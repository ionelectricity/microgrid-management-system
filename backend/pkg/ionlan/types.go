package ionlan

import "time"

// Channels is the number of channels of an iON Smart Relay.
const Channels = 4

// DeviceInfo is the answer of GET /api/deviceInfo, which never needs the
// passcode.
type DeviceInfo struct {
	// Interfaces are "eth" and/or "wifi".
	Interfaces []string `json:"interfaces"`
	// AuthEnabled is true on passcode builds.
	AuthEnabled bool   `json:"authEnabled"`
	FWVersion   string `json:"fwVersion"`
	CtrlVersion string `json:"ctrlVersion"`
}

// DeviceTime is the answer of GET /api/time.
type DeviceTime struct {
	Epoch  int64  `json:"epoch"` // ms
	ISO    string `json:"iso"`
	TZ     string `json:"tz"`
	Synced bool   `json:"synced"`
}

// Channel is the live reading of one channel, in SI units.
type Channel struct {
	Channel        int     `json:"channel"` // 1-4
	RelayOn        bool    `json:"relayOn"`
	Mode           string  `json:"mode,omitempty"` // timetable or manual, when the device says
	Voltage        float64 `json:"voltage"`        // V RMS
	Current        float64 `json:"current"`        // A RMS
	ActivePower    float64 `json:"activePower"`    // W, negative while exporting
	ApparentPower  float64 `json:"apparentPower"`  // VA
	PowerFactor    float64 `json:"powerFactor"`    // -1 to 1
	Frequency      float64 `json:"frequency"`      // Hz
	EnergyImported float64 `json:"energyImported"` // Wh
	EnergyExported float64 `json:"energyExported"` // Wh
	VoltageTHD     float64 `json:"voltageThd"`     // ratio, 0.03 = 3 %
	CurrentTHD     float64 `json:"currentThd"`     // ratio
	// RelayStatus is the raw status byte: bits 7-4 cause, 3-1 mode, 0 on.
	RelayStatus int `json:"relayStatus"`
}

// Measurements is the live-data page (pageMData).
type Measurements struct {
	Time time.Time `json:"time"`
	// Stale is true when the metering chip's data is old ("old" or
	// "very_old"), which points to an internal fault.
	Stale     bool   `json:"stale"`
	DataState string `json:"dataState"`
	// NeutralEarthVoltage is the RMS voltage between neutral and earth.
	NeutralEarthVoltage float64   `json:"neutralEarthVoltage"`
	Channels            []Channel `json:"channels"`
}

// ChannelHarmonics holds 51 values per spectrum: index 0 is DC, index n
// the nth harmonic, on the device's own 0-1 scale.
type ChannelHarmonics struct {
	Channel int       `json:"channel"`
	Voltage []float64 `json:"voltage"`
	Current []float64 `json:"current"`
}

// Harmonics is the spectrum page (pageFFTData).
type Harmonics struct {
	Stale    bool               `json:"stale"`
	Channels []ChannelHarmonics `json:"channels"`
}

// RelayState is GET /api/relays: the real relay positions, and the
// commanded positions not yet confirmed by the hardware.
type RelayState struct {
	// Reported[i] is the position of channel i+1: true is on.
	Reported [Channels]bool `json:"reported"`
	// Desired[i] is a pending command for channel i+1, or nil.
	Desired [Channels]*bool `json:"desired"`
}

// GroupMode is one group's mode from GET /api/relays/modes.
type GroupMode struct {
	// Reported is schedule, manual_override, schedule_override,
	// managed[_<cause>], local_control, timetable, unlock, fault[_<cause>]
	// or unknown.
	Reported string `json:"reported"`
	// Desired is the target of a transition in flight, or "".
	Desired string `json:"desired,omitempty"`
}

// Commandable group modes for SetRelayModes.
var CommandableModes = map[string]bool{"managed": true, "unlock": true, "schedule": true, "manual_override": true}
