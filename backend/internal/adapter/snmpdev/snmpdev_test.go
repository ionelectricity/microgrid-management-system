package snmpdev

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/snmp"
)

// A UPS on battery, as the UPS-MIB describes it; the numbers are test
// values, not a recording.
var upsObjects = map[string]snmp.Object{
	"1.3.6.1.2.1.33.1.2.1.0":     {Type: gosnmp.Integer, Value: 2},    // batteryNormal
	"1.3.6.1.2.1.33.1.2.2.0":     {Type: gosnmp.Integer, Value: 95},   // s on battery
	"1.3.6.1.2.1.33.1.2.3.0":     {Type: gosnmp.Integer, Value: 41},   // min remaining
	"1.3.6.1.2.1.33.1.2.4.0":     {Type: gosnmp.Integer, Value: 87},   // %
	"1.3.6.1.2.1.33.1.2.5.0":     {Type: gosnmp.Integer, Value: 2712}, // 0.1 V
	"1.3.6.1.2.1.33.1.2.6.0":     {Type: gosnmp.Integer, Value: -153}, // 0.1 A
	"1.3.6.1.2.1.33.1.2.7.0":     {Type: gosnmp.Integer, Value: 24},
	"1.3.6.1.2.1.33.1.3.1.0":     {Type: gosnmp.Counter32, Value: uint32(3)},
	"1.3.6.1.2.1.33.1.3.3.1.2.1": {Type: gosnmp.Integer, Value: 0},
	"1.3.6.1.2.1.33.1.3.3.1.3.1": {Type: gosnmp.Integer, Value: 0},
	"1.3.6.1.2.1.33.1.4.1.0":     {Type: gosnmp.Integer, Value: 5}, // battery
	"1.3.6.1.2.1.33.1.4.2.0":     {Type: gosnmp.Integer, Value: 500},
	"1.3.6.1.2.1.33.1.4.4.1.2.1": {Type: gosnmp.Integer, Value: 230},
	"1.3.6.1.2.1.33.1.4.4.1.3.1": {Type: gosnmp.Integer, Value: 118},
	"1.3.6.1.2.1.33.1.4.4.1.4.1": {Type: gosnmp.Integer, Value: 2650},
	"1.3.6.1.2.1.33.1.4.4.1.5.1": {Type: gosnmp.Integer, Value: 53},
	"1.3.6.1.2.1.33.1.6.1.0":     {Type: gosnmp.Gauge32, Value: uint(1)},
	// upsInputCurrent and upsInputTruePower are missing, as on many
	// small UPSs.
}

func TestUPSMIB(t *testing.T) {
	agent := snmp.NewStaticAgent("127.0.0.1:0", "public", upsObjects)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := agent.Start(ctx); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte("secrets:\n  comm: public\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mapPath, _ := filepath.Abs("../../../deploy/maps/snmp/ups-mib.yaml")
	cfg, err := config.Parse([]byte(`
site: { id: lab, name: Lab, timezone: UTC }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
secrets_file: secrets.yaml
devices:
  - id: ups-a
    driver: snmp
    category: ups
    snmp: { target: "`+agent.Addrs()[0]+`", community_secret: comm, map: "`+mapPath+`" }
`), dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(&cfg.Devices[0], cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
	defer pcancel()
	samples, err := d.Poll(pctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Sample{}
	for _, s := range samples {
		got[s.Key.Quantity()] = s
	}
	num := func(q string) float64 {
		f, _ := got[q].Value.Float()
		return f
	}
	if v := got["ups.battery.status"].Value.Text(); v != "normal" {
		t.Fatal(v)
	}
	if !got["ups.output.on_battery"].Value.IsTrue() || got["ups.output.on_bypass"].Value.IsTrue() || got["ups.output.source"].Value.Text() != "battery" {
		t.Fatalf("%+v", got["ups.output.source"])
	}
	if math.Abs(num("ups.battery.voltage")-271.2) > 1e-9 || math.Abs(num("ups.battery.current")+15.3) > 1e-9 || num("ups.output.frequency") != 50 {
		t.Fatal(num("ups.battery.voltage"), num("ups.battery.current"), num("ups.output.frequency"))
	}
	if num("ups.output.load") != 53 || num("ups.alarms") != 1 || num("ups.input.line_bads") != 3 {
		t.Fatal("load, alarms or line bads")
	}
	if q := got["ups.input.current"].Quality; q != model.QualityBad {
		t.Fatalf("a missing object reads %v", q)
	}
}
