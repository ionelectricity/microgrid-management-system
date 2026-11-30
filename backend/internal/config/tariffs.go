package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Tariffs are the prices of energy from and to the grid, per kWh. They
// price the energy accounting's grid slots and drive the plans.
type Tariffs struct {
	// Currency is an ISO 4217 code. Default EUR.
	Currency string  `yaml:"currency"`
	Grid     *Tariff `yaml:"grid"`
	FeedIn   *Tariff `yaml:"feedin"`
}

// Tariff is a price per kWh: fixed, by time of use, or evcc's.
type Tariff struct {
	Fixed *float64 `yaml:"fixed"`
	// Periods are time-of-use prices; the first that matches a time
	// applies, and together they must cover every time of the year.
	Periods []TariffPeriod `yaml:"periods"`
	// EVCC is the id of an evcc device whose tariff of the same name
	// (/api/tariff/grid or /api/tariff/feedin) is read every 15 minutes:
	// a dynamic tariff with the day-ahead prices evcc knows.
	EVCC string `yaml:"evcc"`
}

// TariffPeriod is one price of a time-of-use tariff.
type TariffPeriod struct {
	// Name such as peak, off-peak, ponta, cheias or vazio.
	Name string `yaml:"name"`
	// Days are mon-sun, weekdays, weekends or daily. Default every day.
	Days []string `yaml:"days"`
	// Months are jan-dec, or ranges such as apr-oct. Default every month.
	Months []string `yaml:"months"`
	// SummerTime limits the period to when daylight saving time is (true)
	// or is not (false) in force at the site: the seasons of tariffs
	// defined by legal time, such as Portugal's.
	SummerTime *bool `yaml:"summer_time"`
	// From and To are local times, HH:MM; To before From runs past
	// midnight. Default the whole day.
	From  string  `yaml:"from"`
	To    string  `yaml:"to"`
	Price float64 `yaml:"price"`

	days         map[time.Weekday]bool
	months       map[time.Month]bool
	fromM, untoM int
}

var monthNames = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8,
	"sep": 9, "oct": 10, "nov": 11, "dec": 12}

// ParseMonths reads month names and ranges such as apr-oct (or nov-feb,
// across the year's end).
func ParseMonths(names []string) (map[time.Month]bool, error) {
	out := map[time.Month]bool{}
	for _, n := range names {
		a, b, isRange := strings.Cut(strings.ToLower(n), "-")
		from, ok1 := monthNames[a]
		to, ok2 := from, true
		if isRange {
			to, ok2 = monthNames[b]
		}
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("%q is not a month such as jan or a range such as apr-oct", n)
		}
		for m := from; ; m = m%12 + 1 {
			out[m] = true
			if m == to {
				break
			}
		}
	}
	return out, nil
}

// Matches reports whether the period applies at the local time lt.
func (p *TariffPeriod) Matches(lt time.Time) bool {
	if p.days != nil && !p.days[lt.Weekday()] || p.months != nil && !p.months[lt.Month()] {
		return false
	}
	if p.SummerTime != nil && lt.IsDST() != *p.SummerTime {
		return false
	}
	m := lt.Hour()*60 + lt.Minute()
	if p.fromM <= p.untoM {
		return m >= p.fromM && m < p.untoM
	}
	return m >= p.fromM || m < p.untoM
}

// PeriodAt returns the period in force at the local time lt.
func (t *Tariff) PeriodAt(lt time.Time) (*TariffPeriod, bool) {
	for i := range t.Periods {
		if t.Periods[i].Matches(lt) {
			return &t.Periods[i], true
		}
	}
	return nil, false
}

func (t *Tariff) validate(v *validator, p string, c *Config) {
	n := 0
	if t.Fixed != nil {
		n++
	}
	if len(t.Periods) > 0 {
		n++
	}
	if t.EVCC != "" {
		n++
		if d := c.Device(t.EVCC); d == nil || d.Driver != DriverEVCC {
			v.add(p+".evcc", "%q is not an evcc device", t.EVCC)
		}
	}
	if n != 1 {
		v.add(p, "needs exactly one of fixed, periods or evcc")
	}
	before := len(v.problems)
	usesDST := false
	for i := range t.Periods {
		tp := &t.Periods[i]
		pp := fmt.Sprintf("%s.periods[%d]", p, i)
		if len(tp.Days) > 0 {
			days, err := ParseDays(tp.Days)
			if err != nil {
				v.add(pp+".days", "%v", err)
			}
			tp.days = map[time.Weekday]bool{}
			for _, d := range days {
				tp.days[d] = true
			}
		}
		if len(tp.Months) > 0 {
			ms, err := ParseMonths(tp.Months)
			if err != nil {
				v.add(pp+".months", "%v", err)
			}
			tp.months = ms
		}
		usesDST = usesDST || tp.SummerTime != nil
		tp.fromM, tp.untoM = 0, 24*60
		if tp.From != "" {
			m, err := ParseClock(tp.From)
			if err != nil || m%15 != 0 {
				v.add(pp+".from", "%q is not a time on the quarter hour such as 08:00", tp.From)
			}
			tp.fromM = m
		}
		if tp.To != "" {
			m, err := ParseClock(tp.To)
			if err != nil || m%15 != 0 {
				v.add(pp+".to", "%q is not a time on the quarter hour such as 22:00", tp.To)
			}
			tp.untoM = m
		}
		if tp.fromM == tp.untoM && (tp.From != "" || tp.To != "") {
			v.add(pp, "from and to are the same time")
		}
	}
	if len(t.Periods) == 0 || len(v.problems) > before {
		return
	}
	// Every quarter hour of every weekday of every month needs a price.
	dst := []bool{false}
	if usesDST {
		dst = []bool{false, true}
	}
	for m := time.January; m <= time.December; m++ {
		for wd := 0; wd < 7; wd++ {
			for q := 0; q < 96; q++ {
				for _, d := range dst {
					// A Sunday-based week in 2023, an arbitrary year with
					// every weekday in every month.
					lt := time.Date(2023, m, 1, q/4, q%4*15, 0, 0, time.UTC)
					for lt.Weekday() != time.Weekday(wd) {
						lt = lt.AddDate(0, 0, 1)
					}
					if !t.matchesWith(lt, d) {
						v.add(p+".periods", "no period covers %s %s %02d:%02d%s; add a last period without days, months or times",
							time.Weekday(wd).String()[:3], m.String()[:3], q/4, q%4*15, map[bool]string{true: " in summer time", false: ""}[d && usesDST])
						return
					}
				}
			}
		}
	}
}

