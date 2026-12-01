package ocpp

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Actions.
const (
	ActionStart        = "ocpp.start"
	ActionStop         = "ocpp.stop"
	ActionSetCurrent   = "ocpp.set_current"
	ActionAvailability = "ocpp.availability"
	ActionReset        = "ocpp.reset"
	ActionTrigger      = "ocpp.trigger"
	ActionUnlock       = "ocpp.unlock"
)

// The identity dc-ems's simulated charge point boots with (package sim).
const (
	simVendor = "dc-ems"
	simModel  = "simulator"
)

// connector is what a station said about one connector.
type connector struct {
	Status, Error, Info string
	Tx                  int       `json:"tx"`
	TxStart             time.Time `json:"txStart"`
	MeterStart          float64   `json:"meterStart"` // Wh
	IDTag               string    `json:"idTag"`

	powerW, energyWh, soc, offeredA *float64
	currentA, voltageV              [3]*float64
	meterAt                         time.Time
	limitA                          *float64
}

// Station is a charge point: the adapter of a device with driver ocpp.
type Station struct {
	c        *CentralSystem
	dev      string
	name     string
	id       string
	oc       *config.OCPPDevice
	password string

	mu       sync.Mutex
	online   bool
	remote   string
	lastMsg  time.Time
	vendor   string
	model    string
	firmware string
	serial   string
	fwStatus string
	station  connector // connector 0
	conns    []*connector
}

func newStation(c *CentralSystem, dev *config.Device, password string) *Station {
	st := &Station{c: c, dev: dev.ID, name: dev.Name, id: dev.OCPP.StationID, oc: dev.OCPP, password: password}
	for i := 0; i < dev.OCPP.Connectors; i++ {
		st.conns = append(st.conns, &connector{})
	}
	return st
}

func (st *Station) kvKey(n int) string { return fmt.Sprintf("ocpp.%s.c%d", st.id, n) }

// restore loads the connectors' running transactions.
func (st *Station) restore() {
	for i, cn := range st.conns {
		if v, ok, err := st.c.db.GetKV(context.Background(), st.kvKey(i+1)); err == nil && ok {
			var saved connector
			if jsonUnmarshal(v, &saved) == nil {
				cn.Tx, cn.TxStart, cn.MeterStart, cn.IDTag = saved.Tx, saved.TxStart, saved.MeterStart, saved.IDTag
			}
		}
	}
}

func (st *Station) save(n int) {
	cn := st.conns[n-1]
	st.c.saveKV(st.kvKey(n), connector{Tx: cn.Tx, TxStart: cn.TxStart, MeterStart: cn.MeterStart, IDTag: cn.IDTag})
}

func (st *Station) setOnline(on bool, remote string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.online, st.remote = on, remote
	if on {
		st.lastMsg = st.c.now()
	}
}

func (st *Station) seen() {
	st.mu.Lock()
	st.lastMsg = st.c.now()
	st.mu.Unlock()
}

func (st *Station) authorized(tag string) bool {
	return tag == st.oc.IDTag || len(st.oc.AuthorizedTags) == 0 || slices.Contains(st.oc.AuthorizedTags, tag)
}

func (st *Station) boot(r *core.BootNotificationRequest) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.vendor, st.model, st.firmware = r.ChargePointVendor, r.ChargePointModel, r.FirmwareVersion
	st.serial = r.ChargePointSerialNumber
	if st.serial == "" {
		st.serial = r.ChargeBoxSerialNumber
	}
}

// conn returns connector n (1-based), or nil.
func (st *Station) conn(n int) *connector {
	if n < 1 || n > len(st.conns) {
		return nil
	}
	return st.conns[n-1]
}

func (st *Station) status(r *core.StatusNotificationRequest) {
	st.mu.Lock()
	defer st.mu.Unlock()
	cn := &st.station
	if r.ConnectorId > 0 {
		if cn = st.conn(r.ConnectorId); cn == nil {
			return
		}
	}
	cn.Status, cn.Info = string(r.Status), r.Info
	cn.Error = string(r.ErrorCode)
	if cn.Error == string(core.NoError) {
		cn.Error = ""
	}
	if r.ConnectorId > 0 && r.Status == core.ChargePointStatusAvailable && cn.Tx != 0 {
		// A connector that is available again has no transaction; the
		// stop may have been lost.
		cn.Tx = 0
		st.save(r.ConnectorId)
	}
}

