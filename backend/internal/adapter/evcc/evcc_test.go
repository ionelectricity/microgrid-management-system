package evcc

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// The field names follow evcc's documented state (docs.evcc.io/en/reference/state
// and server/openapi.yaml); the values are made up for the test.
const currentState = `{"result": {
  "grid": {"power": 1520.4, "energy": 812.5, "returnEnergy": 1290.1},
  "pvPower": 6200, "pvEnergy": 4021.7, "homePower": 3100,
  "battery": {"soc": 64, "power": -1200, "capacity": 10.2},
  "batteryMode": "normal",
  "loadpoints": [
    {"title": "Garage", "chargePower": 3680, "chargedEnergy": 5230, "charging": true, "connected": true, "mode": "smart", "vehicleSoc": 48, "vehicleTitle": "Van",
     "minCurrent": 6, "maxCurrent": 16, "phasesActive": 1, "chargeCurrents": [16.01, 0, 0]},
    {"title": "", "chargePower": 0, "charging": false, "connected": false, "mode": "off"}
  ]}}`

const olderState = `{"gridPower": -800, "pvPower": 2000, "homePower": 1200, "batterySoc": 90, "batteryPower": 500,
  "loadpoints": [{"title": "Carport", "chargePower": 0, "mode": "pv", "charging": false, "connected": true}]}`

type fakeEVCC struct {
	mu    sync.Mutex
	state string
	calls []string
	auth  string
}

func (f *fakeEVCC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = r.Header.Get("Authorization")
	if r.URL.Path == "/api/state" {
		_, _ = io.WriteString(w, f.state)
		return
	}
	switch r.URL.Path {
	case "/api/tariff/grid": // the current form
		_, _ = io.WriteString(w, `{"rates":[{"start":"2026-11-02T11:00:00Z","end":"2026-11-02T11:15:00Z","value":0.31},
			{"start":"2026-11-02T10:45:00Z","end":"2026-11-02T11:00:00Z","value":0.29},{"start":"2026-11-02T11:15:00Z","end":"2026-11-02T11:15:00Z","value":1}]}`)
		return
	case "/api/tariff/feedin": // releases before 0.130
		_, _ = io.WriteString(w, `{"result":{"rates":[{"start":"2026-11-02T10:00:00Z","end":"2026-11-02T11:00:00Z","price":0.07}]}}`)
		return
	}
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if strings.HasPrefix(r.URL.Path, "/api/loadpoints/9/") {
		http.Error(w, "loadpoint not found", http.StatusBadRequest)
		return
	}
	_, _ = io.WriteString(w, `{"result": "ok"}`)
}

