package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const minimal = `
site: { id: lab, name: Lab }
server: { listen: ["192.168.10.5:8443"] }
devices:
  - { id: sim, driver: simulator, simulator: { profile: dcbus } }
`

func TestDefaults(t *testing.T) {
	c, err := Parse([]byte(minimal), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if c.Poll.Interval.D() != time.Second || c.Poll.StaleAfter.D() != 3*time.Second || c.Storage.Retention.Raw.D() != 7*24*time.Hour ||
		c.Storage.Retention.Minute.D() != 365*24*time.Hour || c.Auth.Argon2.MemoryKiB != 19456 || c.Server.TLS.Mode != TLSSelfSigned {
		t.Fatalf("defaults: %+v", c)
	}
	if d := c.Devices[0]; d.PollInterval.D() != time.Second || d.Simulator.Sectors != 3 {
		t.Fatalf("device defaults: %+v", d)
	}
}

func problems(t *testing.T, raw string) []string {
	t.Helper()
	_, err := Parse([]byte(raw), t.TempDir())
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want a validation error, got %v", err)
	}
	return ve.Problems
}

func TestUnknownKeysAreErrors(t *testing.T) {
	_, err := Parse([]byte(minimal+"pol: { interval: 1s }\n"), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "pol") {
		t.Fatalf("a typo must be an error: %v", err)
	}
}

func TestValidationReportsEverything(t *testing.T) {
	p := problems(t, `
site: { id: "Bad Id", name: "" , timezone: Mars/Olympus }
server: { listen: ["0.0.0.0:8443"] }
devices:
  - { id: a, driver: modbus, modbus: { url: "udp://x", map: "" } }
  - { id: a, driver: nope }
alarms:
  - { id: r, point: "no-slash", high: { warning: 30, critical: 20 } }
dcgrid:
  variant: 600
  sectors:
    - { id: s1, device: "", index: 0, limits: { u1: 100, umin: 200, umax: 400 } }
`)
	want := []string{"site.id", "site.name", "site.timezone", "server.listen[0]", "devices[0].modbus.url", "devices[0].modbus.map",
		"devices[1].id", "devices[1].driver", "alarms[0].point", "alarms[0].high", "dcgrid.variant", "dcgrid.bus",
		"dcgrid.sectors[0].device", "dcgrid.sectors[0].index", "dcgrid.sectors[0].limits"}
	joined := strings.Join(p, "\n")
	for _, w := range want {
		if !strings.Contains(joined, w+":") {
			t.Errorf("missing problem for %s in:\n%s", w, joined)
		}
	}
}

