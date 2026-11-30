// Package envmon is the environment monitoring module for data centres:
// zones (aisles, rooms, racks), the dew point of each zone with a
// temperature and a humidity sensor, and the power usage effectiveness.
package envmon

import (
	"math"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Device is the device id under which the module publishes derived points.
const Device = "env"

// KeyPUE is the derived PUE point.
var KeyPUE = model.Key(Device, "site.pue")

// DewPointKey is the derived dew point of a zone.
func DewPointKey(zone string) model.PointKey { return model.Key(Device, zone+".dew_point") }

// DewPoint returns the dew point in °C of air at t °C and rh % relative
// humidity, by the Magnus formula with the constants of Sonntag (1990),
// accurate to about 0.35 °C between -45 °C and 60 °C.
func DewPoint(t, rh float64) float64 {
	if rh <= 0 || rh > 100 || math.IsNaN(t) {
		return math.NaN()
	}
	const b, c = 17.62, 243.12
	g := math.Log(rh/100) + b*t/(c+t)
	return c * g / (b - g)
}

type zoneCalc struct {
	zone     config.Zone
	tKey     model.PointKey
	rhKey    model.PointKey
	dewPoint model.PointKey
}

// Module derives the zone points. It is safe for concurrent use.
type Module struct {
	cfg     *config.EnvMon
	hub     *hub.Hub
	byInput map[model.PointKey][]*zoneCalc
	pueIn   map[model.PointKey]bool
}

// New returns the module for a configuration.
func New(cfg *config.EnvMon, h *hub.Hub) *Module {
	m := &Module{cfg: cfg, hub: h, byInput: map[model.PointKey][]*zoneCalc{}, pueIn: map[model.PointKey]bool{}}
	for _, z := range cfg.Zones {
		if z.Temperature == "" || z.Humidity == "" {
			continue
		}
		zc := &zoneCalc{zone: z, tKey: model.PointKey(z.Temperature), rhKey: model.PointKey(z.Humidity), dewPoint: DewPointKey(z.ID)}
		m.byInput[zc.tKey] = append(m.byInput[zc.tKey], zc)
		m.byInput[zc.rhKey] = append(m.byInput[zc.rhKey], zc)
	}
	if cfg.PUE != nil {
		m.pueIn[model.PointKey(cfg.PUE.Facility)] = true
		m.pueIn[model.PointKey(cfg.PUE.IT)] = true
	}
	return m
}

// Meta describes the derived points.
func (m *Module) Meta() []model.PointMeta {
	var out []model.PointMeta
	for _, z := range m.cfg.Zones {
		if z.Temperature != "" && z.Humidity != "" {
			out = append(out, model.PointMeta{Key: DewPointKey(z.ID), Name: z.Name + " dew point", Unit: "°C", Kind: model.KindNumber, Historize: true})
		}
	}
	if m.cfg.PUE != nil {
		out = append(out, model.PointMeta{Key: KeyPUE, Name: "Power usage effectiveness", Kind: model.KindNumber, Historize: true})
	}
	return out
}

// OnSamples recomputes the derived points that depend on a batch. It is a
// hub listener.
func (m *Module) OnSamples(batch []model.Sample) {
	var out []model.Sample
	seen := map[*zoneCalc]bool{}
	pue := false
	for _, s := range batch {
		for _, zc := range m.byInput[s.Key] {
			if seen[zc] {
				continue
			}
			seen[zc] = true
			if d, ok := m.dewPoint(zc); ok {
				out = append(out, d)
			}
		}
		if m.pueIn[s.Key] {
			pue = true
		}
	}
	if pue {
		if p, ok := m.pue(); ok {
			out = append(out, p)
		}
	}
	m.hub.Publish(out)
}

func worst(a, b model.Quality) model.Quality {
	switch {
	case a == model.QualityBad || b == model.QualityBad:
		return model.QualityBad
	case a == model.QualityStale || b == model.QualityStale:
		return model.QualityStale
	case a == model.QualitySimulated || b == model.QualitySimulated:
		return model.QualitySimulated
	}
	return model.QualityGood
}

func later(a, b int64) time.Time { return time.UnixMilli(max(a, b)) }

func (m *Module) dewPoint(zc *zoneCalc) (model.Sample, bool) {
	t, ok1 := m.hub.Get(zc.tKey)
	rh, ok2 := m.hub.Get(zc.rhKey)
	if !ok1 || !ok2 || !t.Quality.Usable() || !rh.Quality.Usable() {
		return model.Sample{}, false
	}
	tv, ok1 := t.Value.Float()
	rv, ok2 := rh.Value.Float()
	d := DewPoint(tv, rv)
	if !ok1 || !ok2 || math.IsNaN(d) {
		return model.Sample{}, false
	}
	return model.Sample{Key: zc.dewPoint, Value: model.Number(math.Round(d*100) / 100), Time: later(t.TS, rh.TS), Quality: worst(t.Quality, rh.Quality)}, true
}

func (m *Module) pue() (model.Sample, bool) {
	f, ok1 := m.hub.Get(model.PointKey(m.cfg.PUE.Facility))
	it, ok2 := m.hub.Get(model.PointKey(m.cfg.PUE.IT))
	if !ok1 || !ok2 || !f.Quality.Usable() || !it.Quality.Usable() {
		return model.Sample{}, false
	}
	fv, _ := f.Value.Float()
	iv, _ := it.Value.Float()
	if iv <= 0 || fv < iv {
		return model.Sample{}, false
	}
	return model.Sample{Key: KeyPUE, Value: model.Number(math.Round(fv/iv*1000) / 1000), Time: later(f.TS, it.TS), Quality: worst(f.Quality, it.Quality)}, true
}

// ZoneView is a zone with its live points.
type ZoneView struct {
	ID     string                       `json:"id"`
	Name   string                       `json:"name"`
	Kind   string                       `json:"kind"`
	Points map[string]*model.PointState `json:"points"`
	Keys   map[string]model.PointKey    `json:"keys"`
	Extra  []model.PointState           `json:"extra"`
}

// View is the environment as the API returns it.
type View struct {
	Zones []ZoneView        `json:"zones"`
	PUE   *model.PointState `json:"pue,omitempty"`
}

// View returns the live state of every zone.
func (m *Module) View() View {
	v := View{Zones: []ZoneView{}}
	for _, z := range m.cfg.Zones {
		zv := ZoneView{ID: z.ID, Name: z.Name, Kind: z.Kind, Points: map[string]*model.PointState{}, Keys: map[string]model.PointKey{}, Extra: []model.PointState{}}
		add := func(name, key string) {
			if key == "" {
				return
			}
			zv.Keys[name] = model.PointKey(key)
			if s, ok := m.hub.Get(model.PointKey(key)); ok {
				zv.Points[name] = &s
			}
		}
		add("temperature", z.Temperature)
		add("humidity", z.Humidity)
		add("diff_pressure", z.DiffPressure)
		if z.Temperature != "" && z.Humidity != "" {
			add("dew_point", string(DewPointKey(z.ID)))
		}
		for _, k := range z.Points {
			if s, ok := m.hub.Get(model.PointKey(k)); ok {
				zv.Extra = append(zv.Extra, s)
			}
		}
		v.Zones = append(v.Zones, zv)
	}
	if m.cfg.PUE != nil {
		if s, ok := m.hub.Get(KeyPUE); ok {
			v.PUE = &s
		}
	}
	return v
}
