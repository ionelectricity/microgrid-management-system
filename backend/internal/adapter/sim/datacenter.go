package sim

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

type zone struct {
	cold, coldRH, itKW, pressure walk
	leakUntil, doorUntil         time.Duration
	hotUntil, smokeUntil         time.Duration
}

// upsRating is the simulated UPS's rating, kW.
const upsRating = 20.0

type dataCenter struct {
	r            *rand.Rand
	zones        []*zone
	coolingUntil time.Duration
	utilityUntil time.Duration
	now          time.Duration
	pue          walk
	// The UPS: input and output voltage, battery charge and temperature.
	upsIn, upsOut, upsTemp walk
	upsCharge              float64
	// Dry-contact outputs, switched by io.set.
	outputs [2]bool
}

func newDataCenter(n int, r *rand.Rand) *dataCenter {
	d := &dataCenter{r: r, pue: walk{v: 1.45, lo: 1.3, hi: 1.6, sigma: 0.002},
		upsIn: walk{v: 230.5, lo: 227, hi: 234, sigma: 0.05}, upsOut: walk{v: 230, lo: 229.5, hi: 230.5, sigma: 0.02},
		upsTemp: walk{v: 24, lo: 22, hi: 27, sigma: 0.01}, upsCharge: 100}
	for i := 0; i < n; i++ {
		d.zones = append(d.zones, &zone{
			cold:     walk{v: 22.5 + 0.3*float64(i), lo: 20, hi: 25, sigma: 0.03},
			coldRH:   walk{v: 47, lo: 40, hi: 55, sigma: 0.08},
			itKW:     walk{v: 4.5, lo: 2, hi: 7, sigma: 0.03},
			pressure: walk{v: 12, lo: 8, hi: 16, sigma: 0.05},
		})
	}
	return d
}

func (d *dataCenter) points() [][4]string {
	var p [][4]string
	for i := range d.zones {
		n := i + 1
		z := func(q string) string { return fmt.Sprintf("zone%d.%s", n, q) }
		name := fmt.Sprintf("Zone %d", n)
		p = append(p,
			[4]string{z("cold.temperature"), name + " cold aisle temperature", "°C", ""},
			[4]string{z("cold.humidity"), name + " cold aisle humidity", "%", ""},
			[4]string{z("hot.temperature"), name + " hot aisle temperature", "°C", ""},
			[4]string{z("hot.humidity"), name + " hot aisle humidity", "%", ""},
			[4]string{z("diff_pressure"), name + " cold-hot differential pressure", "Pa", ""},
			[4]string{z("leak"), name + " leak detected", "", "bool"},
			[4]string{z("door"), name + " door open", "", "bool"},
			[4]string{z("smoke"), name + " smoke detected", "", "bool"},
			[4]string{z("it_power"), name + " IT power", "kW", ""},
		)
	}
	// The UPS points use the quantities of deploy/maps/snmp/ups-mib.yaml,
	// so the dashboard treats a simulated and a real UPS alike.
	return append(p,
		[4]string{"facility.it_power", "IT power", "kW", ""},
		[4]string{"facility.power", "Facility power", "kW", ""},
		[4]string{"ups.input.voltage", "UPS input voltage", "V", ""},
		[4]string{"ups.output.voltage", "UPS output voltage", "V", ""},
		[4]string{"ups.output.power", "UPS output power", "W", ""},
		[4]string{"ups.output.load", "UPS output load", "%", ""},
		[4]string{"ups.output.source", "UPS output source", "", "string"},
		[4]string{"ups.output.on_battery", "UPS on battery", "", "bool"},
		[4]string{"ups.battery.charge", "UPS battery charge", "%", ""},
		[4]string{"ups.battery.runtime", "UPS estimated runtime", "min", ""},
		[4]string{"ups.battery.status", "UPS battery status", "", "string"},
		[4]string{"ups.battery.low", "UPS battery low or depleted", "", "bool"},
		[4]string{"ups.battery.temperature", "UPS battery temperature", "°C", ""},
		[4]string{"io.di1", "Fire panel alarm (dry contact)", "", "bool"},
		[4]string{"io.di2", "Generator running (dry contact)", "", "bool"},
		[4]string{"io.di3", "Cabinet A door contact", "", "bool"},
		[4]string{"io.di4", "CRAC common fault (dry contact)", "", "bool"},
		[4]string{"io.do1", "Alarm beacon output", "", "bool-w"},
		[4]string{"io.do2", "Extract fan output", "", "bool-w"},
	)
}

func (d *dataCenter) step(now, dt time.Duration, wall time.Time) {
	d.now = now
	day := math.Sin(2 * math.Pi * (dayFraction(wall) - 0.375)) // warmest mid-afternoon
	for _, z := range d.zones {
		z.cold.step(d.r, dt)
		z.cold.v += 0.0002 * day * dt.Seconds()
		if now < d.coolingUntil {
			z.cold.v = math.Min(32, z.cold.v+0.02*dt.Seconds())
		}
		z.coldRH.step(d.r, dt)
		z.itKW.step(d.r, dt)
		z.pressure.step(d.r, dt)
	}
	d.pue.step(d.r, dt)
	d.upsIn.step(d.r, dt)
	d.upsOut.step(d.r, dt)
	d.upsTemp.step(d.r, dt)
	load := d.itKW() / upsRating
	if now < d.utilityUntil {
		// On battery: a full battery lasts about 30 min at 25 % load.
		d.upsCharge = math.Max(0, d.upsCharge-100*dt.Seconds()/(30*60*0.25/math.Max(load, 0.05)))
	} else {
		d.upsCharge = math.Min(100, d.upsCharge+0.05*dt.Seconds())
	}
}

