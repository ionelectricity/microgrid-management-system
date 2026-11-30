package snmp

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

// Engine is the SNMP engine identity (RFC 3411): a stable engine ID under
// the enterprise number, the boot counter and the engine time.
type Engine struct {
	ID      string // raw bytes
	Boots   uint32
	started time.Time
}

// LoadEngine reads the engine ID from the database, creating it on first
// use, and counts this start as a boot.
func LoadEngine(ctx context.Context, d *db.DB) (*Engine, error) {
	e := &Engine{started: time.Now()}
	v, ok, err := d.GetKV(ctx, "snmp.engine_id")
	if err != nil {
		return nil, err
	}
	if ok {
		raw, err := hex.DecodeString(v)
		if err != nil || len(raw) < 5 {
			ok = false
		} else {
			e.ID = string(raw)
		}
	}
	if !ok {
		// RFC 3411 SnmpEngineID: the enterprise number with the top bit
		// set, format 5 (octets), then 8 random octets.
		raw := make([]byte, 13)
		binary.BigEndian.PutUint32(raw, 0x80000000|67518)
		raw[4] = 5
		if _, err := rand.Read(raw[5:]); err != nil {
			return nil, err
		}
		e.ID = string(raw)
		if err := d.SetKV(ctx, "snmp.engine_id", hex.EncodeToString(raw)); err != nil {
			return nil, err
		}
	}
	b, _, err := d.GetKV(ctx, "snmp.engine_boots")
	if err != nil {
		return nil, err
	}
	n, _ := strconv.ParseUint(b, 10, 32)
	if n >= 2147483647 {
		n = 0
	}
	e.Boots = uint32(n) + 1
	if err := d.SetKV(ctx, "snmp.engine_boots", strconv.FormatUint(uint64(e.Boots), 10)); err != nil {
		return nil, err
	}
	return e, nil
}

// Time is the engine time in seconds.
func (e *Engine) Time() uint32 { return uint32(time.Since(e.started) / time.Second) }

// Ticks is the uptime in hundredths of a second, for sysUpTime.
func (e *Engine) Ticks() uint32 { return uint32(time.Since(e.started) / (10 * time.Millisecond)) }

// TicksAt is sysUpTime at a past moment, 0 before the start.
func (e *Engine) TicksAt(t time.Time) uint32 {
	if t.Before(e.started) {
		return 0
	}
	return uint32(t.Sub(e.started) / (10 * time.Millisecond))
}

var authProtos = map[string]gosnmp.SnmpV3AuthProtocol{
	"md5": gosnmp.MD5, "sha": gosnmp.SHA, "sha224": gosnmp.SHA224, "sha256": gosnmp.SHA256,
	"sha384": gosnmp.SHA384, "sha512": gosnmp.SHA512,
}

var privProtos = map[string]gosnmp.SnmpV3PrivProtocol{
	"none": gosnmp.NoPriv, "des": gosnmp.DES, "aes": gosnmp.AES, "aes192": gosnmp.AES192,
	"aes256": gosnmp.AES256, "aes192c": gosnmp.AES192C, "aes256c": gosnmp.AES256C,
}

// usm builds USM parameters for a configured user.
func usm(u *config.SNMPUser, cfg *config.Config, logger gosnmp.Logger) *gosnmp.UsmSecurityParameters {
	sp := &gosnmp.UsmSecurityParameters{
		UserName:                 u.Name,
		AuthenticationProtocol:   authProtos[u.Auth],
		AuthenticationPassphrase: cfg.Secret(u.AuthSecret),
		PrivacyProtocol:          privProtos[u.Priv],
		Logger:                   logger,
	}
	if u.Priv != "none" {
		sp.PrivacyPassphrase = cfg.Secret(u.PrivSecret)
	}
	return sp
}

func msgFlags(u *config.SNMPUser) gosnmp.SnmpV3MsgFlags {
	if u.Priv == "none" {
		return gosnmp.AuthNoPriv
	}
	return gosnmp.AuthPriv
}

// salt hands out AES/DES salts: a random start, then a counter, so that no
// two messages of this engine share one.
type salt struct {
	mu sync.Mutex
	n  uint64
}

func newSalt() *salt {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return &salt{n: binary.BigEndian.Uint64(b[:])}
}

func (s *salt) next() []byte {
	s.mu.Lock()
	s.n++
	n := s.n
	s.mu.Unlock()
	out := make([]byte, 8)
	binary.BigEndian.PutUint64(out, n)
	return out
}
