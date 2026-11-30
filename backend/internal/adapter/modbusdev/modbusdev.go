// Package modbusdev is the adapter for Modbus TCP and RTU devices described
// by a register map file.
//
// Points of the same table that sit close together are read in one request
// (up to 120 registers or 1000 bits, bridging gaps of up to 8), which keeps
// a 1 s poll of dozens of points to a handful of requests. A Modbus
// exception affects only the points of its request, which turn bad; a
// transport failure fails the poll, and the collector reconnects.
package modbusdev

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

	"github.com/simonvetter/modbus"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// ActionWrite writes a writable point.
const ActionWrite = "point.write"

const (
	maxRegs = 120
	maxBits = 1000
	maxGap  = 8
)

type block struct {
	table  config.Table
	start  uint16
	count  uint16
	points []*config.RegisterPoint
}

// Device is the adapter.
type Device struct {
	id      string
	cfg     *config.Modbus
	m       *config.RegisterMap
	timeout time.Duration
	blocks  []block
	byQty   map[string]*config.RegisterPoint
	client  *modbus.ModbusClient
	log     *slog.Logger
	now     func() time.Time
}

// New returns the adapter for a device.
func New(d *config.Device, l *slog.Logger) (*Device, error) {
	if d.Modbus == nil || d.Modbus.RegisterMap == nil {
		return nil, errors.New("modbus device without a register map")
	}
	dev := &Device{id: d.ID, cfg: d.Modbus, m: d.Modbus.RegisterMap, timeout: d.Timeout.D(),
		byQty: map[string]*config.RegisterPoint{}, log: l, now: time.Now}
	for i := range dev.m.Points {
		p := &dev.m.Points[i]
		dev.byQty[p.Quantity] = p
	}
	dev.blocks = plan(dev.m.Points)
	return dev, nil
}

// plan groups points into read requests.
func plan(points []config.RegisterPoint) []block {
	ps := make([]*config.RegisterPoint, len(points))
	for i := range points {
		ps[i] = &points[i]
	}
	slices.SortFunc(ps, func(a, b *config.RegisterPoint) int {
		if a.T != b.T {
			return int(a.T) - int(b.T)
		}
		return int(a.Addr) - int(b.Addr)
	})
	var out []block
	for _, p := range ps {
		width := uint16(max(p.Words(), 1))
		limit := uint16(maxRegs)
		if p.T.Bits() {
			limit = maxBits
		}
		if n := len(out); n > 0 {
			b := &out[n-1]
			end := b.start + b.count
			if b.table == p.T && p.Addr <= end+maxGap && p.Addr+width-b.start <= limit {
				if p.Addr+width > end {
					b.count = p.Addr + width - b.start
				}
				b.points = append(b.points, p)
				continue
			}
		}
		out = append(out, block{table: p.T, start: p.Addr, count: width, points: []*config.RegisterPoint{p}})
	}
	return out
}

func (d *Device) key(q string) model.PointKey { return model.Key(d.id, q) }

// Points implements adapter.Adapter.
func (d *Device) Points() []model.PointMeta { return d.m.Meta(d.id) }

// Actions implements adapter.Adapter.
func (d *Device) Actions() []adapter.Action {
	var out []adapter.Action
	for _, p := range d.m.Points {
		if p.Writable {
			out = append(out, adapter.Action{Name: ActionWrite, MinRole: "maintenance", Description: "Write a setpoint within its limits."})
			break
		}
	}
	seen := map[string]bool{}
	for _, c := range d.m.Commands {
		if !seen[c.Action] {
			seen[c.Action] = true
			desc := c.Description
			if desc == "" {
				desc = "Mapped to register writes in " + d.m.Model + "."
			}
			out = append(out, adapter.Action{Name: c.Action, MinRole: c.MinRole, Description: desc})
		}
	}
	return out
}

type logWriter struct{ l *slog.Logger }

func (w logWriter) Write(p []byte) (int, error) {
	w.l.Debug(strings.TrimSpace(string(p)))
	return len(p), nil
}

