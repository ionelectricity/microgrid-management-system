package ionlan

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The fixtures in testdata are copied from ion-intelligent-electricity/ion-lan
// (fixtures/, commit cf91bfa, 2026-10-31), so the Go client decodes every
// case the way the JavaScript and Python clients do.

func load(t *testing.T, name string, out any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9 }

func TestMeasurementsFixtures(t *testing.T) {
	var f struct {
		Cases []struct {
			Name     string          `json:"name"`
			Variant  string          `json:"variant"`
			Page     json.RawMessage `json:"page"`
			Expected struct {
				Time     string `json:"time"`
				Stale    bool   `json:"stale"`
				Channels []struct {
					Channel        int     `json:"channel"`
					RelayOn        bool    `json:"relay_on"`
					Mode           *string `json:"mode"`
					Voltage        float64 `json:"voltage"`
					Current        float64 `json:"current"`
					ActivePower    float64 `json:"active_power"`
					ApparentPower  float64 `json:"apparent_power"`
					PowerFactor    float64 `json:"power_factor"`
					Frequency      float64 `json:"frequency"`
					EnergyImported float64 `json:"energy_imported"`
					EnergyExported float64 `json:"energy_exported"`
					VoltageTHD     float64 `json:"voltage_thd"`
					CurrentTHD     float64 `json:"current_thd"`
				} `json:"channels"`
			} `json:"expected"`
		} `json:"cases"`
	}
	load(t, "relay-readings.json", &f)
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			m, err := DecodeMeasurements(c.Page)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.Time.Format("2006-01-02T15:04:05.000Z"); got != c.Expected.Time {
				t.Errorf("time %s, want %s", got, c.Expected.Time)
			}
			if m.Stale != c.Expected.Stale {
				t.Errorf("stale %v, want %v", m.Stale, c.Expected.Stale)
			}
			for i, want := range c.Expected.Channels {
				got := m.Channels[i]
				wantMode := ""
				if want.Mode != nil {
					wantMode = *want.Mode
				}
				if got.Channel != want.Channel || got.RelayOn != want.RelayOn || got.Mode != wantMode {
					t.Errorf("channel %d: got %d/%v/%q, want %d/%v/%q", i+1, got.Channel, got.RelayOn, got.Mode, want.Channel, want.RelayOn, wantMode)
				}
				pairs := [][2]float64{
					{got.Voltage, want.Voltage}, {got.Current, want.Current}, {got.ActivePower, want.ActivePower},
					{got.ApparentPower, want.ApparentPower}, {got.PowerFactor, want.PowerFactor}, {got.Frequency, want.Frequency},
					{got.EnergyImported, want.EnergyImported}, {got.EnergyExported, want.EnergyExported},
					{got.VoltageTHD, want.VoltageTHD}, {got.CurrentTHD, want.CurrentTHD},
				}
				for j, p := range pairs {
					if !near(p[0], p[1]) {
						t.Errorf("channel %d field %d: got %v, want %v", i+1, j, p[0], p[1])
					}
				}
			}
		})
	}
}

func TestHarmonicsFixtures(t *testing.T) {
	var f struct {
		Cases []struct {
			Name     string          `json:"name"`
			Page     json.RawMessage `json:"page"`
			Error    string          `json:"expected_error"`
			Expected *struct {
				Stale    bool `json:"stale"`
				Channels []struct {
					Channel int       `json:"channel"`
					Voltage []float64 `json:"voltage"`
					Current []float64 `json:"current"`
				} `json:"channels"`
			} `json:"expected"`
		} `json:"cases"`
	}
	load(t, "relay-harmonics.json", &f)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			h, err := DecodeHarmonics(c.Page)
			if c.Error != "" {
				var de *DecodeError
				if !errors.As(err, &de) {
					t.Fatalf("want a decode error (%s), got %v", c.Error, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if h.Stale != c.Expected.Stale {
				t.Errorf("stale %v", h.Stale)
			}
			for i, want := range c.Expected.Channels {
				for j := range want.Voltage {
					if !near(h.Channels[i].Voltage[j], want.Voltage[j]) || !near(h.Channels[i].Current[j], want.Current[j]) {
						t.Fatalf("channel %d index %d: got %v/%v, want %v/%v", i+1, j,
							h.Channels[i].Voltage[j], h.Channels[i].Current[j], want.Voltage[j], want.Current[j])
					}
				}
			}
		})
	}
}

func TestErrorFixtures(t *testing.T) {
	var f struct {
		Cases []struct {
			Name   string  `json:"name"`
			Status int     `json:"status"`
			Body   string  `json:"body"`
			Error  *string `json:"error"`
		} `json:"cases"`
	}
	load(t, "relay-errors.json", &f)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var out map[string]any
			err := parseAnswer(c.Status, []byte(c.Body), "/api/x", &out)
			want := ""
			if c.Error != nil {
				want = *c.Error
			}
			var de *DeviceError
			var dec *DecodeError
			switch want {
			case "":
				if err != nil {
					t.Fatalf("want no error, got %v", err)
				}
			case "DeviceBusyError":
				if !errors.Is(err, ErrBusy) {
					t.Fatalf("got %v", err)
				}
			case "NoDataError":
				if !errors.Is(err, ErrNoData) {
					t.Fatalf("got %v", err)
				}
			case "AuthenticationError":
				if !errors.Is(err, ErrUnauthorized) {
					t.Fatalf("got %v", err)
				}
			case "DeviceError":
				if !errors.As(err, &de) && !errors.As(err, &dec) && !errors.Is(err, ErrUnsupported) {
					t.Fatalf("got %v", err)
				}
			default:
				t.Fatalf("unknown expected error %s", want)
			}
		})
	}
}

