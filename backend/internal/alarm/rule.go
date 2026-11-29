// Package alarm evaluates alarm rules against live point values and keeps
// the alarm list.
//
// The life cycle follows ISA-18.2. A rule's condition raises an alarm,
// which is active and unacknowledged. An operator acknowledges it; when the
// condition goes away it clears. An alarm leaves the list once it is both
// cleared and acknowledged. Shelving hides a nuisance alarm for a limited
// time without acknowledging it. Every step is stored, so the list survives
// a restart and the history can be reviewed.
package alarm

import (
	"fmt"
	"math"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Severity of an alarm. The empty severity means no alarm.
type Severity string

const (
	None     Severity = ""
	Warning  Severity = "warning"
	Critical Severity = "critical"
)

func (s Severity) rank() int {
	switch s {
	case Warning:
		return 1
	case Critical:
		return 2
	}
	return 0
}

// Limits are the warning and critical limits of one side.
type Limits struct {
	Warning  *float64 `json:"warning,omitempty"`
	Critical *float64 `json:"critical,omitempty"`
}

func (l *Limits) at(s Severity) *float64 {
	if l == nil {
		return nil
	}
	if s == Critical {
		return l.Critical
	}
	return l.Warning
}

// Match raises when the value equals Value.
type Match struct {
	Value    model.Value `json:"value"`
	Severity Severity    `json:"severity"`
}

// Rule is one alarm condition on one point.
type Rule struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Key    model.PointKey `json:"point"`
	High   *Limits        `json:"high,omitempty"`
	Low    *Limits        `json:"low,omitempty"`
	Equals *Match         `json:"equals,omitempty"`
	// States maps value texts to severities, for enumerations such as a
	// sector state or an operating state.
	States     map[string]Severity `json:"states,omitempty"`
	Deadband   float64             `json:"deadband,omitempty"`
	Delay      time.Duration       `json:"-"`
	ClearDelay time.Duration       `json:"-"`
	// Builtin rules come from the modules, not from config.yaml.
	Builtin bool `json:"builtin"`
	// Describe returns the alarm text for a value. Nil uses a generic one.
	Describe func(v model.Value, sev Severity) string `json:"-"`
	// Unit is used in generic messages.
	Unit string `json:"unit,omitempty"`
}

// FromConfig converts configured rules.
func FromConfig(rules []config.AlarmRule) []Rule {
	out := make([]Rule, 0, len(rules))
	for _, c := range rules {
		r := Rule{ID: c.ID, Name: c.Name, Key: model.PointKey(c.Point), Deadband: c.Deadband,
			Delay: c.Delay.D(), ClearDelay: c.ClearDelay.D()}
		if c.High != nil {
			r.High = &Limits{Warning: c.High.Warning, Critical: c.High.Critical}
		}
		if c.Low != nil {
			r.Low = &Limits{Warning: c.Low.Warning, Critical: c.Low.Critical}
		}
		if c.Equals != nil {
			var v model.Value
			switch x := c.Equals.Value.(type) {
			case bool:
				v = model.Bool(x)
			case int:
				v = model.Number(float64(x))
			case float64:
				v = model.Number(x)
			case string:
				v = model.String(x)
			}
			r.Equals = &Match{Value: v, Severity: Severity(c.Equals.Severity)}
		}
		out = append(out, r)
	}
	return out
}

// side tells which limits raised a numeric alarm.
type side uint8

const (
	noSide side = iota
	highSide
	lowSide
)

// level returns the severity a value calls for, and the side that called
// for it. Once at a level, the value must come back by the deadband before
// the level drops.
func (r *Rule) level(v model.Value, cur Severity) (Severity, side) {
	switch {
	case r.Equals != nil:
		if matches(v, r.Equals.Value) {
			return r.Equals.Severity, noSide
		}
		return None, noSide
	case r.States != nil:
		return r.States[v.Text()], noSide
	}
	f, ok := v.Float()
	if !ok || math.IsNaN(f) {
		return cur, noSide
	}
	best, bestSide := None, noSide
	for _, sev := range []Severity{Critical, Warning} {
		if sev.rank() <= best.rank() {
			continue
		}
		band := 0.0
		if cur.rank() >= sev.rank() {
			band = r.Deadband
		}
		if lim := r.High.at(sev); lim != nil && f >= *lim-band {
			best, bestSide = sev, highSide
		} else if lim := r.Low.at(sev); lim != nil && f <= *lim+band {
			best, bestSide = sev, lowSide
		}
	}
	return best, bestSide
}

func matches(v, want model.Value) bool {
	if want.Kind() == model.KindString || v.Kind() == model.KindString {
		return v.Text() == want.Text()
	}
	a, _ := v.Float()
	b, _ := want.Float()
	return a == b
}

func (r *Rule) limit(sev Severity, s side) *float64 {
	switch s {
	case highSide:
		return r.High.at(sev)
	case lowSide:
		return r.Low.at(sev)
	}
	return nil
}

func (r *Rule) message(v model.Value, sev Severity, s side) string {
	if r.Describe != nil {
		return r.Describe(v, sev)
	}
	unit := ""
	if r.Unit != "" {
		unit = " " + r.Unit
	}
	if lim := r.limit(sev, s); lim != nil {
		f, _ := v.Float()
		word := "at or above"
		if s == lowSide {
			word = "at or below"
		}
		return fmt.Sprintf("%s: %s%s, %s the %s limit of %s%s", r.Name, num(f), unit, word, sev, num(*lim), unit)
	}
	return fmt.Sprintf("%s: %s%s", r.Name, v.Text(), unit)
}

func num(f float64) string { return fmt.Sprintf("%.4g", f) }
