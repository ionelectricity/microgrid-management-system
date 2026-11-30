package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/modbussim"
	"github.com/sampaio96/modsecur-ems/backend/pkg/ionlan/ionlantest"
)

// The integration test runs the whole service against three devices: the
// DC bus simulator, a Modbus TCP environment sensor (an in-process Modbus
// server with the register map from the dc-ems landing page) and a fake iON
// Smart Relay that answers like the HANbreaker firmware.

const envMap = `
model: Environment sensor (register map from the dc-ems landing page)
points:
  - { quantity: inlet_temp, name: Inlet temperature, register: 40001, type: float32, unit: "°C" }
  - { quantity: humidity, name: Relative humidity, register: 40003, type: float32, unit: "%" }
  - { quantity: diff_pressure, name: Differential pressure, register: 40005, type: float32, unit: "Pa" }
`

const cfgTemplate = `
site: { id: it, name: Integration test, timezone: Europe/Lisbon }
server: { listen: ["127.0.0.1:0"] }
storage: { path: %s }
secrets_file: secrets.yaml
log: { level: warn }
poll: { interval: 200ms, stale_after: 700ms, comm_loss_after: 1s, command_ttl: 5s }
devices:
  - { id: dcsim, driver: simulator, simulator: { profile: dcbus, sectors: 2, seed: 1 } }
  - { id: envsensor, driver: modbus, modbus: { url: "%s", unit_id: 1, map: env.yaml } }
  - id: relay
    driver: ionlan
    ionlan: { url: "%s", passcode_secret: relay, insecure_skip_verify: true }
dcgrid:
  bus: { device: dcsim }
  insulation: { warning: 500, critical: 100 }
  sectors:
    - { id: s1, name: Sector 1, device: dcsim, index: 1 }
envmon:
  zones:
    - { id: cold, name: Cold aisle, kind: cold_aisle, temperature: envsensor/inlet_temp, humidity: envsensor/humidity }
alarms:
  - { id: inlet-temp, name: Inlet temperature, point: envsensor/inlet_temp, high: { warning: 27, critical: 32 }, deadband: 0.5 }
floorplans:
  - id: room
    name: Room
    image: room.svg
    width: 100
    height: 50
    markers:
      - { x: 10, y: 20, label: Inlet, points: [envsensor/inlet_temp] }
      - { x: 90, y: 40, label: Relay, device: relay }
`

type client struct {
	t    *testing.T
	base string
	http *http.Client
	csrf string
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: base, http: &http.Client{Jar: jar, Timeout: 15 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}}
}

func (c *client) do(method, path string, body any, out any) int {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			c.t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
	return resp.StatusCode
}

func (c *client) login(user, pw string) {
	c.t.Helper()
	var me struct {
		CSRFToken string `json:"csrfToken"`
	}
	if code := c.do("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": pw}, &me); code != 200 {
		c.t.Fatalf("login %s: %d", user, code)
	}
	c.csrf = me.CSRFToken
}

type point struct {
	Key     string          `json:"key"`
	Value   json.RawMessage `json:"value"`
	Quality string          `json:"quality"`
}

func (c *client) point(key string) (point, bool) {
	var res struct {
		Points []point `json:"points"`
	}
	c.do("GET", "/api/v1/points?keys="+url.QueryEscape(key), nil, &res)
	if len(res.Points) == 0 {
		return point{}, false
	}
	return res.Points[0], true
}

