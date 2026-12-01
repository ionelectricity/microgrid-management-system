package energy

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("%s = %.9f, want %.9f", what, got, want)
	}
}

func f(v float64) *float64 { return &v }

var t0 = time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

// run feeds readings every second over [from, to), with kw and the
// counter value at each second from val, and collects the slots closed.
func run(s *state, from, to time.Time, step time.Duration, read func(t time.Time) (e, r, p *float64)) []Slot {
	var out []Slot
	for t := from; t.Before(to); t = t.Add(step) {
		e, r, p := read(t)
		if sl := s.observe(t, e, r, p); sl != nil {
			out = append(out, *sl)
		}
	}
	return out
}

func TestPowerIntegrationSplitsAtBoundaries(t *testing.T) {
	var s state
	// 4 kW, read every second half a second off the boundaries.
	slots := run(&s, t0.Add(-30*time.Second+500*time.Millisecond), t0.Add(30*time.Minute+time.Second), time.Second,
		func(time.Time) (*float64, *float64, *float64) { return nil, nil, f(4) })
	if len(slots) != 3 {
		t.Fatalf("closed %d slots, want 3 (09:45, 10:00, 10:15)", len(slots))
	}
	if !slots[0].Partial {
		t.Fatal("the slot of the first reading must be partial")
	}
	for _, sl := range slots[1:] {
		near(t, "energy of "+sl.Start.Format("15:04"), sl.Energy, 1.0)
		if sl.Partial || sl.Recovered || sl.ReturnEnergy != 0 {
			t.Fatalf("slot %+v: want complete", sl)
		}
	}
	// Negative power counts in the return direction.
	var b state
	slots = run(&b, t0.Add(-5*time.Second), t0.Add(15*time.Minute+time.Second), time.Second,
		func(time.Time) (*float64, *float64, *float64) { return nil, nil, f(-2) })
	near(t, "return energy", slots[1].ReturnEnergy, 0.5)
	near(t, "energy", slots[1].Energy, 0)
}

func TestPowerGapIsNotIntegrated(t *testing.T) {
	var s state
	read := func(time.Time) (*float64, *float64, *float64) { return nil, nil, f(4) }
	run(&s, t0.Add(-time.Second), t0.Add(5*time.Minute+time.Second), time.Second, read)
	// Three minutes without readings: nothing is integrated over them.
	slots := run(&s, t0.Add(8*time.Minute), t0.Add(15*time.Minute+time.Second), time.Second, read)
	if len(slots) != 1 {
		t.Fatalf("closed %d slots", len(slots))
	}
	near(t, "energy", slots[0].Energy, 4*12.0/60)
	if !slots[0].Partial {
		t.Fatal("a slot with a gap must be partial")
	}
	// A meter that goes silent has its slot closed, partial.
	if sl := s.expire(t0.Add(30*time.Minute + 30*time.Second)); sl != nil {
		t.Fatalf("expired too early: %+v", sl)
	}
	sl := s.expire(t0.Add(31*time.Minute + time.Second))
	if sl == nil || !sl.Partial || !sl.Start.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("expire = %+v", sl)
	}
}

func TestCountersSplitAndRecover(t *testing.T) {
	var s state
	counter := func(t time.Time) float64 { return 100 + 4*t.Sub(t0).Hours() } // 4 kW
	read := func(t time.Time) (*float64, *float64, *float64) { return f(counter(t)), nil, f(4) }
	slots := run(&s, t0.Add(-10*time.Second+300*time.Millisecond), t0.Add(20*time.Minute), time.Second, read)
	if len(slots) != 2 {
		t.Fatalf("closed %d slots", len(slots))
	}
	near(t, "10:00", slots[1].Energy, 1.0)
	if slots[1].Partial || slots[1].Recovered {
		t.Fatalf("10:00 = %+v", slots[1])
	}
	// No readings from 10:20 to 10:50: the counter's increase over the
	// gap goes to 10:45, which is recovered; 10:15 lost its tail.
	slots = run(&s, t0.Add(50*time.Minute), t0.Add(60*time.Minute+time.Second), time.Second, read)
	if len(slots) != 2 {
		t.Fatalf("closed %d slots: %+v", len(slots), slots)
	}
	if !slots[0].Partial || slots[0].Recovered || !slots[0].Start.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("10:15 = %+v", slots[0])
	}
	near(t, "10:15", slots[0].Energy, 4*(5*time.Minute-700*time.Millisecond).Hours())
	if slots[1].Partial || !slots[1].Recovered {
		t.Fatalf("10:45 = %+v", slots[1])
	}
	// From the last reading before the gap, 10:19:59.3, to 11:00.
	near(t, "10:45", slots[1].Energy, 4*(40*time.Minute+700*time.Millisecond).Hours())
	// Power is ignored for a direction with a counter.
	near(t, "return", slots[1].ReturnEnergy, 0)
}

