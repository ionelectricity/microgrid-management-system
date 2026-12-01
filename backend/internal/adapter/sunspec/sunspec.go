// Package sunspec is the adapter for SunSpec devices: inverters, meters and
// batteries that describe their Modbus registers with SunSpec information
// models.
//
// On connecting, it looks for the "SunS" marker at register 40000, 0 and
// 50000 (or the configured base) and walks the model list. Every model it
// has a definition of (common 1, inverters 101-103 and 111-113, nameplate
// 120, storage 124, MPPT 160, meters 201-204 and 211-214, battery 802) is
// read on each poll, scale factors applied, and published as
// m<model>.<point>, such as m103.W, or m160.2.DCW for the second MPPT
// input. A value the device marks as not implemented is left out.
//
// Aliases add the conventional quantities the dashboard and the DC module
// use (kW, positive while charging or importing): ac.power, pv.power for a
// plain PV inverter, grid.power for a meter, battery.soc and battery.power
// for a battery. The battery power sign follows evcc's
// sunspec-battery-control template, which reads model 802 W as positive
// while discharging. Config aliases add or replace any of them.
//
// Writes are opt-in, each needs the maintenance role, and every write is
// read back (control.go): the active power limit through model 704 or 123
// (power_limit), the battery modes through model 124 (battery_control),
// and point.write for the RW points listed in writable.
package sunspec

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
	"sync"
	"time"

	"github.com/simonvetter/modbus"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

const maxRead = 120

var (
	_ adapter.Adapter    = (*Device)(nil)
	_ adapter.Discoverer = (*Device)(nil)
)

type block struct {
	id, nth int
	addr    uint16 // zero-based address of the model's ID register
	length  int    // registers, ID and L included
	points  []layoutPoint
}

// Device is the adapter.
type Device struct {
	id      string
	cfg     *config.SunSpecDevice
	timeout time.Duration
	log     *slog.Logger
	now     func() time.Time
	client  *modbus.ModbusClient

	mu       sync.Mutex
	blocks   []block
	text     map[string]string
	aliases  map[string]config.Alias
	describe func([]model.PointMeta)
	found    string
}

// New returns the adapter for a device.
func New(d *config.Device, log *slog.Logger) (*Device, error) {
	if d.SunSpec == nil {
		return nil, errors.New("sunspec device without settings")
	}
	return &Device{id: d.ID, cfg: d.SunSpec, timeout: d.Timeout.D(), log: log, now: time.Now, text: map[string]string{}}, nil
}

func (d *Device) key(q string) model.PointKey { return model.Key(d.id, q) }

// OnDiscover implements adapter.Discoverer: the points are known only
// once the model list has been read.
func (d *Device) OnDiscover(fn func([]model.PointMeta)) { d.describe = fn }

// Points implements adapter.Adapter: before connecting, only the
// configured aliases are known.
func (d *Device) Points() []model.PointMeta {
	var out []model.PointMeta
	for q, a := range d.cfg.Aliases {
		name := a.Name
		if name == "" {
			name = q
		}
		out = append(out, model.PointMeta{Key: d.key(q), Name: name, Unit: a.Unit, Kind: model.KindNumber, Historize: true})
	}
	return out
}

type logWriter struct{ l *slog.Logger }

func (w logWriter) Write(p []byte) (int, error) {
	w.l.Debug(strings.TrimSpace(string(p)))
	return len(p), nil
}

// Connect implements adapter.Adapter: it opens the connection and reads
// the model list.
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
	_ = c.SetEncoding(modbus.BIG_ENDIAN, modbus.HIGH_WORD_FIRST)
	d.client = c
	return d.discover(ctx)
}

