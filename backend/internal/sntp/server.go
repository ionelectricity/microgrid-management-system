package sntp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/sysclock"
)

// Upstream describes the reference the host clock follows, when known.
type Upstream struct {
	Stratum        int
	IP             net.IP
	RootDelay      time.Duration
	RootDispersion time.Duration
	At             time.Time
}

// Server answers SNTP and NTP client requests.
type Server struct {
	cfg      *config.SNTPServer
	log      *slog.Logger
	allow    []*net.IPNet
	clock    func() sysclock.State
	now      func() time.Time
	upstream func() (Upstream, bool)

	mu      sync.Mutex
	conns   []*net.UDPConn
	clients map[string]*rate
	wg      sync.WaitGroup
	// everSynced keeps LI off 3 once the clock was synchronized
	// (RFC 4330 section 4).
	everSynced atomic.Bool
	served     atomic.Uint64
	refused    atomic.Uint64
}

type rate struct {
	tokens float64
	at     time.Time
}

// NewServer returns a server. upstream may be nil.
func NewServer(cfg *config.SNTPServer, upstream func() (Upstream, bool), log *slog.Logger) *Server {
	s := &Server{cfg: cfg, log: log, clock: sysclock.Read, now: time.Now, upstream: upstream, clients: map[string]*rate{}}
	for _, n := range cfg.Allow {
		if _, ipn, err := net.ParseCIDR(n); err == nil {
			s.allow = append(s.allow, ipn)
		}
	}
	return s
}

// Start opens the sockets and serves until ctx ends.
func (s *Server) Start(ctx context.Context) error {
	for _, l := range s.cfg.Listen {
		addr, err := net.ResolveUDPAddr("udp", l)
		if err != nil {
			s.Close()
			return err
		}
		c, err := net.ListenUDP("udp", addr)
		if err != nil {
			s.Close()
			return fmt.Errorf("sntp server: %w", err)
		}
		s.mu.Lock()
		s.conns = append(s.conns, c)
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serve(c)
		s.log.Info("sntp server listening", "addr", c.LocalAddr().String())
	}
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	return nil
}

// Addrs returns the bound addresses.
func (s *Server) Addrs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.conns {
		out = append(out, c.LocalAddr().String())
	}
	return out
}

