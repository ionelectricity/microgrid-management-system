package ionrelay

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/pkg/ionlan/ionlantest"
)

func TestRelayClockAndSNTP(t *testing.T) {
	fake := ionlantest.New("12345678")
	defer fake.Close()
	fake.ClockOffset = -42 * time.Second
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte("secrets:\n  pass: \"12345678\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte(`
site: { id: lab, name: Lab, timezone: Europe/Lisbon }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
secrets_file: secrets.yaml
sntp:
  server: { listen: ["192.168.10.5:123"] }
  relays: { tz: "WET0WEST,M3.5.0/1,M10.5.0" }
devices:
  - id: relay-a
    driver: ionlan
    ionlan: { url: "`+fake.URL()+`", passcode_secret: pass, insecure_skip_verify: true }
`), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.SNTP.Relays.Servers; len(got) != 1 || got[0] != "192.168.10.5" {
		t.Fatalf("default relay servers %v", got)
	}
	r, err := New(&cfg.Devices[0], cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := r.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	samples, err := r.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[model.PointKey]model.Value{}
	for _, s := range samples {
		got[s.Key] = s.Value
	}
	off, _ := got["relay-a/clock.offset"].Float()
	if off > -41 || off < -43 || got["relay-a/clock.synced"].IsTrue() {
		t.Fatalf("offset %v synced %v", off, got["relay-a/clock.synced"])
	}
	if _, err := r.Execute(ctx, adapter.Command{Action: ActionSNTP}); err != nil {
		t.Fatal(err)
	}
	if fake.SNTPServers[0] != "192.168.10.5" || fake.TZ != "WET0WEST,M3.5.0/1,M10.5.0" {
		t.Fatalf("%v %q", fake.SNTPServers, fake.TZ)
	}
	if _, err := r.Execute(ctx, adapter.Command{Action: ActionSyncClock}); err != nil || fake.SyncRequests != 1 {
		t.Fatal(err, fake.SyncRequests)
	}
	samples, _ = r.Poll(ctx)
	for _, s := range samples {
		if s.Key == "relay-a/clock.synced" && !s.Value.IsTrue() {
			t.Fatal("not synced after the sync command")
		}
	}
}