// Connect implements adapter.Adapter.
func (d *Device) Connect(ctx context.Context) error {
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
	var lg *log.Logger
	if d.log != nil {
		lg = log.New(logWriter{d.log.With("device", d.id)}, "", 0)
	} else {
		lg = log.New(io.Discard, "", 0)
	}
	c, err := modbus.NewClient(&modbus.ClientConfiguration{
		URL: d.cfg.URL, Speed: d.cfg.Speed, DataBits: d.cfg.DataBits, Parity: parity, StopBits: d.cfg.StopBits,
		Timeout: d.timeout, Logger: lg,
	})
	if err != nil {
		return err
	}
	if err := c.Open(); err != nil {
		return err
	}
	_ = c.SetUnitId(d.cfg.UnitID)
	end := modbus.BIG_ENDIAN
	if d.m.ByteOrder == "little" {
		end = modbus.LITTLE_ENDIAN
	}
	_ = c.SetEncoding(end, modbus.HIGH_WORD_FIRST)
	d.client = c
	return nil
}

// isException reports whether err is an answer from the device rather than
// a transport failure.
func isException(err error) bool {
	for _, e := range []error{modbus.ErrIllegalFunction, modbus.ErrIllegalDataAddress, modbus.ErrIllegalDataValue,
		modbus.ErrServerDeviceFailure, modbus.ErrAcknowledge, modbus.ErrServerDeviceBusy, modbus.ErrMemoryParityError,
		modbus.ErrGWPathUnavailable, modbus.ErrGWTargetFailedToRespond} {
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
	out := make([]model.Sample, 0, len(d.m.Points))
	exceptions := 0
	for _, b := range d.blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		values, err := d.read(b)
		if err != nil {
			if !isException(err) {
				return nil, fmt.Errorf("read %s %d-%d: %w", b.table, b.start, b.start+b.count-1, err)
			}
			exceptions++
			for _, p := range b.points {
				out = append(out, model.Sample{Key: d.key(p.Quantity), Value: model.Number(math.NaN()), Time: at, Quality: model.QualityBad})
			}
			continue
		}
		for _, p := range b.points {
			v, err := d.decode(p, values, int(p.Addr-b.start))
			q := model.QualityGood
			if err != nil {
				q = model.QualityBad
			}
			out = append(out, model.Sample{Key: d.key(p.Quantity), Value: v, Time: at, Quality: q})
		}
	}
	if exceptions == len(d.blocks) {
		return out, errors.New("every read was refused by the device; check the unit id and the register map")
	}
	return append(out, d.derive(out, at)...), nil
}

// derive computes the map's derived points from a poll's samples.
func (d *Device) derive(samples []model.Sample, at time.Time) []model.Sample {
	if len(d.m.Derived) == 0 {
		return nil
	}
	vals := make(map[model.PointKey]model.Sample, len(samples))
	for _, s := range samples {
		vals[s.Key] = s
	}
	out := make([]model.Sample, 0, len(d.m.Derived))
	for _, dp := range d.m.Derived {
		sum, q := 0.0, model.QualityGood
		for _, term := range dp.Sum {
			sign := 1.0
			if strings.HasPrefix(term, "-") {
				sign, term = -1, term[1:]
			}
			s, ok := vals[d.key(term)]
			f, isNum := s.Value.Float()
			if !ok || !isNum || s.Quality != model.QualityGood || math.IsNaN(f) {
				q = model.QualityBad
				break
			}
			sum += sign * f
		}
		v := model.Number(math.Round(sum*dp.Scale*1e9) / 1e9)
		if q != model.QualityGood {
			v = model.Number(math.NaN())
		}
		out = append(out, model.Sample{Key: d.key(dp.Quantity), Value: v, Time: at, Quality: q})
	}
	return out
}

// blockValues holds a block read: registers or bits.
type blockValues struct {
	regs []uint16
	bits []bool
}

