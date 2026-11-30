package snmp

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Receiver is the trap receiver.
type Receiver struct {
	cfg     *config.SNMPTraps
	root    *config.Config
	hub     *hub.Hub
	journal *journal.Journal
	log     *slog.Logger
	comms   [][]byte
	allow   []*net.IPNet
	rules   []trapRule
	glog    gosnmp.Logger
	limiter *limiter
	now     func() time.Time

	mu        sync.Mutex
	listeners []*gosnmp.TrapListener
	addrs     []string
	state     map[model.PointKey]*trapPoint
	received  uint64
}

type trapRule struct {
	cfg    config.TrapRule
	oid    OID
	clear  OID
	source *net.IPNet
}

type trapPoint struct {
	on   bool
	last time.Time
	hold time.Duration
}

// knownTraps names common notifications in the journal.
var knownTraps = map[string]string{
	"1.3.6.1.6.3.1.1.5.1": "coldStart", "1.3.6.1.6.3.1.1.5.2": "warmStart", "1.3.6.1.6.3.1.1.5.3": "linkDown",
	"1.3.6.1.6.3.1.1.5.4": "linkUp", "1.3.6.1.6.3.1.1.5.5": "authenticationFailure",
	// UPS-MIB, RFC 1628 section 4.
	"1.3.6.1.2.1.33.2.1": "upsTrapOnBattery", "1.3.6.1.2.1.33.2.2": "upsTrapTestCompleted",
	"1.3.6.1.2.1.33.2.3": "upsTrapAlarmEntryAdded", "1.3.6.1.2.1.33.2.4": "upsTrapAlarmEntryRemoved",
}

// NewReceiver prepares the receiver; Start opens its sockets.
func NewReceiver(cfg *config.Config, h *hub.Hub, j *journal.Journal, log *slog.Logger) (*Receiver, error) {
	t := cfg.SNMP.Traps
	r := &Receiver{cfg: t, root: cfg, hub: h, journal: j, log: log, glog: gosnmp.NewLogger(quietLogger()),
		limiter: newLimiter(50, 100), now: time.Now, state: map[model.PointKey]*trapPoint{}}
	for _, n := range t.Allow {
		if _, ipn, err := net.ParseCIDR(n); err == nil {
			r.allow = append(r.allow, ipn)
		}
	}
	for _, s := range t.CommunitySecrets {
		if c := cfg.Secret(s); c != "" {
			r.comms = append(r.comms, []byte(c))
		}
	}
	for _, c := range t.Rules {
		tr := trapRule{cfg: c, oid: MustOID(c.OID)}
		if c.ClearOID != "" {
			tr.clear = MustOID(c.ClearOID)
		}
		if c.Source != "" {
			if ip := net.ParseIP(c.Source); ip != nil {
				bits := 32
				if ip.To4() == nil {
					bits = 128
				}
				tr.source = &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}
			} else if _, ipn, err := net.ParseCIDR(c.Source); err == nil {
				tr.source = ipn
			}
		}
		r.rules = append(r.rules, tr)
		r.state[c.Key()] = &trapPoint{hold: c.Hold.D()}
	}
	return r, nil
}

// Meta describes the points the rules drive.
func (r *Receiver) Meta() []model.PointMeta {
	var out []model.PointMeta
	for _, tr := range r.rules {
		out = append(out, model.PointMeta{Key: tr.cfg.Key(), Name: tr.cfg.Name, Kind: model.KindBool, Historize: true})
	}
	return out
}

func (r *Receiver) params() *gosnmp.GoSNMP {
	g := &gosnmp.GoSNMP{Logger: r.glog, Version: gosnmp.Version2c}
	if len(r.cfg.Users) > 0 {
		table := gosnmp.NewSnmpV3SecurityParametersTable(r.glog)
		for i := range r.cfg.Users {
			u := r.cfg.Users[i]
			_ = table.Add(u.Name, usm(&u, r.root, r.glog))
		}
		g.TrapSecurityParametersTable = table
		// gosnmp authenticates v3 messages only on a v3 handle; v1 and
		// v2c traps are decoded by their own version field either way.
		g.Version, g.SecurityModel = gosnmp.Version3, gosnmp.UserSecurityModel
	}
	return g
}

// Start listens on every address and publishes the rule points every
// second until ctx ends.
func (r *Receiver) Start(ctx context.Context) error {
	for _, addr := range r.cfg.Listen {
		tl := gosnmp.NewTrapListener()
		tl.Params = r.params()
		tl.OnNewTrap = r.onTrap
		errc := make(chan error, 1)
		go func() { errc <- tl.Listen(addr) }()
		select {
		case <-tl.Listening():
		case err := <-errc:
			r.Close()
			return fmt.Errorf("snmp trap receiver %s: %w", addr, err)
		case <-time.After(5 * time.Second):
			r.Close()
			return fmt.Errorf("snmp trap receiver %s: did not start", addr)
		}
		r.mu.Lock()
		r.listeners = append(r.listeners, tl)
		r.mu.Unlock()
		r.log.Info("snmp trap receiver listening", "addr", addr)
	}
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				r.Close()
				return
			case now := <-t.C:
				r.publish(now)
			}
		}
	}()
	r.publish(r.now())
	return nil
}

