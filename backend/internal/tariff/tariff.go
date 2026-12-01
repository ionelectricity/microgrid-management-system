// Package tariff knows the price of grid energy, per kWh, at any time:
// fixed, by time of use, or the dynamic prices an evcc instance knows. It
// records the price of every 15-minute slot as the slot begins, so that
// the energy accounting's costs stay right after the tariff changes.
package tariff

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/planner"
)

// Kinds of tariff.
const (
	Grid   = "grid"
	FeedIn = "feedin"
)

// SlotDuration is the slot the prices are recorded in.
const SlotDuration = 15 * time.Minute

// Fetcher reads an evcc device's tariff of a name.
type Fetcher func(ctx context.Context, device, name string) (planner.Rates, error)

// Options configures the service.
type Options struct {
	Config *config.Tariffs
	Loc    *time.Location
	DB     *db.DB
	Log    *slog.Logger
	Fetch  Fetcher
	Now    func() time.Time
	// Refresh is how often evcc's rates are read. Default 15 minutes; a
	// failed read is retried after a minute.
	Refresh time.Duration
}

type dynamic struct {
	rates   planner.Rates
	updated time.Time // the last good read
	tried   time.Time
	err     string
}

// Service answers prices.
type Service struct {
	o        Options
	mu       sync.Mutex
	dyn      map[string]*dynamic
	recorded time.Time
}

// New returns the service.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Refresh == 0 {
		o.Refresh = 15 * time.Minute
	}
	if o.Loc == nil {
		o.Loc = time.UTC
	}
	return &Service{o: o, dyn: map[string]*dynamic{}}
}

// Currency is the tariffs' currency.
func (s *Service) Currency() string { return s.o.Config.Currency }

func (s *Service) tariff(kind string) *config.Tariff {
	switch kind {
	case Grid:
		return s.o.Config.Grid
	case FeedIn:
		return s.o.Config.FeedIn
	}
	return nil
}

// Rates returns the prices over [from, to): fixed and time-of-use prices
// in 15-minute slots, evcc's as evcc gives them. Times without a known
// price are left out.
func (s *Service) Rates(kind string, from, to time.Time) planner.Rates {
	t := s.tariff(kind)
	if t == nil || !to.After(from) {
		return nil
	}
	if t.EVCC != "" {
		s.mu.Lock()
		d := s.dyn[kind]
		var rs planner.Rates
		if d != nil {
			rs = d.rates
		}
		s.mu.Unlock()
		out := planner.Rates{}
		for _, r := range rs {
			if !r.End.After(from) || !r.Start.Before(to) {
				continue
			}
			out = append(out, r)
		}
		return out
	}
	var out planner.Rates
	for at := from.Truncate(SlotDuration); at.Before(to); at = at.Add(SlotDuration) {
		if p, ok := s.staticPrice(t, at); ok {
			if n := len(out); n > 0 && out[n-1].Value == p && out[n-1].End.Equal(at) {
				out[n-1].End = at.Add(SlotDuration)
				continue
			}
			out = append(out, planner.Rate{Start: at, End: at.Add(SlotDuration), Value: p})
		}
	}
	return out
}

func (s *Service) staticPrice(t *config.Tariff, at time.Time) (float64, bool) {
	if t.Fixed != nil {
		return *t.Fixed, true
	}
	if p, ok := t.PeriodAt(at.In(s.o.Loc)); ok {
		return p.Price, true
	}
	return 0, false
}

