// Package mbmd is the adapter for energy meters described by mbmd
// (github.com/volkszaehler/mbmd, BSD-3-Clause): Eastron SDM, Janitza, ABB,
// DZG, Siemens PAC2200, Schneider iEM3000, Carlo Gavazzi, Finder, ORNO and
// others. mbmd's register definitions say which register holds which
// measurement and how to decode it; this adapter reads them with dc-ems's
// own Modbus client.
//
// Registers next to each other are read in one request. If a meter
// refuses a combined read (a Modbus exception), that group is read one
// measurement at a time from then on, so one register the meter lacks
// costs only its own value.
//
// Quantities follow the dc-ems conventions, prefixed by the meter's role:
// grid.power in kW (import positive), grid.import_energy and
// grid.export_energy in kWh, grid.voltage_l1, grid.current_l1 and so on.
package mbmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/simonvetter/modbus"
	"github.com/volkszaehler/mbmd/meters"
	"github.com/volkszaehler/mbmd/meters/rs485"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// maxBlock is the most registers read in one request.
const maxBlock = 100

// point is one measurement.
type point struct {
	op       rs485.Operation
	quantity string
	scale    float64 // W to kW and the like
	unit     string
	name     string
}

// group is a run of adjacent registers read together.
type group struct {
	fn     uint8
	start  uint16
	length uint16
	points []*point
	split  bool // read point by point after the meter refused the group
}

// Device is the adapter.
type Device struct {
	id      string
	cfg     *config.MbmdDevice
	timeout time.Duration
	log     *slog.Logger
	now     func() time.Time
	client  *modbus.ModbusClient
	points  []*point
	groups  []*group
	probe   rs485.Operation
	model   string
}

var _ adapter.Adapter = (*Device)(nil)

// New returns the adapter for a device.
func New(d *config.Device, log *slog.Logger) (*Device, error) {
	c := d.Mbmd
	if c == nil {
		return nil, errors.New("mbmd device without settings")
	}
	ops, err := config.MbmdOperations(c.Model)
	if err != nil {
		return nil, err
	}
	dev := &Device{id: d.ID, cfg: c, timeout: d.Timeout.D(), log: log, now: time.Now}
	for t, f := range rs485.Producers {
		if strings.EqualFold(t, c.Model) {
			p := f()
			dev.probe, dev.model = p.Probe(), p.Description()
		}
	}
	want := map[meters.Measurement]bool{}
	for _, name := range c.Measurements {
		m, err := meters.MeasurementString(name)
		if err != nil {
			return nil, err
		}
		want[m] = true
	}
	role := c.Role
	if role == "" {
		role = "meter"
	}
	for _, op := range ops {
		if len(want) > 0 && !want[op.IEC61850] {
			continue
		}
		named := op.IEC61850
		if c.Invert {
			named = swapDirection(named)
		}
		q, scale, unit := quantity(named)
		desc, _ := named.DescriptionAndUnit()
		dev.points = append(dev.points, &point{op: op, quantity: role + "." + q, scale: scale, unit: unit, name: desc})
	}
	if len(dev.points) == 0 {
		return nil, fmt.Errorf("no measurements to read from the %s meter", c.Model)
	}
	slices.SortFunc(dev.points, func(a, b *point) int {
		if a.op.FuncCode != b.op.FuncCode {
			return int(a.op.FuncCode) - int(b.op.FuncCode)
		}
		return int(a.op.OpCode) - int(b.op.OpCode)
	})
	dev.groups = plan(dev.points)
	return dev, nil
}

// plan groups adjacent reads of the same function.
func plan(points []*point) []*group {
	var out []*group
	var g *group
	for _, p := range points {
		end := uint32(p.op.OpCode) + uint32(p.op.ReadLen)
		if g != nil && g.fn == p.op.FuncCode && p.op.OpCode >= g.start && p.op.OpCode <= g.start+g.length &&
			end-uint32(g.start) <= maxBlock {
			if n := uint16(end - uint32(g.start)); n > g.length {
				g.length = n
			}
			g.points = append(g.points, p)
			continue
		}
		g = &group{fn: p.op.FuncCode, start: p.op.OpCode, length: p.op.ReadLen, points: []*point{p}}
		out = append(out, g)
	}
	return out
}

