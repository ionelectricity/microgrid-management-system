package snmp

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// varbind is one object instance of the tree.
type varbind struct {
	oid OID
	typ gosnmp.Asn1BER
	val any
}

func (v varbind) pdu() gosnmp.SnmpPDU {
	return gosnmp.SnmpPDU{Name: v.oid.Dotted(), Type: v.typ, Value: v.val}
}

// tree is a sorted snapshot of the served objects.
type tree struct{ vbs []varbind }

func (t *tree) get(o OID) (varbind, bool) {
	i, ok := slices.BinarySearchFunc(t.vbs, o, func(v varbind, o OID) int { return Compare(v.oid, o) })
	if !ok {
		return varbind{}, false
	}
	return t.vbs[i], true
}

func (t *tree) next(o OID) (varbind, bool) {
	i, found := slices.BinarySearchFunc(t.vbs, o, func(v varbind, o OID) int { return Compare(v.oid, o) })
	if found {
		i++
	}
	if i >= len(t.vbs) {
		return varbind{}, false
	}
	return t.vbs[i], true
}

// indexer gives every point a stable row index, kept in the database, so
// that an index means the same point across restarts (RFC 6933 asks the
// same of entPhysicalIndex).
type indexer struct {
	mu   sync.Mutex
	db   *db.DB
	idx  map[model.PointKey]uint32
	last uint32
}

const kvIndex = "snmp.point_index"

func newIndexer(ctx context.Context, d *db.DB) (*indexer, error) {
	ix := &indexer{db: d, idx: map[model.PointKey]uint32{}}
	v, ok, err := d.GetKV(ctx, kvIndex)
	if err != nil {
		return nil, err
	}
	if ok {
		if err := json.Unmarshal([]byte(v), &ix.idx); err != nil {
			ix.idx = map[model.PointKey]uint32{}
		}
	}
	for _, n := range ix.idx {
		ix.last = max(ix.last, n)
	}
	return ix, nil
}

// assign returns the indices of keys, giving new keys the next numbers.
func (ix *indexer) assign(keys []model.PointKey) map[model.PointKey]uint32 {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	added := false
	for _, k := range keys {
		if _, ok := ix.idx[k]; !ok {
			ix.last++
			ix.idx[k] = ix.last
			added = true
		}
	}
	out := make(map[model.PointKey]uint32, len(keys))
	for _, k := range keys {
		out[k] = ix.idx[k]
	}
	if added && ix.db != nil {
		b, _ := json.Marshal(ix.idx)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = ix.db.SetKV(ctx, kvIndex, string(b))
		cancel()
	}
	return out
}

// Sensor types, scales and states of ENTITY-SENSOR-MIB (RFC 3433).
const (
	sensorOther      = 1
	sensorVoltsAC    = 3
	sensorVoltsDC    = 4
	sensorAmperes    = 5
	sensorWatts      = 6
	sensorHertz      = 7
	sensorCelsius    = 8
	sensorPercentRH  = 9
	sensorTruthValue = 12

	scaleMilli = 8
	scaleUnits = 9
	scaleKilo  = 10

	statusOK             = 1
	statusUnavailable    = 2
	statusNonoperational = 3
)

type sensorKind struct{ typ, scale, precision int }

// dcHints are words in a point key that mark a DC voltage.
var dcHints = []string{"dc", "bus.", "battery", "pv.", "sector", "mppt", "string"}

// sensorOf maps a point to a sensor type, or reports false for points that
// fit none (text points, and units without a type are served as other).
func sensorOf(m model.PointMeta) (sensorKind, bool) {
	if m.Kind == model.KindBool {
		return sensorKind{sensorTruthValue, scaleUnits, 0}, true
	}
	if m.Kind != model.KindNumber {
		return sensorKind{}, false
	}
	k := strings.ToLower(string(m.Key))
	switch m.Unit {
	case "V":
		for _, h := range dcHints {
			if strings.Contains(k, h) {
				return sensorKind{sensorVoltsDC, scaleUnits, 1}, true
			}
		}
		return sensorKind{sensorVoltsAC, scaleUnits, 1}, true
	case "A":
		return sensorKind{sensorAmperes, scaleUnits, 2}, true
	case "mA":
		return sensorKind{sensorAmperes, scaleMilli, 1}, true
	case "W":
		return sensorKind{sensorWatts, scaleUnits, 0}, true
	case "kW":
		return sensorKind{sensorWatts, scaleKilo, 2}, true
	case "Hz":
		return sensorKind{sensorHertz, scaleUnits, 2}, true
	case "°C":
		return sensorKind{sensorCelsius, scaleUnits, 1}, true
	case "%":
		if strings.Contains(k, "humidity") {
			return sensorKind{sensorPercentRH, scaleUnits, 0}, true
		}
	}
	return sensorKind{sensorOther, scaleUnits, 2}, true
}

