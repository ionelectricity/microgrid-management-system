// Package modbussim is a Modbus TCP server holding plain register tables,
// for integration tests and bench work without hardware. Addresses that
// are not in a table answer with an illegal-data-address exception, like a
// real device.
package modbussim

import (
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/simonvetter/modbus"
)

// Server is the simulated device.
type Server struct {
	mu       sync.Mutex
	holding  map[uint16]uint16
	input    map[uint16]uint16
	coils    map[uint16]bool
	discrete map[uint16]bool
	srv      *modbus.ModbusServer
	// URL is tcp://127.0.0.1:<port>.
	URL string
}

// Start serves on addr ("127.0.0.1:0" picks a free port).
func Start(addr string) (*Server, error) {
	if host, port, err := net.SplitHostPort(addr); err == nil && port == "0" {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
		if err != nil {
			return nil, err
		}
		addr = net.JoinHostPort(host, strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
		ln.Close()
	}
	s := &Server{holding: map[uint16]uint16{}, input: map[uint16]uint16{}, coils: map[uint16]bool{}, discrete: map[uint16]bool{},
		URL: "tcp://" + addr}
	var err error
	s.srv, err = modbus.NewServer(&modbus.ServerConfiguration{URL: s.URL, Timeout: 5 * time.Minute, MaxClients: 8,
		Logger: log.New(io.Discard, "", 0)}, s)
	if err != nil {
		return nil, err
	}
	if err := s.srv.Start(); err != nil {
		return nil, fmt.Errorf("modbus simulator on %s: %w", addr, err)
	}
	return s, nil
}

// Stop stops serving.
func (s *Server) Stop() error { return s.srv.Stop() }

// SetHolding sets holding registers from addr on.
func (s *Server) SetHolding(addr uint16, words ...uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, w := range words {
		s.holding[addr+uint16(i)] = w
	}
}

// SetInput sets input registers from addr on.
func (s *Server) SetInput(addr uint16, words ...uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, w := range words {
		s.input[addr+uint16(i)] = w
	}
}

// DeleteInput removes n input registers from addr on, so reads that touch
// them fail as on a device that lacks them.
func (s *Server) DeleteInput(addr, n uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := uint16(0); i < n; i++ {
		delete(s.input, addr+i)
	}
}

// SetCoil sets a coil.
func (s *Server) SetCoil(addr uint16, v bool) { s.mu.Lock(); s.coils[addr] = v; s.mu.Unlock() }

// SetDiscrete sets a discrete input.
func (s *Server) SetDiscrete(addr uint16, v bool) { s.mu.Lock(); s.discrete[addr] = v; s.mu.Unlock() }

// Float32 returns the two registers of f, high word first.
func Float32(f float32) []uint16 {
	u := math.Float32bits(f)
	return []uint16{uint16(u >> 16), uint16(u)}
}

// Holding returns a holding register.
func (s *Server) Holding(addr uint16) (uint16, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.holding[addr]
	return v, ok
}

// Coil returns a coil.
func (s *Server) Coil(addr uint16) (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.coils[addr]
	return v, ok
}

// HandleCoils implements modbus.RequestHandler.
func (s *Server) HandleCoils(r *modbus.CoilsRequest) ([]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		a := r.Addr + i
		if _, ok := s.coils[a]; !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		if r.IsWrite {
			s.coils[a] = r.Args[i]
		}
		out[i] = s.coils[a]
	}
	return out, nil
}

// HandleDiscreteInputs implements modbus.RequestHandler.
func (s *Server) HandleDiscreteInputs(r *modbus.DiscreteInputsRequest) ([]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		v, ok := s.discrete[r.Addr+i]
		if !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		out[i] = v
	}
	return out, nil
}

// HandleHoldingRegisters implements modbus.RequestHandler.
func (s *Server) HandleHoldingRegisters(r *modbus.HoldingRegistersRequest) ([]uint16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]uint16, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		a := r.Addr + i
		if _, ok := s.holding[a]; !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		if r.IsWrite {
			s.holding[a] = r.Args[i]
		}
		out[i] = s.holding[a]
	}
	return out, nil
}

// HandleInputRegisters implements modbus.RequestHandler.
func (s *Server) HandleInputRegisters(r *modbus.InputRegistersRequest) ([]uint16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]uint16, r.Quantity)
	for i := uint16(0); i < r.Quantity; i++ {
		v, ok := s.input[r.Addr+i]
		if !ok {
			return nil, modbus.ErrIllegalDataAddress
		}
		out[i] = v
	}
	return out, nil
}
