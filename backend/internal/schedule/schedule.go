// Package schedule evaluates time plans: weekly windows and one-off date
// ranges in the site's time zone. Alarm schedules use it to ignore or
// silence alarms; timers use it to know when to fire.
package schedule

import (
	"fmt"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
)

type window struct {
	days     map[time.Weekday]bool
	from, to int // minutes after midnight; to < from runs past midnight
}

type span struct{ from, to time.Time }

// Plan is a set of windows. The zero Plan is never active.
type Plan struct {
	weekly []window
	dates  []span
	loc    *time.Location
}

// New builds a plan.
func New(weekly []config.WeeklyWindow, dates []config.DateRange, loc *time.Location) (*Plan, error) {
	if loc == nil {
		loc = time.UTC
	}
	p := &Plan{loc: loc}
	for _, w := range weekly {
		days, err := config.ParseDays(w.Days)
		if err != nil {
			return nil, err
		}
		from, err := config.ParseClock(w.From)
		if err != nil {
			return nil, err
		}
		to, err := config.ParseClock(w.To)
		if err != nil {
			return nil, err
		}
		win := window{days: map[time.Weekday]bool{}, from: from, to: to}
		for _, d := range days {
			win.days[d] = true
		}
		p.weekly = append(p.weekly, win)
	}
	for _, d := range dates {
		from, err := config.ParseLocalTime(d.From, loc)
		if err != nil {
			return nil, err
		}
		to, err := config.ParseLocalTime(d.To, loc)
		if err != nil {
			return nil, err
		}
		if !to.After(from) {
			return nil, fmt.Errorf("%s to %s is an empty range", d.From, d.To)
		}
		p.dates = append(p.dates, span{from, to})
	}
	return p, nil
}

// Active reports whether t falls in the plan.
func (p *Plan) Active(t time.Time) bool {
	if p == nil {
		return false
	}
	for _, s := range p.dates {
		if !t.Before(s.from) && t.Before(s.to) {
			return true
		}
	}
	lt := t.In(p.loc)
	m := lt.Hour()*60 + lt.Minute()
	wd := lt.Weekday()
	yesterday := (wd + 6) % 7
	for _, w := range p.weekly {
		if w.from < w.to {
			if w.days[wd] && m >= w.from && m < w.to {
				return true
			}
			continue
		}
		// Past midnight: the evening of a listed day, or the early
		// morning after one.
		if (w.days[wd] && m >= w.from) || (w.days[yesterday] && m < w.to) {
			return true
		}
	}
	return false
}

// Location returns the plan's time zone.
func (p *Plan) Location() *time.Location { return p.loc }
