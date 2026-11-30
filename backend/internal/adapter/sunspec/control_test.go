package sunspec

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/modbussim"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// offsetOf is the register of a point in a block image at addr.
func offsetOf(t *testing.T, id, length int, name string, addr uint16) uint16 {
	t.Helper()
	for _, lp := range layout(models[id], length) {
		if quantity(id, 1, lp) == "m"+strconv.Itoa(id)+"."+name {
			return addr + uint16(lp.offset)
		}
	}
	t.Fatalf("no point %s in model %d", name, id)
	return 0
}

type hybrid struct {
	sim              *modbussim.Server
	m123, m124, m704 uint16 // block addresses
	l123, l124, l704 int
	dev              *Device
}

func newHybrid(t *testing.T, with704 bool) *hybrid {
	t.Helper()
	sim, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sim.Stop() })
	h := &hybrid{sim: sim, l123: 26, l124: 26, l704: 67}
	sim.SetHolding(40000, 0x5375, 0x6e53)
	im := &image{sim: sim, addr: 40002}
	im.model(t, 1, 68, map[string][]uint16{"Mn": str("TestMaker", 16)})
	im.model(t, 103, 52, map[string][]uint16{"W": u(1000), "W_SF": u(0)})
	h.m123 = im.addr
	im.model(t, 123, h.l123, map[string][]uint16{
		"WMaxLimPct": u(1000), "WMaxLimPct_SF": u(0xffff), // -1: tenths of a percent
		"WMaxLim_Ena": u(0), "WMaxLimPct_RvrtTms": u(0), "Conn": u(1),
	})
	h.m124 = im.addr
	im.model(t, 124, h.l124, map[string][]uint16{
		"WChaMax": u(5000), "WChaMax_SF": u(0), "StorCtl_Mod": u(0), "ChaGriSet": u(0),
		"OutWRte": u(1000), "InWRte": u(1000), "InOutWRte_SF": u(0xffff), "MinRsvPct": u(100), "MinRsvPct_SF": u(0xffff),
		"ChaState": u(650), "ChaState_SF": u(0xffff),
	})
	if with704 {
		h.m704 = im.addr
		im.model(t, 704, h.l704, map[string][]uint16{
			"WMaxLimPctEna": u(0), "WMaxLimPct": u(100), "WMaxLimPct_SF": u(0), "WMaxLimPctRvrtTms": u(0, 0),
		})
	}
	sim.SetHolding(im.addr, 0xffff, 0)
	base := 40000
	d, err := New(&config.Device{ID: "hy", Driver: config.DriverSunSpec, Timeout: config.Duration(time.Second),
		SunSpec: &config.SunSpecDevice{URL: sim.URL, UnitID: 1, Base: &base, PowerLimit: true,
			PowerLimitRevert: config.Duration(15 * time.Minute), BatteryControl: true, MaxChargeRate: 50,
			Writable: []string{"m124.MinRsvPct", "m124.ChaGriSet", "m103.W"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	h.dev = d
	return h
}

func (h *hybrid) reg(t *testing.T, id int, name string) uint16 {
	t.Helper()
	var addr uint16
	var l int
	switch id {
	case 123:
		addr, l = h.m123, h.l123
	case 124:
		addr, l = h.m124, h.l124
	case 704:
		addr, l = h.m704, h.l704
	}
	v, _ := h.sim.Holding(offsetOf(t, id, l, name, addr))
	return v
}

func (h *hybrid) exec(t *testing.T, c adapter.Command) adapter.Result {
	t.Helper()
	res, err := h.dev.Execute(context.Background(), c)
	if err != nil {
		t.Fatalf("%s: %v", c.Action, err)
	}
	return res
}

func TestPowerLimitThroughModel123(t *testing.T) {
	h := newHybrid(t, false)
	h.exec(t, adapter.Command{Action: ActionPowerLimit, Value: model.Number(60)})
	// The scale factor is -1: 60 % is written as 600.
	if h.reg(t, 123, "WMaxLimPct") != 600 || h.reg(t, 123, "WMaxLim_Ena") != 1 || h.reg(t, 123, "WMaxLimPct_RvrtTms") != 900 {
		t.Fatal(h.reg(t, 123, "WMaxLimPct"), h.reg(t, 123, "WMaxLim_Ena"), h.reg(t, 123, "WMaxLimPct_RvrtTms"))
	}
	h.exec(t, adapter.Command{Action: ActionPowerLimit, Value: model.Number(100)})
	if h.reg(t, 123, "WMaxLimPct") != 1000 || h.reg(t, 123, "WMaxLim_Ena") != 0 {
		t.Fatal("the limit was not removed")
	}
	if _, err := h.dev.Execute(context.Background(), adapter.Command{Action: ActionPowerLimit, Value: model.Number(120)}); err == nil {
		t.Fatal("accepted 120 %")
	}
}

func TestPowerLimitPrefersModel704(t *testing.T) {
	h := newHybrid(t, true)
	h.exec(t, adapter.Command{Action: ActionPowerLimit, Value: model.Number(40)})
	if h.reg(t, 704, "WMaxLimPct") != 40 || h.reg(t, 704, "WMaxLimPctEna") != 1 {
		t.Fatal(h.reg(t, 704, "WMaxLimPct"), h.reg(t, 704, "WMaxLimPctEna"))
	}
	if h.reg(t, 123, "WMaxLim_Ena") != 0 {
		t.Fatal("model 123 was written too")
	}
	// The uint32 revert time: 900 s in the low word.
	if hi, lo := h.reg(t, 704, "WMaxLimPctRvrtTms"), func() uint16 {
		v, _ := h.sim.Holding(offsetOf(t, 704, h.l704, "WMaxLimPctRvrtTms", h.m704) + 1)
		return v
	}(); hi != 0 || lo != 900 {
		t.Fatal(hi, lo)
	}
}

func TestBatteryModesThroughModel124(t *testing.T) {
	h := newHybrid(t, false)
	h.exec(t, adapter.Command{Action: ActionBatteryCharge})
	// OutWRte -50 % with a scale factor of -1 is -500.
	if h.reg(t, 124, "ChaGriSet") != 1 || h.reg(t, 124, "StorCtl_Mod") != 2 || int16(h.reg(t, 124, "OutWRte")) != -500 {
		t.Fatal(h.reg(t, 124, "ChaGriSet"), h.reg(t, 124, "StorCtl_Mod"), int16(h.reg(t, 124, "OutWRte")))
	}
	h.exec(t, adapter.Command{Action: ActionBatteryHold})
	if h.reg(t, 124, "StorCtl_Mod") != 2 || h.reg(t, 124, "OutWRte") != 0 {
		t.Fatal("hold")
	}
	h.exec(t, adapter.Command{Action: ActionBatteryNormal})
	if h.reg(t, 124, "StorCtl_Mod") != 0 || h.reg(t, 124, "OutWRte") != 1000 || h.reg(t, 124, "InWRte") != 1000 {
		t.Fatal("normal")
	}
}

func TestPointWrite(t *testing.T) {
	h := newHybrid(t, false)
	res := h.exec(t, adapter.Command{Action: ActionWrite, Point: "m124.MinRsvPct", Value: model.Number(20)})
	if h.reg(t, 124, "MinRsvPct") != 200 || len(res.Expect) != 1 || !res.Expect[0].Met(model.Number(20)) {
		t.Fatal(h.reg(t, 124, "MinRsvPct"), res)
	}
	h.exec(t, adapter.Command{Action: ActionWrite, Point: "m124.ChaGriSet", Value: model.String("GRID")})
	if h.reg(t, 124, "ChaGriSet") != 1 {
		t.Fatal("symbol")
	}
	var inv *adapter.InvalidError
	if _, err := h.dev.Execute(context.Background(), adapter.Command{Action: ActionWrite, Point: "m124.ChaGriSet", Value: model.Number(7)}); !errors.As(err, &inv) {
		t.Fatalf("an unknown enum value: %v", err)
	}
	if _, err := h.dev.Execute(context.Background(), adapter.Command{Action: ActionWrite, Point: "m124.InWRte", Value: model.Number(1)}); !errors.As(err, &inv) {
		t.Fatalf("a point not in writable: %v", err)
	}
	if _, err := h.dev.Execute(context.Background(), adapter.Command{Action: ActionWrite, Point: "m103.W", Value: model.Number(1)}); !errors.As(err, &inv) {
		t.Fatalf("a read-only point: %v", err)
	}
}

func TestModel704LayoutNamesItsGroups(t *testing.T) {
	names := map[string]bool{}
	for _, lp := range layout(models[704], 67) {
		q := quantity(704, 1, lp)
		if names[q] {
			t.Fatalf("%s twice", q)
		}
		names[q] = true
	}
	for _, q := range []string{"m704.PFWInj.PF", "m704.PFWAbsRvrt.Ext", "m704.WMaxLimPct", "m704.AntiIslEna"} {
		if !names[q] {
			t.Fatalf("no %s in %v", q, names)
		}
	}
}