// quantity names a measurement in the dc-ems way and gives the factor to
// its unit: power in kW, reactive and apparent power in kvar and kVA.
func quantity(m meters.Measurement) (string, float64, string) {
	name := m.String()
	_, unit := m.DescriptionAndUnit()
	scale := 1.0
	switch unit {
	case "W":
		scale, unit = 0.001, "kW"
	case "var":
		scale, unit = 0.001, "kvar"
	case "VA":
		scale, unit = 0.001, "kVA"
	}
	special := map[string]string{
		"Import": "import_energy", "Export": "export_energy", "Sum": "energy",
		"ReactiveImport": "reactive_import_energy", "ReactiveExport": "reactive_export_energy", "ReactiveSum": "reactive_energy",
		"Cosphi": "power_factor", "ChargeState": "soc",
	}
	for prefix, to := range special {
		if rest, ok := strings.CutPrefix(name, prefix); ok && (rest == "" || isSuffix(rest)) {
			return to + snake(rest), scale, unit
		}
	}
	return strings.TrimPrefix(snake(name), "_"), scale, unit
}

// isSuffix reports whether s is a phase or tariff suffix such as L1 or T2.
func isSuffix(s string) bool {
	return len(s) == 2 && (s[0] == 'L' || s[0] == 'T') && s[1] >= '1' && s[1] <= '3'
}

// snake turns a measurement name, or the rest of one, into snake case with
// a leading underscore: VoltageL1_L2 is _voltage_l1_l2, DCPowerS1 is
// _dc_power_s1, THDL1 is _thd_l1, L1 is _l1.
func snake(s string) string {
	var words []string
	for _, seg := range strings.Split(s, "_") {
		words = append(words, camelWords(seg)...)
	}
	var b strings.Builder
	for _, w := range words {
		if w != "" {
			b.WriteString("_" + strings.ToLower(w))
		}
	}
	return b.String()
}

// camelWords splits PowerL1 into Power, L1; DCPowerS1 into DC, Power, S1;
// THDL1 into THD, L1: a letter followed by digits is one word, a run of
// capitals is one word up to the capital that starts the next word.
func camelWords(s string) []string {
	r := []rune(s)
	var out []string
	for i := 0; i < len(r); {
		j := i + 1
		switch {
		case unicode.IsDigit(r[i]):
			for j < len(r) && unicode.IsDigit(r[j]) {
				j++
			}
		case unicode.IsUpper(r[i]) && j < len(r) && unicode.IsDigit(r[j]):
			// L1, S2, T1
			for j < len(r) && unicode.IsDigit(r[j]) {
				j++
			}
		case unicode.IsUpper(r[i]) && j < len(r) && unicode.IsUpper(r[j]):
			// A run of capitals: DC in DCPower, THD in THDL1.
			for j < len(r) && unicode.IsUpper(r[j]) {
				j++
			}
			switch {
			case j < len(r) && unicode.IsLower(r[j]):
				j-- // the last capital starts the next word
			case j < len(r) && unicode.IsDigit(r[j]):
				j-- // the last capital and the digits are a word
			}
		default:
			for j < len(r) && unicode.IsLower(r[j]) {
				j++
			}
		}
		out = append(out, string(r[i:j]))
		i = j
	}
	return out
}

func (d *Device) key(q string) model.PointKey { return model.Key(d.id, q) }

// Points implements adapter.Adapter.
func (d *Device) Points() []model.PointMeta {
	out := make([]model.PointMeta, 0, len(d.points))
	for _, p := range d.points {
		out = append(out, model.PointMeta{Key: d.key(p.quantity), Name: p.name, Unit: p.unit, Kind: model.KindNumber, Historize: true})
	}
	return out
}

// Actions implements adapter.Adapter: meters are read-only.
func (d *Device) Actions() []adapter.Action { return nil }

type logWriter struct{ l *slog.Logger }

func (w logWriter) Write(p []byte) (int, error) {
	w.l.Debug(strings.TrimSpace(string(p)))
	return len(p), nil
}

// Connect implements adapter.Adapter: it opens the connection and makes
// the meter's probe read (usually the L1 voltage).
func (d *Device) Connect(context.Context) error {
	if d.client != nil {
		_ = d.client.Close()
	}
	parity := modbus.PARITY_NONE
	switch d.cfg.Parity {
	case "even":
		parity = modbus.PARITY_EVEN
	case "odd":
		parity = modbus.PARITY_ODD
	}
	lg := log.New(io.Discard, "", 0)
	if d.log != nil {
		lg = log.New(logWriter{d.log.With("device", d.id)}, "", 0)
	}
	c, err := modbus.NewClient(&modbus.ClientConfiguration{URL: d.cfg.URL, Speed: d.cfg.Speed, DataBits: d.cfg.DataBits,
		Parity: parity, StopBits: d.cfg.StopBits, Timeout: d.timeout, Logger: lg})
	if err != nil {
		return err
	}
	if err := c.Open(); err != nil {
		return err
	}
	_ = c.SetUnitId(d.cfg.UnitID)
	d.client = c
	if d.probe.ReadLen > 0 {
		if _, err := d.read(d.probe.FuncCode, d.probe.OpCode, d.probe.ReadLen); err != nil {
			return fmt.Errorf("the %s meter does not answer its probe read: %w", d.model, err)
		}
	}
	return nil
}

