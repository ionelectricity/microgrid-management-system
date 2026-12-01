// Package timer sends commands at set times ("eventos programados":
// switching digital outputs on a schedule, such as lights, a ventilation
// stage or a heater).
//
// A timer's command goes through the command service exactly as a user's
// would, with the timer's role: the same checks, the same command log, the
// same refusal if the device is not communicating. A timer that was due
// while dc-ems was stopped does not fire late; commands are never sent
// late. The last firing of each timer is kept in the database, so a
// restart in the same minute does not fire it twice.
package timer

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Executor runs commands; *command.Service is one.
type Executor interface {
	Execute(ctx context.Context, sess *auth.Session, remote string, req command.Request) (command.Record, error)
}

type entry struct {
	cfg   config.Timer
	days  map[time.Weekday]bool
	at    int // minutes after midnight, -1 without a daily time
	dates []time.Time
}

// Service runs the timers.
type Service struct {
	entries []*entry
	exec    Executor
	db      *db.DB
	loc     *time.Location
	log     *slog.Logger
	now     func() time.Time

	mu   sync.Mutex
	last map[string]Fired
}

// Fired is a timer's last firing.
type Fired struct {
	At      time.Time `json:"at"`
	Slot    string    `json:"slot"`
	Status  string    `json:"status"`
	Message string    `json:"message,omitempty"`
}

// New builds the timers.
func New(cfg *config.Config, exec Executor, d *db.DB, log *slog.Logger) (*Service, error) {
	s := &Service{exec: exec, db: d, loc: cfg.Location(), log: log, now: time.Now, last: map[string]Fired{}}
	for _, t := range cfg.Timers {
		e := &entry{cfg: t, days: map[time.Weekday]bool{}, at: -1}
		if t.At != "" {
			m, err := config.ParseClock(t.At)
			if err != nil {
				return nil, err
			}
			e.at = m
			days, err := config.ParseDays(t.Days)
			if err != nil {
				return nil, err
			}
			for _, wd := range days {
				e.days[wd] = true
			}
		}
		for _, ds := range t.Dates {
			tm, err := config.ParseLocalTime(ds, s.loc)
			if err != nil {
				return nil, err
			}
			e.dates = append(e.dates, tm)
		}
		s.entries = append(s.entries, e)
	}
	return s, nil
}

func kvKey(id string) string { return "timer." + id + ".slot" }

// Run fires the timers until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if len(s.entries) == 0 {
		return
	}
	for _, e := range s.entries {
		if v, ok, err := s.db.GetKV(ctx, kvKey(e.cfg.ID)); err == nil && ok {
			s.mu.Lock()
			s.last[e.cfg.ID] = Fired{Slot: v}
			s.mu.Unlock()
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			s.check(ctx, now)
		}
	}
}

// slot names the minute a timer is due in, or "" when it is not due.
func (e *entry) slot(now time.Time, loc *time.Location) string {
	lt := now.In(loc)
	if e.at >= 0 && e.days[lt.Weekday()] && lt.Hour()*60+lt.Minute() == e.at {
		return lt.Format("2006-01-02T15:04")
	}
	for _, d := range e.dates {
		// Due in its minute only: a date missed while stopped is not sent
		// late.
		if !now.Before(d) && now.Sub(d) < time.Minute {
			return d.In(loc).Format("2006-01-02T15:04") + "/date"
		}
	}
	return ""
}

func (s *Service) check(ctx context.Context, now time.Time) {
	for _, e := range s.entries {
		if e.cfg.Disabled {
			continue
		}
		slot := e.slot(now, s.loc)
		if slot == "" {
			continue
		}
		s.mu.Lock()
		done := s.last[e.cfg.ID].Slot == slot
		s.mu.Unlock()
		if done {
			continue
		}
		s.fire(ctx, e, slot, now)
	}
}

func (s *Service) fire(ctx context.Context, e *entry, slot string, now time.Time) {
	// Mark the slot first: a crash during the command must not repeat it.
	_ = s.db.SetKV(ctx, kvKey(e.cfg.ID), slot)
	c := e.cfg.Command
	req := command.Request{Action: c.Action, Target: c.Target, Channel: c.Channel, Group: c.Group, Sector: c.Sector,
		Point: c.Point, Confirm: true, Reason: "timer " + e.cfg.ID + ": " + e.cfg.Name}
	if v, ok := config.ToValue(c.Value); ok {
		req.Value = &v
	}
	sess := &auth.Session{User: auth.User{Username: "timer:" + e.cfg.ID, Role: auth.Role(e.cfg.Role)}}
	rec, err := s.exec.Execute(ctx, sess, "timer", req)
	f := Fired{At: now, Slot: slot, Status: rec.Status, Message: rec.Message}
	if err != nil {
		f.Status, f.Message = "failed", err.Error()
	}
	s.mu.Lock()
	s.last[e.cfg.ID] = f
	s.mu.Unlock()
	if s.log != nil {
		s.log.Info("timer fired", "timer", e.cfg.ID, "action", c.Action, "target", c.Target, "status", f.Status)
	}
}

// Status is a timer for the API.
type Status struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	At       string       `json:"at,omitempty"`
	Days     []string     `json:"days,omitempty"`
	Dates    []string     `json:"dates,omitempty"`
	Role     string       `json:"role"`
	Disabled bool         `json:"disabled"`
	Command  string       `json:"command"`
	Next     *time.Time   `json:"next,omitempty"`
	Last     *Fired       `json:"last,omitempty"`
	Value    *model.Value `json:"value,omitempty"`
}

// List returns the timers with their next and last firing.
func (s *Service) List() []Status {
	now := s.now()
	out := make([]Status, 0, len(s.entries))
	for _, e := range s.entries {
		c := e.cfg.Command
		desc := c.Action + " " + c.Target
		if c.Channel > 0 {
			desc += fmt.Sprintf(" channel %d", c.Channel)
		}
		if c.Point != "" {
			desc += " " + c.Point
		}
		st := Status{ID: e.cfg.ID, Name: e.cfg.Name, At: e.cfg.At, Days: e.cfg.Days, Dates: e.cfg.Dates, Role: e.cfg.Role,
			Disabled: e.cfg.Disabled, Command: strings.TrimSpace(desc)}
		if v, ok := config.ToValue(c.Value); ok {
			st.Value = &v
		}
		if n, ok := e.next(now, s.loc); ok && !e.cfg.Disabled {
			st.Next = &n
		}
		s.mu.Lock()
		if f, ok := s.last[e.cfg.ID]; ok && !f.At.IsZero() {
			ff := f
			st.Last = &ff
		}
		s.mu.Unlock()
		out = append(out, st)
	}
	return out
}

// next returns the next firing after now.
func (e *entry) next(now time.Time, loc *time.Location) (time.Time, bool) {
	var cands []time.Time
	if e.at >= 0 {
		lt := now.In(loc)
		for d := 0; d <= 7; d++ {
			day := time.Date(lt.Year(), lt.Month(), lt.Day()+d, e.at/60, e.at%60, 0, 0, loc)
			if day.After(now) && e.days[day.Weekday()] {
				cands = append(cands, day)
				break
			}
		}
	}
	for _, d := range e.dates {
		if d.After(now) {
			cands = append(cands, d)
		}
	}
	if len(cands) == 0 {
		return time.Time{}, false
	}
	return slices.MinFunc(cands, func(a, b time.Time) int { return a.Compare(b) }), true
}