// Close stops listening.
func (r *Receiver) Close() {
	r.mu.Lock()
	ls := r.listeners
	r.listeners = nil
	r.mu.Unlock()
	for _, l := range ls {
		l.Close()
	}
}

func (r *Receiver) allowed(ip net.IP) bool {
	if len(r.allow) == 0 {
		return true
	}
	for _, n := range r.allow {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// trapOID returns a notification's snmpTrapOID; for v1 traps it is built
// as RFC 3584 section 3.1 does.
func trapOID(p *gosnmp.SnmpPacket) OID {
	if p.Version == gosnmp.Version1 {
		if p.GenericTrap == 6 {
			if e, err := ParseOID(p.Enterprise); err == nil {
				return e.Append(0, uint32(p.SpecificTrap)) //nolint:gosec
			}
			return nil
		}
		return MustOID("1.3.6.1.6.3.1.1.5").Append(uint32(p.GenericTrap + 1)) //nolint:gosec
	}
	for _, v := range p.Variables {
		if o, err := ParseOID(v.Name); err == nil && Compare(o, OIDSnmpTrapOID) == 0 {
			if s, ok := v.Value.(string); ok {
				if t, err := ParseOID(s); err == nil {
					return t
				}
			}
		}
	}
	return nil
}

func (r *Receiver) onTrap(p *gosnmp.SnmpPacket, from *net.UDPAddr) {
	if from == nil || !r.allowed(from.IP) || !r.limiter.allow(from.IP.String()) {
		return
	}
	switch p.Version {
	case gosnmp.Version1, gosnmp.Version2c:
		ok := 0
		for _, c := range r.comms {
			ok |= subtle.ConstantTimeCompare([]byte(p.Community), c)
		}
		if ok != 1 {
			r.log.Debug("snmp trap with a wrong community dropped", "from", from.IP.String())
			return
		}
	case gosnmp.Version3:
		if p.MsgFlags&gosnmp.AuthNoPriv == 0 {
			return
		}
	default:
		return
	}
	oid := trapOID(p)
	if oid == nil {
		return
	}
	now := r.now()
	name := knownTraps[oid.String()]
	if name == "" {
		name = oid.String()
	}
	var vars []string
	for _, v := range p.Variables {
		o, _ := ParseOID(v.Name)
		if Compare(o, OIDSysUpTime) == 0 || Compare(o, OIDSnmpTrapOID) == 0 {
			continue
		}
		vars = append(vars, fmt.Sprintf("%s=%v", strings.TrimPrefix(v.Name, "."), printable(v)))
		if len(vars) == 8 {
			vars = append(vars, "…")
			break
		}
	}
	r.mu.Lock()
	r.received++
	matched := []string{}
	for _, tr := range r.rules {
		if tr.source != nil && !tr.source.Contains(from.IP) {
			continue
		}
		st := r.state[tr.cfg.Key()]
		switch {
		case Compare(oid, tr.oid) == 0:
			st.on, st.last = true, now
			matched = append(matched, tr.cfg.ID)
		case tr.clear != nil && Compare(oid, tr.clear) == 0:
			st.on = false
			matched = append(matched, tr.cfg.ID+" (clear)")
		}
	}
	r.mu.Unlock()
	if len(matched) > 0 {
		r.publish(now)
	}
	if r.journal != nil {
		msg := fmt.Sprintf("SNMP trap %s from %s", name, from.IP.String())
		if len(vars) > 0 {
			msg += ": " + strings.Join(vars, ", ")
		}
		data := map[string]any{"oid": oid.String(), "version": p.Version.String()}
		if len(matched) > 0 {
			data["rules"] = matched
		}
		r.journal.Post(journal.Event{Kind: journal.KindTrap, Severity: journal.Info, Source: from.IP.String(), Message: msg, Data: data})
	}
}

func printable(v gosnmp.SnmpPDU) any {
	switch x := v.Value.(type) {
	case []byte:
		s := string(x)
		for _, c := range s {
			if c < 32 && c != '\t' {
				return fmt.Sprintf("%x", x)
			}
		}
		return s
	}
	return v.Value
}

// publish refreshes the rule points, ending holds that ran out.
func (r *Receiver) publish(now time.Time) {
	r.mu.Lock()
	keys := make([]model.PointKey, 0, len(r.state))
	for k := range r.state {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]model.Sample, 0, len(keys))
	for _, k := range keys {
		st := r.state[k]
		if st.on && st.hold > 0 && now.Sub(st.last) > st.hold {
			st.on = false
		}
		out = append(out, model.Sample{Key: k, Value: model.Bool(st.on), Time: now, Quality: model.QualityGood})
	}
	r.mu.Unlock()
	r.hub.Publish(out)
}

// Received is the number of traps accepted since the start.
func (r *Receiver) Received() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.received
}