func TestCounterDropoutAndReset(t *testing.T) {
	var m meterTotal
	sum := 0.0
	for _, v := range []float64{100, 101, 50, 102, 103} { // 50 is a dropout
		sum += m.add(v)
	}
	near(t, "after a dropout", sum, 3)
	for _, v := range []float64{5, 6, 7} { // a reset, confirmed by 6
		sum += m.add(v)
	}
	near(t, "after a reset", sum, 4)
}

func TestRestartContinuesTheSlot(t *testing.T) {
	var s state
	counter := func(t time.Time) float64 { return 50 + 4*t.Sub(t0).Hours() }
	read := func(t time.Time) (*float64, *float64, *float64) { return f(counter(t)), nil, nil }
	run(&s, t0.Add(-2*time.Second), t0.Add(5*time.Minute), time.Second, read)
	// Down for three minutes within the slot: the counter covers it.
	slots := run(&s, t0.Add(8*time.Minute), t0.Add(15*time.Minute+time.Second), time.Second, read)
	near(t, "slot", slots[len(slots)-1].Energy, 1.0)
	if sl := slots[len(slots)-1]; sl.Partial || sl.Recovered {
		t.Fatalf("slot = %+v", sl)
	}
}

type fixture struct {
	db  *db.DB
	svc *Service
	now time.Time
}

func newFixture(t *testing.T, cfg *config.Energy, units map[model.PointKey]string) *fixture {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	fx := &fixture{db: d, now: t0}
	fx.svc = fx.open(t, cfg, units)
	return fx
}

