package snmp

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func freePort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func loadConfig(t *testing.T, extra string) *config.Config {
	t.Helper()
	dir := t.TempDir()
	secrets := "secrets:\n  ro: public-ro\n  trapc: trap-comm\n  auth: auth-passphrase-1\n  priv: priv-passphrase-1\n"
	if err := os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte(secrets), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse([]byte(`
site: { id: lab, name: Lab, timezone: UTC }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
secrets_file: secrets.yaml
`+extra), dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func openDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func testHub() *hub.Hub {
	h := hub.New()
	h.Describe(
		model.PointMeta{Key: "relay-a/ch1.voltage", Name: "PDU A voltage", Unit: "V", Kind: model.KindNumber, Historize: true},
		model.PointMeta{Key: "room/zone1.temperature", Name: "Zone 1 temperature", Unit: "°C", Kind: model.KindNumber, Historize: true},
		model.PointMeta{Key: "room/zone1.humidity", Name: "Zone 1 humidity", Unit: "%", Kind: model.KindNumber, Historize: true},
		model.PointMeta{Key: "room/zone1.leak", Name: "Zone 1 leak", Kind: model.KindBool, Historize: true},
		model.PointMeta{Key: "dc/bus.band", Name: "Bus band", Kind: model.KindString},
	)
	now := time.Now()
	h.Publish([]model.Sample{
		{Key: "relay-a/ch1.voltage", Value: model.Number(231.47), Time: now, Quality: model.QualityGood},
		{Key: "room/zone1.temperature", Value: model.Number(22.54), Time: now, Quality: model.QualityGood},
		{Key: "room/zone1.humidity", Value: model.Number(47.6), Time: now, Quality: model.QualityStale},
		{Key: "room/zone1.leak", Value: model.Bool(false), Time: now, Quality: model.QualityGood},
		{Key: "dc/bus.band", Value: model.String("normal"), Time: now, Quality: model.QualitySimulated},
	})
	return h
}

func startAgent(t *testing.T) (*Agent, *config.Config) {
	t.Helper()
	cfg := loadConfig(t, `
snmp:
  agent:
    listen: ["127.0.0.1:0"]
    community_secrets: [ro]
    users: [{ name: nms, auth: sha256, auth_secret: auth, priv: aes, priv_secret: priv }]
    contact: noc@example.com
    location: Room 1
`)
	h := testHub()
	eng := alarm.NewEngine(nil, nil, nil, quiet(), nil)
	a, err := NewAgent(context.Background(), Sources{Config: cfg, Hub: h, Alarms: eng, Version: "test",
		Interval: func(string) time.Duration { return time.Second }}, openDB(t), quiet())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return a, cfg
}

func client(t *testing.T, addr string, v gosnmp.SnmpVersion, setup ...func(*gosnmp.GoSNMP)) *gosnmp.GoSNMP {
	t.Helper()
	host, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	g := &gosnmp.GoSNMP{Target: host, Port: uint16(p), Version: v, Timeout: 700 * time.Millisecond, Retries: 0, MaxOids: 20, Community: "public-ro"}
	for _, f := range setup {
		f(g)
	}
	if err := g.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Conn.Close() })
	return g
}