func (st *Station) startTx(r *core.StartTransactionRequest, tx int) bool {
	ok := st.authorized(r.IdTag)
	st.mu.Lock()
	defer st.mu.Unlock()
	cn := st.conn(r.ConnectorId)
	if cn == nil {
		return false
	}
	if ok {
		cn.Tx, cn.MeterStart, cn.IDTag = tx, float64(r.MeterStart), r.IdTag
		cn.TxStart = st.c.now()
		if r.Timestamp != nil {
			cn.TxStart = r.Timestamp.Time
		}
		e := float64(r.MeterStart)
		cn.energyWh = &e
		st.save(r.ConnectorId)
	}
	st.c.log.Info("ocpp transaction started", "station", st.id, "connector", r.ConnectorId, "transaction", tx, "accepted", ok)
	return ok
}

func (st *Station) stopTx(r *core.StopTransactionRequest) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i, cn := range st.conns {
		if cn.Tx == r.TransactionId {
			cn.Tx = 0
			e := float64(r.MeterStop)
			if cn.energyWh == nil || e >= *cn.energyWh {
				cn.energyWh = &e
			}
			st.save(i + 1)
			st.c.log.Info("ocpp transaction stopped", "station", st.id, "connector", i+1, "transaction", r.TransactionId,
				"reason", string(r.Reason), "kwh", (float64(r.MeterStop)-cn.MeterStart)/1000)
			return
		}
	}
}

// scale converts a sampled value to W, Wh, A, V or %.
func scale(v float64, u types.UnitOfMeasure) float64 {
	switch u {
	case types.UnitOfMeasureKW, types.UnitOfMeasureKWh, types.UnitOfMeasureKVA, types.UnitOfMeasureKvar, types.UnitOfMeasureKvarh:
		return v * 1000
	}
	return v
}

func phaseIndex(p types.Phase) int {
	switch p {
	case types.PhaseL1, types.PhaseL1N:
		return 0
	case types.PhaseL2, types.PhaseL2N:
		return 1
	case types.PhaseL3, types.PhaseL3N:
		return 2
	}
	return -1
}

func (st *Station) meterValues(n int, mvs []types.MeterValue) {
	st.mu.Lock()
	defer st.mu.Unlock()
	cn := st.conn(n)
	if cn == nil {
		return // connector 0: the station's main meter, not mapped
	}
	now := st.c.now()
	for _, mv := range mvs {
		var powerSum float64
		havePhasePower := false
		for _, sv := range mv.SampledValue {
			if sv.Format == types.ValueFormatSignedData {
				continue
			}
			if sv.Location != "" && sv.Location != types.LocationOutlet {
				continue // inlet, body or EV readings
			}
			f, err := strconv.ParseFloat(strings.TrimSpace(sv.Value), 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				continue
			}
			f = scale(f, sv.Unit)
			m := sv.Measurand
			if m == "" {
				m = types.MeasurandEnergyActiveImportRegister
			}
			ph := phaseIndex(sv.Phase)
			v := f
			switch m {
			case types.MeasurandEnergyActiveImportRegister:
				if sv.Phase == "" {
					cn.energyWh = &v
				}
			case types.MeasurandPowerActiveImport:
				if sv.Phase == "" {
					cn.powerW = &v
				} else if ph >= 0 {
					powerSum += f
					havePhasePower = true
				}
			case types.MeasurandCurrentImport:
				if ph >= 0 {
					cn.currentA[ph] = &v
				}
			case types.MeasurandVoltage:
				if ph >= 0 {
					cn.voltageV[ph] = &v
				}
			case types.MeasurandSoC:
				cn.soc = &v
			case types.MeasurandCurrentOffered:
				cn.offeredA = &v
			}
		}
		if havePhasePower {
			p := powerSum
			cn.powerW = &p
		}
		cn.meterAt = now
	}
}

func (st *Station) key(q string) model.PointKey { return model.Key(st.dev, q) }

func connPrefix(n int) string { return fmt.Sprintf("c%d.", n) }