func (d *Device) read(b block) (blockValues, error) {
	switch b.table {
	case config.TableCoil:
		v, err := d.client.ReadCoils(b.start, b.count)
		return blockValues{bits: v}, err
	case config.TableDiscrete:
		v, err := d.client.ReadDiscreteInputs(b.start, b.count)
		return blockValues{bits: v}, err
	case config.TableInput:
		v, err := d.client.ReadRegisters(b.start, b.count, modbus.INPUT_REGISTER)
		return blockValues{regs: v}, err
	}
	v, err := d.client.ReadRegisters(b.start, b.count, modbus.HOLDING_REGISTER)
	return blockValues{regs: v}, err
}

// words orders a multi-register value most significant first.
func (d *Device) words(w []uint16) []uint16 {
	if d.m.WordOrder == "low_first" {
		r := slices.Clone(w)
		slices.Reverse(r)
		return r
	}
	return w
}

func (d *Device) decode(p *config.RegisterPoint, v blockValues, off int) (model.Value, error) {
	if p.T.Bits() {
		if off >= len(v.bits) {
			return model.Number(math.NaN()), errors.New("short read")
		}
		return model.Bool(v.bits[off]), nil
	}
	n := p.Words()
	if off+n > len(v.regs) {
		return model.Number(math.NaN()), errors.New("short read")
	}
	w := d.words(v.regs[off : off+n])
	var raw float64
	switch p.Type {
	case "bool":
		return model.Bool(w[0]>>uint(*p.Bit)&1 == 1), nil
	case "uint16":
		raw = float64(w[0])
	case "int16":
		raw = float64(int16(w[0]))
	case "uint32":
		raw = float64(uint32(w[0])<<16 | uint32(w[1]))
	case "int32":
		raw = float64(int32(uint32(w[0])<<16 | uint32(w[1])))
	case "float32":
		raw = float64(math.Float32frombits(uint32(w[0])<<16 | uint32(w[1])))
	case "uint64":
		raw = float64(u64(w))
	case "int64":
		raw = float64(int64(u64(w)))
	case "float64":
		raw = math.Float64frombits(u64(w))
	}
	if math.IsNaN(raw) || math.IsInf(raw, 0) {
		return model.Number(math.NaN()), errors.New("not a number")
	}
	return model.Number(raw*p.Scale + p.Offset), nil
}

func u64(w []uint16) uint64 {
	return uint64(w[0])<<48 | uint64(w[1])<<32 | uint64(w[2])<<16 | uint64(w[3])
}

// encode turns an engineering value into registers for a register type.
func (d *Device) encode(typ string, v float64) ([]uint16, error) {
	var w []uint16
	switch typ {
	case "uint16":
		if v < 0 || v > math.MaxUint16 || v != math.Trunc(v) {
			return nil, fmt.Errorf("%v does not fit a uint16", v)
		}
		w = []uint16{uint16(v)}
	case "int16":
		if v < math.MinInt16 || v > math.MaxInt16 || v != math.Trunc(v) {
			return nil, fmt.Errorf("%v does not fit an int16", v)
		}
		w = []uint16{uint16(int16(v))}
	case "uint32", "int32":
		if v != math.Trunc(v) || (typ == "uint32" && (v < 0 || v > math.MaxUint32)) || (typ == "int32" && (v < math.MinInt32 || v > math.MaxInt32)) {
			return nil, fmt.Errorf("%v does not fit a %s", v, typ)
		}
		var u uint32
		if typ == "uint32" {
			u = uint32(v)
		} else {
			u = uint32(int32(v))
		}
		w = []uint16{uint16(u >> 16), uint16(u)}
	case "float32":
		u := math.Float32bits(float32(v))
		w = []uint16{uint16(u >> 16), uint16(u)}
	case "float64":
		u := math.Float64bits(v)
		w = []uint16{uint16(u >> 48), uint16(u >> 32), uint16(u >> 16), uint16(u)}
	default:
		return nil, fmt.Errorf("writing %s registers is not supported", typ)
	}
	return d.words(w), nil
}

