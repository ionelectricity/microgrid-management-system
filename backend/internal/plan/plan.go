// Package plan runs loads in the cheapest slots of a tariff: for each
// plan, before a daily deadline, evcc's planner picks when the load runs
// for its duration; a command starts it as a planned slot begins and
// another stops it as the run ends.
//
// Commands go through the command service exactly as a user's would, as
// plan:<id> with the plan's role: the same checks, the same command log,
// the same refusal when the device is not communicating. A failed command
// is retried after a minute. The plan is recomputed at every slot
// boundary, with the time still to run, so new prices are taken up; the
// run state is kept in the database, so a restart neither loses the time
// run nor leaves a started load without its stop.
package plan

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/planner"
	"github.com/sampaio96/modsecur-ems/backend/internal/tariff"
)

// Executor runs commands; *command.Service is one.
type Executor interface {
	Execute(ctx context.Context, sess *auth.Session, remote string, req command.Request) (command.Record, error)
}

// Rates gives a tariff's prices; *tariff.Service is one.
type Rates interface {
	Rates(kind string, from, to time.Time) planner.Rates
}

// run is a plan's state for one deadline, kept in the database.
type run struct {
	Target time.Time     `json:"target"`
	Ran    time.Duration `json:"ran"`
	Active bool          `json:"active"`
	Since  time.Time     `json:"since,omitempty"`
	// StopDue: a stop failed and is retried.
	StopDue bool `json:"stopDue,omitempty"`
}

// Sent is the last command of a plan.
type Sent struct {
	At      time.Time `json:"at"`
	Action  string    `json:"action"`
	Status  string    `json:"status"`
	Message string    `json:"message,omitempty"`
}

type entry struct {
	cfg     config.Plan
	days    map[time.Weekday]bool
	by      int
	run     run
	plan    planner.Rates
	planned time.Time // slot the plan was made in
	retryAt time.Time
	last    *Sent
}

// Service runs the plans.
type Service struct {
	entries []*entry
	rates   Rates
	exec    Executor
	db      *db.DB
	loc     *time.Location
	log     *slog.Logger
	now     func() time.Time
	mu      sync.Mutex
}

// New builds the plans of a configuration.
func New(cfg *config.Config, rates Rates, exec Executor, d *db.DB, log *slog.Logger) (*Service, error) {
	s := &Service{rates: rates, exec: exec, db: d, loc: cfg.Location(), log: log, now: time.Now}
	for _, p := range cfg.Plans {
		by, err := config.ParseClock(p.By)
		if err != nil {
			return nil, err
		}
		days, err := config.ParseDays(p.Days)
		if err != nil {
			return nil, err
		}
		e := &entry{cfg: p, by: by, days: map[time.Weekday]bool{}}
		for _, wd := range days {
			e.days[wd] = true
		}
		s.entries = append(s.entries, e)
	}
	return s, nil
}

func kvKey(id string) string { return "plan." + id }

