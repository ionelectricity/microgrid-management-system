package historian

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// MaxBuckets bounds the points per series a query returns.
const MaxBuckets = 5000

// niceSteps are the bucket widths queries snap to.
var niceSteps = []time.Duration{
	time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// Query asks for the trend of points over a time range.
type Query struct {
	Keys     []model.PointKey
	From, To time.Time
	// Step is the bucket width. 0 picks one that gives about 1000 points
	// per series; raw samples are returned when the range is short enough.
	Step time.Duration
}

// Point is one bucket of a series. For raw samples Min, Max and Avg are the
// sample value and N is 1.
type Point struct {
	TS  int64   `json:"ts"`
	Avg float64 `json:"avg"`
	Min float64 `json:"min"`
	Max float64 `json:"max"`
	N   int64   `json:"n"`
}

// Series is the trend of one point.
type Series struct {
	Key    model.PointKey `json:"key"`
	Step   int64          `json:"stepMs"`
	Points []Point        `json:"points"`
}

// ErrRange is returned for an empty or reversed time range.
var ErrRange = errors.New("the time range is empty: from must be before to")

// PlanStep returns the bucket width for a range: 0 means raw samples.
func PlanStep(span, requested time.Duration) time.Duration {
	if requested > 0 {
		for _, s := range niceSteps {
			if s >= requested {
				requested = s
				break
			}
		}
		for span/requested > MaxBuckets {
			requested *= 2
		}
		return requested
	}
	if span <= 20*time.Minute {
		return 0
	}
	for _, s := range niceSteps {
		if span/s <= 1000 {
			return s
		}
	}
	return niceSteps[len(niceSteps)-1]
}

// Query returns one series per known key, in the order of q.Keys.
func (h *Historian) Query(ctx context.Context, q Query) ([]Series, error) {
	if !q.From.Before(q.To) {
		return nil, ErrRange
	}
	step := PlanStep(q.To.Sub(q.From), q.Step)
	// Raw samples older than the raw retention are gone; use the minute
	// tier for such ranges.
	if step < time.Minute && q.From.Before(time.Now().Add(-h.opts.RawRetention)) {
		step = PlanStep(q.To.Sub(q.From), time.Minute)
	}
	ids, err := h.lookupIDs(ctx, q.Keys)
	if err != nil {
		return nil, err
	}
	mark, err := h.Watermark(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Series, 0, len(q.Keys))
	for _, k := range q.Keys {
		s := Series{Key: k, Step: step.Milliseconds(), Points: []Point{}}
		if id, ok := ids[k]; ok {
			if s.Points, err = h.series(ctx, id, q.From, q.To, step, mark); err != nil {
				return nil, err
			}
		}
		out = append(out, s)
	}
	return out, nil
}

func (h *Historian) series(ctx context.Context, id int64, from, to time.Time, step time.Duration, mark time.Time) ([]Point, error) {
	f, t := db.Millis(from), db.Millis(to)
	if step == 0 {
		rows, err := h.db.R.QueryContext(ctx,
			`SELECT ts, value FROM samples_raw WHERE point_id = ? AND ts >= ? AND ts < ? ORDER BY ts LIMIT ?`,
			id, f, t, MaxBuckets*10)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		pts := []Point{}
		for rows.Next() {
			var p Point
			if err := rows.Scan(&p.TS, &p.Avg); err != nil {
				return nil, err
			}
			p.Min, p.Max, p.N = p.Avg, p.Avg, 1
			pts = append(pts, p)
		}
		return pts, rows.Err()
	}
	ms := step.Milliseconds()
	var pts []Point
	if step < time.Minute {
		var err error
		if pts, err = h.buckets(ctx, rawBuckets, ms, id, f, t); err != nil {
			return nil, err
		}
		return pts, nil
	}
	// The minute tier up to the watermark, raw samples after it.
	m := db.Millis(mark)
	if m > f {
		var err error
		if pts, err = h.buckets(ctx, minuteBuckets, ms, id, f, min(m, t)); err != nil {
			return nil, err
		}
	}
	if m < t {
		tail, err := h.buckets(ctx, rawBuckets, ms, id, max(m, f), t)
		if err != nil {
			return nil, err
		}
		pts = mergeBuckets(pts, tail)
	}
	if pts == nil {
		pts = []Point{}
	}
	return pts, nil
}

const rawBuckets = `
	SELECT ts - ts % ?1 AS b, AVG(value), MIN(value), MAX(value), COUNT(*)
	FROM samples_raw WHERE point_id = ?2 AND ts >= ?3 AND ts < ?4
	GROUP BY b ORDER BY b`

const minuteBuckets = `
	SELECT ts - ts % ?1 AS b, SUM(vavg * n) / SUM(n), MIN(vmin), MAX(vmax), SUM(n)
	FROM samples_1m WHERE point_id = ?2 AND ts >= ?3 AND ts < ?4
	GROUP BY b ORDER BY b`

func (h *Historian) buckets(ctx context.Context, query string, step, id, from, to int64) ([]Point, error) {
	if from >= to {
		return nil, nil
	}
	rows, err := h.db.R.QueryContext(ctx, query, step, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pts []Point
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.TS, &p.Avg, &p.Min, &p.Max, &p.N); err != nil {
			return nil, err
		}
		pts = append(pts, p)
	}
	return pts, rows.Err()
}

