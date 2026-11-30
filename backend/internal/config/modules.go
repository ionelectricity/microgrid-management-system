package config

import (
	"fmt"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// DCGrid configures the DC microgrid module (VDE SPEC 90037).
type DCGrid struct {
	// Variant is the nominal-voltage column of VDE SPEC 90037 Table 7.1:
	// 540 (the default, for a bus that follows an LFP battery) or 650.
	Variant int `yaml:"variant"`
	// Bus binds the bus quantities to device points.
	Bus DCBus `yaml:"bus"`
	// Sectors lists the sector controllers.
	Sectors []DCSector `yaml:"sectors"`
	// Insulation limits, in kΩ, for the insulation resistance alarm.
	Insulation LowLimits `yaml:"insulation"`
	// Leakage limits, in mA, for the residual current alarm.
	Leakage HighLimits `yaml:"leakage"`
}

// DCBus binds the bus quantities. Device names a device that publishes the
// conventional points (bus.voltage, bus.insulation, battery.soc and so on);
// Points overrides single quantities with any point key.
type DCBus struct {
	Device string            `yaml:"device"`
	Points map[string]string `yaml:"points"`
}

// BusQuantities are the bus quantities, each with its conventional point
// name on the bus device.
var BusQuantities = map[string]string{
	"voltage":         "bus.voltage",     // V, L+ to L-
	"plus_to_pe":      "bus.plus_to_pe",  // V
	"minus_to_pe":     "bus.minus_to_pe", // V
	"current":         "bus.current",     // A
	"insulation":      "bus.insulation",  // kΩ
	"leakage":         "bus.leakage",     // mA
	"battery_soc":     "battery.soc",     // %
	"battery_voltage": "battery.voltage", // V
	"battery_current": "battery.current", // A, positive while charging
	"battery_power":   "battery.power",   // kW, positive while charging
	"pv_power":        "pv.power",        // kW
	"grid_power":      "grid.power",      // kW, positive while importing
}

// SectorQuantities are the sector quantities, each with its conventional
// point name; %d is the sector index on its device.
var SectorQuantities = map[string]string{
	"state":       "sector%d.state",       // VDE SPEC 90037 Table 9.1, 0-10
	"ua":          "sector%d.ua",          // V, bus side
	"ub":          "sector%d.ub",          // V, sector side
	"current":     "sector%d.current",     // A
	"power":       "sector%d.power",       // kW
	"temperature": "sector%d.temperature", // °C, pre-charge resistor
	"sv":          "sector%d.sv",          // pre-charge contact closed
	"se":          "sector%d.se",          // main contact closed
}

// DCSector is one sector controller (an iON Smart Relay, DC variant).
type DCSector struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Device and Index name the device that publishes the sector's
	// conventional points and carries out its commands.
	Device string            `yaml:"device"`
	Index  int               `yaml:"index"`
	Points map[string]string `yaml:"points"`
	Limits SectorLimits      `yaml:"limits"`
}

// SectorLimits are the controller's pre-charge settings (VDE SPEC 90037
// section 9 and Table 9.1). The backend uses them to explain the state and
// to refuse commands the controller would refuse; the controller applies
// them itself.
type SectorLimits struct {
	U1     float64  `yaml:"u1"`      // V: waiting starts at UA >= U1
	Umin   float64  `yaml:"umin"`    // V: undervoltage at UA <= Umin
	Umax   float64  `yaml:"umax"`    // V: overvoltage at UA >= Umax
	DeltaU float64  `yaml:"delta_u"` // V: pre-charge ends at |UA - UB| <= ΔU
	Tmax   *float64 `yaml:"tmax"`    // °C: pre-charge resistor limit, if known
	T1     Duration `yaml:"t1"`
	T2     Duration `yaml:"t2"`
	T3     Duration `yaml:"t3"`
}

// LowLimits raise when a value falls to a limit.
type LowLimits struct {
	Warning  float64 `yaml:"warning"`
	Critical float64 `yaml:"critical"`
}

// HighLimits raise when a value rises to a limit.
type HighLimits struct {
	Warning  float64 `yaml:"warning"`
	Critical float64 `yaml:"critical"`
}

func (g *DCGrid) applyDefaults() {
	if g.Variant == 0 {
		g.Variant = 540
	}
	for i := range g.Sectors {
		s := &g.Sectors[i]
		if s.Name == "" {
			s.Name = s.ID
		}
		l := &s.Limits
		// The iON Smart Relay's defaults, per pole.
		if l.U1 == 0 {
			l.U1 = 260
		}
		if l.Umin == 0 {
			l.Umin = 200
		}
		if l.Umax == 0 {
			l.Umax = 400
		}
		if l.DeltaU == 0 {
			l.DeltaU = 5
		}
		setDur(&l.T1, 5*time.Second)
		setDur(&l.T2, 3500*time.Millisecond)
		setDur(&l.T3, time.Second)
	}
}

