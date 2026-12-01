package config

import (
	"fmt"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Circuit is a branch of the electrical distribution with a rating: the
// grid connection, a feeder, a DC sector. The loads under it are capped so
// that it, and every circuit above it, stays within its limits, as evcc's
// circuits do: a load may only grow into a circuit's headroom, and a
// circuit over its limit, or whose meter has gone silent, cuts its loads
// back.
type Circuit struct {
	ID     string `yaml:"id"`
	Name   string `yaml:"name"`
	Parent string `yaml:"parent"`
	// MaxPower in kW and MaxCurrent in A per phase are the ratings; zero
	// does not limit. Operators may lower them at run time, never raise
	// them.
	MaxPower   float64 `yaml:"max_power"`
	MaxCurrent float64 `yaml:"max_current"`
	// Power (kW) and Currents (A, one point per phase; the largest
	// counts) measure the circuit. Without them it counts its loads and
	// the circuits under it.
	Power    string   `yaml:"power"`
	Currents []string `yaml:"currents"`
	// Timeout is how old a meter value may be. An older one counts as an
	// overload, so the loads are cut back. Default 1m, evcc's.
	Timeout Duration `yaml:"timeout"`
	// Loads are the controllable loads directly on this circuit.
	Loads []CircuitLoad `yaml:"loads"`
}

// CircuitLoad is a load the circuits control.
type CircuitLoad struct {
	// Device is an ocpp station (with Connector, default 1) or an evcc
	// device (with Loadpoint).
	Device    string `yaml:"device"`
	Connector int    `yaml:"connector"`
	Loadpoint int    `yaml:"loadpoint"`
	// MaxCurrent is the most the load asks for, in A. Default the
	// station's max_current; required for an evcc loadpoint, since evcc's
	// own maximum is the one being set.
	MaxCurrent float64 `yaml:"max_current"`
}

func validateCircuits(v *validator, c *Config) {
	byID := map[string]*Circuit{}
	for i := range c.Circuits {
		ci := &c.Circuits[i]
		p := fmt.Sprintf("circuits[%d]", i)
		if !model.ValidID(ci.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if byID[ci.ID] != nil {
			v.add(p+".id", "%q is used twice", ci.ID)
		}
		byID[ci.ID] = ci
		if ci.Name == "" {
			ci.Name = ci.ID
		}
		if ci.MaxPower < 0 || ci.MaxCurrent < 0 {
			v.add(p, "max_power and max_current cannot be negative")
		}
		if ci.MaxPower == 0 && ci.MaxCurrent == 0 {
			v.add(p, "needs max_power and/or max_current")
		}
		for _, k := range append([]string{ci.Power}, ci.Currents...) {
			if k == "" {
				continue
			}
			if _, err := model.ParseKey(k); err != nil {
				v.add(p, "%v", err)
			}
		}
		if ci.Timeout == 0 {
			ci.Timeout = Duration(time.Minute)
		}
		if ci.Timeout.D() < 5*time.Second {
			v.add(p+".timeout", "must be at least 5s")
		}
		for j := range ci.Loads {
			l := &ci.Loads[j]
			lp := fmt.Sprintf("%s.loads[%d]", p, j)
			d := c.Device(l.Device)
			switch {
			case d == nil:
				v.add(lp+".device", "%q is not a device", l.Device)
			case d.Driver == DriverOCPP:
				if l.Connector == 0 {
					l.Connector = 1
				}
				if d.OCPP != nil && (l.Connector < 1 || l.Connector > max(d.OCPP.Connectors, 1)) {
					v.add(lp+".connector", "the station has connectors 1-%d", max(d.OCPP.Connectors, 1))
				}
				if l.Loadpoint != 0 {
					v.add(lp+".loadpoint", "is for evcc devices")
				}
				if d.OCPP != nil && l.MaxCurrent == 0 {
					l.MaxCurrent = d.OCPP.MaxCurrent
				}
				if d.OCPP != nil && l.MaxCurrent > d.OCPP.MaxCurrent && d.OCPP.MaxCurrent > 0 {
					v.add(lp+".max_current", "is above the station's max_current, %g A", d.OCPP.MaxCurrent)
				}
			case d.Driver == DriverEVCC:
				if l.Loadpoint < 1 {
					v.add(lp+".loadpoint", "is required for an evcc device: the loadpoint number")
				}
				if l.MaxCurrent <= 0 {
					v.add(lp+".max_current", "is required for an evcc loadpoint")
				}
			default:
				v.add(lp+".device", "%q is neither an ocpp station nor an evcc device", l.Device)
			}
		}
	}
	for i := range c.Circuits {
		ci := &c.Circuits[i]
		if ci.Parent == "" {
			continue
		}
		if byID[ci.Parent] == nil {
			v.add(fmt.Sprintf("circuits[%d].parent", i), "%q is not a circuit", ci.Parent)
			continue
		}
		seen := map[string]bool{ci.ID: true}
		for p := byID[ci.Parent]; p != nil; p = byID[p.Parent] {
			if seen[p.ID] {
				v.add(fmt.Sprintf("circuits[%d].parent", i), "circuits %s and %s are each other's parents", ci.ID, p.ID)
				break
			}
			seen[p.ID] = true
		}
	}
	loads := map[string]bool{}
	for i := range c.Circuits {
		for j, l := range c.Circuits[i].Loads {
			k := fmt.Sprintf("%s/%d/%d", l.Device, l.Connector, l.Loadpoint)
			if loads[k] {
				v.add(fmt.Sprintf("circuits[%d].loads[%d]", i, j), "the load is on two circuits")
			}
			loads[k] = true
		}
	}
}
