package dcgrid

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Device is the device id under which the module publishes derived points.
const Device = "dc"

// Derived point keys.
var (
	KeyBand      = model.Key(Device, "bus.band")
	KeyBandTime  = model.Key(Device, "bus.band_time")
	KeyOperating = model.Key(Device, "bus.operating_state")
)

// Sector actions.
const (
	ActionPrecharge = "sector.precharge"
	ActionOpen      = "sector.open"
	ActionReset     = "sector.reset"
)

// Module derives the bus band and operating state and answers questions
// about the sectors. It is safe for concurrent use.
type Module struct {
	cfg    *config.DCGrid
	th     Thresholds
	hub    *hub.Hub
	busKey model.PointKey

	mu        sync.Mutex
	have      bool
	band      Band
	bandSince time.Time // zero: in the band since before the first sample
}

// New returns the module for a configuration.
func New(cfg *config.DCGrid, h *hub.Hub) *Module {
	return &Module{cfg: cfg, th: ThresholdsFor(cfg.Variant), hub: h, busKey: cfg.BusKey("voltage")}
}

// Thresholds returns the Table 7.1 limits in use.
func (m *Module) Thresholds() Thresholds { return m.th }

// Meta describes the derived points.
func (m *Module) Meta() []model.PointMeta {
	return []model.PointMeta{
		{Key: KeyBand, Name: "Bus voltage band (VDE SPEC 90037 Table 7.1)", Kind: model.KindString},
		{Key: KeyBandTime, Name: "Time in the voltage band", Unit: "s", Kind: model.KindNumber, Historize: false},
		{Key: KeyOperating, Name: "Bus operating state (VDE SPEC 90037 Table 7.2)", Kind: model.KindString},
	}
}

// OnSamples derives the band points from new bus voltage samples. It is a
// hub listener.
func (m *Module) OnSamples(batch []model.Sample) {
	for _, s := range batch {
		if s.Key == m.busKey && s.Quality.Usable() {
			if u, ok := s.Value.Float(); ok {
				m.update(u, s.Time, s.Quality)
			}
		}
	}
}

func (m *Module) update(u float64, at time.Time, q model.Quality) {
	b := m.th.Band(u)
	m.mu.Lock()
	switch {
	case !m.have:
		m.have, m.band, m.bandSince = true, b, time.Time{}
	case b != m.band:
		m.band, m.bandSince = b, at
	}
	since := m.bandSince
	m.mu.Unlock()

	inBand := time.Duration(1<<63 - 1)
	out := []model.Sample{{Key: KeyBand, Value: model.String(string(b)), Time: at, Quality: q}}
	if !since.IsZero() {
		inBand = at.Sub(since)
		out = append(out, model.Sample{Key: KeyBandTime, Value: model.Number(inBand.Seconds()), Time: at, Quality: q})
	}
	out = append(out, model.Sample{Key: KeyOperating, Value: model.String(string(StateOf(b, inBand))), Time: at, Quality: q})
	m.hub.Publish(out)
}

// Sector returns a sector by id.
func (m *Module) Sector(id string) (*config.DCSector, bool) {
	for i := range m.cfg.Sectors {
		if m.cfg.Sectors[i].ID == id {
			return &m.cfg.Sectors[i], true
		}
	}
	return nil, false
}

// ErrStale is returned when the controller's state is not fresh.
var ErrStale = errors.New("no fresh state from the sector controller; commands are blocked until it answers again")

func (m *Module) measured(s *config.DCSector) (Measured, error) {
	st, ok := m.hub.Get(s.Key("state"))
	if !ok || !st.Quality.Usable() {
		return Measured{}, ErrStale
	}
	f, ok := st.Value.Float()
	if !ok {
		return Measured{}, fmt.Errorf("the sector state %q is not a number", st.Value.Text())
	}
	me := Measured{State: SectorState(int(f))}
	me.UA, me.HaveUA = m.hub.Number(s.Key("ua"))
	me.Temperature, me.HaveTemp = m.hub.Number(s.Key("temperature"))
	return me, nil
}

