// Package sim is the simulator adapter. It stands in for hardware in demos
// and integration tests, and every value it produces is flagged
// "simulated", so no screen can mistake it for a measurement.
//
// Two profiles exist. "datacenter" simulates aisle temperatures and
// humidities, differential pressure, leak and door contacts, and IT and
// facility power. "dcbus" simulates a bipolar DC bus that follows an LFP
// battery, PV, an inverter, insulation monitoring, and sector controllers
// that run the Table 9.1 pre-charge state machine (a Go port of
// ionelectricity/dc-microgrid-precharge), so the full command path, from the
// dashboard to the controller's state, can be exercised without hardware.
//
// The numbers are illustrative: they follow the ratings of the
// installation the backend was written for (a 30 kWh battery between 557 V
// and 691 V, 10 kWp of PV, sector controllers with U1 260 V, Umin 200 V,
// Umax 400 V per pole), not measurements.
package sim

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/dcgrid"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// ActionInject starts a simulated incident.
const ActionInject = "sim.inject"

// ActionIOSet switches a simulated dry-contact output.
const ActionIOSet = "io.set"

const step = 100 * time.Millisecond

// Sim is the adapter.
type Sim struct {
	id      string
	profile string
	rng     *rand.Rand
	now     func() time.Time
	last    time.Time
	elapsed time.Duration // simulated time since start

	dc *dcBus
	dt *dataCenter
}

// New returns a simulator for a device.
func New(d *config.Device) *Sim {
	s := &Sim{id: d.ID, profile: d.Simulator.Profile, now: time.Now,
		rng: rand.New(rand.NewPCG(uint64(d.Simulator.Seed), 0x9e3779b97f4a7c15))}
	switch s.profile {
	case config.ProfileDCBus:
		s.dc = newDCBus(d.Simulator.Sectors, s.rng)
	default:
		s.dt = newDataCenter(d.Simulator.Zones, s.rng)
	}
	return s
}

// SetClock replaces the clock, for tests.
func (s *Sim) SetClock(now func() time.Time) { s.now = now }

func (s *Sim) key(q string) model.PointKey { return model.Key(s.id, q) }

// Points implements adapter.Adapter.
func (s *Sim) Points() []model.PointMeta {
	var defs [][4]string
	if s.dc != nil {
		defs = s.dc.points()
	} else {
		defs = s.dt.points()
	}
	out := make([]model.PointMeta, 0, len(defs))
	for _, d := range defs {
		m := model.PointMeta{Key: s.key(d[0]), Name: d[1], Unit: d[2], Kind: model.KindNumber, Historize: true}
		switch d[3] {
		case "bool":
			m.Kind = model.KindBool
		case "bool-w":
			m.Kind, m.Writable = model.KindBool, true
		case "string":
			m.Kind, m.Historize = model.KindString, false
		}
		out = append(out, m)
	}
	return out
}

// Actions implements adapter.Adapter.
func (s *Sim) Actions() []adapter.Action {
	inject := adapter.Action{Name: ActionInject, MinRole: "maintenance", Description: "Start a simulated incident: " + strings.Join(s.incidents(), ", ") + "."}
	if s.dc == nil {
		return []adapter.Action{inject, {Name: ActionIOSet, MinRole: "operator", Description: "Switch a dry-contact output (io.do1, io.do2) on or off."}}
	}
	return []adapter.Action{
		{Name: dcgrid.ActionPrecharge, MinRole: "operator", Description: "Start the sector's pre-charge; the controller then closes the main contact."},
		{Name: dcgrid.ActionOpen, MinRole: "operator", Description: "Open the sector."},
		{Name: dcgrid.ActionReset, MinRole: "operator", Description: "Reset the sector's fault."},
		inject,
	}
}

func (s *Sim) incidents() []string {
	if s.dc != nil {
		return []string{"precharge_timeout", "overcurrent", "overtemperature", "bus_undervoltage", "insulation_fault"}
	}
	return []string{"hot_aisle_overheat", "leak", "door_open", "smoke", "cooling_failure", "utility_failure"}
}

