package snmp

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

// Agent is the read-only SNMP agent.
type Agent struct {
	cfg     *config.SNMPAgent
	root    *config.Config
	log     *slog.Logger
	engine  *Engine
	build   *builder
	allow   []*net.IPNet
	comms   [][]byte
	users   map[string]config.SNMPUser
	v3      *gosnmp.GoSNMP // decodes authenticated requests
	probe   *gosnmp.GoSNMP // decodes discovery probes
	v2      *gosnmp.GoSNMP
	salt    *salt
	glog    gosnmp.Logger
	limiter *limiter
	static  interface{ current() *tree }

	mu    sync.Mutex
	conns []*net.UDPConn
	wg    sync.WaitGroup
}

// NewAgent prepares the agent; Start opens its sockets.
func NewAgent(ctx context.Context, src Sources, d *db.DB, log *slog.Logger) (*Agent, error) {
	cfg := src.Config.SNMP.Agent
	engine := src.Engine
	if engine == nil {
		var err error
		if engine, err = LoadEngine(ctx, d); err != nil {
			return nil, err
		}
	}
	ix, err := newIndexer(ctx, d)
	if err != nil {
		return nil, err
	}
	a := &Agent{cfg: cfg, root: src.Config, log: log, engine: engine, build: &builder{src: src, engine: engine, ix: ix},
		users: map[string]config.SNMPUser{}, salt: newSalt(), limiter: newLimiter(200, 400)}
	a.glog = gosnmp.NewLogger(quietLogger())
	for _, n := range cfg.Allow {
		if _, ipn, err := net.ParseCIDR(n); err == nil {
			a.allow = append(a.allow, ipn)
		}
	}
	for _, s := range cfg.CommunitySecrets {
		if c := src.Config.Secret(s); c != "" {
			a.comms = append(a.comms, []byte(c))
		}
	}
	a.v2 = &gosnmp.GoSNMP{Version: gosnmp.Version2c, Logger: a.glog}
	a.probe = &gosnmp.GoSNMP{Version: gosnmp.Version3, SecurityModel: gosnmp.UserSecurityModel, Logger: a.glog,
		SecurityParameters: &gosnmp.UsmSecurityParameters{Logger: a.glog}}
	if len(cfg.Users) > 0 {
		table := gosnmp.NewSnmpV3SecurityParametersTable(a.glog)
		for i := range cfg.Users {
			u := cfg.Users[i]
			a.users[u.Name] = u
			sp := usm(&u, src.Config, a.glog)
			sp.AuthoritativeEngineID = engine.ID
			if err := table.Add(u.Name, sp); err != nil {
				return nil, err
			}
		}
		a.v3 = &gosnmp.GoSNMP{Version: gosnmp.Version3, SecurityModel: gosnmp.UserSecurityModel, Logger: a.glog}
		a.v3.SetTrapSecurityParametersTable(table)
	}
	return a, nil
}

func quietLogger() *log.Logger { return log.New(io.Discard, "", 0) }

// EngineID returns the agent's engine ID in hex, for manager configs.
func (a *Agent) EngineID() string { return fmt.Sprintf("%x", a.engine.ID) }

// Start opens the listen sockets and serves until ctx ends.
func (a *Agent) Start(ctx context.Context) error {
	for _, l := range a.cfg.Listen {
		addr, err := net.ResolveUDPAddr("udp", l)
		if err != nil {
			a.Close()
			return err
		}
		c, err := net.ListenUDP("udp", addr)
		if err != nil {
			a.Close()
			return fmt.Errorf("snmp agent: %w", err)
		}
		a.mu.Lock()
		a.conns = append(a.conns, c)
		a.mu.Unlock()
		a.wg.Add(1)
		go a.serve(c)
		if a.engine != nil {
			a.log.Info("snmp agent listening", "addr", c.LocalAddr().String(), "engine_id", a.EngineID())
		}
	}
	go func() {
		<-ctx.Done()
		a.Close()
	}()
	return nil
}