// Check says whether a sector action is allowed now.
func (m *Module) Check(sectorID, action string) error {
	s, ok := m.Sector(sectorID)
	if !ok {
		return fmt.Errorf("no sector %q", sectorID)
	}
	me, err := m.measured(s)
	if err != nil {
		return err
	}
	switch action {
	case ActionPrecharge:
		return CheckStart(me)
	case ActionOpen:
		return CheckOpen(me)
	case ActionReset:
		return CheckReset(me, Limits{U1: s.Limits.U1, Umin: s.Limits.Umin, Umax: s.Limits.Umax, Tmax: s.Limits.Tmax})
	}
	return fmt.Errorf("unknown sector action %q", action)
}

// Watched returns the points whose changes alter the view.
func (m *Module) Watched() []model.PointKey {
	var keys []model.PointKey
	for q := range config.BusQuantities {
		if k := m.cfg.BusKey(q); k != "" {
			keys = append(keys, k)
		}
	}
	for i := range m.cfg.Sectors {
		for q := range config.SectorQuantities {
			keys = append(keys, m.cfg.Sectors[i].Key(q))
		}
	}
	return append(keys, KeyBand, KeyBandTime, KeyOperating)
}

// View is the DC microgrid as the API returns it.
type View struct {
	Variant         int                           `json:"variant"`
	Thresholds      Thresholds                    `json:"thresholds"`
	Bands           map[Band]BandInfo             `json:"bands"`
	OperatingStates map[OperatingState]BandInfo   `json:"operatingStates"`
	SectorStates    map[string]BandInfo           `json:"sectorStates"`
	Bus             BusView                       `json:"bus"`
	Sectors         []SectorView                  `json:"sectors"`
	Points          map[string]*model.PointState `json:"-"`
}

// BusView is the bus.
type BusView struct {
	Band           *model.PointState            `json:"band"`
	BandTime       *model.PointState            `json:"bandTime"`
	OperatingState *model.PointState            `json:"operatingState"`
	Points         map[string]*model.PointState `json:"points"`
	Keys           map[string]model.PointKey    `json:"keys"`
}

// SectorView is a sector.
type SectorView struct {
	ID               string                       `json:"id"`
	Name             string                       `json:"name"`
	Device           string                       `json:"device"`
	State            *int                         `json:"state"`
	StateName        string                       `json:"stateName"`
	StateDescription string                       `json:"stateDescription"`
	IsError          bool                         `json:"isError"`
	Points           map[string]*model.PointState `json:"points"`
	Keys             map[string]model.PointKey    `json:"keys"`
	Limits           LimitsView                   `json:"limits"`
	Commands         map[string]CommandCheck      `json:"commands"`
}

// LimitsView are a sector's settings.
type LimitsView struct {
	U1     float64  `json:"u1"`
	Umin   float64  `json:"umin"`
	Umax   float64  `json:"umax"`
	DeltaU float64  `json:"deltaU"`
	Tmax   *float64 `json:"tmax,omitempty"`
	T1     int64    `json:"t1Ms"`
	T2     int64    `json:"t2Ms"`
	T3     int64    `json:"t3Ms"`
}

// CommandCheck says whether a command is allowed now, and why not.
type CommandCheck struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
}

// View returns the live state of the bus and the sectors.
func (m *Module) View() View {
	get := func(k model.PointKey) *model.PointState {
		if k == "" {
			return nil
		}
		if s, ok := m.hub.Get(k); ok {
			return &s
		}
		return nil
	}
	v := View{
		Variant: m.cfg.Variant, Thresholds: m.th, Bands: Bands, OperatingStates: OperatingStates,
		SectorStates: map[string]BandInfo{},
		Bus: BusView{Band: get(KeyBand), BandTime: get(KeyBandTime), OperatingState: get(KeyOperating),
			Points: map[string]*model.PointState{}, Keys: map[string]model.PointKey{}},
		Sectors: []SectorView{},
	}
	for s, info := range sectorStateInfo {
		v.SectorStates[strconv.Itoa(int(s))] = info
	}
	for q := range config.BusQuantities {
		if k := m.cfg.BusKey(q); k != "" {
			v.Bus.Keys[q] = k
			if p := get(k); p != nil {
				v.Bus.Points[q] = p
			}
		}
	}
	for i := range m.cfg.Sectors {
		s := &m.cfg.Sectors[i]
		l := s.Limits
		sv := SectorView{ID: s.ID, Name: s.Name, Device: s.Device,
			Points: map[string]*model.PointState{}, Keys: map[string]model.PointKey{},
			Limits: LimitsView{U1: l.U1, Umin: l.Umin, Umax: l.Umax, DeltaU: l.DeltaU, Tmax: l.Tmax,
				T1: l.T1.D().Milliseconds(), T2: l.T2.D().Milliseconds(), T3: l.T3.D().Milliseconds()},
			Commands: map[string]CommandCheck{}}
		for q := range config.SectorQuantities {
			k := s.Key(q)
			sv.Keys[q] = k
			if p := get(k); p != nil {
				sv.Points[q] = p
			}
		}
		if me, err := m.measured(s); err == nil {
			st := int(me.State)
			sv.State = &st
			info := me.State.Info()
			sv.StateName, sv.StateDescription, sv.IsError = info.Name, info.Description, me.State.IsError()
		} else {
			sv.StateName, sv.StateDescription = "Unknown", err.Error()
		}
		for _, a := range []string{ActionPrecharge, ActionOpen, ActionReset} {
			if err := m.Check(s.ID, a); err != nil {
				sv.Commands[a] = CommandCheck{Reason: err.Error()}
			} else {
				sv.Commands[a] = CommandCheck{Allowed: true}
			}
		}
		v.Sectors = append(v.Sectors, sv)
	}
	return v
}

