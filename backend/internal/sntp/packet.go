// Package sntp serves and checks time with the Simple Network Time Protocol
// (RFC 4330, the SNTPv4 subset of NTP).
//
// The server gives the plant LAN one time: the iON Smart Relays, PDUs and
// other controllers point their SNTP client at dc-ems. It serves the host
// clock as the operating system keeps it (chrony or systemd-timesyncd, from
// a site NTP server or GPS): while the kernel reports the clock
// synchronized it answers as a secondary server; on an isolated LAN with no
// time source it can answer as an uncalibrated local clock (reference
// LOCL, stratum 10 by default), so that every device at least agrees with
// the EMS, or refuse with "not synchronized".
//
// The monitor queries upstream servers now and then and publishes the
// host clock's offset to them, so a drifting clock raises an alarm.
package sntp

import (
	"encoding/binary"
	"errors"
	"math"
	"time"
)

// Leap indicators.
const (
	LeapNone   = 0
	LeapInsert = 1
	LeapDelete = 2
	LeapAlarm  = 3 // clock not synchronized
)

// Modes.
const (
	ModeSymActive  = 1
	ModeSymPassive = 2
	ModeClient     = 3
	ModeServer     = 4
)

// ntpEpochOffset is the number of seconds from 1900 to 1970.
const ntpEpochOffset = 2208988800

// Packet is the 48-byte NTP header (RFC 4330 section 4).
type Packet struct {
	Leap, Version, Mode uint8
	Stratum             uint8
	Poll                int8
	Precision           int8
	RootDelay           uint32 // signed 16.16 seconds
	RootDispersion      uint32 // unsigned 16.16 seconds
	RefID               [4]byte
	RefTime             uint64
	Originate           uint64
	Receive             uint64
	Transmit            uint64
}

// ErrShort is returned for a packet under 48 bytes.
var ErrShort = errors.New("an NTP packet has at least 48 bytes")

// Decode reads a packet.
func Decode(b []byte) (Packet, error) {
	if len(b) < 48 {
		return Packet{}, ErrShort
	}
	p := Packet{Leap: b[0] >> 6, Version: (b[0] >> 3) & 7, Mode: b[0] & 7, Stratum: b[1], Poll: int8(b[2]), Precision: int8(b[3])}
	p.RootDelay = binary.BigEndian.Uint32(b[4:])
	p.RootDispersion = binary.BigEndian.Uint32(b[8:])
	copy(p.RefID[:], b[12:16])
	p.RefTime = binary.BigEndian.Uint64(b[16:])
	p.Originate = binary.BigEndian.Uint64(b[24:])
	p.Receive = binary.BigEndian.Uint64(b[32:])
	p.Transmit = binary.BigEndian.Uint64(b[40:])
	return p, nil
}

// Encode writes a packet.
func (p *Packet) Encode() []byte {
	b := make([]byte, 48)
	b[0] = p.Leap<<6 | (p.Version&7)<<3 | p.Mode&7
	b[1], b[2], b[3] = p.Stratum, byte(p.Poll), byte(p.Precision)
	binary.BigEndian.PutUint32(b[4:], p.RootDelay)
	binary.BigEndian.PutUint32(b[8:], p.RootDispersion)
	copy(b[12:16], p.RefID[:])
	binary.BigEndian.PutUint64(b[16:], p.RefTime)
	binary.BigEndian.PutUint64(b[24:], p.Originate)
	binary.BigEndian.PutUint64(b[32:], p.Receive)
	binary.BigEndian.PutUint64(b[40:], p.Transmit)
	return b
}

// ToNTP converts a time to the 64-bit NTP timestamp format.
func ToNTP(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	sec := uint64(t.Unix() + ntpEpochOffset)
	frac := (uint64(t.Nanosecond()) << 32) / 1e9
	return sec<<32 | frac
}

// FromNTP converts an NTP timestamp. Era 0 is assumed for seconds after
// 1968 and era 1 before (RFC 4330 section 3), which covers 1968 to 2104.
func FromNTP(ts uint64) time.Time {
	if ts == 0 {
		return time.Time{}
	}
	sec := int64(ts >> 32)
	if sec&0x80000000 == 0 {
		sec += 1 << 32
	}
	nsec := int64(((ts & 0xffffffff) * 1e9) >> 32)
	return time.Unix(sec-ntpEpochOffset, nsec)
}

// Short converts a duration to the NTP short format (16.16 seconds).
func Short(d time.Duration) uint32 {
	if d < 0 {
		return uint32(int32(math.Max(math.MinInt32, d.Seconds()*65536)))
	}
	return uint32(math.Min(math.MaxUint32, d.Seconds()*65536))
}

// FromShort reads the NTP short format as unsigned.
func FromShort(v uint32) time.Duration {
	return time.Duration(float64(v) / 65536 * float64(time.Second))
}