// read returns registers as mbmd's transforms expect them: big-endian
// bytes in register order.
func (d *Device) read(fn uint8, addr, n uint16) ([]byte, error) {
	typ := modbus.HOLDING_REGISTER
	if fn == rs485.ReadInputReg {
		typ = modbus.INPUT_REGISTER
	}
	regs, err := d.client.ReadRegisters(addr, n, typ)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 2*len(regs))
	for i, r := range regs {
		b[2*i], b[2*i+1] = byte(r>>8), byte(r)
	}
	return b, nil
}

func isException(err error) bool {
	for _, e := range []error{modbus.ErrIllegalFunction, modbus.ErrIllegalDataAddress, modbus.ErrIllegalDataValue,
		modbus.ErrServerDeviceFailure, modbus.ErrServerDeviceBusy, modbus.ErrGWPathUnavailable, modbus.ErrGWTargetFailedToRespond} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// Poll implements adapter.Adapter.
func (d *Device) Poll(ctx context.Context) ([]model.Sample, error) {
	if d.client == nil {
		return nil, errors.New("not connected")
	}
	at := d.now()
	out := make([]model.Sample, 0, len(d.points))
	bad := 0
	for _, g := range d.groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !g.split {
			b, err := d.read(g.fn, g.start, g.length)
			switch {
			case err == nil:
				for _, p := range g.points {
					off := 2 * int(p.op.OpCode-g.start)
					out = append(out, d.sample(p, b[off:off+2*int(p.op.ReadLen)], at))
				}
				continue
			case !isException(err):
				return nil, err
			case len(g.points) > 1:
				g.split = true
				if d.log != nil {
					d.log.Info("meter refused a combined read; reading its registers one by one", "device", d.id,
						"start", g.start, "registers", g.length, "err", err)
				}
			}
		}
		for _, p := range g.points {
			b, err := d.read(p.op.FuncCode, p.op.OpCode, p.op.ReadLen)
			if err != nil {
				if !isException(err) {
					return nil, err
				}
				bad++
				out = append(out, model.Sample{Key: d.key(p.quantity), Value: model.Number(math.NaN()), Time: at, Quality: model.QualityBad})
				continue
			}
			out = append(out, d.sample(p, b, at))
		}
	}
	if bad == len(d.points) {
		return out, fmt.Errorf("the meter refused every register of the %s definition; check the model", d.model)
	}
	return out, nil
}

func (d *Device) sample(p *point, b []byte, at time.Time) model.Sample {
	v := p.op.Transform(b)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return model.Sample{Key: d.key(p.quantity), Value: model.Number(math.NaN()), Time: at, Quality: model.QualityBad}
	}
	v *= p.scale
	if d.cfg.Invert {
		v = invert(p.op.IEC61850, v)
	}
	return model.Sample{Key: d.key(p.quantity), Value: model.Number(math.Round(v*1e6) / 1e6), Time: at, Quality: model.QualityGood}
}

// swapDirection names an import measurement as the export one and the
// other way round, for a meter installed the other way round.
func swapDirection(m meters.Measurement) meters.Measurement {
	name := m.String()
	for _, pair := range [][2]string{{"ReactiveImport", "ReactiveExport"}, {"Import", "Export"}} {
		for _, from := range []int{0, 1} {
			if rest, ok := strings.CutPrefix(name, pair[from]); ok {
				if s, err := meters.MeasurementString(pair[1-from] + rest); err == nil {
					return s
				}
				return m
			}
		}
	}
	return m
}

// invert flips signed power values for a meter installed the other way
// round. Import and export swap places in the quantity names instead (see
// New).
func invert(m meters.Measurement, v float64) float64 {
	name := m.String()
	if strings.Contains(name, "Power") && !strings.HasPrefix(name, "Import") && !strings.HasPrefix(name, "Export") &&
		!strings.HasPrefix(name, "Apparent") {
		return -v
	}
	return v
}

// Execute implements adapter.Adapter.
func (d *Device) Execute(context.Context, adapter.Command) (adapter.Result, error) {
	return adapter.Result{}, adapter.ErrUnsupported
}

// Close implements adapter.Adapter.
func (d *Device) Close() error {
	if d.client == nil {
		return nil
	}
	err := d.client.Close()
	d.client = nil
	return err
}