// Points describes the station's points.
func (st *Station) Points() []model.PointMeta {
	num := func(q, name, unit string) model.PointMeta {
		return model.PointMeta{Key: st.key(q), Name: name, Unit: unit, Kind: model.KindNumber, Historize: true}
	}
	text := func(q, name string) model.PointMeta {
		return model.PointMeta{Key: st.key(q), Name: name, Kind: model.KindString}
	}
	out := []model.PointMeta{
		text("status", "Station status"), text("error", "Station error"),
		text("vendor", "Vendor"), text("model", "Model"), text("firmware", "Firmware"), text("firmware_status", "Firmware update"),
		num("last_message_age", "Seconds since the last message", "s"),
		num("min_current", "Lowest current limit", "A"),
		num("max_current", "Highest current limit", "A"),
	}
	for n := 1; n <= len(st.conns); n++ {
		p := connPrefix(n)
		c := fmt.Sprintf("Connector %d ", n)
		out = append(out,
			text(p+"status", c+"status"), text(p+"error", c+"error"),
			model.PointMeta{Key: st.key(p + "charging"), Name: c + "charging", Kind: model.KindBool, Historize: true},
			model.PointMeta{Key: st.key(p + "connected"), Name: c + "vehicle connected", Kind: model.KindBool, Historize: true},
			num(p+"transaction", c+"transaction", ""),
			num(p+"power", c+"power", "kW"),
			num(p+"energy", c+"meter", "kWh"),
			num(p+"session_energy", c+"energy this session", "kWh"),
			num(p+"current_l1", c+"current L1", "A"), num(p+"current_l2", c+"current L2", "A"), num(p+"current_l3", c+"current L3", "A"),
			num(p+"voltage_l1", c+"voltage L1", "V"), num(p+"voltage_l2", c+"voltage L2", "V"), num(p+"voltage_l3", c+"voltage L3", "V"),
			num(p+"soc", c+"vehicle state of charge", "%"),
			num(p+"limit", c+"current limit", "A"),
			num(p+"offered", c+"current offered", "A"),
		)
	}
	return out
}

// Actions lists the commands.
func (st *Station) Actions() []adapter.Action {
	return []adapter.Action{
		{Name: ActionStart, MinRole: "operator", Description: "Start charging on a connector (channel), as a remote start with the station's id tag."},
		{Name: ActionStop, MinRole: "operator", Description: "Stop the transaction on a connector (channel)."},
		{Name: ActionSetCurrent, MinRole: "operator", Description: fmt.Sprintf("Limit a connector (channel) to a current: 0 pauses, or %g-%g A.", st.oc.MinCurrent, st.oc.MaxCurrent)},
		{Name: ActionAvailability, MinRole: "operator", Description: "Make a connector (channel; 0 the station) available (true) or unavailable (false)."},
		{Name: ActionReset, MinRole: "maintenance", Description: "Restart the station: soft or hard."},
		{Name: ActionTrigger, MinRole: "maintenance", Description: "Ask for a message now: StatusNotification, MeterValues, BootNotification or Heartbeat."},
		{Name: ActionUnlock, MinRole: "maintenance", Description: "Release the cable of a connector (channel)."},
	}
}

// Connect succeeds once the station has connected.
func (st *Station) Connect(context.Context) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.online {
		return fmt.Errorf("station %s has not connected to %s%s", st.id, st.c.cfg.Path, st.id)
	}
	return nil
}

// Close does nothing: the central system owns the connection.
func (st *Station) Close() error { return nil }

// fresh is how long meter values stand while charging.
func (st *Station) fresh() time.Duration {
	if m := st.c.cfg.MeterInterval.D(); m > 0 {
		return max(3*m, time.Minute)
	}
	return 2 * time.Minute
}

