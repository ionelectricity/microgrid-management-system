package config

import (
	"strings"
	"testing"
	"time"
)

// A tri-period tariff whose times change with legal time, the shape of
// Portugal's weekly cycle; the prices are made up.
const touTariff = `tariffs:
  currency: EUR
  grid:
    periods:
      - { name: ponta, days: [weekdays], summer_time: false, from: "09:30", to: "12:00", price: 0.30 }
      - { name: ponta, days: [weekdays], summer_time: true, from: "09:15", to: "12:15", price: 0.30 }
      - { name: vazio, from: "00:00", to: "07:00", price: 0.10 }
      - { name: vazio, months: [nov-feb], days: [sun], price: 0.10 }
      - { name: cheias, price: 0.18 }
  feedin: { fixed: 0.05 }
plans:
  - { id: precool, by: "07:00", duration: 2h, start: { action: relay.on, target: relay, channel: 1 } }
`

func TestTariffPeriods(t *testing.T) {
	c, err := Parse([]byte(minimal+touTariff), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := c.Tariffs.Grid
	at := func(s string, loc *time.Location) string {
		tm, _ := time.ParseInLocation("2006-01-02T15:04", s, loc)
		p, ok := g.PeriodAt(tm)
		if !ok {
			return "-"
		}
		return p.Name
	}
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Skip("no time zone database")
	}
	for s, want := range map[string]string{
		"2026-11-02T09:15": "cheias", // Monday, winter time
		"2026-11-02T09:30": "ponta",
		"2026-07-06T09:15": "ponta", // Monday, summer time
		"2026-11-01T13:00": "vazio", // Sunday in November
		"2026-07-05T13:00": "cheias",
		"2026-07-05T06:45": "vazio",
	} {
		if got := at(s, lisbon); got != want {
			t.Errorf("%s: %s, want %s", s, got, want)
		}
	}
	if p := c.Plans[0]; p.Tariff != "grid" || p.Prefer != "cheapest" || p.Window.D() != 24*time.Hour || p.Role != "operator" {
		t.Fatalf("plan defaults: %+v", p)
	}
}

func TestTariffProblems(t *testing.T) {
	p := problems(t, minimal+`tariffs:
  currency: euro
  grid:
    periods:
      - { days: [weekdays], from: "08:00", to: "22:10", price: 0.3 }
  feedin: { fixed: 0.05, evcc: nope }
plans:
  - { id: p1, tariff: co2, by: "7:00", duration: 30h, window: 24h, start: { action: x } }
`)
	all := strings.Join(p, "\n")
	for _, want := range []string{`"euro" is not an ISO 4217 code`, `"22:10" is not a time on the quarter hour`,
		`tariffs.feedin.evcc: "nope" is not an evcc device`, "tariffs.feedin: needs exactly one of",
		"plans[0].tariff: must be grid or feedin", `plans[0].by: "7:00" is not a time of day`,
		"plans[0].duration: must be more than zero and at most the window", "plans[0].start: needs action and target"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	p = problems(t, minimal+`tariffs:
  grid:
    periods:
      - { days: [weekdays], price: 0.3 }
`)
	if all := strings.Join(p, "\n"); !strings.Contains(all, "no period covers Sun Jan 00:00") {
		t.Fatalf("coverage: %s", all)
	}
}
