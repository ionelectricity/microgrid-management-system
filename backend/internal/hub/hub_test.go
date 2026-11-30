package hub

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

func TestValuesInJSON(t *testing.T) {
	for in, want := range map[string]model.Value{
		"1.5": model.Number(1.5), "true": model.Bool(true), `"A3"`: model.String("A3"),
	} {
		var v model.Value
		if err := json.Unmarshal([]byte(in), &v); err != nil || !v.Equal(want) {
			t.Errorf("%s: %v %v", in, v, err)
		}
		out, _ := json.Marshal(want)
		if string(out) != in {
			t.Errorf("marshal %v: %s", want, out)
		}
	}
	if out, _ := json.Marshal(model.Number(math.NaN())); string(out) != "null" {
		t.Errorf("NaN must be null, got %s", out)
	}
	if _, err := model.ParseKey("Bad/x"); err == nil {
		t.Error("device ids are lower case")
	}
}

func TestVersionsDeltasAndStaleness(t *testing.T) {
	h := New()
	var got [][]model.Sample
	h.OnPublish(func(b []model.Sample) { got = append(got, b) })
	now := time.Unix(1000, 0)
	s := func(k string, v float64, at time.Time) model.Sample {
		return model.Sample{Key: model.PointKey(k), Value: model.Number(v), Time: at, Quality: model.QualityGood}
	}
	h.Publish([]model.Sample{s("a/x", 1, now), s("b/y", 2, now)})
	v1, all := h.Snapshot()
	if len(all) != 2 || v1 == 0 {
		t.Fatalf("snapshot %d %v", v1, all)
	}
	// An unchanged value does not bump the version, but listeners see it.
	h.Publish([]model.Sample{s("a/x", 1, now.Add(time.Second))})
	if h.Version() != v1 || len(got) != 2 {
		t.Fatalf("an unchanged value bumped the version (%d -> %d) or was not passed on", v1, h.Version())
	}
	h.Publish([]model.Sample{s("a/x", 3, now.Add(2*time.Second))})
	v2, ch := h.ChangesSince(v1)
	if v2 <= v1 || len(ch) != 1 || ch[0].Key != "a/x" {
		t.Fatalf("delta %v", ch)
	}
	// b/y was last refreshed at now; with a 3 s limit it turns stale at now+4 s.
	stale := h.SweepStale(now.Add(4*time.Second), func(string) time.Duration { return 3 * time.Second })
	if len(stale) != 1 || stale[0] != "b/y" {
		t.Fatalf("stale %v", stale)
	}
	if p, _ := h.Get("b/y"); p.Quality != model.QualityStale {
		t.Fatalf("quality %s", p.Quality)
	}
	if _, ok := h.Number("b/y"); ok {
		t.Fatal("a stale value must not be usable")
	}
}

func TestSubscribersCoalesce(t *testing.T) {
	h := New()
	c, cancel := h.Subscribe()
	defer cancel()
	for i := 0; i < 5; i++ {
		h.Publish([]model.Sample{{Key: "a/x", Value: model.Number(float64(i)), Time: time.Now(), Quality: model.QualityGood}})
	}
	<-c
	select {
	case <-c:
		t.Fatal("signals must coalesce into one")
	default:
	}
}