// sensorValue encodes a value as EntitySensorValue. RFC 3433 limits
// percentRH to 0-100 with no decimals and the rest to ±10^9.
func sensorValue(s sensorKind, v model.Value) (int, bool) {
	if s.typ == sensorTruthValue {
		if v.IsTrue() {
			return 1, true
		}
		return 2, true
	}
	f, ok := v.Float()
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	x := math.Round(f * math.Pow10(s.precision))
	if s.typ == sensorPercentRH {
		x = math.Max(0, math.Min(100, math.Round(f)))
	}
	if x > 1e9 || x < -1e9 {
		return 0, false
	}
	return int(x), true
}

// Sources are what the agent serves.
type Sources struct {
	Config  *config.Config
	Hub     *hub.Hub
	Alarms  *alarm.Engine
	Journal *journal.Journal
	Version string
	// Interval returns a device's poll interval, for the sensors' update
	// rate.
	Interval func(device string) time.Duration
	// Engine is the SNMP engine, shared with the trap sender. Default:
	// loaded from the database.
	Engine *Engine
}

// builder makes trees.
type builder struct {
	src    Sources
	engine *Engine
	ix     *indexer

	mu      sync.Mutex
	cached  *tree
	builtAt time.Time
}

func str(o OID, s string) varbind { return varbind{o, gosnmp.OctetString, s} }
func integer(o OID, n int) varbind {
	return varbind{o, gosnmp.Integer, max(math.MinInt32, min(math.MaxInt32, n))}
}
func gauge(o OID, n uint) varbind { return varbind{o, gosnmp.Gauge32, uint(min(n, math.MaxUint32))} }

// current returns the tree, rebuilt at most once a second: a walk sees one
// consistent snapshot.
func (b *builder) current() *tree {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cached != nil && time.Since(b.builtAt) < time.Second {
		return b.cached
	}
	b.cached, b.builtAt = b.build(), time.Now()
	return b.cached
}