// Price returns the price in force at t.
func (s *Service) Price(kind string, t time.Time) (float64, bool) {
	tf := s.tariff(kind)
	if tf == nil {
		return 0, false
	}
	if tf.EVCC == "" {
		return s.staticPrice(tf, t)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.dyn[kind]; d != nil {
		if r, ok := planner.SlotAt(t, d.rates); ok {
			return r.Value, true
		}
	}
	return 0, false
}

// Period names the time-of-use period at t, if the tariff has periods.
func (s *Service) Period(kind string, t time.Time) string {
	if tf := s.tariff(kind); tf != nil && len(tf.Periods) > 0 {
		if p, ok := tf.PeriodAt(t.In(s.o.Loc)); ok {
			return p.Name
		}
	}
	return ""
}

// Run reads evcc's rates and records every slot's prices until ctx ends.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		now := s.o.Now()
		s.refresh(ctx, now)
		s.record(ctx, now)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// refresh reads the evcc tariffs that are due.
func (s *Service) refresh(ctx context.Context, now time.Time) {
	for _, kind := range []string{Grid, FeedIn} {
		t := s.tariff(kind)
		if t == nil || t.EVCC == "" || s.o.Fetch == nil {
			continue
		}
		s.mu.Lock()
		d := s.dyn[kind]
		if d == nil {
			d = &dynamic{}
			s.dyn[kind] = d
		}
		due := d.tried.IsZero() || now.Sub(d.updated) >= s.o.Refresh && now.Sub(d.tried) >= time.Minute
		if due {
			d.tried = now
		}
		s.mu.Unlock()
		if !due {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		rates, err := s.o.Fetch(cctx, t.EVCC, kind)
		cancel()
		s.mu.Lock()
		if err != nil {
			if d.err == "" && s.o.Log != nil {
				s.o.Log.Warn("evcc tariff unreadable", "tariff", kind, "device", t.EVCC, "err", err)
			}
			d.err = err.Error()
		} else {
			d.rates, d.updated, d.err = rates, now, ""
		}
		s.mu.Unlock()
	}
}

// record stores the prices of the slot now is in, once.
func (s *Service) record(ctx context.Context, now time.Time) {
	slot := now.Truncate(SlotDuration)
	if slot.Equal(s.recorded) || s.o.DB == nil {
		return
	}
	var grid, feedin sql.NullFloat64
	if p, ok := s.Price(Grid, slot); ok {
		grid = sql.NullFloat64{Float64: p, Valid: true}
	}
	if p, ok := s.Price(FeedIn, slot); ok {
		feedin = sql.NullFloat64{Float64: p, Valid: true}
	}
	if !grid.Valid && !feedin.Valid {
		return // evcc not read yet; try again
	}
	if _, err := s.o.DB.W.ExecContext(ctx, `INSERT OR REPLACE INTO tariff_slots (ts, grid, feedin) VALUES (?, ?, ?)`,
		slot.Unix(), grid, feedin); err != nil {
		if ctx.Err() == nil && s.o.Log != nil {
			s.o.Log.Warn("tariff record failed", "err", err)
		}
		return
	}
	s.recorded = slot
}

// Status describes a tariff for the API.
type Status struct {
	Kind    string        `json:"kind"`
	Source  string        `json:"source"` // fixed, periods or evcc
	Device  string        `json:"device,omitempty"`
	Now     *float64      `json:"now,omitempty"`
	Period  string        `json:"period,omitempty"`
	Rates   planner.Rates `json:"rates"`
	Updated *time.Time    `json:"updated,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// Status returns the tariffs with their prices over [from, to).
func (s *Service) Status(from, to time.Time) []Status {
	now := s.o.Now()
	var out []Status
	for _, kind := range []string{Grid, FeedIn} {
		t := s.tariff(kind)
		if t == nil {
			continue
		}
		st := Status{Kind: kind, Rates: s.Rates(kind, from, to), Period: s.Period(kind, now)}
		switch {
		case t.Fixed != nil:
			st.Source = "fixed"
		case len(t.Periods) > 0:
			st.Source = "periods"
		default:
			st.Source, st.Device = "evcc", t.EVCC
			s.mu.Lock()
			if d := s.dyn[kind]; d != nil {
				if !d.updated.IsZero() {
					u := d.updated
					st.Updated = &u
				}
				st.Error = d.err
			}
			s.mu.Unlock()
		}
		if st.Rates == nil {
			st.Rates = planner.Rates{}
		}
		if p, ok := s.Price(kind, now); ok {
			st.Now = &p
		}
		out = append(out, st)
	}
	return out
}