// Summary is a point's statistics over a range, minute by minute: from the
// one-minute tier, and the raw samples after the last roll-up.
type Summary struct {
	Min, Max, Mean float64
	Samples        int64
	// Minutes is the number of minutes with samples; the others were not
	// recorded (dc-ems stopped, or the point had no usable value).
	Minutes int64
	// MinutesAbove counts the minutes whose maximum exceeded the limit
	// asked for.
	MinutesAbove int64
	// Share is, for a 0/1 point such as comm.online, the time it was 1,
	// in minutes: a whole minute at 1, none at 0, a mixed minute by its
	// mean.
	Share float64
}

const summaryMinutes = `
	SELECT MIN(vmin), MAX(vmax), TOTAL(vavg * n), TOTAL(n), COUNT(*),
	       TOTAL(CASE WHEN vmax > ?1 THEN 1 ELSE 0 END),
	       TOTAL(CASE WHEN vmin >= 1 THEN 1.0 WHEN vmax <= 0 THEN 0.0 ELSE vavg END)
	FROM samples_1m WHERE point_id = ?2 AND ts >= ?3 AND ts < ?4`

const summaryRaw = `
	SELECT MIN(mn), MAX(mx), TOTAL(sm), TOTAL(c), COUNT(*),
	       TOTAL(CASE WHEN mx > ?1 THEN 1 ELSE 0 END),
	       TOTAL(CASE WHEN mn >= 1 THEN 1.0 WHEN mx <= 0 THEN 0.0 ELSE sm / c END)
	FROM (SELECT ts - ts % 60000 AS m, MIN(value) AS mn, MAX(value) AS mx, TOTAL(value) AS sm, COUNT(*) AS c
	      FROM samples_raw WHERE point_id = ?2 AND ts >= ?3 AND ts < ?4 GROUP BY m)`

// Summarize returns a point's statistics over [from, to), and false when
// it has no samples there. above, if not nil, is the limit MinutesAbove
// counts.
func (h *Historian) Summarize(ctx context.Context, k model.PointKey, from, to time.Time, above *float64) (Summary, bool, error) {
	if !from.Before(to) {
		return Summary{}, false, ErrRange
	}
	ids, err := h.lookupIDs(ctx, []model.PointKey{k})
	if err != nil {
		return Summary{}, false, err
	}
	id, ok := ids[k]
	if !ok {
		return Summary{}, false, nil
	}
	mark, err := h.Watermark(ctx)
	if err != nil {
		return Summary{}, false, err
	}
	limit := math.MaxFloat64
	if above != nil {
		limit = *above
	}
	f, t, m := db.Millis(from), db.Millis(to), db.Millis(mark)
	var s Summary
	var sum, n float64
	s.Min, s.Max = math.Inf(1), math.Inf(-1)
	part := func(query string, a, b int64) error {
		if a >= b {
			return nil
		}
		var lo, hi sql.NullFloat64
		var ps, pn, minutes, over, share float64
		if err := h.db.R.QueryRowContext(ctx, query, limit, id, a, b).Scan(&lo, &hi, &ps, &pn, &minutes, &over, &share); err != nil {
			return err
		}
		if !lo.Valid {
			return nil
		}
		s.Min, s.Max = math.Min(s.Min, lo.Float64), math.Max(s.Max, hi.Float64)
		sum, n = sum+ps, n+pn
		s.Minutes += int64(minutes)
		s.MinutesAbove += int64(over)
		s.Share += share
		return nil
	}
	// The minute tier holds whole minutes up to the watermark; raw
	// samples after it are grouped by minute here. A range that starts
	// or ends inside a minute takes that minute from the raw tier.
	if err := part(summaryMinutes, f, min(m, t)); err != nil {
		return Summary{}, false, err
	}
	if err := part(summaryRaw, max(m, f), t); err != nil {
		return Summary{}, false, err
	}
	if n == 0 {
		return Summary{}, false, nil
	}
	s.Samples, s.Mean = int64(n), sum/n
	return s, true, nil
}

// mergeBuckets joins two sorted bucket lists, combining a bucket present in
// both (the watermark can fall inside a bucket).
func mergeBuckets(a, b []Point) []Point {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	last := &a[len(a)-1]
	if b[0].TS == last.TS {
		n := last.N + b[0].N
		last.Avg = (last.Avg*float64(last.N) + b[0].Avg*float64(b[0].N)) / float64(n)
		last.Min = math.Min(last.Min, b[0].Min)
		last.Max = math.Max(last.Max, b[0].Max)
		last.N = n
		b = b[1:]
	}
	return append(a, b...)
}

// WriteCSV writes the result of a query as CSV: one row per bucket and
// point, with an ISO 8601 UTC time.
func WriteCSV(w io.Writer, series []Series) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"time", "point", "avg", "min", "max", "samples"}); err != nil {
		return err
	}
	for _, s := range series {
		for _, p := range s.Points {
			rec := []string{
				time.UnixMilli(p.TS).UTC().Format("2006-01-02T15:04:05.000Z"),
				string(s.Key),
				num(p.Avg), num(p.Min), num(p.Max),
				strconv.FormatInt(p.N, 10),
			}
			if err := cw.Write(rec); err != nil {
				return err
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Stats summarises the database for /health.
type Stats struct {
	Points    int64     `json:"points"`
	Watermark time.Time `json:"rolledUpUntil"`
}

// Stats returns the number of stored points and the roll-up watermark.
func (h *Historian) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	if err := h.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM points`).Scan(&s.Points); err != nil {
		return s, fmt.Errorf("count points: %w", err)
	}
	var err error
	s.Watermark, err = h.Watermark(ctx)
	return s, err
}
