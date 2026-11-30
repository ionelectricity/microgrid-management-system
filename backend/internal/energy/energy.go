package energy

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Meter describes a meter of the accounting.
type Meter struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Group  string `json:"group"`
	Device string `json:"device,omitempty"`
	Power  string `json:"power,omitempty"`
	Energy string `json:"energy,omitempty"`
	Return string `json:"returnEnergy,omitempty"`
	// Auto is true for a meter found by point name.
	Auto bool `json:"auto,omitempty"`
	// Active is false for a meter that has slots but is no longer
	// configured or found.
	Active bool `json:"active"`
}

type role uint8

const (
	rolePower role = iota
	roleEnergy
	roleReturn
)

type binding struct {
	m     *meter
	role  role
	scale float64 // to kW or kWh; 0 until resolved from the point's unit
}

type meter struct {
	info  Meter
	st    state
	dirty bool
}

// Units reports a point's unit; the hub's metadata in production.
type Units func(model.PointKey) (string, bool)

// Options configures the service.
type Options struct {
	Config *config.Energy
	DB     *db.DB
	Log    *slog.Logger
	// Units gives the unit of a point, to scale W and Wh.
	Units Units
	// DeviceName names a device for auto meters; nil uses the id.
	DeviceName func(string) string
	// Retention keeps slots this long. Zero keeps them forever.
	Retention time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// Service follows the meters and stores their slots.
type Service struct {
	o Options

	mu         sync.Mutex
	meters     map[string]*meter
	bind       map[model.PointKey][]*binding
	checked    map[model.PointKey]bool
	suppressed map[string]bool // auto ids a configured meter takes the place of
	restored   map[string]state
	known      map[string]Meter // meters with stored slots, active or not
	pending    []stored

	kick chan struct{}
	wg   sync.WaitGroup
}

type stored struct {
	meter string
	slot  Slot
}

// New loads the checkpoints and binds the configured meters.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Config == nil {
		o.Config = &config.Energy{}
	}
	s := &Service{o: o, meters: map[string]*meter{}, bind: map[model.PointKey][]*binding{},
		checked: map[model.PointKey]bool{}, suppressed: map[string]bool{}, restored: map[string]state{},
		known: map[string]Meter{}, kick: make(chan struct{}, 1)}
	rows, err := o.DB.R.QueryContext(ctx, `SELECT id, grp, title, state FROM energy_meters`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m Meter
		var st sql.NullString
		if err := rows.Scan(&m.ID, &m.Group, &m.Name, &st); err != nil {
			rows.Close()
			return nil, err
		}
		s.known[m.ID] = m
		if st.Valid && st.String != "" {
			var x state
			if err := json.Unmarshal([]byte(st.String), &x); err != nil {
				o.Log.Warn("energy checkpoint unreadable; the meter starts afresh", "meter", m.ID, "err", err)
				continue
			}
			s.restored[m.ID] = x
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range o.Config.Meters {
		s.add(Meter{ID: c.ID, Name: c.Name, Group: c.Group, Power: c.Power, Energy: c.Energy, Return: c.ReturnEnergy})
		// The auto meter of a point a configured meter reads would count
		// the flow twice.
		s.suppressed[c.ID] = true
		for _, k := range []string{c.Power, c.Energy, c.ReturnEnergy} {
			if p, ok := autoPoint(model.PointKey(k)); ok && k != "" {
				s.suppressed[p.id] = true
			}
		}
	}
	return s, nil
}

// add creates a meter and binds its points. The caller holds mu or owns s.
func (s *Service) add(info Meter) *meter {
	info.Active = true
	if info.Device == "" {
		for _, k := range []string{info.Power, info.Energy, info.Return} {
			if k != "" {
				info.Device = model.PointKey(k).Device()
				break
			}
		}
	}
	m := &meter{info: info, st: s.restored[info.ID]}
	s.meters[info.ID] = m
	for r, k := range map[role]string{rolePower: info.Power, roleEnergy: info.Energy, roleReturn: info.Return} {
		if k != "" {
			s.bind[model.PointKey(k)] = append(s.bind[model.PointKey(k)], &binding{m: m, role: r})
		}
	}
	m.dirty = true
	return m
}

// autoSpec is how a point name makes an auto meter.
type autoSpec struct {
	id, suffix, group string
	role              role
}

var (
	autoNames = map[string]struct {
		suffix, group string
		role          role
	}{
		"grid.power":               {"grid", "grid", rolePower},
		"grid.import_energy":       {"grid", "grid", roleEnergy},
		"grid.export_energy":       {"grid", "grid", roleReturn},
		"pv.power":                 {"pv", "pv", rolePower},
		"pv.energy":                {"pv", "pv", roleEnergy},
		"battery.power":            {"battery", "battery", rolePower},
		"battery.charge_energy":    {"battery", "battery", roleEnergy},
		"battery.discharge_energy": {"battery", "battery", roleReturn},
		"home.power":               {"home", "home", rolePower},
		"facility.power":           {"facility", "facility", rolePower},
		"facility.it_power":        {"it", "it", rolePower},
	}
	lpPower   = regexp.MustCompile(`^(lp[0-9]{1,2})\.charge_power$`)
	ocppPoint = regexp.MustCompile(`^(c[0-9]{1,2})\.(power|energy)$`)
)

// autoPoint tells which auto meter a point belongs to.
func autoPoint(k model.PointKey) (autoSpec, bool) {
	dev, q := k.Split()
	if dev == "" {
		return autoSpec{}, false
	}
	if a, ok := autoNames[q]; ok {
		return autoSpec{id: dev + "." + a.suffix, suffix: a.suffix, group: a.group, role: a.role}, true
	}
	if m := lpPower.FindStringSubmatch(q); m != nil {
		return autoSpec{id: dev + "." + m[1], suffix: m[1], group: "ev", role: rolePower}, true
	}
	if m := ocppPoint.FindStringSubmatch(q); m != nil {
		r := rolePower
		if m[2] == "energy" {
			r = roleEnergy
		}
		return autoSpec{id: dev + "." + m[1], suffix: m[1], group: "ev", role: r}, true
	}
	return autoSpec{}, false
}

// autoBind binds a point to its auto meter, creating the meter. The
// caller holds mu.
func (s *Service) autoBind(k model.PointKey) {
	if !s.o.Config.AutoEnabled() {
		return
	}
	a, ok := autoPoint(k)
	if !ok || s.suppressed[a.id] || s.o.Config.Excluded(a.id) || !config.ValidMeterID(a.id) {
		return
	}
	if ms := s.bind[k]; len(ms) > 0 {
		return // a configured meter reads it
	}
	m, ok := s.meters[a.id]
	if !ok {
		dev := k.Device()
		name := dev
		if s.o.DeviceName != nil {
			name = s.o.DeviceName(dev)
		}
		title := config.EnergyGroups[a.group]
		if a.group == "ev" {
			title = a.suffix
		}
		m = s.add(Meter{ID: a.id, Name: name + " " + title, Group: a.group, Device: dev, Auto: true})
	} else if !m.info.Auto {
		return
	}
	switch a.role {
	case rolePower:
		m.info.Power = string(k)
	case roleEnergy:
		m.info.Energy = string(k)
	case roleReturn:
		m.info.Return = string(k)
	}
	s.bind[k] = append(s.bind[k], &binding{m: m, role: a.role})
	m.dirty = true
}

// scaleOf converts a unit to kW or kWh.
func scaleOf(unit string) float64 {
	switch unit {
	case "W", "Wh":
		return 1e-3
	case "MW", "MWh":
		return 1e3
	}
	return 1
}

// OnSamples is a hub listener: it takes the meters' readings.
func (s *Service) OnSamples(batch []model.Sample) {
	type reading struct {
		at          time.Time
		e, r, p     *float64
		haveReading bool
	}
	var touched map[*meter]*reading
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, smp := range batch {
		bs, ok := s.bind[smp.Key]
		if !ok && !s.checked[smp.Key] {
			s.checked[smp.Key] = true
			s.autoBind(smp.Key)
			bs = s.bind[smp.Key]
		}
		if len(bs) == 0 || !smp.Quality.Usable() {
			continue
		}
		f, ok := smp.Value.Float()
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		for _, b := range bs {
			if b.scale == 0 {
				b.scale = 1
				if s.o.Units != nil {
					if u, ok := s.o.Units(smp.Key); ok {
						b.scale = scaleOf(u)
					}
				}
			}
			if touched == nil {
				touched = map[*meter]*reading{}
			}
			r := touched[b.m]
			if r == nil {
				r = &reading{}
				touched[b.m] = r
			}
			v := f * b.scale
			switch b.role {
			case rolePower:
				r.p = &v
			case roleEnergy:
				r.e = &v
			case roleReturn:
				r.r = &v
			}
			if smp.Time.After(r.at) {
				r.at = smp.Time
			}
		}
	}
	closed := false
	for m, r := range touched {
		if sl := m.st.observe(r.at, r.e, r.r, r.p); sl != nil {
			s.pending = append(s.pending, stored{meter: m.info.ID, slot: *sl})
			closed = true
		}
		m.dirty = true
	}
	if closed {
		select {
		case s.kick <- struct{}{}:
		default:
		}
	}
}

// Run stores closed slots and checkpoints, closes the slots of silent
// meters and applies retention until ctx ends; then it stores the
// checkpoints a last time, so that a restart continues the slots in
// progress.
func (s *Service) Run(ctx context.Context) {
	s.wg.Add(1)
	defer s.wg.Done()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	lastFlush, lastPrune := s.o.Now(), time.Time{}
	for {
		select {
		case <-ctx.Done():
			if err := s.Flush(context.Background()); err != nil {
				s.o.Log.Error("energy checkpoint failed", "err", err)
			}
			return
		case <-s.kick:
			s.flushLogged(ctx)
			lastFlush = s.o.Now()
		case <-tick.C:
			now := s.o.Now()
			s.Expire(now)
			if now.Sub(lastFlush) >= time.Minute {
				s.flushLogged(ctx)
				lastFlush = now
			}
			if now.Sub(lastPrune) >= time.Hour {
				if err := s.Prune(ctx, now); err != nil && ctx.Err() == nil {
					s.o.Log.Warn("energy retention failed", "err", err)
				}
				lastPrune = now
			}
		}
	}
}

// Wait blocks until Run has returned.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) flushLogged(ctx context.Context) {
	if err := s.Flush(ctx); err != nil && ctx.Err() == nil {
		s.o.Log.Error("energy write failed", "err", err)
	}
}

