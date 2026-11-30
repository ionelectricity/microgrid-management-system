// Package dcgrid is the DC microgrid module: the voltage bands and operating
// states of VDE SPEC 90037 (Tables 7.1 and 7.2), the sector pre-charge state
// machine (Table 9.1), the checks that keep operator commands within the
// controllers' own rules, and the derived bus points.
//
// The module is optional. Without a dcgrid block in config.yaml nothing in
// this package runs.
package dcgrid

import "time"

// Band is a voltage band of Table 7.1, "B1" to "B7".
type Band string

const (
	B1 Band = "B1"
	B2 Band = "B2"
	B3 Band = "B3"
	B4 Band = "B4"
	B5 Band = "B5"
	B6 Band = "B6"
	B7 Band = "B7"
)

// BandInfo describes a band.
type BandInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Bands describes each band (Table 7.1 and section 7.3).
var Bands = map[Band]BandInfo{
	B1: {"Blackout", "Smart Breakers disconnect. Used during pre-charging; otherwise reached only briefly, e.g. in a short circuit."},
	B2: {"Emergency", "Overload condition. Loads have to be reduced."},
	B3: {"Nominal", "Normal operating range. Devices run permanently at rated power."},
	B4: {"Overvoltage", "Devices may reduce power. Should last at most 60 s; the voltage must be brought down, e.g. by charging storage."},
	B5: {"Temporary overvoltage", "Surge protection not active. If it lasts more than 5 s, the upstream Smart Breaker opens."},
	B6: {"Protection", "Transient overvoltages from switching, lasting microseconds. Surge protection devices operate."},
	B7: {"Forbidden", "Damage of devices is very likely."},
}

// Thresholds are the band limits U1 to U6 of Table 7.1, in volts, between
// L+ and L-. Each Ux is the lower limit of band B(x+1).
type Thresholds struct {
	U1 float64 `json:"u1"`
	U2 float64 `json:"u2"`
	U3 float64 `json:"u3"`
	U4 float64 `json:"u4"`
	U5 float64 `json:"u5"`
	U6 float64 `json:"u6"`
}

// ThresholdsFor returns the limits of a nominal-voltage variant of Table
// 7.1: 540 V or 650 V. The two differ only in U2.
func ThresholdsFor(variant int) Thresholds {
	t := Thresholds{U1: 400, U2: 620, U3: 750, U4: 800, U5: 880, U6: 2000}
	if variant == 540 {
		t.U2 = 485
	}
	return t
}

// Band returns the band of a bus voltage.
func (t Thresholds) Band(u float64) Band {
	switch {
	case u < t.U1:
		return B1
	case u < t.U2:
		return B2
	case u < t.U3:
		return B3
	case u < t.U4:
		return B4
	case u < t.U5:
		return B5
	case u < t.U6:
		return B6
	}
	return B7
}

// OperatingState is an operating state of Table 7.2, "A1" to "A7".
type OperatingState string

const (
	A1 OperatingState = "A1"
	A2 OperatingState = "A2"
	A3 OperatingState = "A3"
	A4 OperatingState = "A4"
	A5 OperatingState = "A5"
	A6 OperatingState = "A6"
	A7 OperatingState = "A7"
)

// OperatingStates describes each state (section 7.4.3).
var OperatingStates = map[OperatingState]BandInfo{
	A1: {"Blackout", "Equipment shuts off. Pre-charging may start again."},
	A2: {"Acute undervoltage", "The sources cannot meet the demand. Equipment keeps operating and may reduce its power; shedding loads may stabilize the grid."},
	A3: {"Normal working state", "Equipment provides its rated power."},
	A4: {"Abnormal state", "Equipment must withstand it and keep operating, and may reduce its performance."},
	A5: {"Overvoltage, protection inactive", "The voltage is too high but not limited by overvoltage protection. Equipment may switch off to protect itself."},
	A6: {"Overvoltage protection active", "Overvoltage protection limits the voltage to U6, but only briefly. Equipment may switch off to protect itself."},
	A7: {"Prohibited state", "Damage to equipment is very likely. This state must be avoided."},
}

// table72 gives the operating state for each band by time range S1, S2,
// S3a, S3b, S4 (Table 7.2).
var table72 = map[Band][5]OperatingState{
	B1: {A4, A2, A1, A1, A1},
	B2: {A4, A4, A2, A2, A2},
	B3: {A3, A3, A3, A3, A3},
	B4: {A3, A3, A3, A4, A5},
	B5: {A4, A5, A5, A7, A7},
	B6: {A6, A7, A7, A7, A7},
	B7: {A7, A7, A7, A7, A7},
}

// TimeRange returns the index of the time range of a stay in a band
// (section 7.4.1): S1 under 50 µs, S2 to 1 ms, S3a to 5 s, S3b to 60 s, S4
// beyond. Where ranges meet, the stay counts to the shorter one.
func TimeRange(t time.Duration) int {
	switch {
	case t < 50*time.Microsecond:
		return 0
	case t <= time.Millisecond:
		return 1
	case t <= 5*time.Second:
		return 2
	case t <= 60*time.Second:
		return 3
	}
	return 4
}

// TimeRangeNames are the names of the time ranges.
var TimeRangeNames = [5]string{"S1", "S2", "S3a", "S3b", "S4"}

// StateOf returns the operating state after a stay of t in band b. With
// 1 Hz polling a stay is known to the second, so S1 and S2 only apply to
// the first sample in a band.
func StateOf(b Band, t time.Duration) OperatingState {
	row, ok := table72[b]
	if !ok {
		return A7
	}
	return row[TimeRange(t)]
}