func (fx *fixture) open(t *testing.T, cfg *config.Energy, units map[model.PointKey]string) *Service {
	t.Helper()
	svc, err := New(context.Background(), Options{Config: cfg, DB: fx.db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Units: func(k model.PointKey) (string, bool) { u, ok := units[k]; return u, ok },
		Now:   func() time.Time { return fx.now }})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func feed(svc *Service, from, to time.Time, values func(t time.Time) map[model.PointKey]float64) {
	for t := from; t.Before(to); t = t.Add(time.Second) {
		var batch []model.Sample
		for k, v := range values(t) {
			batch = append(batch, model.Sample{Key: k, Value: model.Number(v), Time: t, Quality: model.QualityGood})
		}
		svc.OnSamples(batch)
	}
}

func TestServiceAutoMetersUnitsAndRestart(t *testing.T) {
	cfg := &config.Energy{Exclude: []string{"evcc.*"}, Meters: []config.EnergyMeter{
		{ID: "it-a", Name: "IT room A", Group: "it", Power: "pdu-a/power"},
	}}
	units := map[model.PointKey]string{"deye/grid.power": "W", "deye/grid.import_energy": "Wh", "deye/grid.export_energy": "kWh"}
	fx := newFixture(t, cfg, units)
	hours := func(t time.Time) float64 { return t.Sub(t0).Hours() }
	values := func(t time.Time) map[model.PointKey]float64 {
		return map[model.PointKey]float64{
			"deye/grid.power":         3000, // W
			"deye/grid.import_energy": 1e6 + 4000*hours(t),
			"deye/grid.export_energy": 20 + 0.4*hours(t),
			"deye/pv.power":           2,
			"evcc/grid.power":         3,   // excluded
			"pdu-a/power":             1.2, // the configured meter
			"other/voltage":           230,
		}
	}
	feed(fx.svc, t0.Add(-5*time.Second), t0.Add(20*time.Minute), values)
	ids := []string{}
	for _, m := range fx.svc.Meters() {
		ids = append(ids, m.ID)
	}
	if got := strings.Join(ids, ","); got != "deye.grid,deye.pv,it-a" {
		t.Fatalf("meters = %s", got)
	}
	fx.now = t0.Add(20 * time.Minute)
	if err := fx.svc.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A restart five minutes later: the slot in progress continues from
	// the checkpoint, and the counters' increase over the downtime goes
	// into it.
	svc := fx.open(t, cfg, units)
	fx.now = t0.Add(46 * time.Minute)
	feed(svc, t0.Add(25*time.Minute), t0.Add(45*time.Minute+2*time.Second), values)
	if err := svc.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Query(context.Background(), Query{From: t0, To: t0.Add(45 * time.Minute), Step: "15m", Meters: []string{"deye.grid", "deye.pv", "it-a"}})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Series{}
	for _, sr := range res.Series {
		byID[sr.Meter.ID] = sr
	}
	g := byID["deye.grid"]
	if len(g.Buckets) != 3 {
		t.Fatalf("grid buckets = %+v", g.Buckets)
	}
	for i, b := range g.Buckets {
		near(t, "grid import", b.Energy, 1.0) // 4 kWh/h from the Wh counter
		near(t, "grid export", b.ReturnEnergy, 0.1)
		if b.Partial || b.Recovered || b.Slots != 1 {
			t.Fatalf("grid bucket %d = %+v", i, b)
		}
	}
	// PV is integrated from power: 10:15 misses the downtime from
	// 10:19:59 to 10:25.
	pv := byID["deye.pv"]
	if len(pv.Buckets) != 3 || pv.Buckets[0].Partial || !pv.Buckets[1].Partial || pv.Buckets[2].Partial {
		t.Fatalf("pv buckets = %+v", pv.Buckets)
	}
	near(t, "pv 10:00", pv.Buckets[0].Energy, 0.5)
	near(t, "pv 10:15", pv.Buckets[1].Energy, 2*599.0/3600)
	near(t, "it-a total", byID["it-a"].Energy, 1.2*(900+599+900)/3600.0)
	near(t, "group grid", res.Groups["grid"].Energy, 3)
}

func TestQueryLocalDaysAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Skip("no time zone database")
	}
	fx := newFixture(t, &config.Energy{}, nil)
	ctx := context.Background()
	if _, err := fx.db.W.ExecContext(ctx, `INSERT INTO energy_meters (id, grp, title) VALUES ('m.grid', 'grid', 'Grid')`); err != nil {
		t.Fatal(err)
	}
	// 25 October 2026 is 25 hours long in Lisbon.
	day := time.Date(2026, 10, 25, 0, 0, 0, 0, loc)
	next := time.Date(2026, 10, 26, 0, 0, 0, 0, loc)
	n := 0
	for ts := day.Add(-time.Hour); ts.Before(next.Add(time.Hour)); ts = ts.Add(SlotDuration) {
		if _, err := fx.db.W.ExecContext(ctx, `INSERT INTO energy_slots (meter, ts, energy, return_energy) VALUES ('m.grid', ?, 0.25, 0.05)`, ts.Unix()); err != nil {
			t.Fatal(err)
		}
		if _, err := fx.db.W.ExecContext(ctx, `INSERT INTO tariff_slots (ts, grid, feedin) VALUES (?, 0.30, 0.08)`, ts.Unix()); err != nil {
			t.Fatal(err)
		}
		n++
	}
	svc := fx.open(t, &config.Energy{}, nil)
	fx.now = next.Add(48 * time.Hour)
	res, err := svc.Query(ctx, Query{From: day, To: next, Step: "1d", Loc: loc})
	if err != nil {
		t.Fatal(err)
	}
	b := res.Series[0].Buckets
	if len(b) != 1 || b[0].Slots != 100 || b[0].Expected != 100 || b[0].TS != day.UnixMilli() {
		t.Fatalf("day buckets = %+v", b)
	}
	near(t, "day energy", b[0].Energy, 25)
	near(t, "day cost", *b[0].Cost, 100*(0.25*0.30-0.05*0.08))
	res, err = svc.Query(ctx, Query{From: day, To: next, Step: "1h", Loc: loc})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(res.Series[0].Buckets); got != 25 {
		t.Fatalf("hours = %d, want 25", got)
	}
	if res.Series[0].Meter.Active {
		t.Fatal("a meter only in the database is not active")
	}
	var buf bytes.Buffer
	if err := WriteCSV(&buf, res, loc); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 26 || !strings.HasPrefix(lines[2], "2026-10-25T01:00:00+01:00,m.grid,Grid,grid,1,0.2,") ||
		!strings.HasPrefix(lines[3], "2026-10-25T01:00:00Z,") {
		t.Fatalf("csv:\n%s", strings.Join(lines[:4], "\n"))
	}
	if _, err := svc.Query(ctx, Query{From: day, To: day.AddDate(0, 4, 0), Step: "15m", Loc: loc}); err == nil {
		t.Fatal("a 15m query over four months must fail")
	}
}