func (d *dataCenter) itKW() float64 {
	total := 0.0
	for _, z := range d.zones {
		total += z.itKW.v
	}
	return total
}

// hotRH is the relative humidity of cold-aisle air heated to the hot-aisle
// temperature at the same moisture content (Magnus saturation pressure).
func hotRH(tCold, rhCold, tHot float64) float64 {
	es := func(t float64) float64 { return 6.112 * math.Exp(17.62*t/(243.12+t)) }
	return rhCold * es(tCold) / es(tHot)
}

func (d *dataCenter) values() map[string]model.Value {
	v := map[string]model.Value{}
	totalIT := 0.0
	for i, z := range d.zones {
		n := i + 1
		k := func(q string) string { return fmt.Sprintf("zone%d.%s", n, q) }
		cold := z.cold.v
		// The hot aisle sits above the cold one by about 2.2 °C per kW of
		// IT load in the zone.
		hot := cold + 2.2*z.itKW.v
		if d.now < z.hotUntil {
			hot += 8
		}
		v[k("cold.temperature")] = model.Number(round(cold, 2))
		v[k("cold.humidity")] = model.Number(round(z.coldRH.v, 1))
		v[k("hot.temperature")] = model.Number(round(hot, 2))
		v[k("hot.humidity")] = model.Number(round(hotRH(cold, z.coldRH.v, hot), 1))
		v[k("diff_pressure")] = model.Number(round(z.pressure.v, 1))
		v[k("leak")] = model.Bool(d.now < z.leakUntil)
		v[k("door")] = model.Bool(d.now < z.doorUntil)
		v[k("it_power")] = model.Number(round(z.itKW.v, 2))
		totalIT += z.itKW.v
	}
	v["facility.it_power"] = model.Number(round(totalIT, 2))
	v["facility.power"] = model.Number(round(totalIT*d.pue.v, 2))

	onBattery := d.now < d.utilityUntil
	load := totalIT / upsRating
	in, source := round(d.upsIn.v, 1), "normal"
	if onBattery {
		in, source = 0, "battery"
	}
	runtime := d.upsCharge / 100 * 30 * 0.25 / math.Max(load, 0.05)
	status := "normal"
	if d.upsCharge < 20 {
		status = "low"
	}
	v["ups.input.voltage"] = model.Number(in)
	v["ups.output.voltage"] = model.Number(round(d.upsOut.v, 1))
	v["ups.output.power"] = model.Number(math.Round(totalIT * 1000))
	v["ups.output.load"] = model.Number(math.Round(load * 100))
	v["ups.output.source"] = model.String(source)
	v["ups.output.on_battery"] = model.Bool(onBattery)
	v["ups.battery.charge"] = model.Number(math.Round(d.upsCharge))
	v["ups.battery.runtime"] = model.Number(math.Round(runtime))
	v["ups.battery.status"] = model.String(status)
	v["ups.battery.low"] = model.Bool(status != "normal")
	v["ups.battery.temperature"] = model.Number(round(d.upsTemp.v, 1))

	smoke, door1 := false, false
	for i, z := range d.zones {
		zs := d.now < z.smokeUntil
		smoke = smoke || zs
		v[fmt.Sprintf("zone%d.smoke", i+1)] = model.Bool(zs)
		if i == 0 {
			door1 = d.now < z.doorUntil
		}
	}
	v["io.di1"] = model.Bool(smoke)
	// The generator starts 10 s after the utility fails.
	v["io.di2"] = model.Bool(onBattery && d.utilityUntil-d.now < 3*time.Minute-10*time.Second)
	v["io.di3"] = model.Bool(door1)
	v["io.di4"] = model.Bool(d.now < d.coolingUntil)
	v["io.do1"] = model.Bool(d.outputs[0])
	v["io.do2"] = model.Bool(d.outputs[1])
	return v
}

func (d *dataCenter) inject(name string, zoneIdx int, now time.Duration) error {
	if name != "cooling_failure" && name != "utility_failure" && (zoneIdx < 1 || zoneIdx > len(d.zones)) {
		return fmt.Errorf("%s needs a zone, 1-%d (as the sector field)", name, len(d.zones))
	}
	switch name {
	case "hot_aisle_overheat":
		d.zones[zoneIdx-1].hotUntil = now + 2*time.Minute
	case "leak":
		d.zones[zoneIdx-1].leakUntil = now + time.Minute
	case "door_open":
		d.zones[zoneIdx-1].doorUntil = now + 30*time.Second
	case "cooling_failure":
		d.coolingUntil = now + 5*time.Minute
	case "utility_failure":
		d.utilityUntil = now + 3*time.Minute
	case "smoke":
		d.zones[zoneIdx-1].smokeUntil = now + time.Minute
	}
	return nil
}