// Close stops serving.
func (s *Server) Close() {
	s.mu.Lock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *Server) allowed(ip net.IP) bool {
	if len(s.allow) == 0 {
		return true
	}
	for _, n := range s.allow {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// limit allows a client 4 requests in a burst and one every 2 s after
// that: far more than any SNTP client needs (RFC 4330 asks for at least
// 15 s between requests).
func (s *Server) limit(ip string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.clients[ip]
	if r == nil {
		if len(s.clients) > 4096 {
			s.clients = map[string]*rate{}
		}
		r = &rate{tokens: 4, at: now}
		s.clients[ip] = r
	}
	r.tokens = min(4, r.tokens+now.Sub(r.at).Seconds()/2)
	r.at = now
	if r.tokens < 1 {
		return false
	}
	r.tokens--
	return true
}

func (s *Server) serve(c *net.UDPConn) {
	defer s.wg.Done()
	buf := make([]byte, 512)
	for {
		n, from, err := c.ReadFromUDP(buf)
		recv := s.now()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if !s.allowed(from.IP) {
			continue
		}
		req, err := Decode(buf[:n])
		if err != nil {
			continue
		}
		if !s.limit(from.IP.String(), recv) {
			s.refused.Add(1)
			// A rate kiss tells a well-behaved client to back off.
			if out := s.kiss(req, "RATE"); out != nil {
				_, _ = c.WriteToUDP(out, from)
			}
			continue
		}
		out := s.reply(req, recv)
		if out == nil {
			continue
		}
		_, _ = c.WriteToUDP(out, from)
		s.served.Add(1)
	}
}

func (s *Server) kiss(req Packet, code string) []byte {
	mode := uint8(ModeServer)
	if req.Mode == ModeSymActive {
		mode = ModeSymPassive
	} else if req.Mode != ModeClient {
		return nil
	}
	p := Packet{Leap: LeapAlarm, Version: req.Version, Mode: mode, Stratum: 0, Poll: req.Poll, Originate: req.Transmit}
	copy(p.RefID[:], code)
	return p.Encode()
}

// State is what the server would answer now.
type State struct {
	Synced  bool   `json:"synced"`
	Local   bool   `json:"local"`
	Stratum int    `json:"stratum"`
	RefID   string `json:"refId"`
	Served  uint64 `json:"served"`
	Refused uint64 `json:"refused"`
}

// reply answers a request, following RFC 4330 section 6.
func (s *Server) reply(req Packet, recv time.Time) []byte {
	var mode uint8
	switch req.Mode {
	case ModeClient:
		mode = ModeServer
	case ModeSymActive:
		mode = ModeSymPassive
	default:
		return nil
	}
	if req.Version < 1 || req.Version > 4 {
		return nil
	}
	st := s.clock()
	p := Packet{Version: req.Version, Mode: mode, Poll: req.Poll, Precision: -20, Originate: req.Transmit}
	up, haveUp := Upstream{}, false
	if s.upstream != nil {
		up, haveUp = s.upstream()
	}
	switch {
	case st.Synced:
		s.everSynced.Store(true)
		p.Leap = uint8(st.Leap)
		p.Stratum = uint8(s.cfg.Stratum)
		if p.Stratum == 0 {
			p.Stratum = 3
			if haveUp && up.Stratum > 0 && up.Stratum < 15 {
				p.Stratum = uint8(up.Stratum + 1)
			}
		}
		if haveUp && up.IP.To4() != nil {
			copy(p.RefID[:], up.IP.To4())
			p.RootDelay = Short(up.RootDelay)
			p.RootDispersion = Short(up.RootDispersion + st.MaxError)
			p.RefTime = ToNTP(up.At)
		} else {
			copy(p.RefID[:], "SYNC")
			p.RootDispersion = Short(st.MaxError)
			p.RefTime = ToNTP(recv.Truncate(time.Minute))
		}
	case *s.cfg.LocalStratum > 0:
		// No synchronized reference: serve the local clock, the classic
		// "LOCL" undisciplined clock of an isolated network.
		// LI stays 0, as the local clock drivers of ntpd and chrony
		// answer: the clients are meant to follow this clock.
		p.Leap = LeapNone
		p.Stratum = uint8(*s.cfg.LocalStratum)
		copy(p.RefID[:], "LOCL")
		p.RefTime = ToNTP(recv.Truncate(time.Minute))
	default:
		// Not synchronized and no local clock allowed: say so.
		return s.kiss(req, "INIT")
	}
	p.Receive = ToNTP(recv)
	p.Transmit = ToNTP(s.now())
	return p.Encode()
}

// Status reports the server's state.
func (s *Server) Status() State {
	st := s.clock()
	out := State{Synced: st.Synced, Served: s.served.Load(), Refused: s.refused.Load()}
	switch {
	case st.Synced:
		out.Stratum, out.RefID = s.cfg.Stratum, "SYNC"
		if out.Stratum == 0 {
			out.Stratum = 3
		}
		if s.upstream != nil {
			if up, ok := s.upstream(); ok {
				if s.cfg.Stratum == 0 && up.Stratum > 0 && up.Stratum < 15 {
					out.Stratum = up.Stratum + 1
				}
				if up.IP != nil {
					out.RefID = up.IP.String()
				}
			}
		}
	case *s.cfg.LocalStratum > 0:
		out.Local, out.Stratum, out.RefID = true, *s.cfg.LocalStratum, "LOCL"
	default:
		out.RefID = "INIT"
	}
	return out
}
