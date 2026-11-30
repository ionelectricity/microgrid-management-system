package schedule

import (
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
)

func TestWeeklyAndDates(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Skip("no time zone data")
	}
	p, err := New([]config.WeeklyWindow{
		{Days: []string{"weekdays"}, From: "08:00", To: "19:00"},
		{Days: []string{"sat"}, From: "22:00", To: "06:00"},
	}, []config.DateRange{{From: "2026-12-24", To: "2026-12-26"}}, loc)
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		tt, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return tt
	}
	for s, want := range map[string]bool{
		"2026-11-30 07:59": false, // Monday
		"2026-11-30 08:00": true,
		"2026-11-30 18:59": true,
		"2026-11-30 19:00": false,
		"2026-12-05 23:30": true,  // Saturday night
		"2026-12-06 05:59": true,  // Sunday morning after it
		"2026-12-06 06:00": false, // over
		"2026-12-06 23:30": false, // Sunday night is not listed
		"2026-12-25 03:00": true,  // the date range
		"2026-12-26 03:00": false,
	} {
		if got := p.Active(at(s)); got != want {
			t.Errorf("%s: active %v, want %v", s, got, want)
		}
	}
}
