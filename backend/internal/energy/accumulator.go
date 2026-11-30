// Package energy accounts energy in 15-minute slots: for every meter, the
// kWh in its main direction (grid import, battery charge, PV production,
// consumption) and in the other one, slot by slot, kept in the database.
//
// The scheme follows evcc's (github.com/evcc-io/evcc, core/metrics, MIT
// License, Copyright (c) evcc.io (andig, naltatis, premultiply)): a
// direction with an energy counter is accounted by the counter's increase,
// one without by integrating the power. A counter that reads lower once is
// a dropout; a second, increasing lower reading confirms a reset.
//
// Unlike evcc, which drops a slot it did not follow from its start, every
// slot is kept and flagged: partial when the meter was not followed for
// all of it (the first slot, a gap longer than MaxGap, a meter that went
// silent), recovered when a counter's increase over a gap or a restart
// was put into it. A counter's increase between two readings that span a
// slot boundary is split by time when they are at most MaxGap apart, and
// power is integrated only over such intervals, so a meter that comes back
// after an hour does not multiply its power by the hour.
package energy

import (
	"time"
)

// SlotDuration is the length of an energy slot, as evcc's and the
// European day-ahead market's.
const SlotDuration = 15 * time.Minute

// MaxGap is the longest time between two readings that power is integrated
// over, and that a counter's increase is split across a boundary by.
const MaxGap = time.Minute

// Slot is the energy of one meter in one slot.
type Slot struct {
	Start        time.Time `json:"start"`
	Energy       float64   `json:"energy"`       // kWh, main direction
	ReturnEnergy float64   `json:"returnEnergy"` // kWh, other direction
	Partial      bool      `json:"partial,omitempty"`
	Recovered    bool      `json:"recovered,omitempty"`
}

// meterTotal follows a cumulative counter, in kWh.
type meterTotal struct {
	Last  *float64 `json:"last,omitempty"`
	reset *float64
}

// add returns the increase over the last reading and advances it.
func (t *meterTotal) add(v float64) float64 {
	switch {
	case t.Last == nil:
		t.Last = &v
	case v >= *t.Last:
		d := v - *t.Last
		t.Last, t.reset = &v, nil
		return d
	case t.reset != nil && v > *t.reset:
		// Confirmed reset: count from the new reading on.
		t.Last, t.reset = &v, nil
	default:
		t.reset = &v
	}
	return 0
}

// state is what a meter remembers between readings, and across restarts.
type state struct {
	Energy   meterTotal `json:"energy"`
	Return   meterTotal `json:"return"`
	EnergyAt time.Time  `json:"energyAt"` // the last energy counter reading
	ReturnAt time.Time  `json:"returnAt"` // the last return counter reading
	At       time.Time  `json:"at"`       // the last reading of any kind
	Cur      Slot       `json:"cur"`      // the slot in progress; zero Start for none
}

// counted reports whether the meter is accounted by counters.
func (s *state) counted() bool { return s.Energy.Last != nil || s.Return.Last != nil }

// observe takes one reading at t: the counters and the power the meter
// gave, any of them nil. It returns the slot it closed, if t is in a later
// one.
func (s *state) observe(t time.Time, energy, ret, kw *float64) *Slot {
	if !s.At.IsZero() && !t.After(s.At) {
		return nil // out of order, or the same reading again
	}
	start := t.Truncate(SlotDuration)
	followed := !s.At.IsZero() && t.Sub(s.At) <= MaxGap
	var prev *Slot
	if s.Cur.Start.IsZero() || start.After(s.Cur.Start) {
		if !s.Cur.Start.IsZero() {
			p := s.Cur
			// Its tail is missing unless this reading follows within
			// MaxGap; a counter's increase over the gap goes to the new
			// slot, flagged recovered.
			p.Partial = p.Partial || !followed
			prev = &p
		}
		s.Cur = Slot{Start: start, Partial: !followed}
	} else if !followed && !s.counted() && energy == nil && ret == nil {
		// A gap within the slot that power cannot bridge.
		s.Cur.Partial = true
	}

	// put adds kWh measured over [from, t] to the right slots. It
	// reports whether the measurement began before the slot in progress
	// and could not be split, so the slot's head is covered but it holds
	// energy from before it.
	put := func(kwh float64, from time.Time, main bool) bool {
		add := func(sl *Slot, v float64) {
			if main {
				sl.Energy += v
			} else {
				sl.ReturnEnergy += v
			}
		}
		switch {
		case from.IsZero():
		case !from.Before(s.Cur.Start):
			add(&s.Cur, kwh)
		case prev != nil && t.Sub(from) <= MaxGap && !from.Before(prev.Start):
			f := float64(s.Cur.Start.Sub(from)) / float64(t.Sub(from))
			add(prev, kwh*f)
			add(&s.Cur, kwh*(1-f))
		default:
			add(&s.Cur, kwh)
			if kwh > 0 {
				s.Cur.Recovered = true
			}
			return true
		}
		return false
	}
	hasEnergy := energy != nil || s.Energy.Last != nil
	hasReturn := ret != nil || s.Return.Last != nil
	if kw != nil && followed {
		kwh := *kw * t.Sub(s.At).Hours()
		switch {
		case kwh >= 0 && !hasEnergy:
			put(kwh, s.At, true)
		case kwh < 0 && !hasReturn:
			put(-kwh, s.At, false)
		}
	}
	bridged := false
	if energy != nil {
		bridged = put(s.Energy.add(*energy), s.EnergyAt, true)
		s.EnergyAt = t
	}
	if ret != nil {
		bridged = put(s.Return.add(*ret), s.ReturnAt, false) || bridged
		s.ReturnAt = t
	}
	if bridged && !followed {
		// A counter covered the gap before this slot: its head is not
		// missing.
		s.Cur.Partial = false
	}
	s.At = t
	return prev
}

// expire closes the slot in progress, partial, when no reading came within
// MaxGap of its end.
func (s *state) expire(now time.Time) *Slot {
	if s.Cur.Start.IsZero() || now.Sub(s.Cur.Start.Add(SlotDuration)) <= MaxGap {
		return nil
	}
	p := s.Cur
	p.Partial = true
	s.Cur = Slot{}
	return &p
}