func (t *Tariff) matchesWith(lt time.Time, dst bool) bool {
	for i := range t.Periods {
		p := t.Periods[i]
		if p.SummerTime != nil {
			if *p.SummerTime != dst {
				continue
			}
			p.SummerTime = nil
		}
		if p.Matches(lt) {
			return true
		}
	}
	return false
}

func (t *Tariffs) validate(v *validator, c *Config) {
	if t.Currency == "" {
		t.Currency = "EUR"
	} else if len(t.Currency) != 3 || strings.ToUpper(t.Currency) != t.Currency {
		v.add("tariffs.currency", "%q is not an ISO 4217 code such as EUR", t.Currency)
	}
	if t.Grid == nil && t.FeedIn == nil {
		v.add("tariffs", "needs grid and/or feedin")
	}
	if t.Grid != nil {
		t.Grid.validate(v, "tariffs.grid", c)
	}
	if t.FeedIn != nil {
		t.FeedIn.validate(v, "tariffs.feedin", c)
	}
}

// Plan runs a load in the cheapest (or dearest) slots of a tariff before
// a daily deadline: a command when a planned slot begins, another when the
// run ends. The planner is evcc's.
type Plan struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Tariff is grid (default) or feedin.
	Tariff string `yaml:"tariff"`
	// Prefer is cheapest (default) or dearest, such as for selling to the
	// grid at the best feed-in price.
	Prefer string `yaml:"prefer"`
	// Duration is how long the load must run before the deadline.
	Duration Duration `yaml:"duration"`
	// By is the local deadline, HH:MM, on Days (default daily).
	By   string   `yaml:"by"`
	Days []string `yaml:"days"`
	// Window is how long before the deadline the run may start. Default
	// 24h, at most 48h.
	Window Duration `yaml:"window"`
	// Continuous runs in one stretch, the cheapest window, instead of the
	// cheapest slots.
	Continuous bool `yaml:"continuous"`
	// Role is the role the commands run with: operator (default) or
	// maintenance. They pass every check a user's would.
	Role     string        `yaml:"role"`
	Disabled bool          `yaml:"disabled"`
	Start    TimerCommand  `yaml:"start"`
	Stop     *TimerCommand `yaml:"stop"`
}

func (pl *Plan) validate(v *validator, p string, c *Config) {
	if !model.ValidID(pl.ID) {
		v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
	}
	if pl.Name == "" {
		pl.Name = pl.ID
	}
	switch pl.Tariff {
	case "":
		pl.Tariff = "grid"
		fallthrough
	case "grid":
		if c.Tariffs == nil || c.Tariffs.Grid == nil {
			v.add(p+".tariff", "needs tariffs.grid")
		}
	case "feedin":
		if c.Tariffs == nil || c.Tariffs.FeedIn == nil {
			v.add(p+".tariff", "needs tariffs.feedin")
		}
	default:
		v.add(p+".tariff", "must be grid or feedin")
	}
	switch pl.Prefer {
	case "":
		pl.Prefer = "cheapest"
	case "cheapest", "dearest":
	default:
		v.add(p+".prefer", "must be cheapest or dearest")
	}
	if pl.Window == 0 {
		pl.Window = Duration(24 * time.Hour)
	}
	if pl.Window.D() < time.Hour || pl.Window.D() > 48*time.Hour {
		v.add(p+".window", "must be 1h to 48h")
	}
	if pl.Duration.D() <= 0 || pl.Duration.D() > pl.Window.D() {
		v.add(p+".duration", "must be more than zero and at most the window")
	}
	if m, err := ParseClock(pl.By); err != nil || m >= 24*60 {
		v.add(p+".by", "%q is not a time of day such as 07:00", pl.By)
	}
	if len(pl.Days) == 0 {
		pl.Days = []string{"daily"}
	}
	if _, err := ParseDays(pl.Days); err != nil {
		v.add(p+".days", "%v", err)
	}
	switch pl.Role {
	case "":
		pl.Role = "operator"
	case "operator", "maintenance":
	default:
		v.add(p+".role", "must be operator or maintenance")
	}
	for at, cmd := range map[string]*TimerCommand{"start": &pl.Start, "stop": pl.Stop} {
		if cmd == nil {
			continue
		}
		if cmd.Action == "" || cmd.Target == "" {
			v.add(p+"."+at, "needs action and target")
		}
		if cmd.Value != nil {
			if _, ok := ToValue(cmd.Value); !ok {
				v.add(p+"."+at+".value", "must be a boolean, a number or a string")
			}
		}
	}
}