// Connect implements adapter.Adapter.
func (s *Sim) Connect(context.Context) error {
	s.last = s.now()
	return nil
}

// Poll implements adapter.Adapter. It advances the model to now in 100 ms
// steps (at most 5 s at once) and returns its state.
func (s *Sim) Poll(context.Context) ([]model.Sample, error) {
	now := s.now()
	gap := min(now.Sub(s.last), 5*time.Second)
	s.last = now
	for ; gap > 0; gap -= step {
		dt := min(gap, step)
		s.elapsed += dt
		if s.dc != nil {
			s.dc.step(s.elapsed, dt, now)
		} else {
			s.dt.step(s.elapsed, dt, now)
		}
	}
	var vals map[string]model.Value
	if s.dc != nil {
		vals = s.dc.values()
	} else {
		vals = s.dt.values()
	}
	out := make([]model.Sample, 0, len(vals))
	for q, v := range vals {
		out = append(out, model.Sample{Key: s.key(q), Value: v, Time: now, Quality: model.QualitySimulated})
	}
	return out, nil
}

// Execute implements adapter.Adapter.
func (s *Sim) Execute(_ context.Context, c adapter.Command) (adapter.Result, error) {
	if c.Action == ActionInject {
		return s.inject(c)
	}
	if s.dc == nil {
		if c.Action != ActionIOSet {
			return adapter.Result{}, adapter.ErrUnsupported
		}
		idx := map[string]int{"io.do1": 0, "io.do2": 1}
		i, ok := idx[c.Point]
		if !ok || c.Value.Kind() != model.KindBool {
			return adapter.Result{}, &adapter.InvalidError{Reason: "io.set takes point io.do1 or io.do2 and true or false"}
		}
		s.dt.outputs[i] = c.Value.IsTrue()
		return adapter.Result{Message: "simulated output switched",
			Expect: []adapter.Expectation{{Key: s.key(c.Point), AnyOf: []model.Value{c.Value}}}}, nil
	}
	if c.Sector < 1 || c.Sector > len(s.dc.sectors) {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("the simulator has sectors 1-%d", len(s.dc.sectors))}
	}
	f := s.dc.sectors[c.Sector-1].fsm
	switch c.Action {
	case dcgrid.ActionPrecharge:
		f.StartCmd = true
		return adapter.Result{Message: "start command latched in the simulated controller"}, nil
	case dcgrid.ActionOpen:
		f.ForceOpen()
		return adapter.Result{Message: "simulated controller opened"}, nil
	case dcgrid.ActionReset:
		f.ResetCmd = true
		return adapter.Result{Message: "reset command latched in the simulated controller"}, nil
	}
	return adapter.Result{}, adapter.ErrUnsupported
}

func (s *Sim) inject(c adapter.Command) (adapter.Result, error) {
	name := c.Value.Text()
	ok := false
	for _, n := range s.incidents() {
		ok = ok || n == name
	}
	if !ok {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("unknown incident %q; use one of %s", name, strings.Join(s.incidents(), ", "))}
	}
	if s.dc != nil {
		if err := s.dc.inject(name, c.Sector, s.elapsed); err != nil {
			return adapter.Result{}, &adapter.InvalidError{Reason: err.Error()}
		}
	} else if err := s.dt.inject(name, c.Sector, s.elapsed); err != nil {
		return adapter.Result{}, &adapter.InvalidError{Reason: err.Error()}
	}
	return adapter.Result{Message: "simulated incident started: " + name}, nil
}

// Close implements adapter.Adapter.
func (s *Sim) Close() error { return nil }

// walk is a bounded random walk.
type walk struct {
	v, lo, hi, sigma float64
}

func (w *walk) step(r *rand.Rand, dt time.Duration) float64 {
	w.v += r.NormFloat64() * w.sigma * math.Sqrt(dt.Seconds())
	w.v = math.Max(w.lo, math.Min(w.hi, w.v))
	return w.v
}

func round(f float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(f*p) / p
}

// dayFraction is the local time of day from 0 to 1.
func dayFraction(t time.Time) float64 {
	h, m, s := t.Clock()
	return (float64(h) + float64(m)/60 + float64(s)/3600) / 24
}
