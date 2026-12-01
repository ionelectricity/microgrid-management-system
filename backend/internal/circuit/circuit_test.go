package circuit

import (
	"context"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

type fakeHub struct {
	mu sync.Mutex
	v  map[model.PointKey]model.PointState
}

func (h *fakeHub) Get(k model.PointKey) (model.PointState, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.v[k]
	return s, ok
}

func (h *fakeHub) Publish(b []model.Sample) {
	for _, s := range b {
		h.set(string(s.Key), s.Value, s.Time)
	}
}

func (h *fakeHub) Describe(...model.PointMeta) {}

func (h *fakeHub) set(k string, v model.Value, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.v[model.PointKey(k)] = model.PointState{Key: model.PointKey(k), Value: v, TS: at.UnixMilli(), Quality: model.QualityGood}
}

type sentCmd struct {
	user, target string
	channel      int
	amps         float64
}

type fakeExec struct {
	mu  sync.Mutex
	log []sentCmd
}

func (f *fakeExec) Execute(_ context.Context, s *auth.Session, _ string, r command.Request) (command.Record, error) {
	a, _ := r.Value.Float()
	f.mu.Lock()
	f.log = append(f.log, sentCmd{s.User.Username, r.Target, r.Channel, a})
	f.mu.Unlock()
	return command.Record{Status: command.StatusConfirmed}, nil
}

func (f *fakeExec) take() []sentCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.log
	f.log = nil
	return out
}

const circuitsYAML = `
site: { id: lab, name: Lab, timezone: UTC }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
ocpp: { listen: ["127.0.0.1:0"] }
devices:
  - { id: meter, driver: simulator, simulator: { profile: dcbus } }
  - { id: cp1, driver: ocpp }
  - { id: cp2, driver: ocpp }
circuits:
  - { id: site, name: Grid connection, max_power: 30, power: meter/grid.power, timeout: 10s }
  - id: carport
    parent: site
    max_current: 40
    loads: [{ device: cp1 }, { device: cp2 }]
`

