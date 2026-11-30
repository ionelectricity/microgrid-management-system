package config

import (
	"fmt"
	"path"
	"strings"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// EnergyGroups are the groups of the energy accounting. Power is positive
// in the group's main direction: grid import, battery charging, PV
// production, consumption for the rest.
var EnergyGroups = map[string]string{
	"grid":     "Grid",
	"pv":       "PV",
	"battery":  "Battery",
	"home":     "Consumption",
	"ev":       "EV charging",
	"it":       "IT load",
	"facility": "Facility",
	"consumer": "Consumer",
}

// Energy configures the energy accounting: kWh per 15-minute slot for each
// meter, from the meter's energy counters where it has them and from its
// power otherwise, as evcc's metrics do.
type Energy struct {
	// Auto adds the meters found by point name on any device: grid.power
	// (with grid.import_energy and grid.export_energy), pv.power
	// (pv.energy), battery.power (battery.charge_energy,
	// battery.discharge_energy), home.power, facility.power,
	// facility.it_power, an evcc loadpoint's lp<n>.charge_power and an
	// OCPP connector's c<n>.power (c<n>.energy). The meter of
	// <device>/grid.power is <device>.grid, of lp1.charge_power
	// <device>.lp1. On by default.
	Auto *bool `yaml:"auto"`
	// Exclude lists auto meters to leave out, by id or a path.Match
	// pattern such as "evcc.*": two devices that read the same flow, such
	// as evcc reading the inverter, would count it twice.
	Exclude []string `yaml:"exclude"`
	// Meters are added to, or replace by id, the ones found.
	Meters []EnergyMeter `yaml:"meters"`
}

// AutoEnabled reports whether meters are found by name.
func (e *Energy) AutoEnabled() bool { return e.Auto == nil || *e.Auto }

// Excluded reports whether an auto meter is left out.
func (e *Energy) Excluded(id string) bool {
	for _, p := range e.Exclude {
		if ok, _ := path.Match(p, id); ok || p == id {
			return true
		}
	}
	return false
}

// EnergyMeter is one meter of the energy accounting.
type EnergyMeter struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	Group string `yaml:"group"`
	// Power is a point in kW (or W or MW, by its unit), positive in the
	// group's main direction.
	Power string `yaml:"power"`
	// Energy and ReturnEnergy are counters in kWh (or Wh or MWh): import
	// and export, charge and discharge. A direction with a counter is
	// accounted by its increase instead of integrating the power.
	Energy       string `yaml:"energy"`
	ReturnEnergy string `yaml:"return_energy"`
}

func (e *Energy) validate(v *validator) {
	for i, p := range e.Exclude {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			v.add(fmt.Sprintf("energy.exclude[%d]", i), "%q is not a meter id or pattern", p)
		}
	}
	ids := map[string]bool{}
	for i := range e.Meters {
		m := &e.Meters[i]
		p := fmt.Sprintf("energy.meters[%d]", i)
		if !ValidMeterID(m.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-', '_', with '.' between parts")
		} else if ids[m.ID] {
			v.add(p+".id", "%q is used twice", m.ID)
		}
		ids[m.ID] = true
		if _, ok := EnergyGroups[m.Group]; !ok {
			v.add(p+".group", "must be grid, pv, battery, home, ev, it, facility or consumer")
		}
		if m.Power == "" && m.Energy == "" && m.ReturnEnergy == "" {
			v.add(p, "needs power, energy or return_energy")
		}
		for _, f := range [...]struct{ at, key string }{{"power", m.Power}, {"energy", m.Energy}, {"return_energy", m.ReturnEnergy}} {
			if f.key == "" {
				continue
			}
			if _, err := model.ParseKey(f.key); err != nil {
				v.add(p+"."+f.at, "%v", err)
			}
		}
		if m.Name == "" {
			m.Name = m.ID
		}
	}
}

// ValidMeterID reports whether s is a valid energy meter id: ids joined by
// dots, at most 64 characters.
func ValidMeterID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !model.ValidID(part) {
			return false
		}
	}
	return true
}
