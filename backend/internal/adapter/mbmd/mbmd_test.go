package mbmd

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/volkszaehler/mbmd/meters"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/modbussim"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

func TestQuantityNames(t *testing.T) {
	for m, want := range map[meters.Measurement]string{
		meters.Power: "power", meters.PowerL1: "power_l1", meters.VoltageL1: "voltage_l1",
		meters.VoltageL1_L2: "voltage_l1_l2", meters.Import: "import_energy", meters.ImportL2: "import_energy_l2",
		meters.ImportT1: "import_energy_t1", meters.Export: "export_energy", meters.Sum: "energy",
		meters.ReactiveImportL1: "reactive_import_energy_l1", meters.Cosphi: "power_factor", meters.CosphiL3: "power_factor_l3",
		meters.THDL1: "thd_l1", meters.DCPowerS1: "dc_power_s1", meters.ChargeState: "soc", meters.Frequency: "frequency",
		meters.ImportPower: "import_power", meters.ApparentPowerL2: "apparent_power_l2", meters.VoltageL_N_avg: "voltage_l_n_avg",
	} {
		if got, _, _ := quantity(m); got != want {
			t.Errorf("%s: %q, want %q", m, got, want)
		}
	}
	if _, scale, unit := quantity(meters.Power); scale != 0.001 || unit != "kW" {
		t.Fatal(scale, unit)
	}
}

func f32(v float32) []uint16 { return modbussim.Float32(v) }

// TestSDM630 reads an Eastron SDM630 laid out as mbmd's SDM definition
// says: float32 input registers. Test values, not a recording.
func TestSDM630(t *testing.T) {
	sim, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sim.Stop() }()
	sim.SetInput(0x0000, make([]uint16, 0x0180)...)
	sim.SetInput(0x0000, f32(230.1)...)
	sim.SetInput(0x0006, f32(5.5)...)
	sim.SetInput(0x000C, f32(1265)...)
	sim.SetInput(0x0034, f32(3600)...)
	sim.SetInput(0x0046, f32(50)...)
	sim.SetInput(0x0048, f32(1234.5)...)
	sim.SetInput(0x004A, f32(12.25)...)
	// A hole: this meter lacks the L2 apparent power, so the combined
	// read around it fails and the adapter falls back to single reads.
	sim.DeleteInput(0x0014, 2)

	d, err := New(&config.Device{ID: "grid-meter", Timeout: config.Duration(time.Second),
		Mbmd: &config.MbmdDevice{URL: sim.URL, UnitID: 1, Model: "SDM", Role: "grid"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for round := 0; round < 2; round++ {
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
		near := func(a, b float64) bool { return math.Abs(a-b) < 1e-3 }
		for q, want := range map[string]float64{"grid.voltage_l1": 230.1, "grid.current_l1": 5.5, "grid.power_l1": 1.265,
			"grid.power": 3.6, "grid.frequency": 50, "grid.import_energy": 1234.5, "grid.export_energy": 12.25} {
			if !near(f(q), want) || got[q].Quality != model.QualityGood {
				t.Errorf("round %d: %s = %v (%s), want %v", round, q, f(q), got[q].Quality, want)
			}
		}
		if got["grid.apparent_power_l2"].Quality != model.QualityBad {
			t.Errorf("round %d: the missing register is %s", round, got["grid.apparent_power_l2"].Quality)
		}
	}
}

func TestInvertAndMeasurementList(t *testing.T) {
	sim, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sim.Stop() }()
	sim.SetInput(0x0000, make([]uint16, 0x0180)...)
	sim.SetInput(0x0034, f32(2000)...)
	sim.SetInput(0x0048, f32(100)...)
	sim.SetInput(0x004A, f32(7)...)
	d, err := New(&config.Device{ID: "pv-meter", Timeout: config.Duration(time.Second),
		Mbmd: &config.MbmdDevice{URL: sim.URL, UnitID: 1, Model: "sdm", Role: "pv", Invert: true,
			Measurements: []string{"Power", "Import", "Export"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(d.Points()); n != 3 {
		t.Fatalf("%d points", n)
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
	got := map[string]float64{}
	for _, s := range samples {
		got[s.Key.Quantity()], _ = s.Value.Float()
	}
	if got["pv.power"] != -2 || got["pv.export_energy"] != 100 || got["pv.import_energy"] != 7 {
		t.Fatal(got)
	}
}

func TestUnknownModel(t *testing.T) {
	if _, err := New(&config.Device{ID: "m", Mbmd: &config.MbmdDevice{Model: "NOPE"}}, nil); err == nil {
		t.Fatal("accepted an unknown meter type")
	}
}
