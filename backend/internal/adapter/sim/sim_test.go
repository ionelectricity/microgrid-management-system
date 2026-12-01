package sim

import (
	"context"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/dcgrid"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func poll(t *testing.T, s *Sim, c *clock, d time.Duration) map[string]model.Value {
	t.Helper()
	c.t = c.t.Add(d)
	samples, err := s.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]model.Value{}
	for _, x := range samples {
		if x.Quality != model.QualitySimulated {
			t.Fatalf("%s is not flagged simulated", x.Key)
		}
		out[x.Key.Quantity()] = x.Value
	}
	return out
}

func TestDCBusSectorSequence(t *testing.T) {
	s := New(&config.Device{ID: "sim", Simulator: &config.Simulator{Profile: config.ProfileDCBus, Sectors: 2, Seed: 1}})
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	s.SetClock(c.now)
	_ = s.Connect(context.Background())
	v := poll(t, s, c, time.Second)
	if u, _ := v["bus.voltage"].Float(); u < 557 || u > 691 {
		t.Fatalf("the bus follows the battery between 557 and 691 V, got %v", u)
	}
	if v["sector1.state"].Text() != "1" {
		t.Fatalf("with UA above U1 the sector waits, got state %s", v["sector1.state"].Text())
	}
	if _, err := s.Execute(context.Background(), adapter.Command{Action: dcgrid.ActionPrecharge, Sector: 1}); err != nil {
		t.Fatal(err)
	}
	// T1 (5 s) from entering Waiting, about 2 s of pre-charge, T3 (1 s).
	for i := 0; i < 12; i++ {
		v = poll(t, s, c, time.Second)
	}
	if v["sector1.state"].Text() != "4" || !v["sector1.se"].IsTrue() || v["sector1.sv"].IsTrue() {
		t.Fatalf("sector 1 should be closed: state %s SE %v SV %v", v["sector1.state"].Text(), v["sector1.se"], v["sector1.sv"])
	}
	if v["sector2.state"].Text() != "1" {
		t.Fatal("sector 2 got no command and must still wait")
	}
	// An injected overcurrent opens the sector in state 9; a reset clears it.
	if _, err := s.Execute(context.Background(), adapter.Command{Action: ActionInject, Sector: 1, Value: model.String("overcurrent")}); err != nil {
		t.Fatal(err)
	}
	v = poll(t, s, c, time.Second)
	if v["sector1.state"].Text() != "9" {
		t.Fatalf("want state 9, got %s", v["sector1.state"].Text())
	}
	_, _ = s.Execute(context.Background(), adapter.Command{Action: dcgrid.ActionReset, Sector: 1})
	v = poll(t, s, c, time.Second)
	if st := v["sector1.state"].Text(); st != "0" && st != "1" {
		t.Fatalf("after the reset: state %s", st)
	}
	if _, err := s.Execute(context.Background(), adapter.Command{Action: ActionInject, Value: model.String("meteor")}); err == nil {
		t.Fatal("an unknown incident must be refused")
	}
}

func TestDataCenterProfile(t *testing.T) {
	s := New(&config.Device{ID: "room", Simulator: &config.Simulator{Profile: config.ProfileDataCenter, Zones: 2, Seed: 2}})
	c := &clock{t: time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)}
	s.SetClock(c.now)
	_ = s.Connect(context.Background())
	v := poll(t, s, c, time.Second)
	cold, _ := v["zone1.cold.temperature"].Float()
	hot, _ := v["zone1.hot.temperature"].Float()
	if cold < 20 || cold > 25 || hot <= cold {
		t.Fatalf("aisles: cold %v hot %v", cold, hot)
	}
	_, _ = s.Execute(context.Background(), adapter.Command{Action: ActionInject, Sector: 2, Value: model.String("leak")})
	v = poll(t, s, c, time.Second)
	if !v["zone2.leak"].IsTrue() || v["zone1.leak"].IsTrue() {
		t.Fatal("the leak must show in zone 2 only")
	}
	if len(s.Points()) != 37 {
		t.Fatalf("2 zones of 9 points, 2 facility points, 11 UPS points and 6 contacts, got %d", len(s.Points()))
	}
	// A utility failure puts the UPS on battery and starts the generator.
	_, _ = s.Execute(context.Background(), adapter.Command{Action: ActionInject, Value: model.String("utility_failure")})
	v = poll(t, s, c, time.Second)
	if !v["ups.output.on_battery"].IsTrue() || v["ups.output.source"].Text() != "battery" || v["ups.input.voltage"].Text() != "0" {
		t.Fatalf("UPS: %v %v", v["ups.output.on_battery"], v["ups.input.voltage"])
	}
	for i := 0; i < 12; i++ {
		v = poll(t, s, c, time.Second)
	}
	if !v["io.di2"].IsTrue() {
		t.Fatal("the generator contact did not close")
	}
	if c, _ := v["ups.battery.charge"].Float(); c >= 100 {
		t.Fatal("the battery does not discharge")
	}
	// Outputs follow io.set.
	res, err := s.Execute(context.Background(), adapter.Command{Action: ActionIOSet, Point: "io.do2", Value: model.Bool(true)})
	if err != nil || len(res.Expect) != 1 {
		t.Fatal(err)
	}
	if v = poll(t, s, c, time.Second); !v["io.do2"].IsTrue() || v["io.do1"].IsTrue() {
		t.Fatal("outputs")
	}
}