func TestAgentV2c(t *testing.T) {
	a, _ := startAgent(t)
	g := client(t, a.Addrs()[0], gosnmp.Version2c)
	res, err := g.Get([]string{".1.3.6.1.2.1.1.1.0", ".1.3.6.1.2.1.1.2.0", ".1.3.6.1.2.1.1.5.0", ".1.3.6.1.2.1.1.9.0"})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Variables[0].Value.([]byte)) != "dc-ems test, Lab" || res.Variables[1].Value.(string) != ".1.3.6.1.4.1.67518.2.3.1" ||
		string(res.Variables[2].Value.([]byte)) != "lab" || res.Variables[3].Type != gosnmp.NoSuchObject {
		t.Fatalf("%+v", res.Variables)
	}
	// ENTITY-SENSOR-MIB: the temperature in tenths of °C, the stale
	// humidity unavailable, the text point absent.
	sensors := map[string]gosnmp.SnmpPDU{}
	if err := g.Walk(".1.3.6.1.2.1.99.1.1.1", func(p gosnmp.SnmpPDU) error {
		sensors[p.Name] = p
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	if err := g.BulkWalk(".1.3.6.1.4.1.67518.2.1.2.1.2", func(p gosnmp.SnmpPDU) error {
		idx := p.Name[strings.LastIndex(p.Name, ".")+1:]
		names[string(p.Value.([]byte))] = idx
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(names) != 5 {
		t.Fatalf("%v", names)
	}
	val := func(col, key string) gosnmp.SnmpPDU {
		return sensors[".1.3.6.1.2.1.99.1.1.1."+col+"."+names[key]]
	}
	if v := val("1", "room/zone1.temperature"); v.Value != 8 { // celsius
		t.Fatalf("type %+v", v)
	}
	if v := val("4", "room/zone1.temperature"); v.Value != 225 {
		t.Fatalf("value %+v", v)
	}
	if v := val("5", "room/zone1.humidity"); v.Value != 2 { // unavailable: stale
		t.Fatalf("status %+v", v)
	}
	if v := val("1", "relay-a/ch1.voltage"); v.Value != 3 { // voltsAC
		t.Fatalf("type %+v", v)
	}
	if v := val("4", "room/zone1.leak"); v.Value != 2 { // truthvalue false
		t.Fatalf("leak %+v", v)
	}
	if _, ok := sensors[".1.3.6.1.2.1.99.1.1.1.1."+names["dc/bus.band"]]; ok {
		t.Fatal("a text point became a sensor")
	}
	// The point table has the exact text.
	res, err = g.Get([]string{".1.3.6.1.4.1.67518.2.1.2.1.5." + names["dc/bus.band"], ".1.3.6.1.4.1.67518.2.1.2.1.7." + names["dc/bus.band"]})
	if err != nil || string(res.Variables[0].Value.([]byte)) != "normal" || res.Variables[1].Value != 4 {
		t.Fatalf("%v %+v", err, res)
	}
	// Writes are refused.
	set, err := g.Set([]gosnmp.SnmpPDU{{Name: ".1.3.6.1.2.1.1.5.0", Type: gosnmp.OctetString, Value: "x"}})
	if err != nil || set.Error != gosnmp.NotWritable {
		t.Fatalf("%v %+v", err, set)
	}
}

func TestAgentRefusesWrongCommunity(t *testing.T) {
	a, _ := startAgent(t)
	g := client(t, a.Addrs()[0], gosnmp.Version2c)
	g.Community = "guess"
	if _, err := g.Get([]string{".1.3.6.1.2.1.1.1.0"}); err == nil {
		t.Fatal("answered a wrong community")
	}
}

func v3client(t *testing.T, addr, auth, priv string) *gosnmp.GoSNMP {
	return client(t, addr, gosnmp.Version3, func(g *gosnmp.GoSNMP) {
		g.SecurityModel, g.MsgFlags = gosnmp.UserSecurityModel, gosnmp.AuthPriv
		g.SecurityParameters = &gosnmp.UsmSecurityParameters{UserName: "nms", AuthenticationProtocol: gosnmp.SHA256,
			AuthenticationPassphrase: auth, PrivacyProtocol: gosnmp.AES, PrivacyPassphrase: priv}
	})
}

func TestAgentV3(t *testing.T) {
	a, _ := startAgent(t)
	g := v3client(t, a.Addrs()[0], "auth-passphrase-1", "priv-passphrase-1")
	res, err := g.Get([]string{".1.3.6.1.2.1.1.6.0"})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Variables[0].Value.([]byte)) != "Room 1" {
		t.Fatalf("%+v", res.Variables)
	}
	var n int
	if err := g.BulkWalk(".1.3.6.1.4.1.67518.2.1.1", func(gosnmp.SnmpPDU) error { n++; return nil }); err != nil || n != 9 {
		t.Fatal(n, err)
	}
	bad := v3client(t, a.Addrs()[0], "wrong-passphrase", "priv-passphrase-1")
	if _, err := bad.Get([]string{".1.3.6.1.2.1.1.6.0"}); err == nil {
		t.Fatal("answered a wrong passphrase")
	}
}

func TestStaticAgentAndBulk(t *testing.T) {
	objs := map[string]Object{}
	for i := 1; i <= 300; i++ {
		objs["1.3.6.1.4.1.99999.1."+strconv.Itoa(i)] = Object{Type: gosnmp.Integer, Value: i}
	}
	s := NewStaticAgent("127.0.0.1:0", "public-ro", objs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	g := client(t, s.Addrs()[0], gosnmp.Version2c)
	var n int
	if err := g.BulkWalk(".1.3.6.1.4.1.99999", func(gosnmp.SnmpPDU) error { n++; return nil }); err != nil || n != 300 {
		t.Fatal(n, err)
	}
}

func TestTrapReceiverAndSender(t *testing.T) {
	port := freePort(t)
	cfg := loadConfig(t, `
snmp:
  traps:
    listen: ["127.0.0.1:`+strconv.Itoa(port)+`"]
    community_secrets: [trapc]
    users: [{ name: ups, auth: sha, auth_secret: auth, priv: aes, priv_secret: priv }]
    rules:
      - { id: ups-a-on-battery, name: UPS A on battery, oid: 1.3.6.1.2.1.33.2.1, hold: 200ms }
      - { id: dc-ems-alarm, oid: 1.3.6.1.4.1.67518.2.0.1, clear_oid: 1.3.6.1.4.1.67518.2.0.2, point: snmp/peer.alarm }
`)
	h := hub.New()
	d := openDB(t)
	j := journal.New(d, quiet())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go j.Run(ctx)
	r, err := NewReceiver(cfg, h, j, quiet())
	if err != nil {
		t.Fatal(err)
	}
	h.Describe(r.Meta()...)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	send := func(g *gosnmp.GoSNMP, oid string) {
		t.Helper()
		g.Target, g.Port, g.Timeout = "127.0.0.1", uint16(port), time.Second
		if err := g.Connect(); err != nil {
			t.Fatal(err)
		}
		defer g.Conn.Close()
		_, err := g.SendTrap(gosnmp.SnmpTrap{Variables: []gosnmp.SnmpPDU{
			{Name: OIDSnmpTrapOID.Dotted(), Type: gosnmp.ObjectIdentifier, Value: oid},
			{Name: ".1.3.6.1.2.1.33.1.2.3.0", Type: gosnmp.Integer, Value: 12},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(k model.PointKey, want bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if s, ok := h.Get(k); ok && s.Value.IsTrue() == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s never became %v", k, want)
	}
	// A wrong community is dropped.
	send(&gosnmp.GoSNMP{Version: gosnmp.Version2c, Community: "nope"}, ".1.3.6.1.2.1.33.2.1")
	time.Sleep(100 * time.Millisecond)
	if s, _ := h.Get("snmp/trap.ups-a-on-battery"); s.Value.IsTrue() {
		t.Fatal("a trap with a wrong community counted")
	}
	send(&gosnmp.GoSNMP{Version: gosnmp.Version2c, Community: "trap-comm"}, ".1.3.6.1.2.1.33.2.1")
	waitFor("snmp/trap.ups-a-on-battery", true)
	// The hold ends it.
	waitFor("snmp/trap.ups-a-on-battery", false)

	// SNMPv3 traps from a user with authPriv.
	v3 := &gosnmp.GoSNMP{Version: gosnmp.Version3, SecurityModel: gosnmp.UserSecurityModel, MsgFlags: gosnmp.AuthPriv,
		SecurityParameters: &gosnmp.UsmSecurityParameters{UserName: "ups", AuthenticationProtocol: gosnmp.SHA,
			AuthenticationPassphrase: "auth-passphrase-1", PrivacyProtocol: gosnmp.AES, PrivacyPassphrase: "priv-passphrase-1",
			AuthoritativeEngineID: "\x80\x00\x1f\x88\x80abcdefgh", AuthoritativeEngineBoots: 1, AuthoritativeEngineTime: 10}}
	send(v3, ".1.3.6.1.2.1.33.2.1")
	waitFor("snmp/trap.ups-a-on-battery", true)

	// Our own trap channel drives the clear_oid rule.
	engine, err := LoadEngine(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	ch := &config.SNMPTrapChannel{Target: "127.0.0.1:" + strconv.Itoa(port), Version: "v2c", CommunitySecret: "trapc"}
	ts, err := NewTrapSender(ch, cfg, engine)
	if err != nil {
		t.Fatal(err)
	}
	v := model.Bool(true)
	al := &alarm.Alarm{ID: 3, Key: "zone1-leak", Name: "Zone 1 leak", Severity: alarm.Critical, Message: "leak", Point: "room/zone1.leak", Value: &v}
	if _, err := ts.Send(ctx, &notification.Message{Event: notification.EventRaise, Alarm: al, Site: cfg.Site}); err != nil {
		t.Fatal(err)
	}
	waitFor("snmp/peer.alarm", true)
	if _, err := ts.Send(ctx, &notification.Message{Event: notification.EventClear, Alarm: al, Site: cfg.Site}); err != nil {
		t.Fatal(err)
	}
	waitFor("snmp/peer.alarm", false)
	// And over SNMPv3, from the engine the agent uses.
	ch3 := &config.SNMPTrapChannel{Target: ch.Target, Version: "v3",
		User: &config.SNMPUser{Name: "ups", Auth: "sha", AuthSecret: "auth", Priv: "aes", PrivSecret: "priv"}}
	ts3, err := NewTrapSender(ch3, cfg, engine)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts3.Send(ctx, &notification.Message{Event: notification.EventRaise, Alarm: al, Site: cfg.Site}); err != nil {
		t.Fatal(err)
	}
	waitFor("snmp/peer.alarm", true)
	if _, err := ts.Send(ctx, &notification.Message{Event: notification.EventClear, Alarm: al, Site: cfg.Site}); err != nil {
		t.Fatal(err)
	}
	waitFor("snmp/peer.alarm", false)
	time.Sleep(600 * time.Millisecond)
	evs, err := j.List(ctx, journal.Filter{Kinds: []string{journal.KindTrap}})
	if err != nil || len(evs) != 6 || !strings.Contains(evs[5].Message, "upsTrapOnBattery from 127.0.0.1") {
		t.Fatalf("%v %+v", err, evs)
	}
}