// Poll returns what the station last said. While a connector charges,
// power and currents older than three meter intervals are left out, so
// they turn stale; when it does not, they are zero.
func (st *Station) Poll(context.Context) ([]model.Sample, error) {
	now := st.c.now()
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.online {
		return nil, fmt.Errorf("station %s is not connected", st.id)
	}
	var out []model.Sample
	q := model.QualityGood
	if st.vendor == simVendor && st.model == simModel {
		// dc-ems's simulated charge point: its values are not measured.
		q = model.QualitySimulated
	}
	put := func(k string, v model.Value) {
		out = append(out, model.Sample{Key: st.key(k), Value: v, Time: now, Quality: q})
	}
	num := func(q string, p *float64, f float64) {
		if p != nil {
			put(q, model.Number(math.Round(*p*f*1000)/1000))
		}
	}
	put("status", model.String(st.station.Status))
	put("error", model.String(st.station.Error))
	put("vendor", model.String(st.vendor))
	put("model", model.String(st.model))
	put("firmware", model.String(st.firmware))
	put("firmware_status", model.String(st.fwStatus))
	put("last_message_age", model.Number(math.Round(now.Sub(st.lastMsg).Seconds())))
	put("min_current", model.Number(st.oc.MinCurrent))
	put("max_current", model.Number(st.oc.MaxCurrent))
	zero := 0.0
	for i, cn := range st.conns {
		p := connPrefix(i + 1)
		charging := cn.Status == string(core.ChargePointStatusCharging)
		put(p+"status", model.String(cn.Status))
		put(p+"error", model.String(cn.Error))
		put(p+"charging", model.Bool(charging))
		put(p+"connected", model.Bool(plugged(cn.Status)))
		put(p+"transaction", model.Number(float64(cn.Tx)))
		num(p+"energy", cn.energyWh, 1e-3)
		if cn.Tx != 0 && cn.energyWh != nil && *cn.energyWh >= cn.MeterStart {
			se := *cn.energyWh - cn.MeterStart
			num(p+"session_energy", &se, 1e-3)
		}
		num(p+"limit", cn.limitA, 1)
		isFresh := !cn.meterAt.IsZero() && now.Sub(cn.meterAt) <= st.fresh()
		switch {
		case isFresh:
			pw := cn.powerW
			if pw == nil && !charging {
				pw = &zero
			}
			num(p+"power", pw, 1e-3)
			for ph := 0; ph < 3; ph++ {
				q := fmt.Sprintf("%scurrent_l%d", p, ph+1)
				c := cn.currentA[ph]
				if c == nil && !charging {
					c = &zero
				}
				num(q, c, 1)
				num(fmt.Sprintf("%svoltage_l%d", p, ph+1), cn.voltageV[ph], 1)
			}
			num(p+"soc", cn.soc, 1)
			num(p+"offered", cn.offeredA, 1)
		case !charging:
			num(p+"power", &zero, 1)
			for ph := 1; ph <= 3; ph++ {
				num(fmt.Sprintf("%scurrent_l%d", p, ph), &zero, 1)
			}
		}
	}
	return out, nil
}

// plugged reports whether a status means a vehicle is connected.
func plugged(s string) bool {
	switch core.ChargePointStatus(s) {
	case core.ChargePointStatusPreparing, core.ChargePointStatusCharging, core.ChargePointStatusSuspendedEV,
		core.ChargePointStatusSuspendedEVSE, core.ChargePointStatusFinishing:
		return true
	}
	return false
}

func (st *Station) connectorOf(c adapter.Command, allowStation bool) (int, error) {
	n := c.Channel
	if n == 0 && !allowStation {
		n = 1
	}
	if n < 0 || n > len(st.conns) || (n == 0 && !allowStation) {
		return 0, &adapter.InvalidError{Reason: fmt.Sprintf("the station has connectors 1-%d", len(st.conns))}
	}
	return n, nil
}