// fakeRelay serves the group endpoints the way the firmware does.
type fakeRelay struct {
	groups   [Channels]int
	reported [Channels]bool
	desired  [Channels]*bool
	busy     atomic.Int32
	passcode string
}

func (f *fakeRelay) body() map[string]any {
	d, r := map[string]any{}, map[string]any{}
	for i := 0; i < Channels; i++ {
		k := "channel_" + string(rune('1'+i))
		if f.desired[i] == nil {
			d[k] = nil
		} else {
			d[k] = *f.desired[i]
		}
		r[k] = f.reported[i]
	}
	return map[string]any{"desired": d, "reported": r}
}

func (f *fakeRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/deviceInfo" && r.Header.Get("X-API-Key") != f.passcode {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Unauthorized"}`))
		return
	}
	if f.busy.Load() > 0 {
		f.busy.Add(-1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"BUSY","message":"BUSY"}}`))
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/deviceInfo":
		_, _ = w.Write([]byte(`{"interfaces":["eth"],"authEnabled":true,"fwVersion":"2.1.0","ctrlVersion":"1.4.2"}`))
	case "GET /api/relays":
		_ = json.NewEncoder(w).Encode(f.body())
	case "POST /api/relays":
		var want map[string]bool
		_ = json.NewDecoder(r.Body).Decode(&want)
		for a := 0; a < Channels; a++ {
			for b := a + 1; b < Channels; b++ {
				ka, kb := "channel_"+string(rune('1'+a)), "channel_"+string(rune('1'+b))
				va, oka := want[ka]
				vb, okb := want[kb]
				if oka && okb && f.groups[a] == f.groups[b] && va != vb {
					w.WriteHeader(http.StatusConflict)
					_, _ = w.Write([]byte(`{"error":"group_1: conflicting ON/OFF for channels in the same group"}`))
					return
				}
			}
		}
		for i := 0; i < Channels; i++ {
			if v, ok := want["channel_"+string(rune('1'+i))]; ok {
				vv := v
				// The whole group follows.
				for j := 0; j < Channels; j++ {
					if f.groups[j] == f.groups[i] {
						f.desired[j] = &vv
					}
				}
			}
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(f.body())
	case "GET /api/relays/groups":
		_, _ = w.Write([]byte(`{"channel_1":"group_1","channel_2":"group_1","channel_3":"group_2","channel_4":"group_3"}`))
	case "GET /api/relays/modes":
		_, _ = w.Write([]byte(`{"group_1":{"reported":"schedule","desired":null},"group_2":{"reported":"fault_overvoltage","desired":null},"group_3":{"reported":"managed","desired":"schedule"}}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Nothing matches the given URI"))
	}
}

func TestClientAgainstFakeRelay(t *testing.T) {
	f := &fakeRelay{groups: [Channels]int{1, 1, 2, 3}, passcode: "01234567"}
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Without the passcode the device says 401, except for deviceInfo.
	bare, err := New(srv.URL, Options{InsecureSkipVerify: true, BusyDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	info, err := bare.DeviceInfo(ctx)
	if err != nil || !info.AuthEnabled || info.FWVersion != "2.1.0" {
		t.Fatalf("deviceInfo: %+v %v", info, err)
	}
	if _, err := bare.Relays(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("want unauthorized, got %v", err)
	}

	c, err := New(srv.URL, Options{Passcode: "01234567", InsecureSkipVerify: true, BusyDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	f.busy.Store(2) // two BUSY answers, then success
	groups, err := c.RelayGroups(ctx)
	if err != nil || groups[1] != 1 || groups[2] != 1 || groups[3] != 2 || groups[4] != 3 {
		t.Fatalf("groups %v %v", groups, err)
	}
	st, err := c.SetRelays(ctx, map[int]bool{1: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.Desired[0] == nil || !*st.Desired[0] || st.Desired[1] == nil || !*st.Desired[1] || st.Desired[2] != nil {
		t.Fatalf("a command on channel 1 must move its group (channels 1 and 2): %+v", st.Desired)
	}
	var conflict *ConflictError
	if _, err := c.SetRelays(ctx, map[int]bool{1: true, 2: false}); !errors.As(err, &conflict) || !strings.Contains(conflict.Reason, "conflicting") {
		t.Fatalf("want a conflict, got %v", err)
	}
	modes, err := c.RelayModes(ctx)
	if err != nil || modes[2].Reported != "fault_overvoltage" || modes[3].Desired != "schedule" || modes[1].Desired != "" {
		t.Fatalf("modes %+v %v", modes, err)
	}
	if _, err := c.SetRelayModes(ctx, map[int]string{1: "reboot"}); err == nil {
		t.Fatal("an unknown mode must be refused before sending")
	}
	if _, err := c.Harmonics(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("an unknown route must read as unsupported, got %v", err)
	}
}

func TestPinnedCAWithoutHostname(t *testing.T) {
	srv := httptest.NewTLSServer(&fakeRelay{passcode: "x"})
	defer srv.Close()
	// The test server's certificate is for 127.0.0.1/example.com; pinning
	// its own certificate as the CA must work for any host name.
	pemCert := pemEncode(srv.Certificate().Raw)
	c, err := New(srv.URL, Options{CACertPEM: pemCert})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.DeviceInfo(context.Background()); err != nil {
		t.Fatalf("pinned CA: %v", err)
	}
	// Without a pin, the self-signed certificate is refused.
	c2, _ := New(srv.URL, Options{})
	if _, err := c2.DeviceInfo(context.Background()); err == nil {
		t.Fatal("an unknown certificate must be refused")
	}
}
