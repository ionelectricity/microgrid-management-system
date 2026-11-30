package energy

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Steps are the resolutions of a query, and the longest range each may
// span.
var Steps = map[string]time.Duration{
	"15m": 93 * 24 * time.Hour,
	"1h":  400 * 24 * time.Hour,
	"1d":  3700 * 24 * time.Hour,
	"1mo": 3700 * 24 * time.Hour,
}

// ErrQuery is wrapped by the errors of a bad query.
var ErrQuery = errors.New("energy query")

// Query asks for the energy of some meters over a range.
type Query struct {
	From, To time.Time
	// Step is 15m, 1h, 1d or 1mo. Hours, days and months are the site's.
	Step string
	// Meters are ids; none means all.
	Meters []string
	Loc    *time.Location
}

// Bucket is the energy of one meter over one step.
type Bucket struct {
	TS           int64   `json:"ts"` // start, Unix milliseconds
	Energy       float64 `json:"energy"`
	ReturnEnergy float64 `json:"returnEnergy"`
	// Cost is, for a grid meter, its import at the grid price less its
	// export at the feed-in price, over the slots that have a price.
	Cost     *float64 `json:"cost,omitempty"`
	Priced   int      `json:"priced,omitempty"`
	Slots    int      `json:"slots"`    // slots stored
	Expected int      `json:"expected"` // slots the bucket spans, up to now
	Partial  bool     `json:"partial,omitempty"`
	// Recovered: a slot holds energy from before it.
	Recovered bool `json:"recovered,omitempty"`
	// Live: it includes the slot in progress.
	Live bool `json:"live,omitempty"`
}

// Series is one meter's buckets, without the empty ones.
type Series struct {
	Meter        Meter    `json:"meter"`
	Buckets      []Bucket `json:"buckets"`
	Energy       float64  `json:"energy"`
	ReturnEnergy float64  `json:"returnEnergy"`
	Cost         *float64 `json:"cost,omitempty"`
}

// Total sums a group.
type Total struct {
	Energy       float64  `json:"energy"`
	ReturnEnergy float64  `json:"returnEnergy"`
	Cost         *float64 `json:"cost,omitempty"`
}

// Result answers a query.
type Result struct {
	From   time.Time        `json:"from"`
	To     time.Time        `json:"to"`
	Step   string           `json:"step"`
	Series []Series         `json:"series"`
	Groups map[string]Total `json:"groups"`
	// Currency is the tariff's, when costs are known.
	Currency string `json:"currency,omitempty"`
}

// Align returns the start of the step that t is in.
func Align(t time.Time, step string, loc *time.Location) time.Time {
	l := t.In(loc)
	switch step {
	case "1h":
		return t.Add(-time.Duration(l.Minute())*time.Minute - time.Duration(l.Second())*time.Second - time.Duration(l.Nanosecond()))
	case "1d":
		return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
	case "1mo":
		return time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
	}
	return t.Truncate(SlotDuration)
}

// Next returns the start of the step after the one starting at t.
func Next(t time.Time, step string, loc *time.Location) time.Time {
	l := t.In(loc)
	switch step {
	case "1h":
		return t.Add(time.Hour)
	case "1d":
		return time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, loc)
	case "1mo":
		return time.Date(l.Year(), l.Month()+1, 1, 0, 0, 0, 0, loc)
	}
	return t.Add(SlotDuration)
}

type bucketKey struct {
	meter string
	start int64 // Unix seconds
}

