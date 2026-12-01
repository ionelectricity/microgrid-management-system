package sunspec

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/modbussim"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// image writes a model block at addr from point values by name; points not
// given read as not implemented.
type image struct {
	sim  *modbussim.Server
	addr uint16
}

func notImplemented(typ string, size int) []uint16 {
	w := make([]uint16, size)
	switch typ {
	case "int16", "sunssf":
		w[0] = 0x8000
	case "int32":
		w[0] = 0x8000
	case "uint16", "enum16", "bitfield16", "count", "uint32", "enum32", "bitfield32":
		for i := range w {
			w[i] = 0xffff
		}
	}
	return w
}

func (im *image) model(t *testing.T, id, length int, values map[string][]uint16) {
	t.Helper()
	def := models[id]
	regs := make([]uint16, length)
	for _, lp := range layout(def, length) {
		name := lp.def.Name
		if lp.instance > 0 {
			name = string(rune('0'+lp.instance)) + "." + name
		}
		w, ok := values[name]
		if !ok {
			w = notImplemented(lp.def.Type, lp.def.Size)
		}
		copy(regs[lp.offset:lp.offset+lp.def.Size], w)
	}
	regs[0], regs[1] = uint16(id), uint16(length-2)
	im.sim.SetHolding(im.addr, regs...)
	im.addr += uint16(length)
}

func str(s string, regs int) []uint16 {
	b := make([]byte, 2*regs)
	copy(b, s)
	w := make([]uint16, regs)
	for i := range w {
		w[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
	}
	return w
}

func u(v ...uint16) []uint16 { return v }

func TestLayoutFollowsTheModelDefinition(t *testing.T) {
	// Model 103: W is the fifteenth register, after ID, L, the four
	// currents, A_SF, the six voltages and V_SF.
	for _, lp := range layout(models[103], 52) {
		if lp.def.Name == "W" && lp.offset != 14 {
			t.Fatal(lp.offset)
		}
	}
	// Model 160 with two modules: 10 fixed registers, 20 per module.
	n := 0
	for _, lp := range layout(models[160], 50) {
		if lp.def.Name == "DCW" {
			n++
			if want := 10 + (lp.instance-1)*20 + 11; lp.offset != want {
				t.Fatalf("module %d DCW at %d, want %d", lp.instance, lp.offset, want)
			}
		}
	}
	if n != 2 {
		t.Fatal(n)
	}
}

func TestSunSpecInverter(t *testing.T) {
	sim, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Stop()
	sim.SetHolding(40000, 0x5375, 0x6e53)
	im := &image{sim: sim, addr: 40002}
	im.model(t, 1, 68, map[string][]uint16{"Mn": str("TestMaker", 16), "Md": str("Hybrid 10", 16), "SN": str("SN-0001", 16), "Vr": str("1.2.3", 8)})
	im.model(t, 103, 52, map[string][]uint16{
		"A": u(178), "AphA": u(60), "A_SF": u(0xffff), // -1: 17.8 A
		"PhVphA": u(2312), "PhVphB": u(2305), "PhVphC": u(2309), "V_SF": u(0xffff),
		"W": u(4123), "W_SF": u(0), "Hz": u(5001), "Hz_SF": u(0xfffe),
		"WH": u(0x0012, 0xd687), "WH_SF": u(0), // 1234567 Wh
		"TmpCab": u(452), "Tmp_SF": u(0xffff), "St": u(4),
	})
	im.model(t, 160, 50, map[string][]uint16{
		"DCA_SF": u(0xfffe), "DCV_SF": u(0xffff), "DCW_SF": u(0), "N": u(2),
		"1.DCW": u(2100), "1.DCV": u(3801), "1.DCA": u(552), "2.DCW": u(1900),
	})
	sim.SetHolding(im.addr, 0xffff, 0)

	base := 40000
	dev := &config.Device{ID: "inv-1", Driver: config.DriverSunSpec, Timeout: config.Duration(time.Second),
		SunSpec: &config.SunSpecDevice{URL: sim.URL, UnitID: 1, Base: &base,
			Aliases: map[string]config.Alias{"mppt.power": {Sum: []string{"m160.1.DCW", "m160.2.DCW"}, Scale: 0.001, Unit: "kW"}}}}
	d, err := New(dev, nil)
	if err != nil {
		t.Fatal(err)
	}
	var described []model.PointMeta
	d.OnDiscover(func(m []model.PointMeta) { described = m })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Models() != "1, 103, 160" || len(described) == 0 {
		t.Fatalf("%q %d", d.Models(), len(described))
	}
	samples, err := d.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Sample{}
	for _, s := range samples {
		got[s.Key.Quantity()] = s
	}
	f := func(q string) float64 {
		v, ok := got[q].Value.Float()
		if !ok {
			t.Fatalf("%s missing", q)
		}
		return v
	}
	close := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if got["m1.Mn"].Value.Text() != "TestMaker" || got["m1.SN"].Value.Text() != "SN-0001" {
		t.Fatalf("%+v", got["m1.Mn"])
	}
	if !close(f("m103.A"), 17.8) || !close(f("m103.PhVphA"), 231.2) || f("m103.W") != 4123 || !close(f("m103.Hz"), 50.01) {
		t.Fatal(f("m103.A"), f("m103.PhVphA"), f("m103.W"), f("m103.Hz"))
	}
	if f("m103.WH") != 1234567 || !close(f("m103.TmpCab"), 45.2) || f("m103.St") != 4 {
		t.Fatal(f("m103.WH"), f("m103.TmpCab"))
	}
	if _, ok := got["m103.DCW"]; ok {
		t.Fatal("a point marked not implemented was published")
	}
	if f("m160.1.DCW") != 2100 || !close(f("m160.1.DCV"), 380.1) || !close(f("m160.1.DCA"), 5.52) || f("m160.2.DCW") != 1900 {
		t.Fatal("mppt")
	}
	if !close(f("ac.power"), 4.123) || !close(f("pv.power"), 4.123) || !close(f("ac.energy"), 1234.567) || !close(f("mppt.power"), 4.0) {
		t.Fatal(f("ac.power"), f("mppt.power"))
	}
}

func TestNoMarker(t *testing.T) {
	sim, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Stop()
	sim.SetHolding(40000, 1, 2)
	d, _ := New(&config.Device{ID: "x", SunSpec: &config.SunSpecDevice{URL: sim.URL, UnitID: 1}, Timeout: config.Duration(time.Second)}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Connect(ctx); err == nil {
		t.Fatal("found a marker that is not there")
	}
}
