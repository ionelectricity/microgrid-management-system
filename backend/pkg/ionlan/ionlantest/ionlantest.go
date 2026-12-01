// Package ionlantest is a fake iON Smart Relay for tests. It serves the
// endpoints the ionlan client uses with the bodies, status codes and group
// semantics of the HANbreaker firmware: the X-API-Key passcode, the
// live-data page, and /api/relays with commands that move whole groups and
// are confirmed by the hardware after a short delay.
package ionlantest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// Relay is the fake device.
type Relay struct {
	mu       sync.Mutex
	Passcode string
	// Groups maps channels (index 0-3) to groups (1-4).
	Groups [4]int
	// Reported are the relay positions.
	Reported [4]bool
	desired  [4]*bool
	due      time.Time
	// ConfirmAfter delays the hardware confirmation of a command.
	ConfirmAfter time.Duration
	// Voltage and Current per channel.
	Voltage, Current [4]float64
	// ClockOffset shifts the relay's clock; Synced is its SNTP state.
	ClockOffset time.Duration
	Synced      bool
	// SNTPServers and TZ are the stored SNTP settings.
	SNTPServers [3]string
	TZ          string
	// SyncRequests counts POST /api/syncClock.
	SyncRequests int
	srv          *httptest.Server
}

// New starts a fake relay over TLS with the given passcode. Channels 1 and
// 2 form group 1, channels 3 and 4 are groups 2 and 3.
func New(passcode string) *Relay {
	r := &Relay{Passcode: passcode, Groups: [4]int{1, 1, 2, 3}, ConfirmAfter: 300 * time.Millisecond,
		Voltage: [4]float64{231.4, 231.0, 230.9, 231.2}, Current: [4]float64{4.2, 0, 0, 0},
		SNTPServers: [3]string{"pool.ntp.org", "", ""}, TZ: "WET0WEST,M3.5.0/1,M10.5.0"}
	r.srv = httptest.NewTLSServer(r)
	return r
}

// URL returns the https:// address.
func (r *Relay) URL() string { return r.srv.URL }

// Close stops the server.
func (r *Relay) Close() { r.srv.Close() }

// confirm applies pending commands once their delay has passed.
func (r *Relay) confirmLocked() {
	if r.due.IsZero() || time.Now().Before(r.due) {
		return
	}
	for i, d := range r.desired {
		if d != nil {
			r.Reported[i] = *d
			r.desired[i] = nil
		}
	}
	r.due = time.Time{}
}

// Position returns a channel's position (1-4).
func (r *Relay) Position(ch int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.confirmLocked()
	return r.Reported[ch-1]
}

