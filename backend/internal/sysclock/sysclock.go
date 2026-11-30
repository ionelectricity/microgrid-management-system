// Package sysclock reads the operating system's view of its own clock:
// whether a time daemon (chrony, systemd-timesyncd, ntpd) keeps it
// synchronized, how large the kernel thinks the error is, and whether a
// leap second is announced. dc-ems never sets the clock itself; it reports
// and serves what the system has.
package sysclock

import "time"

// State is the kernel's clock state.
type State struct {
	// Known is false where the platform does not report it.
	Known  bool `json:"known"`
	Synced bool `json:"synced"`
	// MaxError is the kernel's bound on the clock error.
	MaxError time.Duration `json:"maxErrorNs"`
	// Leap is 1 when a leap second will be inserted at the end of the day,
	// 2 when one will be deleted, 0 otherwise.
	Leap int `json:"leap"`
}

// Read returns the clock state.
func Read() State { return read() }
