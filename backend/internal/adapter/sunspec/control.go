package sunspec

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/simonvetter/modbus"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Commands.
const (
	// ActionWrite writes one of the points listed in sunspec.writable.
	ActionWrite = "point.write"
	// ActionPowerLimit sets the active power limit, in % of WMax; 100
	// removes it.
	ActionPowerLimit = "sunspec.power_limit"
	// The battery modes, as on the Deye register maps.
	ActionBatteryNormal = "battery.mode.normal"
	ActionBatteryHold   = "battery.mode.hold"
	ActionBatteryCharge = "battery.mode.charge"
)

// Actions implements adapter.Adapter: the commands follow the settings,
// and each checks at run time that the device has the models it needs.
func (d *Device) Actions() []adapter.Action {
	var out []adapter.Action
	if len(d.cfg.Writable) > 0 {
		out = append(out, adapter.Action{Name: ActionWrite, MinRole: "maintenance",
			Description: "Write a SunSpec setting: " + strings.Join(d.cfg.Writable, ", ") + "."})
	}
	if d.cfg.PowerLimit {
		out = append(out, adapter.Action{Name: ActionPowerLimit, MinRole: "maintenance",
			Description: "Limit the inverter's active power to a percentage of its rating (model 704 or 123); 100 removes the limit."})
	}
	if d.cfg.BatteryControl {
		out = append(out,
			adapter.Action{Name: ActionBatteryNormal, MinRole: "maintenance",
				Description: "Normal operation: charging and discharging at up to 100% (model 124)."},
			adapter.Action{Name: ActionBatteryHold, MinRole: "maintenance",
				Description: "Keep the battery from discharging (model 124)."},
			adapter.Action{Name: ActionBatteryCharge, MinRole: "maintenance",
				Description: fmt.Sprintf("Charge the battery from the grid at %.0f%% of WChaMax (model 124).", d.cfg.MaxChargeRate)})
	}
	return out
}

// write is one point to set, by name, in engineering units.
type write struct {
	model int
	point string
	value float64
}

// Execute implements adapter.Adapter. Every write is read back.
func (d *Device) Execute(_ context.Context, c adapter.Command) (adapter.Result, error) {
	if d.client == nil {
		return adapter.Result{}, fmt.Errorf("not connected")
	}
	switch c.Action {
	case ActionWrite:
		return d.writePoint(c)
	case ActionPowerLimit:
		if !d.cfg.PowerLimit {
			return adapter.Result{}, adapter.ErrUnsupported
		}
		return d.powerLimit(c.Value)
	case ActionBatteryNormal, ActionBatteryHold, ActionBatteryCharge:
		if !d.cfg.BatteryControl {
			return adapter.Result{}, adapter.ErrUnsupported
		}
		return d.batteryMode(c.Action)
	}
	return adapter.Result{}, adapter.ErrUnsupported
}

// powerLimit writes WMaxLimPct and then enables the limit, or disables it
// for 100 %, as evcc's sunspec-inverter-curtailable template does. Model
// 704 is preferred to 123, as there.
func (d *Device) powerLimit(v model.Value) (adapter.Result, error) {
	pct, ok := v.Float()
	if !ok || math.IsNaN(pct) || pct < 0 || pct > 100 {
		return adapter.Result{}, &adapter.InvalidError{Reason: "the power limit is a percentage of the inverter's rating, 0-100"}
	}
	revert := d.cfg.PowerLimitRevert.D()
	var seq []write
	switch {
	case d.has(704):
		seq = []write{{704, "WMaxLimPct", pct}}
		if revert > 0 && pct < 100 {
			seq = append(seq, write{704, "WMaxLimPctRvrtTms", revert.Seconds()})
		}
		seq = append(seq, write{704, "WMaxLimPctEna", enable(pct)})
	case d.has(123):
		seq = []write{{123, "WMaxLimPct", pct}}
		if revert > 0 && pct < 100 {
			seq = append(seq, write{123, "WMaxLimPct_RvrtTms", revert.Seconds()})
		}
		seq = append(seq, write{123, "WMaxLim_Ena", enable(pct)})
	default:
		return adapter.Result{}, &adapter.RejectedError{Reason: "the device has neither model 704 nor model 123 (models: " + d.Models() + ")"}
	}
	if err := d.writeSequence(seq); err != nil {
		return adapter.Result{}, err
	}
	if pct >= 100 {
		return adapter.Result{Message: "power limit removed"}, nil
	}
	return adapter.Result{Message: fmt.Sprintf("power limited to %g%% of WMax", pct)}, nil
}

