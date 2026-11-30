package snmpdev

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/snmp"
)

func integer(v int) snmp.Object { return snmp.Object{Type: gosnmp.Integer, Value: v} }
func gauge(v uint) snmp.Object  { return snmp.Object{Type: gosnmp.Gauge32, Value: v} }
func text(s string) snmp.Object { return snmp.Object{Type: gosnmp.OctetString, Value: []byte(s)} }

// pollMap starts a static agent with objects, reads it with a shipped map
// and returns the points described and the samples of one poll.
func pollMap(t *testing.T, mapFile string, objects map[string]snmp.Object) (map[string]model.PointMeta, map[string]model.Sample) {
	t.Helper()
	agent := snmp.NewStaticAgent("127.0.0.1:0", "public", objects)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := agent.Start(ctx); err != nil {
		t.Fatal(err)
	}
	m, err := config.LoadOIDMap(filepath.Join("../../../deploy/maps/snmp", mapFile))
	if err != nil {
		t.Fatal(err)
	}
	root := &config.Config{Secrets: config.Secrets{Values: map[string]string{"comm": "public"}}}
	d, err := New(&config.Device{ID: "pdu", Timeout: config.Duration(time.Second),
		SNMP: &config.SNMPDevice{Target: agent.Addrs()[0], Version: "v2c", CommunitySecret: "comm", OIDMap: m}}, root)
	if err != nil {
		t.Fatal(err)
	}
	metas := map[string]model.PointMeta{}
	d.OnDiscover(func(ms []model.PointMeta) {
		for _, m := range ms {
			metas[m.Key.Quantity()] = m
		}
	})
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	samples, err := d.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Sample{}
	for _, s := range samples {
		got[s.Key.Quantity()] = s
	}
	return metas, got
}

func num(t *testing.T, got map[string]model.Sample, q string) float64 {
	t.Helper()
	s, ok := got[q]
	if !ok {
		t.Fatalf("no %s", q)
	}
	v, _ := s.Value.Float()
	return v
}

// TestAPCRackPDU reads the rPDU2 tables of a small metered and switched
// PDU, as PowerNet-MIB lays them out; the values are test values.
func TestAPCRackPDU(t *testing.T) {
	const dev, phase, outM, outS, probe = "1.3.6.1.4.1.318.1.1.26.4.3.1.", "1.3.6.1.4.1.318.1.1.26.6.3.1.",
		"1.3.6.1.4.1.318.1.1.26.9.4.3.1.", "1.3.6.1.4.1.318.1.1.26.9.2.3.1.", "1.3.6.1.4.1.318.1.1.26.10.2.2.1."
	objects := map[string]snmp.Object{
		"1.3.6.1.4.1.318.1.1.26.11.2.0": integer(345), // 3.45 kW
		"1.3.6.1.4.1.318.1.1.26.11.3.0": integer(1234),
		dev + "1.1":                     integer(1), dev + "3.1": text("Rack A1 PDU"), dev + "4.1": integer(2), dev + "5.1": integer(345),
		dev + "9.1": integer(98765), dev + "16.1": integer(360), dev + "17.1": integer(96),
		probe + "1.1": integer(1), probe + "3.1": text("Inlet probe"), probe + "5.1": integer(2), probe + "8.1": integer(243),
		probe + "9.1": integer(4), probe + "10.1": integer(41),
		probe + "1.2": integer(2), probe + "3.2": text(""), probe + "5.2": integer(4), // notInstalled
		probe + "8.2": integer(-1), probe + "9.2": integer(1), probe + "10.2": integer(-1),
	}
	for i := 1; i <= 3; i++ {
		s := "." + string(rune('0'+i))
		objects[phase+"1"+s] = integer(i)
		objects[phase+"3"+s] = integer(i)
		objects[phase+"4"+s] = integer(2)
		objects[phase+"5"+s] = integer(50 * i) // 5, 10, 15 A
		objects[phase+"6"+s] = integer(-1)     // this model has no phase voltage
		objects[phase+"7"+s] = integer(-1)
		objects[phase+"8"+s] = integer(-1)
		objects[phase+"9"+s] = integer(-1)
	}
	for i, name := range []string{"Server 1", "Server 2"} {
		s := "." + string(rune('1'+i))
		objects[outM+"1"+s] = integer(i + 1)
		objects[outM+"3"+s] = text(name)
		objects[outM+"5"+s] = integer(2)
		objects[outM+"6"+s] = integer(12 + i)
		objects[outM+"11"+s] = integer(500)
		objects[outS+"1"+s] = integer(i + 1)
		objects[outS+"3"+s] = text(name)
		objects[outS+"5"+s] = integer(2 - i) // on, off
	}
	metas, got := pollMap(t, "apc-rpdu2.yaml", objects)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for q, want := range map[string]float64{"group.power": 3.45, "pdu1.power": 3.45, "pdu1.energy": 9876.5, "pdu1.apparent_power": 3.6,
		"pdu1.power_factor": 0.96, "phase2.current": 10, "outlet2.current": 1.3, "outlet1.energy": 50, "probe1.temperature": 24.3, "probe1.humidity": 41} {
		if v := num(t, got, q); !near(v, want) {
			t.Errorf("%s = %v, want %v", q, v, want)
		}
	}
	if got["phase1.voltage"].Quality != model.QualityBad {
		t.Error("-1, unsupported, must read bad")
	}
	if !got["outlet1.on"].Value.IsTrue() || got["outlet2.on"].Value.IsTrue() || got["pdu1.load_state"].Value.Text() != "normal" {
		t.Error(got["outlet1.on"], got["outlet2.on"], got["pdu1.load_state"])
	}
	if _, ok := got["probe2.temperature"]; ok {
		t.Error("a probe that is not installed was published")
	}
	if metas["outlet2.current"].Name != "Outlet Server 2 current" || metas["phase3.current"].Name != "Phase 3 current" || metas["pdu1.power"].Name != "Rack A1 PDU power" {
		t.Errorf("names: %q %q %q", metas["outlet2.current"].Name, metas["phase3.current"].Name, metas["pdu1.power"].Name)
	}
}

