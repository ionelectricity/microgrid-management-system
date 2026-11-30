package historian

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

func newHist(t *testing.T) *Historian {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d, slog.New(slog.NewTextHandler(io.Discard, nil)), metrics.New(), Options{})
}

// fill writes one sample per second of v(i) from start for n seconds.
func fill(h *Historian, k model.PointKey, start time.Time, n int, v func(i int) float64) {
	batch := make([]model.Sample, 0, n)
	for i := 0; i < n; i++ {
		batch = append(batch, model.Sample{Key: k, Value: model.Number(v(i)), Time: start.Add(time.Duration(i) * time.Second), Quality: model.QualityGood})
	}
	h.flush(batch)
}

func TestRawQueryAndQualityFilter(t *testing.T) {
	h := newHist(t)
	start := time.Now().Add(-10 * time.Minute).Truncate(time.Minute)
	h.Write([]model.Sample{
		{Key: "d/x", Value: model.Number(1), Time: start, Quality: model.QualityGood},
		{Key: "d/x", Value: model.Number(2), Time: start.Add(time.Second), Quality: model.QualityStale},
		{Key: "d/x", Value: model.Number(math.NaN()), Time: start.Add(2 * time.Second), Quality: model.QualityGood},
		{Key: "d/s", Value: model.String("A3"), Time: start, Quality: model.QualityGood},
		{Key: "d/x", Value: model.Bool(true), Time: start.Add(3 * time.Second), Quality: model.QualitySimulated},
	})
	h.flush(<-h.queue)
	s, err := h.Query(context.Background(), Query{Keys: []model.PointKey{"d/x", "d/s", "d/none"}, From: start, To: start.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 3 || len(s[0].Points) != 2 || s[0].Points[0].Avg != 1 || s[0].Points[1].Avg != 1 {
		t.Fatalf("only good/simulated numbers and booleans are stored: %+v", s)
	}
	if len(s[1].Points) != 0 || len(s[2].Points) != 0 {
		t.Fatal("text points and unknown points have empty series")
	}
}

func TestRollupAndBucketsAcrossTheWatermark(t *testing.T) {
	h := newHist(t)
	ctx := context.Background()
	// Buckets align to the epoch, so start on a 15-minute boundary.
	start := time.Now().Truncate(15 * time.Minute).Add(-45 * time.Minute)
	fill(h, "d/v", start, 30*60, func(i int) float64 { return float64(i % 60) }) // 0..59 each minute
	// Roll up the first 20 minutes only.
	if err := h.Rollup(ctx, start.Add(20*time.Minute+10*time.Second)); err != nil {
		t.Fatal(err)
	}
	mark, _ := h.Watermark(ctx)
	if !mark.Equal(start.Add(20 * time.Minute)) {
		t.Fatalf("watermark %s, want %s", mark, start.Add(20*time.Minute))
	}
	s, err := h.Query(ctx, Query{Keys: []model.PointKey{"d/v"}, From: start, To: start.Add(30 * time.Minute), Step: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	pts := s[0].Points
	if len(pts) != 6 {
		t.Fatalf("want 6 five-minute buckets, got %d", len(pts))
	}
	for i, p := range pts {
		if p.N != 300 || p.Min != 0 || p.Max != 59 || math.Abs(p.Avg-29.5) > 1e-9 {
			t.Fatalf("bucket %d (from the %s tier): %+v", i, map[bool]string{true: "minute", false: "raw"}[i < 4], p)
		}
	}
	// A bucket straddling the watermark combines both tiers.
	s, err = h.Query(ctx, Query{Keys: []model.PointKey{"d/v"}, From: start, To: start.Add(30 * time.Minute), Step: 15 * time.Minute})
	if err != nil || len(s[0].Points) != 2 || s[0].Points[1].N != 900 {
		t.Fatalf("straddling bucket: %+v %v", s, err)
	}
}

func TestPlanStep(t *testing.T) {
	if PlanStep(10*time.Minute, 0) != 0 {
		t.Error("short ranges return raw samples")
	}
	if got := PlanStep(24*time.Hour, 0); got != 2*time.Minute {
		t.Errorf("a day gives %s", got)
	}
	if got := PlanStep(time.Hour, 7*time.Second); got != 10*time.Second {
		t.Errorf("steps snap to nice values: %s", got)
	}
	if got := PlanStep(30*24*time.Hour, time.Second); 30*24*time.Hour/got > MaxBuckets {
		t.Errorf("too many buckets: %s", got)
	}
}

func TestCSVAndPrune(t *testing.T) {
	h := newHist(t)
	ctx := context.Background()
	old := time.Now().Add(-8 * 24 * time.Hour)
	fill(h, "d/v", old, 3, func(i int) float64 { return float64(i) })
	recent := time.Now().Add(-time.Minute).Truncate(time.Second)
	fill(h, "d/v", recent, 2, func(i int) float64 { return 1.5 })
	if err := h.Prune(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	s, err := h.Query(ctx, Query{Keys: []model.PointKey{"d/v"}, From: recent.Add(-time.Second), To: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteCSV(&buf, s); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 || lines[0] != "time,point,avg,min,max,samples" || !strings.Contains(lines[1], ",d/v,1.5,1.5,1.5,1") {
		t.Fatalf("csv:\n%s", buf.String())
	}
	var n int
	if err := h.db.R.QueryRow(`SELECT COUNT(*) FROM samples_raw`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("raw samples past retention must go: %d left", n)
	}
}

func TestSummarize(t *testing.T) {
	h := newHist(t)
	ctx := context.Background()
	start := time.Now().Truncate(time.Hour).Add(-2 * time.Hour)
	// An hour of a 0/1 point: up, down for 10 minutes from minute 20 (one
	// sample every 30 s while down, as the collector's back-off gives),
	// and up again.
	var batch []model.Sample
	for s := 0; s < 3600; s++ {
		at := start.Add(time.Duration(s) * time.Second)
		down := s >= 20*60 && s < 30*60
		if down && s%30 != 0 {
			continue
		}
		v := 1.0
		if down {
			v = 0
		}
		batch = append(batch, model.Sample{Key: "d/comm.online", Value: model.Number(v), Time: at, Quality: model.QualityGood})
	}
	h.flush(batch)
	// A temperature that passes 30 in 7 of its minutes.
	fill(h, "d/t", start, 3600, func(i int) float64 {
		if i/60 < 7 {
			return 31
		}
		return 25
	})
	// Roll up the first 40 minutes; the rest comes from the raw tier.
	if err := h.Rollup(ctx, start.Add(40*time.Minute+10*time.Second)); err != nil {
		t.Fatal(err)
	}
	s, ok, err := h.Summarize(ctx, "d/comm.online", start, start.Add(time.Hour), nil)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if s.Minutes != 60 || s.Share != 50 || s.Min != 0 || s.Max != 1 {
		t.Fatalf("availability %+v", s)
	}
	limit := 30.0
	s, ok, err = h.Summarize(ctx, "d/t", start, start.Add(time.Hour), &limit)
	if err != nil || !ok || s.MinutesAbove != 7 || s.Max != 31 || s.Min != 25 || s.Samples != 3600 {
		t.Fatalf("temperature %+v %v %v", s, ok, err)
	}
	if math.Abs(s.Mean-(7*31+53*25)/60.0) > 1e-9 {
		t.Fatalf("mean %v", s.Mean)
	}
	if _, ok, _ := h.Summarize(ctx, "d/none", start, start.Add(time.Hour), nil); ok {
		t.Fatal("an unknown point has no summary")
	}
}
