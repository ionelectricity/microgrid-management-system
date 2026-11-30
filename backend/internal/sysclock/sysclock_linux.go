//go:build linux

package sysclock

import (
	"time"

	"golang.org/x/sys/unix"
)

func read() State {
	var tx unix.Timex // Modes 0: read only, no privilege needed
	state, err := unix.Adjtimex(&tx)
	if err != nil {
		return State{}
	}
	s := State{Known: true, MaxError: time.Duration(tx.Maxerror) * time.Microsecond}
	s.Synced = state != unix.TIME_ERROR && tx.Status&unix.STA_UNSYNC == 0
	switch state {
	case unix.TIME_INS:
		s.Leap = 1
	case unix.TIME_DEL:
		s.Leap = 2
	}
	return s
}