// Query returns the energy of the meters over the range, in steps of the
// site's time, with the slots in progress.
func (s *Service) Query(ctx context.Context, q Query) (*Result, error) {
	limit, ok := Steps[q.Step]
	if !ok {
		return nil, fmt.Errorf("%w: step must be 15m, 1h, 1d or 1mo", ErrQuery)
	}
	if q.Loc == nil {
		q.Loc = time.UTC
	}
	from := Align(q.From, q.Step, q.Loc)
	to := Align(q.To, q.Step, q.Loc)
	if to.Before(q.To) {
		to = Next(to, q.Step, q.Loc)
	}
	if !to.After(from) {
		return nil, fmt.Errorf("%w: from must be before to", ErrQuery)
	}
	if to.Sub(from) > limit {
		return nil, fmt.Errorf("%w: a step of %s may span at most %d days", ErrQuery, q.Step, int(limit.Hours()/24))
	}
	all := s.Meters()
	var meters []Meter
	if len(q.Meters) == 0 {
		meters = all
	} else {
		byID := map[string]Meter{}
		for _, m := range all {
			byID[m.ID] = m
		}
		for _, id := range q.Meters {
			m, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("%w: no meter %q", ErrQuery, id)
			}
			meters = append(meters, m)
		}
	}
	want := map[string]Meter{}
	for _, m := range meters {
		want[m.ID] = m
	}

	gran := int64(SlotDuration / time.Second)
	switch q.Step {
	case "1h":
		gran = 3600
	case "1d", "1mo":
		gran = 86400
	}
	buckets := map[bucketKey]*Bucket{}
	get := func(meter string, start time.Time) *Bucket {
		k := bucketKey{meter, start.Unix()}
		b := buckets[k]
		if b == nil {
			b = &Bucket{TS: start.UnixMilli()}
			buckets[k] = b
		}
		return b
	}
	startOf := func(b, off int64) time.Time {
		if gran < 86400 {
			return time.Unix(b*gran-off, 0)
		}
		day := time.Date(1970, 1, 1+int(b), 0, 0, 0, 0, q.Loc)
		if q.Step == "1mo" {
			return time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, q.Loc)
		}
		return day
	}
	// One query per stretch of constant UTC offset, so that local hours
	// and days are right across daylight saving changes.
	for a := from; a.Before(to); {
		_, end := a.In(q.Loc).ZoneBounds()
		if end.IsZero() || end.After(to) {
			end = to
		}
		_, off := a.In(q.Loc).Zone()
		if err := s.queryStretch(ctx, a, end, int64(off), gran, func(meter string, b int64, row Bucket, cost float64) {
			if _, ok := want[meter]; !ok {
				return
			}
			x := get(meter, startOf(b, int64(off)))
			x.Energy += row.Energy
			x.ReturnEnergy += row.ReturnEnergy
			x.Slots += row.Slots
			x.Priced += row.Priced
			x.Partial = x.Partial || row.Partial
			x.Recovered = x.Recovered || row.Recovered
			if row.Priced > 0 && want[meter].Group == "grid" {
				c := cost
				if x.Cost != nil {
					c += *x.Cost
				}
				x.Cost = &c
			}
		}); err != nil {
			return nil, err
		}
		a = end
	}

	// The slots in progress, and those closed but not stored yet. Read
	// after the database so that none is counted twice.
	live := s.unstored()
	for _, u := range live {
		m, ok := want[u.meter]
		if !ok || u.slot.Start.Before(from) || !u.slot.Start.Before(to) {
			continue
		}
		x := get(u.meter, Align(u.slot.Start, q.Step, q.Loc))
		x.Energy += u.slot.Energy
		x.ReturnEnergy += u.slot.ReturnEnergy
		x.Partial = x.Partial || u.slot.Partial
		x.Recovered = x.Recovered || u.slot.Recovered
		x.Live = true
		if m.Group == "grid" {
			if grid, feedin, ok := s.price(ctx, u.slot.Start); ok {
				c := u.slot.Energy*grid - u.slot.ReturnEnergy*feedin
				if x.Cost != nil {
					c += *x.Cost
				}
				x.Cost = &c
				x.Priced++
			}
		}
	}

	now := s.o.Now()
	res := &Result{From: from, To: to, Step: q.Step, Groups: map[string]Total{}}
	for _, m := range meters {
		sr := Series{Meter: m, Buckets: []Bucket{}}
		for t := from; t.Before(to); t = Next(t, q.Step, q.Loc) {
			b := buckets[bucketKey{m.ID, t.Unix()}]
			if b == nil {
				continue
			}
			nx := Next(t, q.Step, q.Loc)
			if nx.After(now) {
				nx = now
			}
			if nx.After(t) {
				b.Expected = int((nx.Sub(t) + SlotDuration - 1) / SlotDuration)
			}
			b.Energy, b.ReturnEnergy = round6(b.Energy), round6(b.ReturnEnergy)
			sr.Energy += b.Energy
			sr.ReturnEnergy += b.ReturnEnergy
			if b.Cost != nil {
				c := round6(*b.Cost)
				b.Cost = &c
				t := c
				if sr.Cost != nil {
					t += *sr.Cost
				}
				sr.Cost = &t
			}
			sr.Buckets = append(sr.Buckets, *b)
		}
		sr.Energy, sr.ReturnEnergy = round6(sr.Energy), round6(sr.ReturnEnergy)
		g := res.Groups[m.Group]
		g.Energy = round6(g.Energy + sr.Energy)
		g.ReturnEnergy = round6(g.ReturnEnergy + sr.ReturnEnergy)
		if sr.Cost != nil {
			c := round6(*sr.Cost)
			sr.Cost = &c
			if g.Cost != nil {
				c = round6(c + *g.Cost)
			}
			g.Cost = &c
		}
		res.Groups[m.Group] = g
		res.Series = append(res.Series, sr)
	}
	if res.Series == nil {
		res.Series = []Series{}
	}
	return res, nil
}

