package modbusdev

import (
	"context"
	"errors"
	"math"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/simonvetter/modbus"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Server is an in-process Modbus TCP device for tests. Addresses outside
// the maps answer with an illegal-data-address exception.
type Server struct {
	mu       sync.Mutex
	Holding  map[uint16]uint16
	Input    map[uint16]uint16
	Coils    map[uint16]bool
	Discrete map[uint16]bool
	srv      *modbus.ModbusServer
	URL      string
}

func (s *Server) HandleCoils(r *modbus.CoilsRequest) ([]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		a := r.Addr + i
		if _, ok := s.Coils[a]; !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		if r.IsWrite {
			s.Coils[a] = r.Args[i]
		}
		out[i] = s.Coils[a]
	}
	return out, nil
}

func (s *Server) HandleDiscreteInputs(r *modbus.DiscreteInputsRequest) ([]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		v, ok := s.Discrete[r.Addr+i]
		if !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		out[i] = v
	}
	return out, nil
}

func (s *Server) HandleHoldingRegisters(r *modbus.HoldingRegistersRequest) ([]uint16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]uint16, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		a := r.Addr + i
		if _, ok := s.Holding[a]; !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		if r.IsWrite {
			s.Holding[a] = r.Args[i]
		}
		out[i] = s.Holding[a]
	}
	return out, nil
}

func (s *Server) HandleInputRegisters(r *modbus.InputRegistersRequest) ([]uint16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]uint16, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		v, ok := s.Input[r.Addr+i]
		if !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		out[i] = v
	}
	return out, nil
}

// SetFloat32 stores a float32 high word first.
func (s *Server) SetFloat32(table map[uint16]uint16, addr uint16, f float32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := math.Float32bits(f)
	table[addr], table[addr+1] = uint16(u>>16), uint16(u)
}

// StartServer starts a server on a free local port.
func StartServer(t *testing.T) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	s := &Server{Holding: map[uint16]uint16{}, Input: map[uint16]uint16{}, Coils: map[uint16]bool{}, Discrete: map[uint16]bool{},
		URL: "tcp://127.0.0.1:" + strconv.Itoa(port)}
	s.srv, err = modbus.NewServer(&modbus.ServerConfiguration{URL: s.URL, Timeout: 30 * time.Second, MaxClients: 4}, s)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.srv.Stop() })
	return s
}

// A test map, not a real device's.
const testMap = `
model: Test device
points:
  - { quantity: temp, register: 40001, type: float32, unit: "°C" }
  - { quantity: rh, register: 40003, type: float32, unit: "%" }
  - { quantity: count, register: 40005, type: uint32 }
  - { quantity: signed, register: 40007, type: int16, scale: 0.1, unit: V }
  - { quantity: alarm_bit, register: 40008, bit: 3 }
  - { quantity: setpoint, register: 40010, type: uint16, scale: 0.5, writable: true, min: 0, max: 100 }
  - { quantity: missing, register: 40200, type: uint16 }
  - { quantity: in_float, table: input, address: 0, type: float32 }
  - { quantity: relay, register: 1, writable: true }
  - { quantity: door, register: 10001 }
commands:
  - { action: sector.reset, sector: 1, write: { register: 40011, value: 1 } }
`

