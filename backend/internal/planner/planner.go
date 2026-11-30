// Package planner picks the cheapest time slots to run a load for a given
// time before a deadline.
//
// It is evcc's planner (github.com/evcc-io/evcc, core/planner, MIT
// License, Copyright (c) evcc.io (andig, naltatis, premultiply)), made a
// pure function of the time and the rates: the cheapest slots, with ties
// going to the later slot, the first slot shortened to start as late as
// possible; or, for a continuous plan, the cheapest window. With no rates,
// or too little time, it runs from the latest start, as evcc does.
// evcc's preconditioning is left out.
package planner

import (
	"cmp"
	"slices"
	"time"
)

// Rate is a price over a time.
type Rate struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Value float64   `json:"value"`
}

// Rates are sorted by start.
type Rates []Rate

// Plan returns the slots to run in for required before target, at now. A
// nil plan means there is time enough after the known rates, and nothing
// needs to run yet.
func Plan(now time.Time, rates Rates, required time.Duration, target time.Time, continuous bool) Rates {
	if required <= 0 {
		return nil
	}
	now = now.Truncate(time.Second)
	latestStart := target.Add(-required)
	if latestStart.Before(now) {
		latestStart = now
		target = latestStart.Add(required)
	}
	simple := Rates{{Start: latestStart, End: target}}
	if len(rates) == 0 {
		return simple
	}
	if target.Sub(now) <= required {
		return continuousPlan(rates, latestStart, target)
	}
	if last := rates[len(rates)-1].End; target.After(last) {
		after := target.Sub(last)
		if after >= required {
			return nil
		}
		target = last
		required -= after
	}
	rates = clampRates(rates, now, target)
	if len(rates) == 0 || Duration(rates) < required {
		return simple
	}
	if continuous {
		return findContinuousWindow(rates, required, target)
	}
	slices.SortStableFunc(rates, sortByCost)
	plan := optimalPlan(rates, required)
	slices.SortFunc(plan, func(a, b Rate) int { return a.Start.Compare(b.Start) })
	return plan
}

// optimalPlan takes the cheapest rates until required is covered; rates
// are sorted by cost, later first among equals.
func optimalPlan(rates Rates, required time.Duration) Rates {
	plan := make(Rates, 0, len(rates))
	for _, r := range rates {
		required -= r.End.Sub(r.Start)
		if required < 0 {
			// The first slot (of several) starts as late as possible.
			if isFirst(r, plan) && len(plan) > 0 {
				r.Start = r.Start.Add(-required)
			} else {
				r.End = r.End.Add(required)
			}
			required = 0
		}
		plan = append(plan, r)
		if required == 0 {
			break
		}
	}
	return plan
}

// continuousPlan runs from start to end, at the known rates where there
// are some.
func continuousPlan(rates Rates, start, end time.Time) Rates {
	res := clampRates(rates, start, end)
	if len(res) == 0 {
		return Rates{{Start: start, End: end}}
	}
	if res[0].Start.After(start) {
		res = slices.Insert(res, 0, Rate{Start: start, End: res[0].Start})
	}
	if last := res[len(res)-1]; last.End.Before(end) {
		res = append(res, Rate{Start: last.End, End: end})
	}
	return res
}

func sortByCost(a, b Rate) int {
	switch {
	case a.Value < b.Value:
		return -1
	case a.Value > b.Value:
		return 1
	}
	return b.Start.Compare(a.Start)
}

func isFirst(r Rate, plan Rates) bool {
	for _, s := range plan {
		if r.Start.After(s.Start) {
			return false
		}
	}
	return true
}

// Duration sums the slots' durations.
func Duration(plan Rates) time.Duration {
	var d time.Duration
	for _, r := range plan {
		d += r.End.Sub(r.Start)
	}
	return d
}

// AverageCost returns the time-weighted average price.
func AverageCost(plan Rates) float64 {
	var cost float64
	var d time.Duration
	for _, r := range plan {
		cost += float64(r.End.Sub(r.Start)) * r.Value
		d += r.End.Sub(r.Start)
	}
	if d == 0 {
		return 0
	}
	return cost / float64(d)
}

// SlotAt returns the slot of the plan at t.
func SlotAt(t time.Time, plan Rates) (Rate, bool) {
	for _, r := range plan {
		if !r.Start.After(t) && r.End.After(t) {
			return r, true
		}
	}
	return Rate{}, false
}

// clampRates keeps the parts of the rates within [start, end).
func clampRates(rates Rates, start, end time.Time) Rates {
	res := make(Rates, 0, len(rates))
	for _, r := range rates {
		if !r.End.After(start) {
			continue
		}
		if !r.Start.Before(end) {
			break
		}
		if r.Start.Before(start) {
			r.Start = start
		}
		if r.End.After(end) {
			r.End = end
		}
		if r.End.After(r.Start) {
			res = append(res, r)
		}
	}
	return res
}

// windowCost is the cost of [start, end), summing durations per price
// first so that it does not depend on how the slots are cut.
func windowCost(rates Rates, start, end time.Time) float64 {
	type priced struct {
		value float64
		dur   time.Duration
	}
	var acc []priced
	for _, r := range clampRates(rates, start, end) {
		if i := slices.IndexFunc(acc, func(p priced) bool { return p.value == r.Value }); i >= 0 {
			acc[i].dur += r.End.Sub(r.Start)
			continue
		}
		acc = append(acc, priced{r.Value, r.End.Sub(r.Start)})
	}
	slices.SortFunc(acc, func(a, b priced) int { return cmp.Compare(a.value, b.value) })
	var cost float64
	for _, p := range acc {
		cost += p.value * float64(p.dur)
	}
	return cost
}

// findContinuousWindow finds the cheapest window of the given length that
// starts at a slot start, the later among equals.
func findContinuousWindow(rates Rates, d time.Duration, target time.Time) Rates {
	best := -1
	var bestCost float64
	for i := range rates {
		end := rates[i].Start.Add(d)
		if end.After(target) {
			break
		}
		if c := windowCost(rates[i:], rates[i].Start, end); best < 0 || c <= bestCost {
			best, bestCost = i, c
		}
	}
	if best < 0 {
		return nil
	}
	return clampRates(rates[best:], rates[best].Start, rates[best].Start.Add(d))
}