func (r *Relay) body() map[string]any {
	d, rep := map[string]any{}, map[string]any{}
	for i := 0; i < 4; i++ {
		k := fmt.Sprintf("channel_%d", i+1)
		if r.desired[i] == nil {
			d[k] = nil
		} else {
			d[k] = *r.desired[i]
		}
		rep[k] = r.Reported[i]
	}
	return map[string]any{"desired": d, "reported": rep}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ServeHTTP implements http.Handler.
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.confirmLocked()
	if req.URL.Path != "/api/deviceInfo" && req.URL.Path != "/api/time" && req.Header.Get("X-API-Key") != r.Passcode {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unauthorized"})
		return
	}
	switch req.Method + " " + req.URL.Path {
	case "GET /api/deviceInfo":
		writeJSON(w, 200, map[string]any{"interfaces": []string{"eth"}, "authEnabled": r.Passcode != "", "fwVersion": "test", "ctrlVersion": "test"})
	case "POST /api/readInfo":
		var body struct{ Page string }
		_ = json.NewDecoder(req.Body).Decode(&body)
		if body.Page != "pageMData" {
			writeJSON(w, 500, map[string]any{"error": map[string]string{"code": "NO_DATA", "message": "NO DATA"}})
			return
		}
		rows := make([]map[string]any, 4)
		now := time.Now().UnixMilli()
		for i := 0; i < 4; i++ {
			relay := 8
			if r.Reported[i] {
				relay = 9
			}
			p := r.Voltage[i] * r.Current[i]
			rows[i] = map[string]any{"time": now, "eap": 1000 * (i + 1), "eam": 0, "freq": 50.0, "vrms": r.Voltage[i], "irms": r.Current[i],
				"pactive": p, "papparent": p * 1.02, "pfactor": 0.98, "pap": p, "pam": 0, "phase": 0.0, "vsgh1": r.Voltage[i], "vsgh2n": 4.6,
				"vthds": 0.02, "isgh1": r.Current[i], "isgh2n": 0.1, "ithds": 0.05, "flag": 0, "relay": relay,
				"vh1_real": r.Voltage[i], "vh1_imag": 0.0, "ih1_real": r.Current[i], "ih1_imag": 0.0}
		}
		writeJSON(w, 200, map[string]any{"vrms_pe": 0.5, "m_data": rows,
			"_meta": map[string]any{"dataState": "fresh", "relayManualState": []int{0, 0, 0, 0}, "fwStatus": "FW_IDLE", "fwVersion": "test"}})
	case "GET /api/time":
		// mysntp.c time_get_handler: epoch in milliseconds of whole
		// seconds, local time, zone abbreviation, sync state.
		now := time.Now().Add(r.ClockOffset).Truncate(time.Second)
		writeJSON(w, 200, map[string]any{"epoch": now.UnixMilli(), "iso": now.UTC().Format("2006-01-02 15:04:05"), "tz": "WET", "synced": r.Synced})
	case "GET /api/sntp/config":
		writeJSON(w, 200, map[string]any{"servers": r.SNTPServers[:], "tz": r.TZ})
	case "POST /api/sntp/config":
		// mysntp.c sntp_config_post_handler.
		var body map[string]string
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			http.Error(w, "Corpo inválido", http.StatusBadRequest)
			return
		}
		if body["server1"] == "" && body["tz"] == "" {
			http.Error(w, "Pelo menos o server1 é obrigatório", http.StatusBadRequest)
			return
		}
		if body["server1"] != "" {
			r.SNTPServers = [3]string{body["server1"], body["server2"], body["server3"]}
		}
		if body["tz"] != "" {
			r.TZ = body["tz"]
		}
		writeJSON(w, 200, map[string]bool{"saved": true})
	case "POST /api/syncClock":
		r.SyncRequests++
		r.Synced = true
		r.ClockOffset = 0
		_, _ = w.Write([]byte("Clock sync started"))
	case "GET /api/relays":
		writeJSON(w, 200, r.body())
	case "POST /api/relays":
		var want map[string]bool
		if err := json.NewDecoder(req.Body).Decode(&want); err != nil || len(want) == 0 {
			writeJSON(w, 400, map[string]string{"error": "no channel_N commands"})
			return
		}
		for a := 1; a <= 4; a++ {
			for b := a + 1; b <= 4; b++ {
				va, oka := want[fmt.Sprintf("channel_%d", a)]
				vb, okb := want[fmt.Sprintf("channel_%d", b)]
				if oka && okb && va != vb && r.Groups[a-1] == r.Groups[b-1] {
					writeJSON(w, 409, map[string]string{"error": fmt.Sprintf("group_%d: conflicting ON/OFF for channels in the same group", r.Groups[a-1])})
					return
				}
			}
		}
		for k, v := range want {
			var ch int
			if _, err := fmt.Sscanf(k, "channel_%d", &ch); err != nil || ch < 1 || ch > 4 {
				continue
			}
			for j := 0; j < 4; j++ {
				if r.Groups[j] == r.Groups[ch-1] {
					vv := v
					r.desired[j] = &vv
				}
			}
		}
		r.due = time.Now().Add(r.ConfirmAfter)
		writeJSON(w, 202, r.body())
	case "GET /api/relays/groups":
		out := map[string]string{}
		for i, g := range r.Groups {
			out[fmt.Sprintf("channel_%d", i+1)] = fmt.Sprintf("group_%d", g)
		}
		writeJSON(w, 200, out)
	case "GET /api/relays/modes", "PATCH /api/relays/modes":
		out := map[string]any{}
		for _, g := range r.Groups {
			out[fmt.Sprintf("group_%d", g)] = map[string]any{"reported": "schedule", "desired": nil}
		}
		status := 200
		if req.Method == http.MethodPatch {
			status = 202
		}
		writeJSON(w, status, out)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(strings.TrimSpace("Nothing matches the given URI")))
	}
}