// TestRaritanPX reads PDU2-MIB measurements, scaled by their decimal
// digits, kept to the sensor types the map names, and a probe in °F.
func TestRaritanPX(t *testing.T) {
	const inM, inC, outM, outC, outCfg, extM, extC = "1.3.6.1.4.1.13742.6.5.2.3.1.", "1.3.6.1.4.1.13742.6.3.3.4.1.",
		"1.3.6.1.4.1.13742.6.5.4.3.1.", "1.3.6.1.4.1.13742.6.3.5.4.1.", "1.3.6.1.4.1.13742.6.3.5.3.1.",
		"1.3.6.1.4.1.13742.6.5.5.3.1.", "1.3.6.1.4.1.13742.6.3.6.3.1."
	objects := map[string]snmp.Object{
		// Inlet 1: current 12.34 A (2 digits), power 2300 W (0 digits),
		// voltage not available.
		inM + "2.1.1.1": integer(1), inM + "4.1.1.1": gauge(1234), inC + "7.1.1.1": gauge(2),
		inM + "2.1.1.5": integer(1), inM + "4.1.1.5": gauge(2300), inC + "7.1.1.5": gauge(0),
		inM + "2.1.1.4": integer(2), inM + "4.1.1.4": gauge(0), inC + "7.1.1.4": gauge(0),
		// Outlet 3 is on and draws 0.5 A.
		outCfg + "3.1.3":  text("Switch"),
		outM + "2.1.3.14": integer(1), outM + "3.1.3.14": integer(7),
		outM + "2.1.3.1": integer(1), outM + "4.1.3.1": gauge(50), outC + "7.1.3.1": gauge(2),
		// Sensor 1 is a temperature probe set to °F: 77.0 °F is 25 °C.
		extC + "2.1.1": integer(10), extC + "4.1.1": text("Rack top"), extC + "16.1.1": integer(14), extC + "17.1.1": gauge(1),
		extM + "2.1.1": integer(1), extM + "4.1.1": integer(770),
		// Sensor 2 is a humidity probe: 45 %.
		extC + "2.1.2": integer(11), extC + "4.1.2": text("Rack top"), extC + "16.1.2": integer(9), extC + "17.1.2": gauge(0),
		extM + "2.1.2": integer(1), extM + "4.1.2": integer(45),
	}
	metas, got := pollMap(t, "raritan-px.yaml", objects)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for q, want := range map[string]float64{"inlet1.current": 12.34, "inlet1.power": 2.3, "outlet3.current": 0.5,
		"sensor1.temperature": 25, "sensor2.humidity": 45} {
		if v := num(t, got, q); !near(v, want) {
			t.Errorf("%s = %v, want %v", q, v, want)
		}
	}
	if _, ok := got["inlet1.voltage"]; ok {
		t.Error("an unavailable sensor was published")
	}
	if _, ok := got["sensor1.humidity"]; ok {
		t.Error("a temperature probe published a humidity")
	}
	if !got["outlet3.on"].Value.IsTrue() || metas["outlet3.on"].Name != "Outlet Switch on" || metas["sensor1.temperature"].Unit != "°C" {
		t.Error(got["outlet3.on"], metas["outlet3.on"].Name, metas["sensor1.temperature"].Unit)
	}
}