func (s *Service) queryStretch(ctx context.Context, from, to time.Time, off, gran int64,
	fn func(meter string, b int64, row Bucket, cost float64)) error {
	rows, err := s.o.DB.R.QueryContext(ctx, `
		SELECT e.meter, (e.ts + ?) / ? AS b, TOTAL(e.energy), TOTAL(e.return_energy), COUNT(*),
		       MAX(e.partial), MAX(e.recovered),
		       TOTAL(e.energy * t.grid) - TOTAL(e.return_energy * COALESCE(t.feedin, 0)), COUNT(t.grid)
		FROM energy_slots e LEFT JOIN tariff_slots t ON t.ts = e.ts
		WHERE e.ts >= ? AND e.ts < ?
		GROUP BY e.meter, b`, off, gran, from.Unix(), to.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var meter string
		var b int64
		var row Bucket
		var partial, recovered int
		var cost float64
		if err := rows.Scan(&meter, &b, &row.Energy, &row.ReturnEnergy, &row.Slots, &partial, &recovered, &cost, &row.Priced); err != nil {
			return err
		}
		row.Partial, row.Recovered = partial != 0, recovered != 0
		fn(meter, b, row, cost)
	}
	return rows.Err()
}

// unstored returns the slots in progress and those waiting to be stored.
func (s *Service) unstored() []stored {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]stored(nil), s.pending...)
	for id, m := range s.meters {
		if !m.st.Cur.Start.IsZero() {
			out = append(out, stored{meter: id, slot: m.st.Cur})
		}
	}
	return out
}

// price returns the stored tariff of a slot.
func (s *Service) price(ctx context.Context, slot time.Time) (grid, feedin float64, ok bool) {
	var g, f sql.NullFloat64
	err := s.o.DB.R.QueryRowContext(ctx, `SELECT grid, feedin FROM tariff_slots WHERE ts = ?`, slot.Unix()).Scan(&g, &f)
	if err != nil || !g.Valid {
		return 0, 0, false
	}
	return g.Float64, f.Float64, true
}

// WriteCSV writes a result as CSV, one row per meter and bucket, with
// times in loc.
func WriteCSV(w io.Writer, r *Result, loc *time.Location) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"start", "meter", "name", "group", "energy_kwh", "return_energy_kwh", "cost",
		"slots", "expected", "partial", "recovered", "live"}); err != nil {
		return err
	}
	num := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	for _, sr := range r.Series {
		for _, b := range sr.Buckets {
			cost := ""
			if b.Cost != nil {
				cost = num(*b.Cost)
			}
			if err := cw.Write([]string{time.UnixMilli(b.TS).In(loc).Format(time.RFC3339), sr.Meter.ID, safeCell(sr.Meter.Name),
				sr.Meter.Group, num(b.Energy), num(b.ReturnEnergy), cost, strconv.Itoa(b.Slots), strconv.Itoa(b.Expected),
				flag(b.Partial), flag(b.Recovered), flag(b.Live)}); err != nil {
				return err
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

// safeCell keeps a spreadsheet from reading a name as a formula.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