func enable(pct float64) float64 {
	if pct >= 100 {
		return 0 // DISABLED
	}
	return 1 // ENABLED
}

// batteryMode writes model 124 the way evcc's fronius-gen24 template does
// for its battery modes 1 (normal), 2 (hold discharge) and 3 (charge).
// StorCtl_Mod is a bit field: bit 0 limits charging to InWRte, bit 1
// limits discharging to OutWRte; a negative OutWRte makes the battery
// charge.
func (d *Device) batteryMode(action string) (adapter.Result, error) {
	if !d.has(124) {
		return adapter.Result{}, &adapter.RejectedError{Reason: "the device has no storage model 124 (models: " + d.Models() + ")"}
	}
	var seq []write
	var msg string
	switch action {
	case ActionBatteryNormal:
		seq = []write{{124, "StorCtl_Mod", 0}, {124, "OutWRte", 100}, {124, "InWRte", 100}}
		msg = "battery in normal operation"
	case ActionBatteryHold:
		seq = []write{{124, "StorCtl_Mod", 2}, {124, "OutWRte", 0}}
		msg = "battery discharge held at 0%"
	case ActionBatteryCharge:
		seq = []write{{124, "ChaGriSet", 1}, {124, "StorCtl_Mod", 2}, {124, "OutWRte", -d.cfg.MaxChargeRate}}
		msg = fmt.Sprintf("battery charging from the grid at %g%% of WChaMax", d.cfg.MaxChargeRate)
	}
	if err := d.writeSequence(seq); err != nil {
		return adapter.Result{}, err
	}
	return adapter.Result{Message: msg}, nil
}

// writePoint writes one of the configured writable points.
func (d *Device) writePoint(c adapter.Command) (adapter.Result, error) {
	allowed := false
	for _, w := range d.cfg.Writable {
		if w == c.Point {
			allowed = true
		}
	}
	if !allowed {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("%q is not in sunspec.writable", c.Point)}
	}
	b, lp, err := d.find(c.Point)
	if err != nil {
		return adapter.Result{}, err
	}
	var v float64
	if s, isText := c.Value.Text(), c.Value.Kind() == model.KindString; isText {
		n, ok := symbol(lp.def, s)
		if !ok {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("%q is not a value of %s", s, c.Point)}
		}
		v = float64(n)
	} else if f, ok := c.Value.Float(); ok {
		v = f
	} else {
		return adapter.Result{}, &adapter.InvalidError{Reason: "the value must be a number or a symbol name"}
	}
	back, err := d.writeLayout(b, lp, v)
	if err != nil {
		return adapter.Result{}, err
	}
	return adapter.Result{Message: fmt.Sprintf("%s written: %g", c.Point, back),
		Expect: []adapter.Expectation{{Key: d.key(c.Point), AnyOf: []model.Value{model.Number(back)}}}}, nil
}

// symbol looks up an enumeration or bit field symbol.
func symbol(p *pointDef, name string) (int, bool) {
	for _, s := range p.Symbols {
		if strings.EqualFold(s.Name, name) {
			return s.Value, true
		}
	}
	return 0, false
}

// writeSequence writes in order; on a failure part-way, the error says
// what was already written.
func (d *Device) writeSequence(seq []write) error {
	var done []string
	for i, w := range seq {
		b, lp, err := d.findIn(w.model, w.point)
		if err == nil {
			_, err = d.writeLayout(b, lp, w.value)
		}
		if err != nil {
			if i == 0 {
				return err
			}
			return &adapter.RejectedError{Reason: fmt.Sprintf("write %d of %d (m%d.%s) failed: %v; already written: %s",
				i+1, len(seq), w.model, w.point, err, strings.Join(done, ", "))}
		}
		done = append(done, fmt.Sprintf("m%d.%s=%g", w.model, w.point, w.value))
	}
	return nil
}

// find resolves a point name such as m124.InWRte or m160.2.DCW.
func (d *Device) find(name string) (block, layoutPoint, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, b := range d.blocks {
		for _, lp := range b.points {
			if quantity(b.id, b.nth, lp) == name {
				return b, lp, nil
			}
		}
	}
	return block{}, layoutPoint{}, &adapter.RejectedError{Reason: fmt.Sprintf("the device has no point %s (models: %s)", name, d.found)}
}

// findIn resolves a point of the first block of a model.
func (d *Device) findIn(id int, point string) (block, layoutPoint, error) {
	return d.find(fmt.Sprintf("m%d.%s", id, point))
}

