package tariff

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/planner"
)

func TestStaticRatesAndRecording(t *testing.T) {
	c, err := config.Parse([]byte(`site: { id: s1, name: S }
server: { listen: ["127.0.0.1:0"] }
storage: { path: x.db }
devices:
  - { id: sim, driver: simulator, simulator: { profile: dcbus } }
tariffs:
  grid:
    periods:
      - { name: cheap, from: "22:00", to: "06:00", price: 0.12 }
      - { name: day, price: 0.25 }
  feedin: { fixed: 0.06 }
`), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Date(2026, 11, 2, 21, 50, 0, 0, time.UTC)
	s := New(Options{Config: c.Tariffs, Loc: time.UTC, DB: d, Now: func() time.Time { return now }})
	r := s.Rates(Grid, now, now.Add(9*time.Hour))
	// 21:45-22:00 day, 22:00-06:00 cheap in one rate, 06:00-06:50 day.
	if len(r) != 3 || r[1].Value != 0.12 || r[1].End.Sub(r[1].Start) != 8*time.Hour || r[2].Value != 0.25 {
		t.Fatalf("rates %+v", r)
	}
	if s.Period(Grid, now.Add(20*time.Minute)) != "cheap" {
		t.Fatal("period")
	}
	s.record(context.Background(), now)
	var grid, feedin float64
	if err := d.R.QueryRow(`SELECT grid, feedin FROM tariff_slots WHERE ts = ?`, now.Truncate(SlotDuration).Unix()).Scan(&grid, &feedin); err != nil {
		t.Fatal(err)
	}
	if grid != 0.25 || feedin != 0.06 {
		t.Fatalf("recorded %v %v", grid, feedin)
	}
}

func TestEvccRatesAreRefreshedAndRetried(t *testing.T) {
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	calls := 0
	fail := false
	fetch := func(_ context.Context, dev, name string) (planner.Rates, error) {
		calls++
		if dev != "evcc" || name != Grid {
			t.Fatalf("fetch %s %s", dev, name)
		}
		if fail {
			return nil, errors.New("timeout")
		}
		return planner.Rates{{Start: now, End: now.Add(time.Hour), Value: 0.21}}, nil
	}
	s := New(Options{Config: &config.Tariffs{Currency: "EUR", Grid: &config.Tariff{EVCC: "evcc"}}, Fetch: fetch,
		Now: func() time.Time { return now }})
	s.refresh(context.Background(), now)
	if p, ok := s.Price(Grid, now.Add(30*time.Minute)); !ok || p != 0.21 {
		t.Fatalf("price %v %v", p, ok)
	}
	s.refresh(context.Background(), now.Add(10*time.Minute))
	if calls != 1 {
		t.Fatalf("refreshed early: %d calls", calls)
	}
	fail = true
	s.refresh(context.Background(), now.Add(15*time.Minute))
	s.refresh(context.Background(), now.Add(15*time.Minute+30*time.Second))
	s.refresh(context.Background(), now.Add(16*time.Minute))
	if calls != 3 {
		t.Fatalf("retry: %d calls", calls)
	}
	st := s.Status(now, now.Add(time.Hour))
	if len(st) != 1 || st[0].Source != "evcc" || st[0].Error != "timeout" || len(st[0].Rates) != 1 || st[0].Now == nil {
		t.Fatalf("status %+v", st)
	}
}
