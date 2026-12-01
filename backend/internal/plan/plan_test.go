package plan

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/planner"
)

type sent struct {
	at     time.Time
	action string
	user   string
}

type fakeExec struct {
	log  []sent
	fail bool
	now  *time.Time
}

func (f *fakeExec) Execute(_ context.Context, sess *auth.Session, _ string, req command.Request) (command.Record, error) {
	f.log = append(f.log, sent{*f.now, req.Action, sess.User.Username})
	if f.fail {
		return command.Record{Status: command.StatusRefused}, errors.New("device not communicating")
	}
	return command.Record{Status: command.StatusConfirmed}, nil
}

// prices are hourly from midnight UTC.
type prices []float64

func (p prices) Rates(_ string, from, to time.Time) planner.Rates {
	day := from.Truncate(24 * time.Hour)
	var out planner.Rates
	for d := 0; d < 3; d++ {
		for h, v := range p {
			s := day.Add(time.Duration(24*d+h) * time.Hour)
			if s.Add(time.Hour).After(from) && s.Before(to) {
				out = append(out, planner.Rate{Start: s, End: s.Add(time.Hour), Value: v})
			}
		}
	}
	return out
}

func newService(t *testing.T, d *db.DB, p prices, ex *fakeExec, now *time.Time, pl config.Plan) *Service {
	t.Helper()
	cfg := &config.Config{Plans: []config.Plan{pl}}
	s, err := New(cfg, p, ex, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.loc = time.UTC
	s.now = func() time.Time { return *now }
	return s
}

func TestPlanRunsInTheCheapestHours(t *testing.T) {
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	day := prices{30, 30, 5, 30, 4, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30}
	stop := config.TimerCommand{Action: "deye.battery_mode", Target: "deye", Value: "normal"}
	pl := config.Plan{ID: "grid-charge", Name: "Grid charge", Tariff: "grid", Prefer: "cheapest", Duration: config.Duration(2 * time.Hour),
		By: "07:00", Days: []string{"daily"}, Window: config.Duration(12 * time.Hour), Role: "operator",
		Start: config.TimerCommand{Action: "deye.battery_mode", Target: "deye", Value: "charge"}, Stop: &stop}
	now := time.Date(2026, 11, 1, 20, 0, 0, 0, time.UTC)
	ex := &fakeExec{now: &now}
	s := newService(t, d, day, ex, &now, pl)
	ctx := context.Background()
	for ; now.Before(time.Date(2026, 11, 2, 3, 30, 0, 0, time.UTC)); now = now.Add(10 * time.Second) {
		s.Check(ctx, now)
	}
	// Started at 02:00 (5), stopped at 03:00, and the second hour is 04:00 (4).
	if len(ex.log) != 2 || ex.log[0].at.Hour() != 2 || ex.log[1].at.Hour() != 3 || ex.log[0].user != "plan:grid-charge" {
		t.Fatalf("commands %+v", ex.log)
	}
	// A restart keeps the hour run.
	s = newService(t, d, day, ex, &now, pl)
	runCtx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	s.Run(runCtx)
	if got := s.List()[0].RanSeconds; got != 3600 {
		t.Fatalf("ran %v s after the restart", got)
	}
	// The device refuses the start at 04:00: retried a minute later.
	ex.fail = true
	for ; now.Before(time.Date(2026, 11, 2, 4, 0, 30, 0, time.UTC)); now = now.Add(10 * time.Second) {
		s.Check(ctx, now)
	}
	ex.fail = false
	for ; now.Before(time.Date(2026, 11, 2, 7, 0, 10, 0, time.UTC)); now = now.Add(10 * time.Second) {
		s.Check(ctx, now)
	}
	var times []string
	for _, c := range ex.log[2:] {
		times = append(times, c.at.Format("15:04:05")+" "+c.action)
	}
	// The refused start, the retry, the stop at 05:00, and the minute
	// lost to the retry made up in the latest of the dear hours.
	want := []string{"04:00:00 deye.battery_mode", "04:01:00 deye.battery_mode", "05:00:00 deye.battery_mode",
		"06:00:00 deye.battery_mode", "06:01:00 deye.battery_mode"}
	if len(times) != len(want) {
		t.Fatalf("commands after 04:00: %v, want %v", times, want)
	}
	for i := range want {
		if times[i] != want[i] {
			t.Fatalf("commands after 04:00: %v, want %v", times, want)
		}
	}
	st := s.List()[0]
	if st.Active || st.RanSeconds != 0 || st.Target.Hour() != 7 || st.Target.Day() != 3 {
		t.Fatalf("after the deadline: %+v", st)
	}
	// Before the next window opens, the plan is a preview at today's prices.
	if !st.Preview || len(st.Plan) != 2 || st.Plan[0].Start.Hour() != 2 || st.Plan[1].Start.Hour() != 4 || *st.Average != 4.5 {
		t.Fatalf("preview: %+v", st.Plan)
	}
}

func TestPlanDearestForFeedIn(t *testing.T) {
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	day := make(prices, 24)
	for i := range day {
		day[i] = 0.05
	}
	day[19] = 0.20
	pl := config.Plan{ID: "sell", Tariff: "feedin", Prefer: "dearest", Duration: config.Duration(time.Hour), By: "23:00",
		Days: []string{"daily"}, Window: config.Duration(24 * time.Hour), Role: "operator",
		Start: config.TimerCommand{Action: "deye.battery_mode", Target: "deye", Value: "normal"}}
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	ex := &fakeExec{now: &now}
	s := newService(t, d, day, ex, &now, pl)
	s.Check(context.Background(), now)
	st := s.List()[0]
	if len(st.Plan) != 1 || st.Plan[0].Start.Hour() != 19 || st.Plan[0].Value != 0.20 {
		t.Fatalf("plan %+v", st.Plan)
	}
}
