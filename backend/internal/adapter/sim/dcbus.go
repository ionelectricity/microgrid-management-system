package sim

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/dcgrid"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Simulator assumptions. The FSM limits U1, Umin, Umax, ΔU and T1-T3 are
// the iON Smart Relay defaults; Imax, IVmax and Tmax are the example values
// of the dc-microgrid-precharge README.
var simFSM = dcgrid.FSMConfig{
	U1: 260, Umin: 200, Umax: 400, DeltaU: 5,
	Imax: 100, IVmax: 10, Tmax: 85,
	T1: 5 * time.Second, T2: 3500 * time.Millisecond, T3: time.Second,
}

const (
	batteryKWh    = 30
	batteryVMin   = 557
	batteryVMax   = 691
	batteryRint   = 0.05  // Ω
	batteryMaxKW  = 30    // the inverter's rating; 50 A at about 620 V
	pvPeakKW      = 10    // kWp
	prechargeR    = 100   // Ω, pre-charge resistor per sector
	prechargeTau  = 0.5   // s, RC of the sector's DC link
	dischargeTau  = 0.3   // s, active discharge
	resistorHeatC = 200.0 // J/K
	resistorTau   = 60.0  // s, cooling
	ambient       = 25.0  // °C
)

type sector struct {
	fsm     *dcgrid.FSM
	ub      float64
	current float64
	temp    float64
	load    walk
	// incident flags
	stuckUntil time.Duration // pre-charge cannot finish
	spike      bool          // one overcurrent step
	heatUntil  time.Duration // resistor heats
}

type dcBus struct {
	r          *rand.Rand
	soc        float64
	uBus       float64
	battKW     float64
	gridKW     float64
	pvKW       float64
	cloud      walk
	insulation float64
	leakage    float64
	sectors    []*sector
	busCurrent float64
	// incidents
	sagUntil  time.Duration
	isoUntil  time.Duration
	asymmetry float64
}

func newDCBus(n int, r *rand.Rand) *dcBus {
	b := &dcBus{r: r, soc: 0.62, cloud: walk{v: 0.9, lo: 0.4, hi: 1, sigma: 0.02}, insulation: 2000, leakage: 2}
	for i := 0; i < n; i++ {
		b.sectors = append(b.sectors, &sector{fsm: dcgrid.NewFSM(simFSM), temp: ambient,
			load: walk{v: 2 + float64(i), lo: 0.5, hi: 6, sigma: 0.15}})
	}
	b.uBus = b.ocv()
	return b
}

func (b *dcBus) ocv() float64 { return batteryVMin + (batteryVMax-batteryVMin)*b.soc }

func (b *dcBus) points() [][4]string {
	p := [][4]string{
		{"bus.voltage", "DC bus voltage, L+ to L-", "V", ""},
		{"bus.plus_to_pe", "L+ to PE", "V", ""},
		{"bus.minus_to_pe", "L- to PE", "V", ""},
		{"bus.current", "Battery port current", "A", ""},
		{"bus.insulation", "Insulation resistance", "kΩ", ""},
		{"bus.leakage", "Residual current", "mA", ""},
		{"battery.soc", "Battery state of charge", "%", ""},
		{"battery.voltage", "Battery voltage", "V", ""},
		{"battery.current", "Battery current, positive charging", "A", ""},
		{"battery.power", "Battery power, positive charging", "kW", ""},
		{"pv.power", "PV power", "kW", ""},
		{"grid.power", "Grid power, positive importing", "kW", ""},
	}
	for i := range b.sectors {
		n := i + 1
		s := func(q string) string { return fmt.Sprintf("sector%d.%s", n, q) }
		name := fmt.Sprintf("Sector %d", n)
		p = append(p,
			[4]string{s("state"), name + " state (Table 9.1)", "", ""},
			[4]string{s("ua"), name + " UA, bus side, per pole", "V", ""},
			[4]string{s("ub"), name + " UB, sector side, per pole", "V", ""},
			[4]string{s("current"), name + " current", "A", ""},
			[4]string{s("power"), name + " power", "kW", ""},
			[4]string{s("temperature"), name + " pre-charge resistor temperature", "°C", ""},
			[4]string{s("sv"), name + " pre-charge contact closed", "", "bool"},
			[4]string{s("se"), name + " main contact closed", "", "bool"},
		)
	}
	return p
}