// Run follows the plans until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if len(s.entries) == 0 {
		return
	}
	for _, e := range s.entries {
		if v, ok, err := s.db.GetKV(ctx, kvKey(e.cfg.ID)); err == nil && ok {
			_ = json.Unmarshal([]byte(v), &e.run)
		}
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		s.Check(ctx, s.now())
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// target returns the next deadline after now.
func (e *entry) target(now time.Time, loc *time.Location) time.Time {
	lt := now.In(loc)
	for d := 0; d <= 8; d++ {
		t := time.Date(lt.Year(), lt.Month(), lt.Day()+d, e.by/60, e.by%60, 0, 0, loc)
		if t.After(now) && e.days[t.Weekday()] {
			return t
		}
	}
	return time.Time{}
}

// ran is the time run towards the current deadline.
func (r *run) ran(now time.Time) time.Duration {
	if r.Active {
		return r.Ran + now.Sub(r.Since)
	}
	return r.Ran
}

// Check starts and stops the plans' loads as due at now.
func (s *Service) Check(ctx context.Context, now time.Time) {
	for _, e := range s.entries {
		s.mu.Lock()
		cmd := s.step(e, now)
		s.mu.Unlock()
		if cmd == nil {
			continue
		}
		s.send(ctx, e, cmd, now)
	}
}

type pending struct {
	start bool
	cmd   config.TimerCommand
}

// step advances a plan's state and returns the command to send, if any.
// The caller holds mu.
func (s *Service) step(e *entry, now time.Time) *pending {
	r := &e.run
	if e.cfg.Disabled {
		if r.Active {
			return s.stopping(e, now)
		}
		return nil
	}
	target := e.target(now, s.loc)
	if !target.Equal(r.Target) {
		// A new deadline: the last run is over.
		if r.Active {
			return s.stopping(e, now)
		}
		*r = run{Target: target, StopDue: r.StopDue}
		e.plan, e.planned = nil, time.Time{}
		s.save(e)
	}
	if r.StopDue && !r.Active {
		if now.Before(e.retryAt) || e.cfg.Stop == nil {
			return nil
		}
		return &pending{start: false, cmd: *e.cfg.Stop}
	}
	remaining := e.cfg.Duration.D() - r.ran(now)
	windowStart := target.Add(-e.cfg.Window.D())
	want := false
	if remaining > 0 && !now.Before(windowStart) {
		slot := now.Truncate(tariff.SlotDuration)
		if e.plan == nil || !e.planned.Equal(slot) {
			rates := s.rates.Rates(e.cfg.Tariff, now, target)
			if e.cfg.Prefer == "dearest" {
				for i := range rates {
					rates[i].Value = -rates[i].Value
				}
			}
			e.plan = planner.Plan(now, rates, remaining, target, e.cfg.Continuous)
			if e.cfg.Prefer == "dearest" {
				for i := range e.plan {
					e.plan[i].Value = -e.plan[i].Value
				}
			}
			e.planned = slot
		}
		_, want = planner.SlotAt(now, e.plan)
	}
	switch {
	case want && !r.Active && !now.Before(e.retryAt):
		return &pending{start: true, cmd: e.cfg.Start}
	case !want && r.Active:
		return s.stopping(e, now)
	}
	return nil
}

// stopping ends the active run and returns its stop command. The caller
// holds mu.
func (s *Service) stopping(e *entry, now time.Time) *pending {
	r := &e.run
	r.Ran += now.Sub(r.Since)
	r.Active, r.Since = false, time.Time{}
	s.save(e)
	if e.cfg.Stop == nil {
		return nil
	}
	r.StopDue = true
	return &pending{start: false, cmd: *e.cfg.Stop}
}

func (s *Service) send(ctx context.Context, e *entry, p *pending, now time.Time) {
	c := p.cmd
	req := command.Request{Action: c.Action, Target: c.Target, Channel: c.Channel, Group: c.Group, Sector: c.Sector,
		Point: c.Point, Confirm: true, Reason: "plan " + e.cfg.ID + ": " + e.cfg.Name}
	if v, ok := config.ToValue(c.Value); ok {
		req.Value = &v
	}
	sess := &auth.Session{User: auth.User{Username: "plan:" + e.cfg.ID, Role: auth.Role(e.cfg.Role)}}
	rec, err := s.exec.Execute(ctx, sess, "plan", req)
	sent := &Sent{At: now, Action: c.Action, Status: rec.Status, Message: rec.Message}
	ok := err == nil && (rec.Status == command.StatusSent || rec.Status == command.StatusConfirmed || rec.Status == command.StatusUnconfirmed)
	if err != nil {
		sent.Status, sent.Message = "failed", err.Error()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e.last = sent
	switch {
	case !ok:
		e.retryAt = now.Add(time.Minute)
	case p.start:
		e.run.Active, e.run.Since, e.run.StopDue = true, now, false
	default:
		e.run.StopDue = false
	}
	s.save(e)
	if s.log != nil {
		s.log.Info("plan command", "plan", e.cfg.ID, "action", c.Action, "target", c.Target, "status", sent.Status)
	}
}

func (s *Service) save(e *entry) {
	b, err := json.Marshal(e.run)
	if err == nil {
		err = s.db.SetKV(context.Background(), kvKey(e.cfg.ID), string(b))
	}
	if err != nil && s.log != nil {
		s.log.Warn("plan state not saved", "plan", e.cfg.ID, "err", err)
	}
}

// Status is a plan for the API.
type Status struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Tariff      string        `json:"tariff"`
	Prefer      string        `json:"prefer"`
	Duration    string        `json:"duration"`
	By          string        `json:"by"`
	Days        []string      `json:"days"`
	Window      string        `json:"window"`
	Continuous  bool          `json:"continuous,omitempty"`
	Role        string        `json:"role"`
	Disabled    bool          `json:"disabled,omitempty"`
	Start       string        `json:"start"`
	Stop        string        `json:"stop,omitempty"`
	Target      *time.Time    `json:"target,omitempty"`
	WindowStart *time.Time    `json:"windowStart,omitempty"`
	RanSeconds  float64       `json:"ranSeconds"`
	Active      bool          `json:"active"`
	Plan        planner.Rates `json:"plan"`
	// Preview: the window has not opened; the plan is as the prices
	// stand now.
	Preview bool     `json:"preview,omitempty"`
	Average *float64 `json:"averagePrice,omitempty"`
	Last    *Sent    `json:"last,omitempty"`
}

func describe(c *config.TimerCommand) string {
	if c == nil {
		return ""
	}
	return c.Action + " " + c.Target
}

// List returns the plans with their current plan.
func (s *Service) List() []Status {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(s.entries))
	for _, e := range s.entries {
		c := e.cfg
		st := Status{ID: c.ID, Name: c.Name, Tariff: c.Tariff, Prefer: c.Prefer, Duration: c.Duration.String(), By: c.By,
			Days: c.Days, Window: c.Window.String(), Continuous: c.Continuous, Role: c.Role, Disabled: c.Disabled,
			Start: describe(&c.Start), Stop: describe(c.Stop), RanSeconds: e.run.ran(now).Seconds(), Active: e.run.Active,
			Plan: planner.Rates{}, Last: e.last}
		if !e.run.Target.IsZero() {
			t, ws := e.run.Target, e.run.Target.Add(-c.Window.D())
			st.Target, st.WindowStart = &t, &ws
		}
		pl := e.plan
		if st.WindowStart != nil && now.Before(*st.WindowStart) && !c.Disabled && s.rates != nil {
			// Before the window opens: the plan as it stands for then.
			ws := *st.WindowStart
			rates := s.rates.Rates(c.Tariff, ws, *st.Target)
			sign := 1.0
			if c.Prefer == "dearest" {
				sign = -1
			}
			for i := range rates {
				rates[i].Value *= sign
			}
			pl = planner.Plan(ws, rates, c.Duration.D(), *st.Target, c.Continuous)
			for i := range pl {
				pl[i].Value *= sign
			}
			st.Preview = true
		}
		for _, r := range pl {
			if r.End.After(now) {
				st.Plan = append(st.Plan, r)
			}
		}
		if len(st.Plan) > 0 {
			a := planner.AverageCost(st.Plan)
			st.Average = &a
		}
		out = append(out, st)
	}
	return out
}