func TestWildcardNeedsOptIn(t *testing.T) {
	raw := strings.Replace(minimal, `listen: ["192.168.10.5:8443"]`, `listen: [":8443"], allow_wildcard: true`, 1)
	if _, err := Parse([]byte(raw), t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestRegisterMaps(t *testing.T) {
	m, err := ParseRegisterMap([]byte(`
points:
  - { quantity: a, register: 40001, type: float32 }
  - { quantity: b, register: 30010 }
  - { quantity: c, register: 10005 }
  - { quantity: d, register: 400100, type: int32 }
  - { quantity: e, table: coil, address: 7, writable: true }
`))
	if err != nil {
		t.Fatal(err)
	}
	got := []struct {
		t Table
		a uint16
		w int
	}{{TableHolding, 0, 2}, {TableInput, 9, 1}, {TableDiscrete, 4, 0}, {TableHolding, 99, 2}, {TableCoil, 7, 0}}
	for i, g := range got {
		p := m.Points[i]
		if p.T != g.t || p.Addr != g.a || p.Words() != g.w {
			t.Errorf("point %s: %s %d words %d", p.Quantity, p.T, p.Addr, p.Words())
		}
	}
	if _, err := ParseRegisterMap([]byte("points:\n  - { quantity: x, register: 20001 }\n")); err == nil {
		t.Error("2xxxx is not a Modicon table")
	}
	if _, err := ParseRegisterMap([]byte("points:\n  - { quantity: x, register: 30001, writable: true }\n")); err == nil {
		t.Error("input registers are read-only")
	}
	if _, err := ParseRegisterMap([]byte("points:\n  - { quantity: x, register: 40001, writable: true }\n")); err == nil {
		t.Error("a writable number needs limits")
	}
}

func TestSecretsMustBePrivate(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "secrets.yaml")
	if err := os.WriteFile(p, []byte("secrets: { relay: \"01234567\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecrets(p); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("a world-readable secrets file must be refused: %v", err)
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSecrets(p)
	if err != nil || s.Values["relay"] != "01234567" {
		t.Fatalf("secrets: %+v %v", s, err)
	}
}

func TestDurations(t *testing.T) {
	for in, want := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, "1.5s": 1500 * time.Millisecond, "15m": 15 * time.Minute} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	if _, err := ParseDuration("a week"); err == nil {
		t.Error("nonsense must fail")
	}
}

// TestExampleConfigs keeps the shipped examples valid. Their secrets files
// live outside the repository; a copy of secrets.example.yaml stands in,
// which also checks that it names every secret the examples use.
func TestExampleConfigs(t *testing.T) {
	example, err := os.ReadFile(filepath.Join("..", "..", "deploy", "secrets.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(secrets, example, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"simulator.yaml", "config.example.yaml", "e2e.yaml"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", name))
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, l := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(l, "secrets_file:") {
				l = "secrets_file: " + secrets
			}
			lines = append(lines, l)
		}
		dir, _ := filepath.Abs(filepath.Join("..", "..", "deploy"))
		if _, err := Parse([]byte(strings.Join(lines, "\n")), dir); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSNMPSecretsAreCheckedWhereTheyAreNamed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte("secrets: { short: \"1234567\", long: \"12345678\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Parse([]byte(minimal+`secrets_file: secrets.yaml
snmp:
  agent:
    listen: ["192.168.10.5:161"]
    community_secrets: [missing]
    users: [{ name: nms, auth_secret: short, priv_secret: long }]
`), dir)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want a validation error, got %v", err)
	}
	all := strings.Join(ve.Problems, "\n")
	for _, want := range []string{
		`snmp.agent.community_secrets[0]: secret "missing" is not in the secrets file`,
		`snmp.agent.users[0].auth_secret: secret "short" is shorter than 8 characters`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "priv_secret") {
		t.Errorf("an 8-character passphrase is enough:\n%s", all)
	}
}

func TestWebMountAppName(t *testing.T) {
	for path, want := range map[string]string{"/data-centers/": "data-centers", "/apps/dc-microgrid/": "dc-microgrid", "/": ""} {
		if got := (WebMount{Path: path}).AppName(); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	if got := (WebMount{Path: "/ui/", App: "dc-microgrid"}).AppName(); got != "dc-microgrid" {
		t.Errorf("app: %q", got)
	}
}

func TestMbmdDevice(t *testing.T) {
	ok := minimal + `  - { id: m1, driver: mbmd, mbmd: { url: "rtu:///dev/ttyUSB0", unit_id: 2, model: SDM, role: grid, measurements: [Power, Import] } }
`
	if _, err := Parse([]byte(ok), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	p := problems(t, minimal+`  - { id: m2, driver: mbmd, mbmd: { url: "tcp://192.168.10.9:502", model: NOPE } }
  - { id: m3, driver: mbmd, mbmd: { url: "tcp://192.168.10.9:502", model: SDM220, role: x, measurements: [Nope, THDL3] } }
`)
	all := strings.Join(p, "\n")
	for _, want := range []string{`"NOPE" is not an mbmd meter type`, `role: must be grid`, `"Nope" is not an mbmd measurement`, `the SDM220 meter has no THDL3`} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
}