func newDevice(t *testing.T, url string) *Device {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte("secrets:\n  evcc: evcc_abc123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte(`
site: { id: lab, name: Lab, timezone: UTC }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
secrets_file: secrets.yaml
devices:
  - id: evcc
    driver: evcc
    poll_interval: 2s
    evcc: { url: "`+url+`", token_secret: evcc, battery_modes: [normal, holddischarge, charge] }
`), dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(&cfg.Devices[0], cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func values(samples []model.Sample) map[string]model.Value {
	out := map[string]model.Value{}
	for _, s := range samples {
		out[s.Key.Quantity()] = s.Value
	}
	return out
}

func TestEVCCState(t *testing.T) {
	f := &fakeEVCC{state: currentState}
	srv := httptest.NewServer(f)
	defer srv.Close()
	d := newDevice(t, srv.URL)
	var described []model.PointMeta
	d.OnDiscover(func(m []model.PointMeta) { described = m })
	ctx := context.Background()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if f.auth != "Bearer evcc_abc123" {
		t.Fatal(f.auth)
	}
	if len(described) == 0 || !strings.Contains(described[len(described)-1].Name, "Loadpoint 2") {
		t.Fatalf("%+v", described)
	}
	s, err := d.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v := values(s)
	for q, want := range map[string]string{
		"grid.power": "1.52", "grid.import_energy": "812.5", "pv.power": "6.2", "home.power": "3.1",
		"battery.soc": "64", "battery.power": "1.2", "battery.mode": "normal",
		"lp1.charge_power": "3.68", "lp1.charged_energy": "5.23", "lp1.mode": "smart", "lp1.charging": "true", "lp1.vehicle": "Van",
		"lp2.mode": "off", "lp2.connected": "false",
	} {
		if got := v[q].Text(); got != want {
			t.Errorf("%s = %s, want %s", q, got, want)
		}
	}
}

func TestEVCCOlderState(t *testing.T) {
	srv := httptest.NewServer(&fakeEVCC{state: olderState})
	defer srv.Close()
	d := newDevice(t, srv.URL)
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s, err := d.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	v := values(s)
	// evcc's battery power is positive while discharging; dc-ems's while
	// charging.
	if v["grid.power"].Text() != "-0.8" || v["battery.power"].Text() != "-0.5" || v["battery.soc"].Text() != "90" || v["lp1.mode"].Text() != "pv" {
		t.Fatalf("%v", v)
	}
}

func TestEVCCCommands(t *testing.T) {
	f := &fakeEVCC{state: currentState}
	srv := httptest.NewServer(f)
	defer srv.Close()
	d := newDevice(t, srv.URL)
	ctx := context.Background()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := d.Execute(ctx, adapter.Command{Action: ActionLoadpointMode, Channel: 1, Value: model.String("now")})
	if err != nil || res.Expect[0].Key != "evcc/lp1.mode" {
		t.Fatal(err, res)
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionLoadpointMode, Channel: 1, Value: model.String("turbo")}); err == nil {
		t.Fatal("accepted an unknown mode")
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionLoadpointMode, Channel: 3, Value: model.String("now")}); err == nil {
		t.Fatal("accepted a loadpoint that does not exist")
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionBatteryMode, Value: model.String("holddischarge")}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, adapter.Command{Action: ActionBatteryMode, Value: model.String("auto")}); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/loadpoints/1/mode/now", "POST /api/batterymode/holddischarge", "DELETE /api/batterymode"}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", f.calls)
	}
}

func TestEVCCTariff(t *testing.T) {
	srv := httptest.NewServer(&fakeEVCC{state: currentState})
	defer srv.Close()
	d := newDevice(t, srv.URL)
	r, err := d.Tariff(context.Background(), "grid")
	if err != nil {
		t.Fatal(err)
	}
	// Sorted, and the empty rate dropped.
	if len(r) != 2 || r[0].Value != 0.29 || r[1].Value != 0.31 || !r[0].End.Equal(r[1].Start) {
		t.Fatalf("grid rates %+v", r)
	}
	r, err = d.Tariff(context.Background(), "feedin")
	if err != nil || len(r) != 1 || r[0].Value != 0.07 {
		t.Fatalf("feedin rates %+v %v", r, err)
	}
}

func TestEVCCMaxCurrent(t *testing.T) {
	f := &fakeEVCC{state: currentState}
	srv := httptest.NewServer(f)
	defer srv.Close()
	d := newDevice(t, srv.URL)
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	s, err := d.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	v := values(s)
	if v["lp1.max_current"] != model.Number(16) || v["lp1.phases"] != model.Number(1) || v["lp1.current_l1"] != model.Number(16.01) {
		t.Fatalf("loadpoint currents: %v %v %v", v["lp1.max_current"], v["lp1.phases"], v["lp1.current_l1"])
	}
	res, err := d.Execute(context.Background(), adapter.Command{Action: ActionMaxCurrent, Channel: 1, Value: model.Number(10.04)})
	if err != nil || len(res.Expect) != 1 || !res.Expect[0].Met(model.Number(10)) {
		t.Fatalf("max current: %+v %v", res, err)
	}
	f.mu.Lock()
	last := f.calls[len(f.calls)-1]
	f.mu.Unlock()
	if last != "POST /api/loadpoints/1/maxcurrent/10" {
		t.Fatalf("call %s", last)
	}
}
