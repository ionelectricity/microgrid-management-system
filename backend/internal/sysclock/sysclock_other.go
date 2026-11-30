//go:build !linux

package sysclock

func read() State { return State{} }