// Expire closes the slots of meters that gave no reading within MaxGap of
// the slot's end.
func (s *Service) Expire(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	closed := false
	for _, m := range s.meters {
		if sl := m.st.expire(now); sl != nil {
			s.pending = append(s.pending, stored{meter: m.info.ID, slot: *sl})
			m.dirty = true
			closed = true
		}
	}
	if closed {
		select {
		case s.kick <- struct{}{}:
		default:
		}
	}
}

// maxPending bounds the slots kept while the database refuses writes.
const maxPending = 50000

// Flush stores the closed slots and the checkpoints of the meters that
// changed, in one transaction.
func (s *Service) Flush(ctx context.Context) error {
	type ck struct {
		info  Meter
		state []byte
	}
	s.mu.Lock()
	rows := s.pending
	s.pending = nil
	var cks []ck
	for _, m := range s.meters {
		if !m.dirty {
			continue
		}
		b, err := json.Marshal(m.st)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		cks = append(cks, ck{m.info, b})
		m.dirty = false
	}
	s.mu.Unlock()
	if len(rows) == 0 && len(cks) == 0 {
		return nil
	}
	err := s.o.DB.Tx(ctx, func(tx *sql.Tx) error {
		for _, c := range cks {
			if _, err := tx.ExecContext(ctx, `INSERT INTO energy_meters (id, grp, title, state) VALUES (?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET grp = excluded.grp, title = excluded.title, state = excluded.state`,
				c.info.ID, c.info.Group, c.info.Name, string(c.state)); err != nil {
				return err
			}
		}
		for _, r := range rows {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO energy_slots (meter, ts, energy, return_energy, partial, recovered)
				VALUES (?, ?, ?, ?, ?, ?)`, r.meter, r.slot.Start.Unix(), round6(r.slot.Energy), round6(r.slot.ReturnEnergy),
				boolInt(r.slot.Partial), boolInt(r.slot.Recovered)); err != nil {
				return err
			}
		}
		return nil
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		// Keep the slots and checkpoints for the next try.
		s.pending = append(rows, s.pending...)
		if n := len(s.pending); n > maxPending {
			s.pending = s.pending[n-maxPending:]
		}
		for _, c := range cks {
			if m, ok := s.meters[c.info.ID]; ok {
				m.dirty = true
			}
		}
		return err
	}
	for _, c := range cks {
		k := c.info
		k.Active = true
		s.known[k.ID] = k
	}
	return nil
}

// Prune deletes slots past the retention.
func (s *Service) Prune(ctx context.Context, now time.Time) error {
	if s.o.Retention <= 0 {
		return nil
	}
	_, err := s.o.DB.W.ExecContext(ctx, `DELETE FROM energy_slots WHERE ts < ?`, now.Add(-s.o.Retention).Unix())
	return err
}

// Meters lists the meters: those followed now, then those with stored
// slots only, by id.
func (s *Service) Meters() []Meter {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Meter, 0, len(s.meters)+len(s.known))
	for _, m := range s.meters {
		out = append(out, m.info)
	}
	for id, k := range s.known {
		if _, ok := s.meters[id]; !ok {
			k.Active = false
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b Meter) int {
		if a.Active != b.Active {
			if a.Active {
				return -1
			}
			return 1
		}
		return cmpString(a.ID, b.ID)
	})
	return out
}

// Current returns the slot in progress of each meter.
func (s *Service) Current() map[string]Slot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Slot, len(s.meters))
	for id, m := range s.meters {
		if !m.st.Cur.Start.IsZero() {
			out[id] = m.st.Cur
		}
	}
	return out
}

func cmpString(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func round6(f float64) float64 { return math.Round(f*1e6) / 1e6 }