// Addrs returns the bound addresses.
func (a *Agent) Addrs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, c := range a.conns {
		out = append(out, c.LocalAddr().String())
	}
	return out
}

// Close stops serving.
func (a *Agent) Close() {
	a.mu.Lock()
	for _, c := range a.conns {
		_ = c.Close()
	}
	a.conns = nil
	a.mu.Unlock()
	a.wg.Wait()
}

func (a *Agent) allowed(ip net.IP) bool {
	if len(a.allow) == 0 {
		return true
	}
	for _, n := range a.allow {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (a *Agent) serve(c *net.UDPConn) {
	defer a.wg.Done()
	buf := make([]byte, 65535)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if !a.allowed(from.IP) || !a.limiter.allow(from.IP.String()) {
			continue
		}
		msg := make([]byte, n)
		copy(msg, buf[:n])
		out, err := a.handle(msg)
		if err != nil {
			a.log.Debug("snmp request dropped", "from", from.String(), "err", err)
			continue
		}
		if out != nil {
			_, _ = c.WriteToUDP(out, from)
		}
	}
}

// version reads the message version without decoding the rest.
func version(msg []byte) (int, error) {
	// SEQUENCE, length, INTEGER 1 byte.
	if len(msg) < 5 || msg[0] != 0x30 {
		return 0, errors.New("not an SNMP message")
	}
	i := 1
	if msg[i]&0x80 != 0 {
		i += int(msg[i]&0x7f) + 1
	} else {
		i++
	}
	if i+2 >= len(msg) || msg[i] != 0x02 || msg[i+1] != 1 {
		return 0, errors.New("not an SNMP message")
	}
	return int(msg[i+2]), nil
}

func (a *Agent) handle(msg []byte) ([]byte, error) {
	v, err := version(msg)
	if err != nil {
		return nil, err
	}
	switch v {
	case 1: // v2c
		if len(a.comms) == 0 {
			return nil, errors.New("v2c is not enabled")
		}
		pk, err := a.v2.UnmarshalTrap(msg, false)
		if err != nil {
			return nil, err
		}
		if !a.community(pk.Community) {
			return nil, errors.New("wrong community")
		}
		resp := &gosnmp.SnmpPacket{Version: gosnmp.Version2c, Community: pk.Community, PDUType: gosnmp.GetResponse,
			RequestID: pk.RequestID, Logger: a.glog}
		a.answer(pk, resp)
		return a.marshal(resp, pk)
	case 3:
		return a.handleV3(msg)
	}
	return nil, fmt.Errorf("SNMP version %d is not served (v2c and v3 are)", v)
}

func (a *Agent) community(c string) bool {
	ok := 0
	for _, want := range a.comms {
		ok |= subtle.ConstantTimeCompare([]byte(c), want)
	}
	return ok == 1
}

// RFC 3414 counters reported in Report PDUs.
var (
	usmStatsNotInTimeWindows = MustOID("1.3.6.1.6.3.15.1.1.2.0")
	usmStatsUnknownEngineIDs = MustOID("1.3.6.1.6.3.15.1.1.4.0")
)

func (a *Agent) handleV3(msg []byte) ([]byte, error) {
	if pk, err := a.probe.UnmarshalTrap(msg, true); err == nil {
		if sp, ok := pk.SecurityParameters.(*gosnmp.UsmSecurityParameters); ok && sp.UserName == "" && sp.AuthoritativeEngineID == "" {
			// Discovery (RFC 3414 section 4): tell the engine ID, boots
			// and time.
			return a.report(pk, usmStatsUnknownEngineIDs, nil)
		}
	}
	if a.v3 == nil {
		return nil, errors.New("v3 is not enabled")
	}
	pk, err := a.v3.UnmarshalTrap(msg, true)
	if err != nil {
		return nil, err
	}
	sp, ok := pk.SecurityParameters.(*gosnmp.UsmSecurityParameters)
	if !ok {
		return nil, errors.New("not a USM message")
	}
	u, ok := a.users[sp.UserName]
	if !ok {
		return nil, errors.New("unknown user")
	}
	if pk.MsgFlags&gosnmp.AuthNoPriv == 0 {
		return nil, errors.New("unauthenticated v3 request")
	}
	if pk.MsgFlags&gosnmp.AuthPriv != gosnmp.AuthPriv && u.Priv != "none" {
		return nil, errors.New("the user must use privacy")
	}
	if sp.AuthoritativeEngineID != a.engine.ID {
		return a.report(pk, usmStatsUnknownEngineIDs, nil)
	}
	// RFC 3414 section 3.2.7: the request must be within 150 s of the
	// engine's time in the same boot.
	now := a.engine.Time()
	if sp.AuthoritativeEngineBoots != a.engine.Boots || diff(sp.AuthoritativeEngineTime, now) > 150 {
		return a.report(pk, usmStatsNotInTimeWindows, &u)
	}
	resp := a.v3Packet(pk, &u, gosnmp.GetResponse, pk.MsgFlags&^gosnmp.Reportable)
	a.answer(pk, resp)
	return a.marshal(resp, pk)
}

func diff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

func (a *Agent) v3Packet(req *gosnmp.SnmpPacket, u *config.SNMPUser, typ gosnmp.PDUType, flags gosnmp.SnmpV3MsgFlags) *gosnmp.SnmpPacket {
	sp := &gosnmp.UsmSecurityParameters{AuthoritativeEngineID: a.engine.ID, AuthoritativeEngineBoots: a.engine.Boots,
		AuthoritativeEngineTime: a.engine.Time(), Logger: a.glog}
	if u != nil {
		user := usm(u, a.root, a.glog)
		sp.UserName, sp.AuthenticationProtocol, sp.AuthenticationPassphrase = user.UserName, user.AuthenticationProtocol, user.AuthenticationPassphrase
		sp.PrivacyProtocol, sp.PrivacyPassphrase = user.PrivacyProtocol, user.PrivacyPassphrase
		if flags&gosnmp.AuthPriv == gosnmp.AuthNoPriv {
			sp.PrivacyProtocol, sp.PrivacyPassphrase = gosnmp.NoPriv, ""
		}
		_ = sp.InitSecurityKeys()
		if flags&gosnmp.AuthPriv == gosnmp.AuthPriv {
			sp.PrivacyParameters = a.salt.next()
		}
	} else {
		flags = gosnmp.NoAuthNoPriv
	}
	return &gosnmp.SnmpPacket{Version: gosnmp.Version3, MsgFlags: flags, SecurityModel: gosnmp.UserSecurityModel,
		SecurityParameters: sp, PDUType: typ, MsgID: req.MsgID, RequestID: req.RequestID, MsgMaxSize: 65507,
		ContextEngineID: a.engine.ID, ContextName: req.ContextName, Logger: a.glog}
}

// report answers with a Report PDU carrying one usmStats counter.
func (a *Agent) report(req *gosnmp.SnmpPacket, counter OID, u *config.SNMPUser) ([]byte, error) {
	flags := gosnmp.NoAuthNoPriv
	if u != nil {
		flags = gosnmp.AuthNoPriv
	}
	resp := a.v3Packet(req, u, gosnmp.Report, flags)
	resp.Variables = []gosnmp.SnmpPDU{{Name: counter.Dotted(), Type: gosnmp.Counter32, Value: uint32(1)}}
	return resp.MarshalMsg()
}

// Error statuses (RFC 3416).
const (
	errTooBig      = 1
	errNotWritable = 17
	errGenErr      = 5
)

// answer fills the response's variables for a request.
func (a *Agent) answer(req, resp *gosnmp.SnmpPacket) {
	var t *tree
	if a.static != nil {
		t = a.static.current()
	} else {
		t = a.build.current()
	}
	switch req.PDUType {
	case gosnmp.GetRequest:
		for _, v := range req.Variables {
			o, err := ParseOID(v.Name)
			if err != nil {
				resp.Variables = append(resp.Variables, gosnmp.SnmpPDU{Name: v.Name, Type: gosnmp.NoSuchObject})
				continue
			}
			if vb, ok := t.get(o); ok {
				resp.Variables = append(resp.Variables, vb.pdu())
			} else {
				resp.Variables = append(resp.Variables, gosnmp.SnmpPDU{Name: v.Name, Type: gosnmp.NoSuchObject})
			}
		}
	case gosnmp.GetNextRequest:
		for _, v := range req.Variables {
			resp.Variables = append(resp.Variables, a.nextPDU(t, v.Name))
		}
	case gosnmp.GetBulkRequest:
		nonRep := min(int(req.NonRepeaters), len(req.Variables))
		maxRep := min(int(req.MaxRepetitions), 64)
		for _, v := range req.Variables[:nonRep] {
			resp.Variables = append(resp.Variables, a.nextPDU(t, v.Name))
		}
		names := make([]string, 0, len(req.Variables)-nonRep)
		for _, v := range req.Variables[nonRep:] {
			names = append(names, v.Name)
		}
		for r := 0; r < maxRep && len(names) > 0 && len(resp.Variables) < 512; r++ {
			end := true
			for i, n := range names {
				p := a.nextPDU(t, n)
				resp.Variables = append(resp.Variables, p)
				names[i] = p.Name
				if p.Type != gosnmp.EndOfMibView {
					end = false
				}
			}
			if end {
				break
			}
		}
	case gosnmp.SetRequest:
		resp.Error, resp.ErrorIndex = errNotWritable, 1
		resp.Variables = req.Variables
	default:
		resp.Error = errGenErr
		resp.Variables = req.Variables
	}
}

func (a *Agent) nextPDU(t *tree, name string) gosnmp.SnmpPDU {
	o, err := ParseOID(name)
	if err != nil {
		return gosnmp.SnmpPDU{Name: name, Type: gosnmp.EndOfMibView}
	}
	vb, ok := t.next(o)
	if !ok {
		return gosnmp.SnmpPDU{Name: name, Type: gosnmp.EndOfMibView}
	}
	return vb.pdu()
}

// marshal encodes the response, trimming a bulk answer that grew too
// large for one datagram, or answering tooBig.
func (a *Agent) marshal(resp, req *gosnmp.SnmpPacket) ([]byte, error) {
	limit := 65000
	if req.MsgMaxSize > 484 && int(req.MsgMaxSize) < limit {
		limit = int(req.MsgMaxSize) - 100
	}
	for {
		out, err := resp.MarshalMsg()
		if err != nil {
			return nil, err
		}
		if len(out) <= limit {
			return out, nil
		}
		if req.PDUType == gosnmp.GetBulkRequest && len(resp.Variables) > 1 {
			resp.Variables = resp.Variables[:len(resp.Variables)/2]
			continue
		}
		resp.Error, resp.Variables = errTooBig, nil
	}
}

// limiter is a per-source token bucket.
type limiter struct {
	mu    sync.Mutex
	rate  float64
	burst float64
	b     map[string]*bucket
}

type bucket struct {
	tokens float64
	at     time.Time
}

func newLimiter(rate, burst float64) *limiter {
	return &limiter{rate: rate, burst: burst, b: map[string]*bucket{}}
}

func (l *limiter) allow(src string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	bk := l.b[src]
	if bk == nil {
		if len(l.b) > 4096 {
			l.b = map[string]*bucket{}
		}
		bk = &bucket{tokens: l.burst, at: now}
		l.b[src] = bk
	}
	bk.tokens = min(l.burst, bk.tokens+now.Sub(bk.at).Seconds()*l.rate)
	bk.at = now
	if bk.tokens < 1 {
		return false
	}
	bk.tokens--
	return true
}
