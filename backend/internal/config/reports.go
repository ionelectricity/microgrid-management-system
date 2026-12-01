package config

import (
	"fmt"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Reports configures the scheduled site reports. A report for a period
// can also be downloaded at any time from the API.
type Reports struct {
	// ArchiveDir keeps every scheduled report, relative to this file.
	// Empty keeps none.
	ArchiveDir string `yaml:"archive_dir"`
	// Keep is how long archived reports are kept. Default 3 years.
	Keep      Duration         `yaml:"keep"`
	Schedules []ReportSchedule `yaml:"schedules"`
}

// ReportSchedule makes a report for each day, week or month once it has
// ended.
type ReportSchedule struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Period is day, week (Monday to Sunday) or month, in the site's time.
	Period string `yaml:"period"`
	// At is the local time of day, HH:MM, on the first day after the
	// period that the report is made. Default 06:00.
	At string `yaml:"at"`
	// Channels are e-mail notification channels the report is sent to,
	// attached as a PDF. A dry-run channel records the message only.
	Channels []string `yaml:"channels"`
}

// Report periods.
const (
	PeriodDay   = "day"
	PeriodWeek  = "week"
	PeriodMonth = "month"
)

func (r *Reports) validate(v *validator, c *Config) {
	if r.Keep == 0 {
		r.Keep = Duration(3 * 365 * 24 * time.Hour)
	}
	if r.Keep.D() < 24*time.Hour {
		v.add("reports.keep", "must be at least 1d")
	}
	channels := map[string]*Channel{}
	if c.Notifications != nil {
		for i := range c.Notifications.Channels {
			channels[c.Notifications.Channels[i].ID] = &c.Notifications.Channels[i]
		}
	}
	ids := map[string]bool{}
	for i := range r.Schedules {
		s := &r.Schedules[i]
		p := fmt.Sprintf("reports.schedules[%d]", i)
		if !model.ValidID(s.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if ids[s.ID] {
			v.add(p+".id", "%q is used twice", s.ID)
		}
		ids[s.ID] = true
		if s.Name == "" {
			s.Name = s.ID
		}
		switch s.Period {
		case PeriodDay, PeriodWeek, PeriodMonth:
		default:
			v.add(p+".period", "must be day, week or month")
		}
		if s.At == "" {
			s.At = "06:00"
		}
		if m, err := ParseClock(s.At); err != nil || m >= 24*60 {
			v.add(p+".at", "%q is not a time of day such as 06:00", s.At)
		}
		if len(s.Channels) == 0 && r.ArchiveDir == "" {
			v.add(p, "needs channels, or reports.archive_dir to keep the reports")
		}
		for j, id := range s.Channels {
			ch := channels[id]
			switch {
			case ch == nil:
				v.add(fmt.Sprintf("%s.channels[%d]", p, j), "%q is not a notification channel", id)
			case ch.Email == nil:
				v.add(fmt.Sprintf("%s.channels[%d]", p, j), "%q is not an e-mail channel; only e-mail carries the PDF", id)
			}
		}
	}
}
