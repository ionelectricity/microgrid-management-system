package sntp

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// Result is one exchange with a server.
type Result struct {
	Server  string        `json:"server"`
	Addr    string        `json:"addr"`
	Offset  time.Duration `json:"offsetNs"`
	Delay   time.Duration `json:"delayNs"`
	Stratum int           `json:"stratum"`
	RefID   string        `json:"refId"`
	Leap    int           `json:"leap"`
	// RootDelay and RootDispersion are the server's distance to its
	// reference.
	RootDelay      time.Duration `json:"rootDelayNs"`
	RootDispersion time.Duration `json:"rootDispersionNs"`
	At             time.Time     `json:"at"`
	IP             net.IP        `json:"-"`
}

// KissError is a kiss-o'-death answer (RFC 4330 section 8).
type KissError struct{ Code string }

func (e *KissError) Error() string { return "the server refused with kiss code " + e.Code }

// Query asks a server for the time once and computes the offset of the
// local clock (positive: the local clock is behind) and the round-trip
// delay, as RFC 4330 section 5 does.
func Query(ctx context.Context, server string) (Result, error) {
	addr := server
	if _, _, err := net.SplitHostPort(server); err != nil {
		addr = net.JoinHostPort(strings.Trim(server, "[]"), "123")
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return Result{}, err
	}
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(5 * time.Second)
	}
	_ = conn.SetDeadline(deadline)
	req := Packet{Version: 4, Mode: ModeClient}
	// The transmit timestamp is checked against the answer's originate
	// field; random low bits make a forged answer unlikely to match.
	t1 := time.Now()
	req.Transmit = ToNTP(t1)
	var r [4]byte
	_, _ = rand.Read(r[:])
	req.Transmit = req.Transmit&^0xffff | uint64(binary.BigEndian.Uint16(r[:2]))
	if _, err := conn.Write(req.Encode()); err != nil {
		return Result{}, err
	}
	buf := make([]byte, 128)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return Result{}, err
		}
		t4 := time.Now()
		p, err := Decode(buf[:n])
		if err != nil || p.Originate != req.Transmit {
			continue // not the answer to this request
		}
		if p.Mode != ModeServer {
			return Result{}, fmt.Errorf("the answer has mode %d, not 4 (server)", p.Mode)
		}
		if p.Stratum == 0 {
			return Result{}, &KissError{Code: strings.TrimRight(string(p.RefID[:]), "\x00")}
		}
		if p.Leap == LeapAlarm {
			return Result{}, errors.New("the server's clock is not synchronized")
		}
		if p.Transmit == 0 {
			return Result{}, errors.New("the answer has no transmit time")
		}
		// T1 is the request as sent with its random low bits.
		t1x, t2, t3 := FromNTP(req.Transmit), FromNTP(p.Receive), FromNTP(p.Transmit)
		res := Result{Server: server, Addr: conn.RemoteAddr().String(), Stratum: int(p.Stratum), Leap: int(p.Leap), At: t4,
			Offset:    (t2.Sub(t1x) + t3.Sub(t4)) / 2,
			Delay:     t4.Sub(t1x) - t3.Sub(t2),
			RootDelay: FromShort(p.RootDelay), RootDispersion: FromShort(p.RootDispersion)}
		if ua, ok := conn.RemoteAddr().(*net.UDPAddr); ok {
			res.IP = ua.IP
		}
		if p.Stratum == 1 || isCode(p.RefID) {
			res.RefID = strings.TrimRight(string(p.RefID[:]), "\x00")
		} else {
			res.RefID = net.IP(p.RefID[:]).String()
		}
		return res, nil
	}
}

// isCode reports whether a reference id is an ASCII code such as LOCL
// rather than an address, as ntpq shows it.
func isCode(id [4]byte) bool {
	for i, c := range id {
		if c == 0 && i > 0 {
			continue
		}
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return true
}