func (g *DCGrid) validate(v *validator) {
	if g.Variant != 540 && g.Variant != 650 {
		v.add("dcgrid.variant", "must be 540 or 650 (VDE SPEC 90037 Table 7.1)")
	}
	if g.Bus.Device == "" && g.Bus.Points["voltage"] == "" {
		v.add("dcgrid.bus", "needs device, or points.voltage")
	}
	for q, k := range g.Bus.Points {
		if _, ok := BusQuantities[q]; !ok {
			v.add("dcgrid.bus.points", "%q is not a bus quantity", q)
		}
		if _, err := model.ParseKey(k); err != nil {
			v.add("dcgrid.bus.points."+q, "%v", err)
		}
	}
	if g.Insulation.Warning < g.Insulation.Critical {
		v.add("dcgrid.insulation", "warning must be at or above critical (kΩ)")
	}
	if g.Leakage.Warning > g.Leakage.Critical && g.Leakage.Critical > 0 {
		v.add("dcgrid.leakage", "warning must be at or below critical (mA)")
	}
	ids := map[string]bool{}
	for i := range g.Sectors {
		s := &g.Sectors[i]
		p := fmt.Sprintf("dcgrid.sectors[%d]", i)
		if !model.ValidID(s.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if ids[s.ID] {
			v.add(p+".id", "%q is used twice", s.ID)
		}
		ids[s.ID] = true
		if s.Device == "" {
			v.add(p+".device", "is required: the device that carries out the sector's commands")
		}
		if s.Index < 1 {
			v.add(p+".index", "must be 1 or more")
		}
		for q, k := range s.Points {
			if _, ok := SectorQuantities[q]; !ok {
				v.add(p+".points", "%q is not a sector quantity", q)
			}
			if _, err := model.ParseKey(k); err != nil {
				v.add(p+".points."+q, "%v", err)
			}
		}
		l := s.Limits
		if !(l.Umin < l.U1 && l.U1 < l.Umax) {
			v.add(p+".limits", "needs umin < u1 < umax")
		}
		if l.DeltaU <= 0 {
			v.add(p+".limits.delta_u", "must be above 0")
		}
		if l.T1.D() <= l.T2.D()+l.T3.D() {
			v.add(p+".limits", "t1 must be above t2 + t3 (VDE SPEC 90037 section 9)")
		}
	}
}

// BusKey returns the point key of a bus quantity, or "" if it is not bound.
func (g *DCGrid) BusKey(quantity string) model.PointKey {
	if k := g.Bus.Points[quantity]; k != "" {
		return model.PointKey(k)
	}
	if g.Bus.Device == "" {
		return ""
	}
	return model.Key(g.Bus.Device, BusQuantities[quantity])
}

// Key returns the point key of a sector quantity.
func (s *DCSector) Key(quantity string) model.PointKey {
	if k := s.Points[quantity]; k != "" {
		return model.PointKey(k)
	}
	return model.Key(s.Device, fmt.Sprintf(SectorQuantities[quantity], s.Index))
}

// EnvMon configures the environment monitoring module.
type EnvMon struct {
	Zones []Zone `yaml:"zones"`
	PUE   *PUE   `yaml:"pue"`
}

// Zone kinds.
var ZoneKinds = map[string]bool{"cold_aisle": true, "hot_aisle": true, "room": true, "rack": true, "outdoor": true, "plant": true}

// Zone is a monitored space.
type Zone struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	Kind string `yaml:"kind"`
	// Temperature (°C) and Humidity (% RH) give the dew point.
	Temperature  string `yaml:"temperature"`
	Humidity     string `yaml:"humidity"`
	DiffPressure string `yaml:"diff_pressure"`
	// Points lists further points shown with the zone, such as a leak or
	// door contact.
	Points []string `yaml:"points"`
}

// PUE computes the power usage effectiveness: facility power over IT power.
type PUE struct {
	Facility string `yaml:"facility"`
	IT       string `yaml:"it"`
}

func (e *EnvMon) validate(v *validator) {
	ids := map[string]bool{}
	for i := range e.Zones {
		z := &e.Zones[i]
		p := fmt.Sprintf("envmon.zones[%d]", i)
		if !model.ValidID(z.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if ids[z.ID] {
			v.add(p+".id", "%q is used twice", z.ID)
		}
		ids[z.ID] = true
		if z.Name == "" {
			z.Name = z.ID
		}
		if !ZoneKinds[z.Kind] {
			v.add(p+".kind", "must be cold_aisle, hot_aisle, room, rack, outdoor or plant")
		}
		for name, k := range map[string]string{"temperature": z.Temperature, "humidity": z.Humidity, "diff_pressure": z.DiffPressure} {
			if k == "" {
				continue
			}
			if _, err := model.ParseKey(k); err != nil {
				v.add(p+"."+name, "%v", err)
			}
		}
		for j, k := range z.Points {
			if _, err := model.ParseKey(k); err != nil {
				v.add(fmt.Sprintf("%s.points[%d]", p, j), "%v", err)
			}
		}
	}
	if e.PUE != nil {
		for name, k := range map[string]string{"facility": e.PUE.Facility, "it": e.PUE.IT} {
			if _, err := model.ParseKey(k); err != nil {
				v.add("envmon.pue."+name, "%v", err)
			}
		}
	}
}
