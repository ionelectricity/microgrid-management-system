package modbusdev

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/modbussim"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// TestShippedMaps loads every register and OID map in deploy/maps.
func TestShippedMaps(t *testing.T) {
	files, _ := filepath.Glob("../../../deploy/maps/*.yaml")
	deye, _ := filepath.Glob("../../../deploy/maps/deye/*.yaml")
	files = append(files, deye...)
	if len(files) < 5 {
		t.Fatalf("only %d maps found", len(files))
	}
	for _, f := range files {
		m, err := config.LoadRegisterMap(f)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		params := map[string]float64{}
		for name := range m.Params {
			params[name] = map[string]float64{"minsoc": 25, "maxsoc": 95, "maxacpower": 12000}[name]
		}
		if err := m.Resolve(params); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	snmp, _ := filepath.Glob("../../../deploy/maps/snmp/*.yaml")
	for _, f := range snmp {
		if _, err := config.LoadOIDMap(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestDeyeRequiresTheSiteParameters(t *testing.T) {
	m, err := config.LoadRegisterMap("../../../deploy/maps/deye/deye-hybrid-3p-lv.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve(nil); err == nil {
		t.Fatal("the battery mode commands ran without minsoc, maxsoc and maxacpower")
	}
}

func TestDeyeHybrid3pLV(t *testing.T) {
	sim, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Stop()
	// A real inverter answers every register of a block; the simulator
	// only those set.
	sim.SetHolding(0, make([]uint16, 700)...)
	// Test values in the layout the map describes (not a recording):
	// importing 1.2 kW, discharging the battery at 800 W, 25.3 °C.
	sim.SetHolding(625, uint16(1200))
	sim.SetHolding(522, 0x5678, 0x0001) // low word first: 0x15678 = 87672 -> 8767.2 kWh
	sim.SetHolding(586, 1253)           // 125.3 - 100 = 25.3 °C
	sim.SetHolding(587, 5310)           // 53.10 V
	sim.SetHolding(588, 76)
	sim.SetHolding(590, 800)              // discharging
	sim.SetHolding(591, uint16(0xffff-1)) // -2 -> -0.02 A raw, charging positive -> 0.02
	sim.SetHolding(672, 1500, 1200, 0, 0)
	sim.SetHolding(214, 75)
	sim.SetHolding(229, 1)
	sim.SetHolding(143, 6000)
	m, err := config.LoadRegisterMap("../../../deploy/maps/deye/deye-hybrid-3p-lv.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve(map[string]float64{"minsoc": 25, "maxsoc": 95, "maxacpower": 12000}); err != nil {
		t.Fatal(err)
	}
	d, err := New(&config.Device{ID: "deye", Timeout: config.Duration(time.Second),
		Modbus: &config.Modbus{URL: sim.URL, UnitID: 1, RegisterMap: m}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	samples, err := d.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Sample{}
	for _, s := range samples {
		got[s.Key.Quantity()] = s
	}
	f := func(q string) float64 {
		v, _ := got[q].Value.Float()
		return v
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	if !near(f("grid.power"), 1.2) || !near(f("grid.import_energy"), 8767.2) || !near(f("battery.temperature"), 25.3) {
		t.Fatal(f("grid.power"), f("grid.import_energy"), f("battery.temperature"))
	}
	if !near(f("battery.power"), -0.8) || !near(f("battery.voltage"), 53.1) || !near(f("battery.current"), 0.02) || f("battery.soc") != 76 {
		t.Fatal(f("battery.power"), f("battery.voltage"), f("battery.current"))
	}
	if !near(f("pv.power"), 2.7) || f("bms.soc") != 75 || f("bms.manufacturer") != 1 {
		t.Fatal(f("pv.power"), f("bms.soc"))
	}
	// Hold mode writes evcc's sequence in order.
	if _, err := d.Execute(ctx, adapter.Command{Action: "battery.mode.hold"}); err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[uint16]uint16{127: 25, 166: 25, 171: 25, 146: 255, 109: 0} {
		if v, _ := sim.Holding(addr); v != want {
			t.Errorf("register %d = %d, want %d", addr, v, want)
		}
	}
	// The feed-in limit stays within the rated power.
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionWrite, Point: "grid.max_sell_power", Value: model.Number(15000)}); err == nil {
		t.Fatal("wrote above maxacpower")
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionWrite, Point: "grid.max_sell_power", Value: model.Number(5000)}); err != nil {
		t.Fatal(err)
	}
	if v, _ := sim.Holding(143); v != 5000 {
		t.Fatal(v)
	}
}

// TestDeyeHybrid3pHVForceH3 reads the HV map as the site's SUN-30K with a
// Force H3 would answer it: test values in the map's layout, not a
// recording.
func TestDeyeHybrid3pHVForceH3(t *testing.T) {
	sim, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Stop()
	sim.SetHolding(0, make([]uint16, 700)...)
	sim.SetHolding(587, 6144)      // 614.4 V: 6 modules of 102.4 V
	sim.SetHolding(590, 1500)      // HV: tens of watts, discharging -> -15 kW
	sim.SetHolding(672, 800, 700)  // HV: tens of watts -> 8 kW + 7 kW
	sim.SetHolding(522, 0x2710, 0) // firmware 1098: whole kWh -> 10000 kWh
	sim.SetHolding(215, 6150)      // BMS voltage, HV factor 0.1 -> 615.0 V
	sim.SetHolding(216, 245)       // BMS current, HV factor 0.1 -> 24.5 A
	sim.SetHolding(224, 98)        // state of health
	sim.SetHolding(229, 1)         // PYLON_HV
	// Fault F24 (DC insulation impedance) is bit 7 of register 556; F58
	// (BMS communication lost) is bit 9 of register 558.
	sim.SetHolding(556, 1<<7)
	sim.SetHolding(558, 1<<9)
	m, err := config.LoadRegisterMap("../../../deploy/maps/deye/deye-hybrid-3p-hv.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve(map[string]float64{"minsoc": 25, "maxsoc": 95, "maxacpower": 30000, "maxdischargecurrent": 50, "gridchargecurrent": 25}); err != nil {
		t.Fatal(err)
	}
	d, err := New(&config.Device{ID: "deye", Timeout: config.Duration(time.Second),
		Modbus: &config.Modbus{URL: sim.URL, UnitID: 1, RegisterMap: m}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	samples, err := d.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Sample{}
	for _, s := range samples {
		got[s.Key.Quantity()] = s
	}
	f := func(q string) float64 {
		v, _ := got[q].Value.Float()
		return v
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	for q, want := range map[string]float64{"battery.voltage": 614.4, "battery.power": -15, "pv.power": 15, "grid.import_energy": 10000,
		"bms.voltage": 615, "bms.current": 24.5, "bms.soh": 98, "bms.manufacturer": 1} {
		if !near(f(q), want) {
			t.Errorf("%s = %v, want %v", q, f(q), want)
		}
	}
	for q, want := range map[string]bool{"fault.dc_insulation": true, "fault.bms_comm_lost": true, "fault.dc_leakage": false, "fault.dc_insulation_permanent": false} {
		if got[q].Value.IsTrue() != want {
			t.Errorf("%s = %v, want %v", q, got[q].Value, want)
		}
	}
	// Charge mode writes the grid charge current of the site.
	if _, err := d.Execute(ctx, adapter.Command{Action: "battery.mode.charge"}); err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[uint16]uint16{128: 25, 127: 95, 130: 1, 146: 0, 109: 50} {
		if v, _ := sim.Holding(addr); v != want {
			t.Errorf("register %d = %d, want %d", addr, v, want)
		}
	}
}
