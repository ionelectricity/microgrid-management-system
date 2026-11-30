package envmon

import (
	"math"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

func TestDewPoint(t *testing.T) {
	// Reference values of the Magnus formula (Sonntag 1990 constants).
	for _, c := range []struct{ t, rh, want float64 }{{20, 50, 9.26}, {25, 60, 16.69}, {10, 100, 10}, {30, 20, 4.58}} {
		if got := DewPoint(c.t, c.rh); math.Abs(got-c.want) > 0.05 {
			t.Errorf("%v °C %v %%: %.2f, want %.2f", c.t, c.rh, got, c.want)
		}
	}
	if !math.IsNaN(DewPoint(20, 0)) || !math.IsNaN(DewPoint(20, 101)) {
		t.Error("impossible humidities give NaN")
	}
}

func TestDerivedPointsCarryTheWorstQuality(t *testing.T) {
	h := hub.New()
	m := New(&config.EnvMon{Zones: []config.Zone{{ID: "z", Name: "Z", Kind: "room", Temperature: "s/t", Humidity: "s/h"}},
		PUE: &config.PUE{Facility: "s/f", IT: "s/it"}}, h)
	h.OnPublish(m.OnSamples)
	now := time.Now()
	h.Publish([]model.Sample{
		{Key: "s/t", Value: model.Number(20), Time: now, Quality: model.QualitySimulated},
		{Key: "s/h", Value: model.Number(50), Time: now, Quality: model.QualityGood},
		{Key: "s/f", Value: model.Number(14.5), Time: now, Quality: model.QualityGood},
		{Key: "s/it", Value: model.Number(10), Time: now, Quality: model.QualityGood},
	})
	d, ok := h.Get(DewPointKey("z"))
	if !ok || d.Quality != model.QualitySimulated {
		t.Fatalf("dew point %+v", d)
	}
	if f, _ := d.Value.Float(); math.Abs(f-9.26) > 0.05 {
		t.Fatalf("dew point %v", f)
	}
	if p, _ := h.Get(KeyPUE); p.Value.Text() != "1.45" {
		t.Fatalf("PUE %v", p.Value)
	}
}
