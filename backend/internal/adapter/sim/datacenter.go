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
	hotUntil                     time.Duration
}

type dataCenter struct {
	r            *rand.Rand
	zones        []*zone
	coolingUntil time.Duration
	now          time.Duration
	pue          walk
}

func newDataCenter(n int, r *rand.Rand) *dataCenter {
	d := &dataCenter{r: r, pue: walk{v: 1.45, lo: 1.3, hi: 1.6, sigma: 0.002}}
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
			[4]string{z("it_power"), name + " IT power", "kW", ""},
		)
	}
	return append(p,
		[4]string{"facility.it_power", "IT power", "kW", ""},
		[4]string{"facility.power", "Facility power", "kW", ""},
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
	return v
}

func (d *dataCenter) inject(name string, zoneIdx int, now time.Duration) error {
	if name != "cooling_failure" && (zoneIdx < 1 || zoneIdx > len(d.zones)) {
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
	}
	return nil
}