type rig struct {
	s   *Service
	hub *fakeHub
	ex  *fakeExec
	now time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	cfg, err := config.Parse([]byte(circuitsYAML), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	r := &rig{hub: &fakeHub{v: map[model.PointKey]model.PointState{}}, ex: &fakeExec{}, now: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}
	r.s = New(cfg, r.hub, r.ex, d, nil)
	return r
}

// draw sets a connector's phase currents and power, connected.
func (r *rig) draw(dev string, amps float64) {
	for ph := 1; ph <= 3; ph++ {
		r.hub.set(dev+"/c1.current_l"+string(rune('0'+ph)), model.Number(amps), r.now)
	}
	r.hub.set(dev+"/c1.power", model.Number(amps*0.69), r.now)
	r.hub.set(dev+"/c1.connected", model.Bool(true), r.now)
}

func (r *rig) step() []sentCmd {
	r.s.Step(context.Background(), r.now)
	r.s.wg.Wait()
	return r.ex.take()
}

func (r *rig) limit(i int) float64 {
	st, _ := r.hub.Get(key("carport", "load"+string(rune('0'+i))+".limit"))
	f, _ := st.Value.Float()
	return f
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.051 {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestHeadroomIsShared(t *testing.T) {
	r := newRig(t)
	r.hub.set("meter/grid.power", model.Number(10), r.now)
	r.draw("cp1", 0)
	r.draw("cp2", 0)
	sent := r.step()
	// The carport's 40 A would give 20 A each; the site's 20 kW of
	// headroom gives 10 kW, 14.4 A, to each.
	near(t, "cp1", r.limit(1), 14.4)
	near(t, "cp2", r.limit(2), 14.4)
	if len(sent) != 2 || sent[0].user != "circuit:carport" || sent[0].channel != 1 {
		t.Fatalf("sent %+v", sent)
	}
	// Nothing changes: nothing is sent until the minute is up.
	r.now = r.now.Add(time.Second)
	if sent := r.step(); len(sent) != 0 {
		t.Fatalf("resent %+v", sent)
	}
	r.now = r.now.Add(time.Minute)
	if sent := r.step(); len(sent) != 2 {
		t.Fatalf("not reasserted: %+v", sent)
	}
}

func TestOverloadCutsAtOnce(t *testing.T) {
	r := newRig(t)
	r.hub.set("meter/grid.power", model.Number(10), r.now)
	r.draw("cp1", 14)
	r.draw("cp2", 14)
	r.step()
	// The base load jumps: the site is 5 kW over.
	r.now = r.now.Add(time.Second)
	r.hub.set("meter/grid.power", model.Number(35), r.now)
	r.draw("cp1", 14)
	r.draw("cp2", 14)
	sent := r.step()
	if len(sent) != 2 {
		t.Fatalf("the cuts were not sent at once: %+v", sent)
	}
	// 5 kW is 7.25 A at 0.69 kW/A, shared: 3.6 A each.
	near(t, "cp1", r.limit(1), 10.3)
	near(t, "cp2", r.limit(2), 10.3)
	st, _ := r.hub.Get(key("site", "overload"))
	if !st.Value.IsTrue() {
		t.Fatal("the site is over its limit")
	}
}

func TestSilentMeterPausesTheLoads(t *testing.T) {
	r := newRig(t)
	r.hub.set("meter/grid.power", model.Number(10), r.now)
	r.draw("cp1", 10)
	r.draw("cp2", 10)
	r.step()
	r.now = r.now.Add(11 * time.Second)
	r.draw("cp1", 10)
	r.draw("cp2", 10)
	sent := r.step()
	if len(sent) != 2 || sent[0].amps != 0 || sent[1].amps != 0 {
		t.Fatalf("sent %+v", sent)
	}
	if st, _ := r.hub.Get(key("site", "meter_ok")); st.Value.IsTrue() {
		t.Fatal("the meter is silent")
	}
}

func TestIdleConnectorWaitsAtTheMinimum(t *testing.T) {
	r := newRig(t)
	r.hub.set("meter/grid.power", model.Number(0), r.now)
	r.draw("cp1", 0)
	r.hub.set("cp2/c1.connected", model.Bool(false), r.now)
	r.step()
	// The connected one shares with nobody; the idle one waits at 6 A in
	// the 8 A left.
	near(t, "cp1", r.limit(1), 32)
	near(t, "idle cp2", r.limit(2), 6)
	// With the site nearly full, the idle one waits at nothing.
	r.now = r.now.Add(time.Second)
	r.hub.set("meter/grid.power", model.Number(10), r.now)
	r.draw("cp1", 0)
	r.step()
	near(t, "cp1", r.limit(1), 28.9)
	near(t, "idle cp2", r.limit(2), 0)
}

func TestNoStarvation(t *testing.T) {
	r := newRig(t)
	// cp1 charges at 28.9 A, all the site's room; then a car plugs into
	// cp2.
	r.hub.set("meter/grid.power", model.Number(10+28.9*0.69), r.now)
	r.draw("cp1", 28.9)
	r.draw("cp2", 0)
	sent := r.step()
	// cp1 is cut to its share at once; cp2 may only grow as the meter
	// shows the room.
	near(t, "cp1", r.limit(1), 14.4)
	near(t, "cp2 before the room shows", r.limit(2), 0)
	if len(sent) != 2 {
		t.Fatalf("sent %+v", sent)
	}
	// cp1 has followed; 30 s on, cp2 may take the room.
	r.now = r.now.Add(30 * time.Second)
	r.hub.set("meter/grid.power", model.Number(10+14.4*0.69), r.now)
	r.draw("cp1", 14.4)
	r.draw("cp2", 0)
	r.step()
	near(t, "cp1", r.limit(1), 14.4)
	near(t, "cp2", r.limit(2), 14.4)
}

func TestOperatorLimits(t *testing.T) {
	r := newRig(t)
	if _, err := r.s.SetLimits(context.Background(), "carport", 0, 50); err == nil {
		t.Fatal("a limit above the rating must be refused")
	}
	if _, err := r.s.SetLimits(context.Background(), "carport", 5, 0); err == nil {
		t.Fatal("the carport has no power rating to lower")
	}
	st, err := r.s.SetLimits(context.Background(), "carport", 0, 16)
	if err != nil || st.MaxCurrent != 16 || st.RatedAmps != 40 {
		t.Fatalf("set limits: %+v %v", st, err)
	}
	r.hub.set("meter/grid.power", model.Number(0), r.now)
	r.draw("cp1", 0)
	r.draw("cp2", 0)
	r.step()
	near(t, "cp1", r.limit(1), 8)
	near(t, "cp2", r.limit(2), 8)
	// Zero restores the rating.
	if st, _ := r.s.SetLimits(context.Background(), "carport", 0, 0); st.MaxCurrent != 40 {
		t.Fatalf("restore: %+v", st)
	}
}