func (b *builder) build() *tree {
	cfg := b.src.Config
	a := cfg.SNMP.Agent
	var vbs []varbind
	add := func(v ...varbind) { vbs = append(vbs, v...) }

	sys := func(n uint32) OID { return OIDSystem.Append(n, 0) }
	add(str(sys(1), "dc-ems "+b.src.Version+", "+cfg.Site.Name),
		varbind{sys(2), gosnmp.ObjectIdentifier, OIDDcEmsProduct.Dotted()},
		varbind{sys(3), gosnmp.TimeTicks, b.engine.Ticks()},
		str(sys(4), a.Contact), str(sys(5), cfg.Site.ID), str(sys(6), a.Location),
		integer(sys(7), 72)) // application and end-to-end layers

	_, states := b.src.Hub.Snapshot()
	byKey := map[model.PointKey]model.PointState{}
	for _, s := range states {
		byKey[s.Key] = s
	}
	var metas []model.PointMeta
	for _, m := range b.src.Hub.AllMeta() {
		if len(a.Points) == 0 || config.MatchAny(a.Points, string(m.Key)) {
			metas = append(metas, m)
		}
	}
	keys := make([]model.PointKey, len(metas))
	for i, m := range metas {
		keys[i] = m.Key
	}
	idx := b.ix.assign(keys)
	now := time.Now()

	// ENTITY-MIB and ENTITY-SENSOR-MIB.
	for _, m := range metas {
		sk, ok := sensorOf(m)
		if !ok {
			continue
		}
		i := idx[m.Key]
		phys := func(col uint32) OID { return OIDEntPhysicalEntry.Append(col, i) }
		sens := func(col uint32) OID { return OIDEntPhySensorEntry.Append(col, i) }
		name := m.Name
		if name == "" {
			name = string(m.Key)
		}
		add(str(phys(2), name), varbind{phys(3), gosnmp.ObjectIdentifier, ".0.0"}, integer(phys(4), 0), integer(phys(5), 8),
			integer(phys(6), -1), str(phys(7), string(m.Key)), str(phys(8), ""), str(phys(9), ""), str(phys(10), b.src.Version),
			str(phys(11), ""), str(phys(12), ""), str(phys(13), ""), str(phys(14), ""), str(phys(15), ""), integer(phys(16), 2))
		st, have := byKey[m.Key]
		status, value, stamp := statusUnavailable, 0, uint32(0)
		if have {
			if v, ok := sensorValue(sk, st.Value); ok {
				value = v
				switch st.Quality {
				case model.QualityGood, model.QualitySimulated:
					status = statusOK
				case model.QualityBad:
					status = statusNonoperational
				}
			} else {
				status = statusNonoperational
			}
			stamp = b.engine.TicksAt(time.UnixMilli(st.TS))
		}
		rate := uint(0)
		if b.src.Interval != nil {
			rate = uint(b.src.Interval(m.Key.Device()).Milliseconds())
		}
		add(integer(sens(1), sk.typ), integer(sens(2), sk.scale), integer(sens(3), sk.precision), integer(sens(4), value),
			integer(sens(5), status), str(sens(6), m.Unit), varbind{sens(7), gosnmp.TimeTicks, stamp}, gauge(sens(8), rate))
	}

	// SEMITRONICA-DC-EMS-MIB.
	site := func(n uint32) OID { return OIDDcEmsSite.Append(n, 0) }
	alarms := b.src.Alarms.List()
	crit, warn := 0, 0
	for _, al := range alarms {
		if al.Severity == alarm.Critical {
			crit++
		} else {
			warn++
		}
	}
	head := journal.Head{}
	if b.src.Journal != nil {
		head = b.src.Journal.Head()
	}
	add(str(site(1), cfg.Site.ID), str(site(2), cfg.Site.Name), str(site(3), b.src.Version), gauge(site(4), uint(len(metas))),
		gauge(site(5), uint(len(alarms))), gauge(site(6), uint(crit)), gauge(site(7), uint(warn)),
		gauge(site(8), uint(max(head.ID, 0))), str(site(9), head.Hash))
	for _, m := range metas {
		i := idx[m.Key]
		col := func(c uint32) OID { return OIDDcEmsPointEntry.Append(c, i) }
		st, have := byKey[m.Key]
		text, milli, quality, age := "", 0, 2, uint(0)
		if have {
			text = st.Value.Text()
			if f, ok := st.Value.Float(); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
				milli = int(math.Max(math.MinInt32, math.Min(math.MaxInt32, math.Round(f*1000))))
			}
			quality = int(st.Quality) + 1
			if st.TS > 0 {
				age = uint(max(0, now.Sub(time.UnixMilli(st.TS)).Seconds()))
			}
		}
		add(str(col(2), string(m.Key)), str(col(3), m.Name), str(col(4), m.Unit), str(col(5), text), integer(col(6), milli),
			integer(col(7), quality), gauge(col(8), age), str(col(9), m.Key.Device()))
	}
	stateNum := map[string]int{alarm.StateActiveUnacked: 1, alarm.StateActiveAcked: 2, alarm.StateClearedUnacked: 3, alarm.StateShelved: 4}
	for _, al := range alarms {
		if al.ID <= 0 {
			continue
		}
		i := uint32(al.ID)
		col := func(c uint32) OID { return OIDDcEmsAlarmEntry.Append(c, i) }
		sev := 1
		if al.Severity == alarm.Critical {
			sev = 2
		}
		add(str(col(2), al.Key), str(col(3), al.Name), integer(col(4), sev), integer(col(5), stateNum[al.State]),
			str(col(6), al.Message), str(col(7), string(al.Point)), str(col(8), al.RaisedAt.UTC().Format(time.RFC3339)))
	}
	slices.SortFunc(vbs, func(x, y varbind) int { return Compare(x.oid, y.oid) })
	return &tree{vbs: vbs}
}