// Execute carries out a command.
func (st *Station) Execute(ctx context.Context, c adapter.Command) (adapter.Result, error) {
	switch c.Action {
	case ActionStart:
		n, err := st.connectorOf(c, false)
		if err != nil {
			return adapter.Result{}, err
		}
		st.mu.Lock()
		tx := st.conns[n-1].Tx
		st.mu.Unlock()
		if tx != 0 {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("transaction %d is running on connector %d", tx, n)}
		}
		if err := st.c.RemoteStart(ctx, st.id, n, st.oc.IDTag); err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: fmt.Sprintf("connector %d: the station accepted the remote start; charging begins when a vehicle is connected", n)}, nil
	case ActionStop:
		n, err := st.connectorOf(c, false)
		if err != nil {
			return adapter.Result{}, err
		}
		st.mu.Lock()
		tx := st.conns[n-1].Tx
		st.mu.Unlock()
		if tx == 0 {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("no transaction is running on connector %d", n)}
		}
		if err := st.c.RemoteStop(ctx, st.id, tx); err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: fmt.Sprintf("connector %d: transaction %d stopping", n, tx),
			Expect: []adapter.Expectation{{Key: st.key(connPrefix(n) + "transaction"), AnyOf: []model.Value{model.Number(0)}}}}, nil
	case ActionSetCurrent:
		n, err := st.connectorOf(c, false)
		if err != nil {
			return adapter.Result{}, err
		}
		a, ok := c.Value.Float()
		if !ok || math.IsNaN(a) || (a != 0 && (a < st.oc.MinCurrent || a > st.oc.MaxCurrent)) {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("the current is 0 (pause) or %g-%g A", st.oc.MinCurrent, st.oc.MaxCurrent)}
		}
		if err := st.SetCurrent(ctx, n, a); err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: fmt.Sprintf("connector %d limited to %g A", n, a),
			Expect: []adapter.Expectation{{Key: st.key(connPrefix(n) + "limit"), AnyOf: []model.Value{model.Number(math.Trunc(a*10) / 10)}}}}, nil
	case ActionAvailability:
		n, err := st.connectorOf(c, true)
		if err != nil {
			return adapter.Result{}, err
		}
		if c.Value.Kind() != model.KindBool {
			return adapter.Result{}, &adapter.InvalidError{Reason: "the value is true (available) or false (unavailable)"}
		}
		msg, err := st.c.Availability(ctx, st.id, n, c.Value.IsTrue())
		if err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: msg}, nil
	case ActionReset:
		kind := strings.ToLower(c.Value.Text())
		if kind != "soft" && kind != "hard" {
			return adapter.Result{}, &adapter.InvalidError{Reason: "the value is soft or hard"}
		}
		if err := st.c.Reset(ctx, st.id, kind == "hard"); err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: "the station is restarting (" + kind + ")"}, nil
	case ActionTrigger:
		msg := c.Value.Text()
		switch msg {
		case "StatusNotification", "MeterValues", "BootNotification", "Heartbeat", "DiagnosticsStatusNotification", "FirmwareStatusNotification":
		default:
			return adapter.Result{}, &adapter.InvalidError{Reason: "the value is StatusNotification, MeterValues, BootNotification or Heartbeat"}
		}
		n, err := st.connectorOf(c, true)
		if err != nil {
			return adapter.Result{}, err
		}
		if err := st.c.Trigger(ctx, st.id, msg, n); err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: "the station sends " + msg}, nil
	case ActionUnlock:
		n, err := st.connectorOf(c, false)
		if err != nil {
			return adapter.Result{}, err
		}
		if err := st.c.Unlock(ctx, st.id, n); err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: fmt.Sprintf("connector %d unlocked", n)}, nil
	}
	return adapter.Result{}, adapter.ErrUnsupported
}

// SetCurrent limits a connector, in A, with a TxDefaultProfile; in W for
// stations that take only watts, at 230 V per phase as evcc converts.
func (st *Station) SetCurrent(ctx context.Context, n int, a float64) error {
	a = math.Trunc(a*10) / 10
	unit, limit := types.ChargingRateUnitAmperes, a
	if st.oc.RateUnit == "W" {
		unit, limit = types.ChargingRateUnitWatts, math.Trunc(a*230*float64(st.oc.Phases))
	}
	if err := st.c.SetLimit(ctx, st.id, n, n, unit, limit); err != nil {
		return err
	}
	st.mu.Lock()
	st.conns[n-1].limitA = &a
	st.mu.Unlock()
	return nil
}

// Phases is the number of phases the station charges on.
func (st *Station) Phases() int { return st.oc.Phases }

// Limits returns the current limits, in A.
func (st *Station) Limits() (minA, maxA float64) { return st.oc.MinCurrent, st.oc.MaxCurrent }

// Connectors returns the number of connectors.
func (st *Station) Connectors() int { return len(st.conns) }
