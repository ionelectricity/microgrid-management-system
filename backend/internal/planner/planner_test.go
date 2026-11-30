package planner

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

// hourly returns rates of an hour each from t0 with the given prices.
func hourly(prices ...float64) Rates {
	out := make(Rates, len(prices))
	for i, p := range prices {
		out[i] = Rate{Start: t0.Add(time.Duration(i) * time.Hour), End: t0.Add(time.Duration(i+1) * time.Hour), Value: p}
	}
	return out
}

func h(n float64) time.Duration { return time.Duration(n * float64(time.Hour)) }

func span(p Rates) [][2]float64 {
	out := make([][2]float64, len(p))
	for i, r := range p {
		out[i] = [2]float64{r.Start.Sub(t0).Hours(), r.End.Sub(t0).Hours()}
	}
	return out
}

func same(t *testing.T, got Rates, want ...[2]float64) {
	t.Helper()
	s := span(got)
	if len(s) != len(want) {
		t.Fatalf("plan %v, want %v", s, want)
	}
	for i := range s {
		if s[i] != want[i] {
			t.Fatalf("plan %v, want %v", s, want)
		}
	}
}

func TestCheapestSlots(t *testing.T) {
	r := hourly(30, 10, 20, 10, 40, 5)
	// Two hours before 06:00: 05:00 (5) and the later of the two 10s.
	same(t, Plan(t0, r, h(2), t0.Add(h(6)), false), [2]float64{3, 4}, [2]float64{5, 6})
	// 1.5 h: the first of the plan's slots starts as late as possible.
	same(t, Plan(t0, r, h(1.5), t0.Add(h(6)), false), [2]float64{3.5, 4}, [2]float64{5, 6})
	if got := AverageCost(Plan(t0, r, h(2), t0.Add(h(6)), false)); got != 7.5 {
		t.Fatalf("average %v", got)
	}
}

func TestContinuousWindow(t *testing.T) {
	r := hourly(30, 10, 20, 10, 40, 5)
	// Cheapest two consecutive hours: 01-03 (30) and 02-04 (30) tie;
	// the later wins.
	same(t, Plan(t0, r, h(2), t0.Add(h(6)), true), [2]float64{2, 3}, [2]float64{3, 4})
}

func TestTooLittleTimeRunsNow(t *testing.T) {
	r := hourly(30, 10, 20)
	now := t0.Add(h(1.5))
	p := Plan(now, r, h(2), t0.Add(h(3)), false)
	same(t, p, [2]float64{1.5, 2}, [2]float64{2, 3}, [2]float64{3, 3.5})
}

func TestBeyondTheRates(t *testing.T) {
	r := hourly(30, 10)
	// Five hours after the last rate: nothing to do yet.
	if p := Plan(t0, r, h(2), t0.Add(h(8)), false); p != nil {
		t.Fatalf("plan %v", span(p))
	}
	// Half an hour of the requirement must fall within the rates; a
	// single slot is shortened at its end, as evcc does.
	same(t, Plan(t0, r, h(2), t0.Add(h(3.5)), false), [2]float64{1, 1.5})
	// No rates: the latest start.
	same(t, Plan(t0, nil, h(2), t0.Add(h(5)), false), [2]float64{3, 5})
}

func TestSlotAt(t *testing.T) {
	p := Plan(t0, hourly(30, 10, 20), h(1), t0.Add(h(3)), false)
	if _, ok := SlotAt(t0.Add(h(1.5)), p); !ok {
		t.Fatal("01:30 is in the plan")
	}
	if _, ok := SlotAt(t0.Add(h(2)), p); ok {
		t.Fatal("02:00 is not")
	}
}