// Execute implements adapter.Adapter.
func (d *Device) Execute(ctx context.Context, c adapter.Command) (adapter.Result, error) {
	if d.client == nil {
		return adapter.Result{}, errors.New("not connected")
	}
	if c.Action == ActionWrite {
		return d.writePoint(c)
	}
	for _, mc := range d.m.Commands {
		if mc.Action == c.Action && (mc.Sector == 0 || mc.Sector == c.Sector) {
			done := make([]string, 0, len(mc.Writes))
			for i, w := range mc.Writes {
				if err := ctx.Err(); err != nil {
					return adapter.Result{}, d.partial(err, i, len(mc.Writes), done)
				}
				if err := d.writeFixed(w); err != nil {
					return adapter.Result{}, d.partial(err, i, len(mc.Writes), done)
				}
				done = append(done, fmt.Sprintf("%v to %s %d", w.Value.Value, w.T, w.Addr))
			}
			return adapter.Result{Message: "wrote " + strings.Join(done, ", ")}, nil
		}
	}
	return adapter.Result{}, adapter.ErrUnsupported
}

// partial reports a write sequence that stopped part-way: the writes
// before it took effect, and the operator must know which.
func (d *Device) partial(err error, i, n int, done []string) error {
	if i == 0 {
		return err
	}
	msg := fmt.Sprintf("write %d of %d failed (%v); already written: %s", i+1, n, err, strings.Join(done, ", "))
	var rej *adapter.RejectedError
	if errors.As(err, &rej) {
		return &adapter.RejectedError{Reason: msg}
	}
	return errors.New(msg)
}

func (d *Device) writePoint(c adapter.Command) (adapter.Result, error) {
	p, ok := d.byQty[c.Point]
	if !ok {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("the device has no point %q", c.Point)}
	}
	if !p.Writable {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("%s is read-only", c.Point)}
	}
	if p.Type == "bool" {
		if c.Value.Kind() != model.KindBool {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("%s takes true or false", c.Point)}
		}
		if p.T != config.TableCoil {
			return adapter.Result{}, &adapter.InvalidError{Reason: "writing single register bits is not supported; map the setpoint to a coil or a whole register"}
		}
		if err := d.client.WriteCoil(p.Addr, c.Value.IsTrue()); err != nil {
			return adapter.Result{}, d.writeErr(err)
		}
		return adapter.Result{Message: "written", Expect: []adapter.Expectation{{Key: d.key(p.Quantity), AnyOf: []model.Value{c.Value}}}}, nil
	}
	f, ok := c.Value.Float()
	if !ok || c.Value.Kind() != model.KindNumber || math.IsNaN(f) {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("%s takes a number", c.Point)}
	}
	if f < p.Min.Value || f > p.Max.Value {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("%s must be between %v and %v %s", c.Point, p.Min.Value, p.Max.Value, p.Unit)}
	}
	raw := (f - p.Offset) / p.Scale
	if p.Type != "float32" && p.Type != "float64" {
		raw = math.Round(raw)
	}
	w, err := d.encode(p.Type, raw)
	if err != nil {
		return adapter.Result{}, &adapter.InvalidError{Reason: err.Error()}
	}
	if err := d.client.WriteRegisters(p.Addr, w); err != nil {
		return adapter.Result{}, d.writeErr(err)
	}
	back, _ := d.decode(p, blockValues{regs: d.words(w)}, 0)
	return adapter.Result{Message: "written", Expect: []adapter.Expectation{{Key: d.key(p.Quantity), AnyOf: []model.Value{back}}}}, nil
}

func (d *Device) writeFixed(w config.RegisterWrite) error {
	if w.T == config.TableCoil {
		return d.writeErr(d.client.WriteCoil(w.Addr, w.Value.Value != 0))
	}
	regs, err := d.encode(w.Type, w.Value.Value)
	if err != nil {
		return err
	}
	return d.writeErr(d.client.WriteRegisters(w.Addr, regs))
}

func (d *Device) writeErr(err error) error {
	if err != nil && isException(err) {
		return &adapter.RejectedError{Reason: err.Error()}
	}
	return err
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