func eventually(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

type commandRecord struct {
	ID      int64  `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
}

func TestIntegration(t *testing.T) {
	dir := t.TempDir()
	mb, err := modbussim.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer mb.Stop()
	mb.SetHolding(0, modbussim.Float32(22.5)...)
	mb.SetHolding(2, modbussim.Float32(45)...)
	mb.SetHolding(4, modbussim.Float32(11.2)...)
	relay := ionlantest.New("01234567")
	defer relay.Close()

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "env.yaml"), []byte(envMap), 0o644))
	must(os.WriteFile(filepath.Join(dir, "room.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 50"><rect width="100" height="50"/></svg>`), 0o644))
	must(os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte("secrets: { relay: \"01234567\" }\nbootstrap_admin: { username: admin, password: \"integration admin pw\" }\n"), 0o600))
	cfgPath := filepath.Join(dir, "config.yaml")
	must(os.WriteFile(cfgPath, []byte(fmt.Sprintf(cfgTemplate, filepath.Join(dir, "db", "t.db"), mb.URL, relay.URL())), 0o644))
	cfg, err := config.Load(cfgPath)
	must(err)
	cfg.Auth.Argon2 = config.Argon2{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := Build(context.Background(), cfg, log, "test")
	must(err)
	must(a.Start())
	defer a.Stop(5 * time.Second)
	base := "https://" + a.Bound()[0]
	admin := newClient(t, base)

	// Health turns ok once every device has answered.
	eventually(t, 10*time.Second, "all devices ok", func() bool {
		var h struct {
			Status  string         `json:"status"`
			Devices map[string]int `json:"devices"`
		}
		admin.do("GET", "/health", nil, &h)
		return h.Status == "ok" && h.Devices["ok"] == 3
	})

	// Everything else needs a session.
	if code := admin.do("GET", "/api/v1/points", nil, nil); code != 401 {
		t.Fatalf("points without a session: %d", code)
	}
	admin.login("admin", "integration admin pw")

	t.Run("live values carry their quality", func(t *testing.T) {
		eventually(t, 5*time.Second, "values", func() bool {
			temp, ok1 := admin.point("envsensor/inlet_temp")
			dew, ok2 := admin.point("env/cold.dew_point")
			volt, ok3 := admin.point("relay/ch1.voltage")
			bus, ok4 := admin.point("dcsim/bus.voltage")
			return ok1 && ok2 && ok3 && ok4 && string(temp.Value) == "22.5" && temp.Quality == "good" &&
				dew.Quality == "good" && volt.Quality == "good" && string(volt.Value) == "231.4" && bus.Quality == "simulated"
		})
	})

	t.Run("websocket sends a snapshot, then deltas", func(t *testing.T) {
		u, _ := url.Parse(base)
		hdr := http.Header{}
		for _, ck := range admin.http.Jar.Cookies(u) {
			hdr.Add("Cookie", ck.Name+"="+ck.Value)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "wss://"+u.Host+"/api/v1/ws", &websocket.DialOptions{HTTPClient: admin.http, HTTPHeader: hdr})
		if err != nil {
			t.Fatal(err)
		}
		defer ws.CloseNow()
		seen := map[string]bool{}
		for !(seen["hello"] && seen["snapshot"] && seen["delta"]) {
			_, data, err := ws.Read(ctx)
			if err != nil {
				t.Fatalf("read: %v (seen %v)", err, seen)
			}
			var m struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(data, &m)
			seen[m.Type] = true
		}
		// JSON-RPC over the socket.
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":7,"method":"dc.get"}`))
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
			}
			if json.Unmarshal(data, &m) == nil && m.ID == 7 {
				if !strings.Contains(string(m.Result), `"variant":540`) {
					t.Fatalf("rpc result: %s", m.Result)
				}
				break
			}
		}
	})

	t.Run("relay command is confirmed by the device", func(t *testing.T) {
		var rec commandRecord
		admin.do("POST", "/api/v1/commands", map[string]any{"action": "relay.set", "target": "relay", "channel": 3, "value": true, "confirm": true, "reason": "test"}, &rec)
		if rec.Status != "confirmed" || !relay.Position(3) {
			t.Fatalf("relay.set: %+v, position %v", rec, relay.Position(3))
		}
		// Opposite commands to one group are the device's to refuse, but
		// the backend sends one channel at a time, so the group follows.
		admin.do("POST", "/api/v1/commands", map[string]any{"action": "relay.set", "target": "relay", "group": 1, "value": true, "confirm": true}, &rec)
		if rec.Status != "confirmed" || !relay.Position(1) || !relay.Position(2) {
			t.Fatalf("group command: %+v", rec)
		}
	})

	t.Run("sector pre-charge closes the sector, every step logged", func(t *testing.T) {
		var rec commandRecord
		eventually(t, 5*time.Second, "sector waiting", func() bool {
			var dc struct {
				Sectors []struct {
					State *int `json:"state"`
				} `json:"sectors"`
			}
			admin.do("GET", "/api/v1/dc", nil, &dc)
			return len(dc.Sectors) == 1 && dc.Sectors[0].State != nil && *dc.Sectors[0].State == 1
		})
		admin.do("POST", "/api/v1/commands", map[string]any{"action": "sector.precharge", "target": "s1", "confirm": true}, &rec)
		if rec.Status != "confirmed" {
			t.Fatalf("precharge: %+v", rec)
		}
		eventually(t, 10*time.Second, "sector closed", func() bool {
			p, _ := admin.point("dcsim/sector1.state")
			return string(p.Value) == "4"
		})
		admin.do("POST", "/api/v1/commands", map[string]any{"action": "sector.reset", "target": "s1", "confirm": true}, &rec)
		if rec.Status != "rejected" || !strings.Contains(rec.Message, "no fault") {
			t.Fatalf("a reset without a fault must be rejected: %+v", rec)
		}
		var log []commandRecord
		admin.do("GET", "/api/v1/commands?target=s1", nil, &log)
		if len(log) != 2 {
			t.Fatalf("both commands must be logged: %+v", log)
		}
	})

	t.Run("roles and CSRF", func(t *testing.T) {
		var u map[string]any
		if code := admin.do("POST", "/api/v1/users", map[string]any{"username": "viewer1", "role": "viewer", "password": "viewer password 1"}, &u); code != 201 {
			t.Fatalf("create viewer: %d %v", code, u)
		}
		v := newClient(t, base)
		v.login("viewer1", "viewer password 1")
		if code := v.do("POST", "/api/v1/commands", map[string]any{"action": "relay.set", "target": "relay", "channel": 4, "value": true, "confirm": true}, nil); code != 403 {
			t.Fatalf("a viewer must not send commands: %d", code)
		}
		v.csrf = ""
		if code := v.do("POST", "/api/v1/auth/logout", nil, nil); code != 403 {
			t.Fatalf("a POST without the CSRF token must be refused: %d", code)
		}
		var rpc struct {
			Error struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		v.login("viewer1", "viewer password 1")
		v.do("POST", "/api/v1/rpc", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "alarms.ack", "params": map[string]string{"key": "x"}}, &rpc)
		if rpc.Error.Code != -32003 {
			t.Fatalf("rpc role check: %+v", rpc)
		}
	})

	t.Run("an alarm raises, is acknowledged and closes", func(t *testing.T) {
		mb.SetHolding(0, modbussim.Float32(29)...)
		type alarmList struct {
			Alarms []struct {
				Key      string `json:"key"`
				Severity string `json:"severity"`
				State    string `json:"state"`
			} `json:"alarms"`
		}
		find := func(state string) bool {
			var l alarmList
			admin.do("GET", "/api/v1/alarms", nil, &l)
			for _, a := range l.Alarms {
				if a.Key == "inlet-temp" && a.State == state && a.Severity == "warning" {
					return true
				}
			}
			return false
		}
		eventually(t, 5*time.Second, "alarm raised", func() bool { return find("active_unacked") })
		if code := admin.do("POST", "/api/v1/alarms/inlet-temp/ack", map[string]string{"comment": "checking CRAC 2"}, nil); code != 200 {
			t.Fatalf("ack: %d", code)
		}
		mb.SetHolding(0, modbussim.Float32(22)...)
		eventually(t, 5*time.Second, "alarm closed", func() bool {
			var l alarmList
			admin.do("GET", "/api/v1/alarms", nil, &l)
			for _, a := range l.Alarms {
				if a.Key == "inlet-temp" {
					return false
				}
			}
			return true
		})
	})

	t.Run("history and CSV", func(t *testing.T) {
		var h struct {
			Series []struct {
				Points []struct {
					Avg float64 `json:"avg"`
				} `json:"points"`
			} `json:"series"`
		}
		eventually(t, 5*time.Second, "history", func() bool {
			admin.do("GET", "/api/v1/history?points=envsensor/inlet_temp&from=-5m", nil, &h)
			return len(h.Series) == 1 && len(h.Series[0].Points) > 3
		})
		req, _ := http.NewRequest("GET", base+"/api/v1/history.csv?points=envsensor/inlet_temp,relay/ch1.voltage&from=-5m", nil)
		resp, err := admin.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.HasPrefix(string(body), "time,point,avg,min,max,samples\n") || !strings.Contains(string(body), "relay/ch1.voltage") {
			t.Fatalf("csv %d: %.200s", resp.StatusCode, body)
		}
	})

	t.Run("energy meters are found by name and their slot is live", func(t *testing.T) {
		var res struct {
			Series []struct {
				Meter struct {
					ID     string `json:"id"`
					Group  string `json:"group"`
					Active bool   `json:"active"`
				} `json:"meter"`
				Buckets []struct {
					Live bool `json:"live"`
				} `json:"buckets"`
			} `json:"series"`
		}
		eventually(t, 5*time.Second, "energy", func() bool {
			if admin.do("GET", "/api/v1/energy?from=-1h&step=15m&meters=dcsim.grid,dcsim.pv,dcsim.battery", nil, &res) != 200 || len(res.Series) != 3 {
				return false
			}
			for _, s := range res.Series {
				if !s.Meter.Active || len(s.Buckets) == 0 || !s.Buckets[len(s.Buckets)-1].Live {
					return false
				}
			}
			return res.Series[0].Meter.Group == "grid"
		})
		if code := admin.do("GET", "/api/v1/energy?step=2h", nil, nil); code != 422 {
			t.Fatalf("a bad step gave %d", code)
		}
	})

	t.Run("floor plans and their image", func(t *testing.T) {
		var plans []struct {
			ID      string `json:"id"`
			Image   string `json:"image"`
			Markers []struct {
				Points []string `json:"points"`
				Device string   `json:"device"`
			} `json:"markers"`
		}
		if code := admin.do("GET", "/api/v1/floorplans", nil, &plans); code != 200 || len(plans) != 1 || len(plans[0].Markers) != 2 ||
			plans[0].Markers[1].Device != "relay" || len(plans[0].Markers[1].Points) != 0 {
			t.Fatalf("plans %d %+v", code, plans)
		}
		req, _ := http.NewRequest("GET", base+plans[0].Image, nil)
		resp, err := admin.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") ||
			!strings.HasPrefix(string(body), "<svg") {
			t.Fatalf("image %d %v %.40s", resp.StatusCode, resp.Header, body)
		}
		if code := admin.do("GET", "/api/v1/floorplans/nope/image", nil, nil); code != 404 {
			t.Fatalf("unknown plan: %d", code)
		}
	})

	t.Run("the site report as a PDF", func(t *testing.T) {
		req, _ := http.NewRequest("GET", base+"/api/v1/reports/site.pdf?from=-1h", nil)
		resp, err := admin.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(string(body), "%PDF-1.") ||
			!strings.Contains(string(body[len(body)-64:]), "%%EOF") || !strings.Contains(resp.Header.Get("Content-Disposition"), "it-report-") {
			t.Fatalf("report %d %v %.40q", resp.StatusCode, resp.Header, body)
		}
		if code := admin.do("GET", "/api/v1/reports/site.pdf?from=-1h&to=-2h", nil, nil); code != 422 {
			t.Fatalf("a reversed period gave %d", code)
		}
		var info struct {
			Schedules []any `json:"schedules"`
			Archive   []any `json:"archive"`
		}
		if code := admin.do("GET", "/api/v1/reports", nil, &info); code != 200 || info.Schedules == nil || info.Archive == nil {
			t.Fatalf("reports %d %+v", code, info)
		}
		if code := admin.do("GET", "/api/v1/reports/archive/..%2Fsecrets.yaml", nil, nil); code != 404 {
			t.Fatalf("archive traversal gave %d", code)
		}
	})

	t.Run("metrics from loopback", func(t *testing.T) {
		req, _ := http.NewRequest("GET", base+"/metrics", nil)
		resp, err := admin.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		for _, want := range []string{`dcems_device_up{device="envsensor"} 1`, "dcems_historian_samples_written_total", `dcems_commands_total{action="relay.set",status="confirmed"} 2`} {
			if !strings.Contains(string(body), want) {
				t.Errorf("metrics lack %q", want)
			}
		}
	})

	t.Run("communication loss: stale values, an alarm, blocked commands", func(t *testing.T) {
		relay.Close()
		eventually(t, 8*time.Second, "relay values stale", func() bool {
			p, _ := admin.point("relay/ch1.voltage")
			return p.Quality == "stale"
		})
		var rec commandRecord
		eventually(t, 8*time.Second, "commands blocked", func() bool {
			admin.do("POST", "/api/v1/commands", map[string]any{"action": "relay.set", "target": "relay", "channel": 1, "value": false, "confirm": true}, &rec)
			return rec.Status == "rejected" && strings.Contains(rec.Message, "not communicating")
		})
		eventually(t, 5*time.Second, "comms alarm", func() bool {
			var l struct {
				Alarms []struct {
					Key      string `json:"key"`
					Severity string `json:"severity"`
				} `json:"alarms"`
			}
			admin.do("GET", "/api/v1/alarms", nil, &l)
			for _, a := range l.Alarms {
				if a.Key == "comms-relay" && a.Severity == "critical" {
					return true
				}
			}
			return false
		})
	})
}