// discover finds the marker and walks the models.
func (d *Device) discover(ctx context.Context) error {
	bases := []uint16{40000, 0, 50000}
	if d.cfg.Base != nil {
		bases = []uint16{uint16(*d.cfg.Base)}
	}
	base, found := uint16(0), false
	for _, b := range bases {
		regs, err := d.client.ReadRegisters(b, 2, modbus.HOLDING_REGISTER)
		if err == nil && regs[0] == 0x5375 && regs[1] == 0x6e53 { // "SunS"
			base, found = b, true
			break
		}
		if err != nil && !isException(err) {
			return err
		}
	}
	if !found {
		return fmt.Errorf("no SunSpec marker at register %v; set sunspec.base if the device uses another", bases)
	}
	var blocks []block
	seen := map[int]int{}
	var ids []string
	addr := int(base) + 2
	for i := 0; i < 64 && addr < 65534; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		regs, err := d.client.ReadRegisters(uint16(addr), 2, modbus.HOLDING_REGISTER)
		if err != nil {
			return fmt.Errorf("model header at %d: %w", addr, err)
		}
		id, l := int(regs[0]), int(regs[1])
		if id == 0xffff || (id == 0 && l == 0) {
			break
		}
		seen[id]++
		ids = append(ids, fmt.Sprint(id))
		def, known := models[id]
		wanted := len(d.cfg.Models) == 0 || slices.Contains(d.cfg.Models, id)
		if known && wanted {
			blocks = append(blocks, block{id: id, nth: seen[id], addr: uint16(addr), length: l + 2, points: layout(def, l+2)})
		}
		addr += l + 2
	}
	d.mu.Lock()
	d.blocks = blocks
	d.aliases = d.defaultAliases()
	for q, a := range d.cfg.Aliases {
		d.aliases[q] = a
	}
	d.found = strings.Join(ids, ", ")
	d.mu.Unlock()
	if d.log != nil {
		d.log.Info("sunspec models found", "device", d.id, "base", base, "models", d.found)
	}
	if d.describe != nil {
		d.describe(d.meta())
	}
	return nil
}

func (d *Device) has(id int) bool {
	return slices.ContainsFunc(d.blocks, func(b block) bool { return b.id == id })
}

func (d *Device) first(ids ...int) (int, bool) {
	for _, id := range ids {
		if d.has(id) {
			return id, true
		}
	}
	return 0, false
}

// defaultAliases are the conventional quantities for the models found.
func (d *Device) defaultAliases() map[string]config.Alias {
	out := map[string]config.Alias{}
	m := func(id int, p string) string { return fmt.Sprintf("m%d.%s", id, p) }
	if inv, ok := d.first(103, 102, 101, 113, 112, 111); ok {
		out["ac.power"] = config.Alias{Sum: []string{m(inv, "W")}, Scale: 0.001, Unit: "kW", Name: "AC power"}
		out["ac.energy"] = config.Alias{Sum: []string{m(inv, "WH")}, Scale: 0.001, Unit: "kWh", Name: "AC energy"}
		if !d.has(124) && !d.has(802) {
			out["pv.power"] = config.Alias{Sum: []string{m(inv, "W")}, Scale: 0.001, Unit: "kW", Name: "PV power"}
		}
	}
	if mt, ok := d.first(203, 204, 202, 201, 213, 214, 212, 211); ok {
		out["grid.power"] = config.Alias{Sum: []string{m(mt, "W")}, Scale: 0.001, Unit: "kW", Name: "Grid power (import positive)"}
		out["grid.import_energy"] = config.Alias{Sum: []string{m(mt, "TotWhImp")}, Scale: 0.001, Unit: "kWh", Name: "Grid energy imported"}
		out["grid.export_energy"] = config.Alias{Sum: []string{m(mt, "TotWhExp")}, Scale: 0.001, Unit: "kWh", Name: "Grid energy exported"}
	}
	switch {
	case d.has(802):
		out["battery.soc"] = config.Alias{Sum: []string{"m802.SoC"}, Scale: 1, Unit: "%", Name: "Battery state of charge"}
		out["battery.power"] = config.Alias{Sum: []string{"-m802.W"}, Scale: 0.001, Unit: "kW", Name: "Battery power (charging positive)"}
		out["battery.voltage"] = config.Alias{Sum: []string{"m802.V"}, Scale: 1, Unit: "V", Name: "Battery voltage"}
	case d.has(124):
		out["battery.soc"] = config.Alias{Sum: []string{"m124.ChaState"}, Scale: 1, Unit: "%", Name: "Battery state of charge"}
	}
	return out
}

