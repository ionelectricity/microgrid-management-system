package sntp

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/sysclock"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestTimestamps(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 123456789, time.UTC)
	back := FromNTP(ToNTP(now))
	if d := back.Sub(now); d < -time.Microsecond || d > time.Microsecond {
		t.Fatal(back, now)
	}
	// Era 1 begins in 2036.
	later := time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	if !FromNTP(ToNTP(later)).Equal(later) {
		t.Fatal("era 1")
	}
}

func startServer(t *testing.T, cfg *config.SNTPServer, clock sysclock.State, offset time.Duration, up func() (Upstream, bool)) string {
	t.Helper()
	s := NewServer(cfg, up, quiet())
	s.clock = func() sysclock.State { return clock }
	s.now = func() time.Time { return time.Now().Add(offset) }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return s.Addrs()[0]
}

func ten() *int { n := 10; return &n }

func TestServerSynchronized(t *testing.T) {
	addr := startServer(t, &config.SNTPServer{Listen: []string{"127.0.0.1:0"}, LocalStratum: ten()},
		sysclock.State{Known: true, Synced: true, MaxError: 5 * time.Millisecond}, 1500*time.Millisecond,
		func() (Upstream, bool) {
			return Upstream{Stratum: 1, IP: net.ParseIP("192.168.10.1"), At: time.Now()}, true
		})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r, err := Query(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	// The server's clock is 1.5 s ahead: the client is behind by that.
	if r.Offset < 1400*time.Millisecond || r.Offset > 1600*time.Millisecond || r.Stratum != 2 || r.RefID != "192.168.10.1" {
		t.Fatalf("%+v", r)
	}
	if r.Delay < 0 || r.Delay > 100*time.Millisecond {
		t.Fatal(r.Delay)
	}
}

func TestServerLocalClockAndRefusal(t *testing.T) {
	addr := startServer(t, &config.SNTPServer{Listen: []string{"127.0.0.1:0"}, LocalStratum: ten()}, sysclock.State{Known: true}, 0, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r, err := Query(ctx, addr)
	if err != nil || r.Stratum != 10 || r.RefID != "LOCL" {
		t.Fatalf("%v %+v", err, r)
	}
	zero := 0
	addr = startServer(t, &config.SNTPServer{Listen: []string{"127.0.0.1:0"}, LocalStratum: &zero}, sysclock.State{Known: true}, 0, nil)
	_, err = Query(ctx, addr)
	var kiss *KissError
	if err == nil || !asKiss(err, &kiss) || kiss.Code != "INIT" {
		t.Fatal(err)
	}
}

func asKiss(err error, k **KissError) bool {
	ke, ok := err.(*KissError)
	if ok {
		*k = ke
	}
	return ok
}

func TestServerRateLimit(t *testing.T) {
	addr := startServer(t, &config.SNTPServer{Listen: []string{"127.0.0.1:0"}, LocalStratum: ten()}, sysclock.State{Known: true, Synced: true}, 0, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	kissed := false
	for i := 0; i < 8; i++ {
		_, err := Query(ctx, addr)
		if k, ok := err.(*KissError); ok && k.Code == "RATE" {
			kissed = true
			break
		}
	}
	if !kissed {
		t.Fatal("no rate limit")
	}
}

func TestMonitorPublishesTheBestServer(t *testing.T) {
	h := hub.New()
	m := NewMonitor(&config.SNTPMonitor{Servers: []string{"far", "near", "dead"}, Interval: config.Duration(time.Minute)}, h, quiet())
	m.query = func(_ context.Context, s string) (Result, error) {
		switch s {
		case "far":
			return Result{Server: s, Offset: 40 * time.Millisecond, Delay: 30 * time.Millisecond, Stratum: 2, At: time.Now()}, nil
		case "near":
			return Result{Server: s, Offset: -12 * time.Millisecond, Delay: 2 * time.Millisecond, Stratum: 1, IP: net.ParseIP("10.0.0.1"), At: time.Now()}, nil
		}
		return Result{}, context.DeadlineExceeded
	}
	h.Describe(m.Meta()...)
	m.round(context.Background())
	get := func(k model.PointKey) model.Value {
		s, _ := h.Get(k)
		return s.Value
	}
	if get(KeySource).Text() != "near" || get(KeyOffset).Text() != "-12" || get(KeyOffsetAbs).Text() != "12" || !get(KeyReachable).IsTrue() {
		t.Fatal(get(KeySource), get(KeyOffset))
	}
	up, ok := m.Upstream()
	if !ok || up.Stratum != 1 || up.IP.String() != "10.0.0.1" {
		t.Fatalf("%+v", up)
	}
	st := m.Status()
	if len(st) != 3 || st[2].OK || st[2].Error == "" {
		t.Fatalf("%+v", st)
	}
}

func TestPosixTZ(t *testing.T) {
	tz, err := PosixTZ("Europe/Lisbon")
	if err != nil {
		t.Skip("no zoneinfo files here:", err)
	}
	if tz != "WET0WEST,M3.5.0/1,M10.5.0" {
		t.Fatal(tz)
	}
	if tz, _ := PosixTZ("UTC"); tz != "UTC0" {
		t.Fatal(tz)
	}
}