// AlarmRules returns the module's built-in alarms: the bus operating state,
// insulation, leakage and each sector's error states.
func (m *Module) AlarmRules() []alarm.Rule {
	rules := []alarm.Rule{{
		ID: "dc-bus-operating-state", Name: "DC bus operating state", Key: KeyOperating, Builtin: true,
		States: map[string]alarm.Severity{
			string(A1): alarm.Critical, string(A2): alarm.Warning, string(A4): alarm.Warning,
			string(A5): alarm.Critical, string(A6): alarm.Critical, string(A7): alarm.Critical,
		},
		Describe: func(v model.Value, _ alarm.Severity) string {
			info := OperatingStates[OperatingState(v.Text())]
			return fmt.Sprintf("DC bus in operating state %s, %s: %s", v.Text(), info.Name, info.Description)
		},
	}}
	f := func(x float64) *float64 { return &x }
	if k := m.cfg.BusKey("insulation"); k != "" && (m.cfg.Insulation.Warning > 0 || m.cfg.Insulation.Critical > 0) {
		l := &alarm.Limits{}
		if m.cfg.Insulation.Warning > 0 {
			l.Warning = f(m.cfg.Insulation.Warning)
		}
		if m.cfg.Insulation.Critical > 0 {
			l.Critical = f(m.cfg.Insulation.Critical)
		}
		rules = append(rules, alarm.Rule{ID: "dc-insulation", Name: "Insulation resistance", Key: k, Low: l, Unit: "kΩ",
			Deadband: 0.05 * max(m.cfg.Insulation.Warning, m.cfg.Insulation.Critical), Delay: 2 * time.Second, Builtin: true})
	}
	if k := m.cfg.BusKey("leakage"); k != "" && (m.cfg.Leakage.Warning > 0 || m.cfg.Leakage.Critical > 0) {
		l := &alarm.Limits{}
		if m.cfg.Leakage.Warning > 0 {
			l.Warning = f(m.cfg.Leakage.Warning)
		}
		if m.cfg.Leakage.Critical > 0 {
			l.Critical = f(m.cfg.Leakage.Critical)
		}
		rules = append(rules, alarm.Rule{ID: "dc-leakage", Name: "Residual current", Key: k, High: l, Unit: "mA",
			Deadband: 0.05 * max(m.cfg.Leakage.Warning, m.cfg.Leakage.Critical), Delay: 2 * time.Second, Builtin: true})
	}
	for i := range m.cfg.Sectors {
		s := m.cfg.Sectors[i]
		states := map[string]alarm.Severity{}
		for st := ErrVoltage; st <= ErrOvertemperature; st++ {
			states[strconv.Itoa(int(st))] = alarm.Critical
		}
		rules = append(rules, alarm.Rule{
			ID: "dc-sector-" + s.ID + "-fault", Name: s.Name + " fault", Key: s.Key("state"), States: states, Builtin: true,
			Describe: func(v model.Value, _ alarm.Severity) string {
				f, _ := v.Float()
				info := SectorState(int(f)).Info()
				return fmt.Sprintf("%s: %s. %s", s.Name, info.Name, info.Description)
			},
		})
	}
	slices.SortFunc(rules, func(a, b alarm.Rule) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	return rules
}