func newDevice(t *testing.T, s *Server, mapText string) *Device {
	t.Helper()
	m, err := config.ParseRegisterMap([]byte(mapText))
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(&config.Device{ID: "dev", Timeout: config.Duration(time.Second),
		Modbus: &config.Modbus{URL: s.URL, UnitID: 1, RegisterMap: m}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func byKey(samples []model.Sample) map[string]model.Sample {
	out := map[string]model.Sample{}
	for _, s := range samples {
		out[s.Key.Quantity()] = s
	}
	return out
}

func TestPlanMergesNearbyRegisters(t *testing.T) {
	m, err := config.ParseRegisterMap([]byte(testMap))
	if err != nil {
		t.Fatal(err)
	}
	blocks := plan(m.Points)
	// coil 0; discrete 0; input 0-1; holding 0-10 (merged) and 199 alone.
	if len(blocks) != 5 {
		for _, b := range blocks {
			t.Logf("%s %d+%d", b.table, b.start, b.count)
		}
		t.Fatalf("want 5 read requests, got %d", len(blocks))
	}
}

func TestPollDecodesAndIsolatesExceptions(t *testing.T) {
	s := StartServer(t)
	s.SetFloat32(s.Holding, 0, 23.5)
	s.SetFloat32(s.Holding, 2, 48.25)
	s.Holding[4], s.Holding[5] = 0x0001, 0x0002 // 65538
	s.Holding[6] = uint16(0xFFF6)               // -10 -> -1.0 V
	s.Holding[7] = 1 << 3
	s.Holding[8], s.Holding[9], s.Holding[10] = 0, 40, 0 // setpoint raw 40 -> 20
	s.SetFloat32(s.Input, 0, -1.5)
	s.Coils[0] = true
	s.Discrete[0] = false
	// 40200 is not served: its read fails alone.
	d := newDevice(t, s, testMap)
	samples, err := d.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := byKey(samples)
	num := func(q string) float64 { f, _ := got[q].Value.Float(); return f }
	checks := map[string]float64{"temp": 23.5, "rh": 48.25, "count": 65538, "signed": -1, "setpoint": 20, "in_float": -1.5}
	for q, want := range checks {
		if math.Abs(num(q)-want) > 1e-6 || got[q].Quality != model.QualityGood {
			t.Errorf("%s: got %v (%s), want %v", q, num(q), got[q].Quality, want)
		}
	}
	if !got["alarm_bit"].Value.IsTrue() || !got["relay"].Value.IsTrue() || got["door"].Value.IsTrue() {
		t.Errorf("bits: alarm_bit %v relay %v door %v", got["alarm_bit"].Value, got["relay"].Value, got["door"].Value)
	}
	if got["missing"].Quality != model.QualityBad {
		t.Errorf("an exception must flag only its own points bad, got %s", got["missing"].Quality)
	}
}

func TestWordOrderLowFirst(t *testing.T) {
	s := StartServer(t)
	u := math.Float32bits(12.75)
	s.Holding[0], s.Holding[1] = uint16(u), uint16(u>>16)
	d := newDevice(t, s, "word_order: low_first\npoints:\n  - { quantity: v, register: 40001, type: float32 }\n")
	samples, err := d.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := samples[0].Value.Float(); f != 12.75 {
		t.Fatalf("got %v", f)
	}
}

func TestWritesRespectLimitsAndMapCommands(t *testing.T) {
	s := StartServer(t)
	for a := uint16(0); a <= 11; a++ {
		s.Holding[a] = 0
	}
	s.Input[0], s.Input[1] = 0, 0
	s.Coils[0], s.Discrete[0] = false, false
	d := newDevice(t, s, testMap)
	ctx := context.Background()

	var inv *adapter.InvalidError
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionWrite, Point: "setpoint", Value: model.Number(150)}); !errors.As(err, &inv) {
		t.Fatalf("a value above max must be refused, got %v", err)
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionWrite, Point: "temp", Value: model.Number(1)}); !errors.As(err, &inv) {
		t.Fatalf("a read-only point must be refused, got %v", err)
	}
	res, err := d.Execute(ctx, adapter.Command{Action: ActionWrite, Point: "setpoint", Value: model.Number(37.5)})
	if err != nil {
		t.Fatal(err)
	}
	if s.Holding[9] != 75 {
		t.Fatalf("raw register %d, want 75 (37.5 / scale 0.5)", s.Holding[9])
	}
	if len(res.Expect) != 1 || !res.Expect[0].Met(model.Number(37.5)) {
		t.Fatalf("the write must expect its read-back value: %+v", res.Expect)
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionWrite, Point: "relay", Value: model.Bool(true)}); err != nil || !s.Coils[0] {
		t.Fatalf("coil write: %v", err)
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: "sector.reset", Sector: 1}); err != nil || s.Holding[10] != 1 {
		t.Fatalf("mapped command: %v, register %d", err, s.Holding[10])
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: "sector.reset", Sector: 2}); !errors.Is(err, adapter.ErrUnsupported) {
		t.Fatalf("an unmapped sector must be unsupported, got %v", err)
	}
}

func TestTransportFailureFailsThePoll(t *testing.T) {
	s := StartServer(t)
	s.Holding[0], s.Holding[1] = 0, 0
	d := newDevice(t, s, "points:\n  - { quantity: v, register: 40001, type: float32 }\n")
	_ = s.srv.Stop()
	if _, err := d.Poll(context.Background()); err == nil {
		t.Fatal("a stopped device must fail the poll")
	}
}