// writeLayout encodes a value for a point, writes it and reads it back.
// It returns the value read back, in engineering units.
func (d *Device) writeLayout(b block, lp layoutPoint, v float64) (float64, error) {
	if lp.def.Access != "RW" {
		return 0, &adapter.InvalidError{Reason: fmt.Sprintf("%s is read-only", lp.def.Name)}
	}
	exp := 0.0
	if name, fixed, has := lp.def.sf(); has {
		exp = float64(fixed)
		if name != "" {
			e, err := d.scaleFactor(b, lp, name)
			if err != nil {
				return 0, err
			}
			exp = e
		}
	}
	rawv := math.Round(v / math.Pow(10, exp))
	regs, err := encode(lp.def.Type, rawv)
	if err != nil {
		return 0, &adapter.InvalidError{Reason: fmt.Sprintf("%s: %v", lp.def.Name, err)}
	}
	if len(lp.def.Symbols) > 0 && lp.def.Type != "bitfield16" && lp.def.Type != "bitfield32" {
		if _, known := symbolOf(lp.def, int(rawv)); !known {
			return 0, &adapter.InvalidError{Reason: fmt.Sprintf("%g is not a value of %s", v, lp.def.Name)}
		}
	}
	addr := b.addr + uint16(lp.offset)
	if err := d.client.WriteRegisters(addr, regs); err != nil {
		if isException(err) {
			return 0, &adapter.RejectedError{Reason: fmt.Sprintf("%s: %v", lp.def.Name, err)}
		}
		return 0, err
	}
	back, err := d.client.ReadRegisters(addr, uint16(len(regs)), modbus.HOLDING_REGISTER)
	if err != nil {
		return 0, fmt.Errorf("%s written, but reading it back failed: %w", lp.def.Name, err)
	}
	got, _ := raw(lp.def.Type, back)
	if got != rawv {
		return 0, &adapter.RejectedError{Reason: fmt.Sprintf("%s reads back %g, not %g", lp.def.Name, got, rawv)}
	}
	return math.Round(got*math.Pow(10, exp)*1e9) / 1e9, nil
}

func symbolOf(p *pointDef, v int) (string, bool) {
	for _, s := range p.Symbols {
		if s.Value == v {
			return s.Name, true
		}
	}
	return "", false
}

// scaleFactor reads the current value of a point's scale factor, in the
// same repeating group or the model's fixed part.
func (d *Device) scaleFactor(b block, lp layoutPoint, name string) (float64, error) {
	var sf *layoutPoint
	for i := range b.points {
		p := &b.points[i]
		if p.def.Name != name {
			continue
		}
		if p.instance == lp.instance {
			sf = p
			break
		}
		if p.instance == 0 && sf == nil {
			sf = p
		}
	}
	if sf == nil {
		return 0, &adapter.RejectedError{Reason: fmt.Sprintf("the scale factor %s of %s is not in the model", name, lp.def.Name)}
	}
	regs, err := d.client.ReadRegisters(b.addr+uint16(sf.offset), 1, modbus.HOLDING_REGISTER)
	if err != nil {
		return 0, err
	}
	e, ok := raw("sunssf", regs)
	if !ok || e < -10 || e > 10 {
		return 0, &adapter.RejectedError{Reason: fmt.Sprintf("the scale factor %s of %s is not implemented", name, lp.def.Name)}
	}
	return e, nil
}

// encode turns a raw integer value into registers, refusing the values
// SunSpec reserves for "not implemented".
func encode(typ string, v float64) ([]uint16, error) {
	switch typ {
	case "int16":
		if v < -32767 || v > 32767 {
			return nil, fmt.Errorf("%g is out of range for int16", v)
		}
		return []uint16{uint16(int16(v))}, nil
	case "uint16", "enum16", "bitfield16":
		if v < 0 || v > 65534 {
			return nil, fmt.Errorf("%g is out of range for %s", v, typ)
		}
		return []uint16{uint16(v)}, nil
	case "int32":
		if v < -2147483647 || v > 2147483647 {
			return nil, fmt.Errorf("%g is out of range for int32", v)
		}
		u := uint32(int32(v))
		return []uint16{uint16(u >> 16), uint16(u)}, nil
	case "uint32", "enum32", "bitfield32":
		if v < 0 || v > 4294967294 {
			return nil, fmt.Errorf("%g is out of range for %s", v, typ)
		}
		u := uint32(v)
		return []uint16{uint16(u >> 16), uint16(u)}, nil
	case "float32":
		u := math.Float32bits(float32(v))
		return []uint16{uint16(u >> 16), uint16(u)}, nil
	}
	return nil, fmt.Errorf("points of type %s cannot be written", typ)
}