func (b *dcBus) step(now time.Duration, dt time.Duration, wall time.Time) {
	sec := dt.Seconds()
	// PV follows the sun between 07:00 and 19:00 local time, with clouds.
	day := dayFraction(wall)*24 - 7
	sun := 0.0
	if day > 0 && day < 12 {
		sun = math.Sin(math.Pi * day / 12)
	}
	b.pvKW = pvPeakKW * sun * b.cloud.step(b.r, dt)

	// Bus voltage per pole; a sag pulls both poles down.
	ua := b.uBus / 2
	if now < b.sagUntil {
		ua = 190
	}
	loads := 0.0
	for _, s := range b.sectors {
		f := s.fsm
		// The sector's current: through the resistor while pre-charging,
		// the load once the main contact is closed.
		switch {
		case f.SE:
			s.ub = ua
			p := s.load.step(b.r, dt)
			s.current = p * 1000 / (2 * ua)
			loads += p
		case f.SV:
			target := ua
			if now < s.stuckUntil {
				target = 0.8 * ua // a fault on the sector side
			}
			s.ub += (target - s.ub) * (1 - math.Exp(-sec/prechargeTau))
			s.current = (ua - s.ub) / prechargeR
		default:
			if f.Discharge {
				s.ub *= math.Exp(-sec / dischargeTau)
			}
			s.current = 0
		}
		if s.spike {
			s.current = simFSM.Imax + 10
			s.spike = false
		}
		heat := 0.0
		if f.SV {
			heat = s.current * s.current * prechargeR
		}
		if now < s.heatUntil {
			heat += 2000
		}
		s.temp += (heat/resistorHeatC - (s.temp-ambient)/resistorTau) * sec
		f.Tick(now, ua, s.ub, s.current, s.temp)
	}

	// The inverter lets the battery take the balance, and buys or sells
	// only near the ends of its charge.
	balance := b.pvKW - loads
	b.gridKW = 0
	switch {
	case b.soc < 0.2 && balance < 0:
		b.gridKW = -balance + 2
	case b.soc > 0.95 && balance > 0:
		b.gridKW = -balance
	}
	b.battKW = math.Max(-batteryMaxKW, math.Min(batteryMaxKW, balance+b.gridKW))
	b.soc = math.Max(0, math.Min(1, b.soc+b.battKW*sec/3600/batteryKWh))
	iBatt := b.battKW * 1000 / b.ocv()
	b.uBus = b.ocv() + iBatt*batteryRint
	b.busCurrent = iBatt

	// Insulation monitoring.
	if now < b.isoUntil {
		b.insulation += (60 - b.insulation) * (1 - math.Exp(-sec/2))
		b.leakage += (25 - b.leakage) * (1 - math.Exp(-sec/2))
		b.asymmetry = 40
	} else {
		b.insulation += (2000 - b.insulation) * (1 - math.Exp(-sec/10))
		b.leakage += (2 + 0.3*b.r.NormFloat64() - b.leakage) * (1 - math.Exp(-sec/2))
		b.asymmetry *= math.Exp(-sec / 5)
	}
}

func (b *dcBus) values() map[string]model.Value {
	ua := b.uBus / 2
	v := map[string]model.Value{
		"bus.voltage":     model.Number(round(b.uBus, 1)),
		"bus.plus_to_pe":  model.Number(round(ua-b.asymmetry, 1)),
		"bus.minus_to_pe": model.Number(round(-ua-b.asymmetry, 1)),
		"bus.current":     model.Number(round(b.busCurrent, 2)),
		"bus.insulation":  model.Number(round(b.insulation, 0)),
		"bus.leakage":     model.Number(round(math.Max(0, b.leakage), 1)),
		"battery.soc":     model.Number(round(b.soc*100, 1)),
		"battery.voltage": model.Number(round(b.uBus, 1)),
		"battery.current": model.Number(round(b.busCurrent, 2)),
		"battery.power":   model.Number(round(b.battKW, 2)),
		"pv.power":        model.Number(round(b.pvKW, 2)),
		"grid.power":      model.Number(round(b.gridKW, 2)),
	}
	for i, s := range b.sectors {
		n := i + 1
		k := func(q string) string { return fmt.Sprintf("sector%d.%s", n, q) }
		v[k("state")] = model.Number(float64(s.fsm.State()))
		v[k("ua")] = model.Number(round(ua, 1))
		v[k("ub")] = model.Number(round(s.ub, 1))
		v[k("current")] = model.Number(round(s.current, 2))
		v[k("power")] = model.Number(round(2*ua*s.current/1000, 2))
		v[k("temperature")] = model.Number(round(s.temp, 1))
		v[k("sv")] = model.Bool(s.fsm.SV)
		v[k("se")] = model.Bool(s.fsm.SE)
	}
	return v
}

func (b *dcBus) inject(name string, sectorIdx int, now time.Duration) error {
	needSector := name == "precharge_timeout" || name == "overcurrent" || name == "overtemperature"
	if needSector && (sectorIdx < 1 || sectorIdx > len(b.sectors)) {
		return fmt.Errorf("%s needs a sector, 1-%d", name, len(b.sectors))
	}
	switch name {
	case "precharge_timeout":
		b.sectors[sectorIdx-1].stuckUntil = now + 2*time.Minute
	case "overcurrent":
		b.sectors[sectorIdx-1].spike = true
	case "overtemperature":
		b.sectors[sectorIdx-1].heatUntil = now + 90*time.Second
	case "bus_undervoltage":
		b.sagUntil = now + 5*time.Second
	case "insulation_fault":
		b.isoUntil = now + 2*time.Minute
	}
	return nil
}
