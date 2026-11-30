package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/sntp"
)

const opsTemplate = `
site: { id: ops, name: Operations test, timezone: Europe/Lisbon }
server: { listen: ["127.0.0.1:0"] }
storage: { path: %s }
secrets_file: secrets.yaml
log: { level: warn }
poll: { interval: 200ms, stale_after: 700ms, comm_loss_after: 1s, command_ttl: 5s }
devices:
  - { id: room, driver: simulator, simulator: { profile: datacenter, zones: 1, seed: 3 } }
alarms:
  - { id: zone1-leak, name: Zone 1 water leak, point: room/zone1.leak, equals: { value: true, severity: critical } }
  - { id: zone1-door, name: Zone 1 door open, point: room/zone1.door, equals: { value: true, severity: warning } }
alarm_schedules:
  - id: doors-always
    name: Doors are ignored around the clock
    rules: ["zone*-door"]
    effect: ignore
    weekly: [{ days: [daily], from: "00:00", to: "24:00" }]
notifications:
  base_url: https://ems.example.lan/
  channels:
    - { id: hook, type: webhook, webhook: { url: "%s", signing_secret: hook } }
    - { id: sms, type: sms, dry_run: true, sms: { url: "https://sms.example.lan/send", to: ["+351910000000"] } }
  policies:
    - id: critical
      match: { severities: [critical] }
      notify_ack: true
      escalation: [{ after: 0s, channels: [hook, sms] }]
snmp:
  agent: { listen: ["127.0.0.1:0"], community_secrets: [snmp], location: Lab bench }
sntp:
  server: { listen: ["127.0.0.1:0"] }
`

func TestOperations(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var events []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Event string `json:"event"`
			Alarm struct {
				Key string `json:"key"`
			} `json:"alarm"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		events = append(events, b.Event+":"+b.Alarm.Key)
		mu.Unlock()
	}))
	defer hook.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte("secrets: { hook: k3y, snmp: lab-ro }\nbootstrap_admin: { username: admin, password: \"operations admin pw\" }\n"), 0o600))
	cfgPath := filepath.Join(dir, "config.yaml")
	must(os.WriteFile(cfgPath, []byte(fmt.Sprintf(opsTemplate, filepath.Join(dir, "db", "o.db"), hook.URL)), 0o644))
	cfg, err := config.Load(cfgPath)
	must(err)
	cfg.Auth.Argon2 = config.Argon2{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1}
	a, err := Build(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
	must(err)
	must(a.Start())
	defer a.Stop(5 * time.Second)
	c := newClient(t, "https://"+a.Bound()[0])
	c.login("admin", "operations admin pw")

	got := func(want string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range events {
			if e == want {
				return true
			}
		}
		return false
	}

	t.Run("the site keys are camelCase, as in the webhook body", func(t *testing.T) {
		var s struct {
			Site map[string]string `json:"site"`
			Apps []struct{ App, Path string }
		}
		c.do("GET", "/api/v1/site", nil, &s)
		if s.Site["id"] == "" || s.Site["timezone"] == "" || s.Apps == nil {
			t.Fatalf("%+v", s)
		}
	})

	t.Run("a critical alarm notifies, the acknowledgement too", func(t *testing.T) {
		var rec commandRecord
		c.do("POST", "/api/v1/commands", map[string]any{"action": "sim.inject", "target": "room", "sector": 1, "value": "leak", "confirm": true}, &rec)
		if rec.Status != "sent" {
			t.Fatalf("%+v", rec)
		}
		eventually(t, 10*time.Second, "webhook raise", func() bool { return got("raise:zone1-leak") })
		if code := c.do("POST", "/api/v1/alarms/zone1-leak/ack", map[string]string{"comment": "mopping"}, nil); code != 200 {
			t.Fatal(code)
		}
		eventually(t, 10*time.Second, "webhook ack", func() bool { return got("ack:zone1-leak") })
		var log []struct {
			Channel, Status, Event string
		}
		eventually(t, 5*time.Second, "notification log", func() bool {
			c.do("GET", "/api/v1/notifications?alarm=zone1-leak", nil, &log)
			sent, dry := 0, 0
			for _, l := range log {
				if l.Channel == "hook" && l.Status == "sent" {
					sent++
				}
				if l.Channel == "sms" && l.Status == "dry_run" {
					dry++
				}
			}
			return sent == 2 && dry == 2
		})
	})

	t.Run("an alarm schedule ignores the door", func(t *testing.T) {
		var rec commandRecord
		c.do("POST", "/api/v1/commands", map[string]any{"action": "sim.inject", "target": "room", "sector": 1, "value": "door_open", "confirm": true}, &rec)
		eventually(t, 5*time.Second, "door open", func() bool {
			p, _ := c.point("room/zone1.door")
			return string(p.Value) == "true"
		})
		time.Sleep(600 * time.Millisecond)
		var l struct {
			Alarms []struct{ Key string } `json:"alarms"`
		}
		c.do("GET", "/api/v1/alarms", nil, &l)
		for _, al := range l.Alarms {
			if al.Key == "zone1-door" {
				t.Fatal("an ignored alarm raised")
			}
		}
		var sch []struct {
			ID     string
			Active bool
		}
		c.do("GET", "/api/v1/schedules", nil, &sch)
		if len(sch) != 1 || !sch[0].Active {
			t.Fatalf("%+v", sch)
		}
	})

	t.Run("the audit chain verifies", func(t *testing.T) {
		time.Sleep(700 * time.Millisecond) // the journal writes every 500 ms
		var res struct {
			OK      bool
			Checked int
		}
		if code := c.do("GET", "/api/v1/audit/verify", nil, &res); code != 200 || !res.OK || res.Checked < 5 {
			t.Fatalf("%d %+v", code, res)
		}
	})

	t.Run("snmp and sntp answer", func(t *testing.T) {
		var sys struct {
			SNMPAgent struct {
				Addrs    []string
				EngineID string
			}
			SNTPServer struct{ Stratum int }
		}
		c.do("GET", "/api/v1/system", nil, &sys)
		if len(sys.SNMPAgent.Addrs) != 1 || sys.SNMPAgent.EngineID == "" {
			t.Fatalf("%+v", sys)
		}
		host, port, _ := net.SplitHostPort(sys.SNMPAgent.Addrs[0])
		p, _ := strconv.Atoi(port)
		g := &gosnmp.GoSNMP{Target: host, Port: uint16(p), Version: gosnmp.Version2c, Community: "lab-ro", Timeout: time.Second}
		must(g.Connect())
		defer g.Conn.Close()
		res, err := g.Get([]string{".1.3.6.1.2.1.1.6.0", ".1.3.6.1.4.1.67518.2.1.1.1.0"})
		must(err)
		if string(res.Variables[0].Value.([]byte)) != "Lab bench" || string(res.Variables[1].Value.([]byte)) != "ops" {
			t.Fatalf("%+v", res.Variables)
		}
		addrs := a.Services.SNTPServer.Addrs()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		r, err := sntp.Query(ctx, addrs[0])
		must(err)
		if r.Offset > time.Second || r.Offset < -time.Second {
			t.Fatalf("%+v", r)
		}
	})
}