// meta describes every point of the models found.
func (d *Device) meta() []model.PointMeta {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []model.PointMeta
	for _, b := range d.blocks {
		for _, lp := range b.points {
			if skip(lp.def) {
				continue
			}
			kind := model.KindNumber
			if lp.def.Type == "string" {
				kind = model.KindString
			}
			label := lp.def.Label
			if label == "" {
				label = lp.def.Name
			}
			switch {
			case lp.single:
				label = fmt.Sprintf("%s %s", lp.group.Name, label)
			case lp.instance > 0:
				label = fmt.Sprintf("%s %d", label, lp.instance)
			}
			out = append(out, model.PointMeta{Key: d.key(quantity(b.id, b.nth, lp)), Name: fmt.Sprintf("%s (model %d)", label, b.id),
				Unit: unit(lp.def.Units), Kind: kind, Historize: kind == model.KindNumber})
		}
	}
	for q, a := range d.aliases {
		name := a.Name
		if name == "" {
			name = q
		}
		out = append(out, model.PointMeta{Key: d.key(q), Name: name, Unit: a.Unit, Kind: model.KindNumber, Historize: true})
	}
	return out
}

// unit maps SunSpec unit names to the ones dc-ems uses.
func unit(u string) string {
	switch u {
	case "C":
		return "°C"
	case "Pct", "%WHRtg", "% WChaMax", "% WDisChaMax", "% WChaMax/sec", "% AhrRtg":
		return "%"
	case "Secs":
		return "s"
	}
	return u
}

// skip leaves out the points that are not values.
func skip(p *pointDef) bool {
	switch p.Type {
	case "pad", "sunssf", "ipaddr", "ipv6addr", "eui48":
		return true
	}
	return p.Name == "ID" || p.Name == "L"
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

// read fetches a block's registers in requests of at most 120.
func (d *Device) read(b block) ([]uint16, error) {
	out := make([]uint16, 0, b.length)
	for off := 0; off < b.length; off += maxRead {
		n := min(maxRead, b.length-off)
		regs, err := d.client.ReadRegisters(b.addr+uint16(off), uint16(n), modbus.HOLDING_REGISTER)
		if err != nil {
			return nil, err
		}
		out = append(out, regs...)
	}
	return out, nil
}

// Poll implements adapter.Adapter.
func (d *Device) Poll(ctx context.Context) ([]model.Sample, error) {
	if d.client == nil {
		return nil, errors.New("not connected")
	}
	d.mu.Lock()
	blocks := d.blocks
	aliases := d.aliases
	d.mu.Unlock()
	at := d.now()
	values := map[string]float64{}
	var out []model.Sample
	for _, b := range blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		regs, err := d.read(b)
		if err != nil {
			return nil, fmt.Errorf("model %d at %d: %w", b.id, b.addr, err)
		}
		for _, s := range decodeBlock(b, regs) {
			q := quantity(b.id, b.nth, s.lp)
			if s.isText {
				out = append(out, model.Sample{Key: d.key(q), Value: model.String(s.text), Time: at, Quality: model.QualityGood})
				continue
			}
			values[q] = s.value
			out = append(out, model.Sample{Key: d.key(q), Value: model.Number(s.value), Time: at, Quality: model.QualityGood})
		}
	}
	for q, a := range aliases {
		sum, ok := 0.0, true
		for _, term := range a.Sum {
			sign := 1.0
			if strings.HasPrefix(term, "-") {
				sign, term = -1, term[1:]
			}
			v, have := values[term]
			if !have {
				ok = false
				break
			}
			sum += sign * v
		}
		scale := a.Scale
		if scale == 0 {
			scale = 1
		}
		if ok {
			out = append(out, model.Sample{Key: d.key(q), Value: model.Number(round(sum * scale)), Time: at, Quality: model.QualityGood})
		} else {
			out = append(out, model.Sample{Key: d.key(q), Value: model.Number(math.NaN()), Time: at, Quality: model.QualityBad})
		}
	}
	return out, nil
}

func round(f float64) float64 { return math.Round(f*1e6) / 1e6 }

// Close implements adapter.Adapter.
func (d *Device) Close() error {
	if d.client == nil {
		return nil
	}
	err := d.client.Close()
	d.client = nil
	return err
}

// Models returns the model ids the device listed, for diagnostics.
func (d *Device) Models() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.found
}
