package schedule

import (
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// AlarmSchedules are the configured alarm schedules ("Horários para
// ignorar alarmes").
type AlarmSchedules struct {
	list []alarmSchedule
}

type alarmSchedule struct {
	cfg  config.AlarmSchedule
	plan *Plan
}

// NewAlarmSchedules builds the schedules.
func NewAlarmSchedules(cfg []config.AlarmSchedule, loc *time.Location) (*AlarmSchedules, error) {
	s := &AlarmSchedules{}
	for _, c := range cfg {
		p, err := New(c.Weekly, c.Dates, loc)
		if err != nil {
			return nil, err
		}
		s.list = append(s.list, alarmSchedule{cfg: c, plan: p})
	}
	return s, nil
}

func (s *AlarmSchedules) active(effect, rule string, point model.PointKey, at time.Time) bool {
	if s == nil {
		return false
	}
	for _, e := range s.list {
		if e.cfg.Effect == effect && e.cfg.Matches(rule, point) && e.plan.Active(at) {
			return true
		}
	}
	return false
}

// Ignored reports whether an alarm may not raise at a time.
func (s *AlarmSchedules) Ignored(rule string, point model.PointKey, at time.Time) bool {
	return s.active(config.EffectIgnore, rule, point, at)
}

// Silenced reports whether an alarm's notifications are held back at a
// time. Ignored alarms are silenced too.
func (s *AlarmSchedules) Silenced(rule string, point model.PointKey, at time.Time) bool {
	return s.active(config.EffectSilence, rule, point, at) || s.active(config.EffectIgnore, rule, point, at)
}

// Status is a schedule and whether it is active.
type Status struct {
	ID     string                `json:"id"`
	Name   string                `json:"name"`
	Effect string                `json:"effect"`
	Rules  []string              `json:"rules,omitempty"`
	Points []string              `json:"points,omitempty"`
	Active bool                  `json:"active"`
	Weekly []config.WeeklyWindow `json:"weekly,omitempty"`
	Dates  []config.DateRange    `json:"dates,omitempty"`
}

// Status lists the schedules.
func (s *AlarmSchedules) Status(at time.Time) []Status {
	out := []Status{}
	if s == nil {
		return out
	}
	for _, e := range s.list {
		out = append(out, Status{ID: e.cfg.ID, Name: e.cfg.Name, Effect: e.cfg.Effect, Rules: e.cfg.Rules, Points: e.cfg.Points,
			Active: e.plan.Active(at), Weekly: e.cfg.Weekly, Dates: e.cfg.Dates})
	}
	return out
}
