package dcgrid

import (
	"fmt"
	"math"
	"time"
)

// SectorState is a state of the pre-charge state machine of VDE SPEC 90037
// Table 9.1, as implemented by github.com/ionelectricity/dc-microgrid-precharge
// (vde_precharge_fsm.c), which runs on the sector controllers.
type SectorState int

const (
	NotReady           SectorState = 0
	Waiting            SectorState = 1
	Precharging        SectorState = 2
	MainCharging       SectorState = 3
	Normal             SectorState = 4
	ErrVoltage         SectorState = 5
	ErrPrechargeCurr   SectorState = 6
	ErrUndervoltage    SectorState = 7
	ErrOvervoltage     SectorState = 8
	ErrOvercurrent     SectorState = 9
	ErrOvertemperature SectorState = 10
)

var sectorStateInfo = map[SectorState]BandInfo{
	NotReady:           {"Not ready", "Both contacts open, active discharge on. Waits for the bus voltage UA to reach U1."},
	Waiting:            {"Waiting", "The bus is up. Pre-charge can start once T1 has passed since UA reached U1."},
	Precharging:        {"Pre-charging", "The pre-charge contact is closed: the sector charges through the pre-charge resistor until |UA - UB| <= ΔU."},
	MainCharging:       {"Main charging", "Both contacts are closed for T3 while the main contact takes over."},
	Normal:             {"Closed", "Normal operation: the main contact carries the current."},
	ErrVoltage:         {"Error: pre-charge timeout", "UB did not reach UA within T2. Reset to try again."},
	ErrPrechargeCurr:   {"Error: pre-charge overcurrent", "The current reached IVmax while pre-charging. Reset to try again."},
	ErrUndervoltage:    {"Error: undervoltage", "UA fell to Umin. A reset is accepted once UA is back at or above Umin."},
	ErrOvervoltage:     {"Error: overvoltage", "UA reached Umax. A reset is accepted once UA is below Umax."},
	ErrOvercurrent:     {"Error: overcurrent", "The current reached Imax in operation. Reset to try again."},
	ErrOvertemperature: {"Error: overtemperature", "The pre-charge resistor reached Tmax. A reset is accepted once it has cooled below Tmax."},
}

// Info names and explains the state.
func (s SectorState) Info() BandInfo {
	if i, ok := sectorStateInfo[s]; ok {
		return i
	}
	return BandInfo{Name: fmt.Sprintf("Unknown state %d", int(s)), Description: "The controller reported a state that Table 9.1 does not define."}
}

// Valid reports whether s is one of the defined states.
func (s SectorState) Valid() bool { _, ok := sectorStateInfo[s]; return ok }

// IsError reports whether s is an error state (5 to 10).
func (s SectorState) IsError() bool { return s >= ErrVoltage && s <= ErrOvertemperature }

// FSMConfig holds the thresholds of the state machine.
type FSMConfig struct {
	U1, Umin, Umax float64 // V
	Imax, IVmax    float64 // A
	Tmax           float64 // °C
	DeltaU         float64 // V
	T1, T2, T3     time.Duration
}

// FSM is a Go port of vde_precharge_fsm.c. It behaves exactly like the C
// library, including its order of checks, so the simulator shows what a
// real controller would do.
type FSM struct {
	Cfg FSMConfig

	// Commands, consumed by Tick as the C library consumes them.
	StartCmd bool
	ResetCmd bool

	state      SectorState
	timerStart time.Duration

	// Outputs.
	SV        bool // pre-charge contact
	SE        bool // main contact
	Discharge bool // active discharge
}

// NewFSM returns a state machine in state 0.
func NewFSM(c FSMConfig) *FSM { return &FSM{Cfg: c, Discharge: true} }

// State returns the current state.
func (f *FSM) State() SectorState { return f.state }

// Tick runs one step at monotonic time now, with the measured bus voltage
// ua, sector voltage ub, current i and resistor temperature temp.
func (f *FSM) Tick(now time.Duration, ua, ub, i, temp float64) {
	elapsed := now - f.timerStart
	iAbs := math.Abs(i)
	c := f.Cfg

	// Global fault checks take precedence over the normal flow.
	if f.state != NotReady {
		switch {
		case temp >= c.Tmax && f.state != ErrOvertemperature:
			f.state = ErrOvertemperature
		case ua >= c.Umax && f.state != ErrOvervoltage:
			f.state = ErrOvervoltage
		case f.state >= MainCharging && ua <= c.Umin:
			f.state = ErrUndervoltage
		case f.state >= MainCharging && iAbs >= c.Imax:
			f.state = ErrOvercurrent
		case f.state == Precharging && iAbs >= c.IVmax:
			f.state = ErrPrechargeCurr
		}
	}

	switch f.state {
	case NotReady:
		f.SV, f.SE, f.Discharge = false, false, true
		if ua >= c.U1 {
			f.state = Waiting
			f.timerStart = now
		}
	case Waiting:
		f.SV, f.SE, f.Discharge = false, false, true
		if ua < c.Umin {
			f.state = NotReady
		} else if f.StartCmd && elapsed >= c.T1 {
			f.state = Precharging
			f.timerStart = now
			f.StartCmd = false
		}
	case Precharging:
		f.SV, f.SE, f.Discharge = true, false, false
		if math.Abs(ua-ub) <= c.DeltaU {
			f.state = MainCharging
			f.timerStart = now
		} else if elapsed > c.T2 {
			f.state = ErrVoltage
		}
	case MainCharging:
		f.SV, f.SE, f.Discharge = true, true, false
		if elapsed >= c.T3 {
			f.state = Normal
		}
	case Normal:
		f.SV, f.SE, f.Discharge = false, true, false
	case ErrVoltage, ErrPrechargeCurr, ErrOvercurrent:
		f.SV, f.SE, f.Discharge = false, false, true
		if f.ResetCmd {
			f.ResetCmd = false
			f.state = NotReady
		}
	case ErrUndervoltage:
		f.SV, f.SE, f.Discharge = false, false, true
		if f.ResetCmd {
			f.ResetCmd = false
			if ua >= c.Umin {
				f.state = NotReady
			}
		}
	case ErrOvervoltage:
		f.SV, f.SE, f.Discharge = false, false, true
		if f.ResetCmd {
			f.ResetCmd = false
			if ua < c.Umax {
				f.state = NotReady
			}
		}
	case ErrOvertemperature:
		// Table 9.1 leaves SE unchanged ('*').
		f.SV = false
		if f.ResetCmd {
			f.ResetCmd = false
			if temp < c.Tmax {
				f.state = NotReady
			}
		}
	}
}

// ForceOpen opens both contacts and returns to state 0. The C library has
// no open command; the simulator uses this for an operator stop.
func (f *FSM) ForceOpen() {
	f.state = NotReady
	f.SV, f.SE, f.Discharge = false, false, true
	f.StartCmd, f.ResetCmd = false, false
}

// Measured are the latest values the backend has for a sector.
type Measured struct {
	State       SectorState
	UA          float64
	HaveUA      bool
	Temperature float64
	HaveTemp    bool
}

// Limits are the sector settings the checks use.
type Limits struct {
	U1, Umin, Umax float64
	Tmax           *float64
}

// CheckStart says whether a pre-charge may start. The controller only
// starts from Waiting; the backend refuses the command elsewhere instead of
// leaving it latched in the controller.
func CheckStart(m Measured) error {
	switch {
	case m.State == Waiting:
		return nil
	case m.State == NotReady:
		return fmt.Errorf("the sector is not ready: the bus voltage UA has not reached U1")
	case m.State == Precharging || m.State == MainCharging:
		return fmt.Errorf("the sector is already pre-charging")
	case m.State == Normal:
		return fmt.Errorf("the sector is already closed")
	case m.State.IsError():
		return fmt.Errorf("the sector is in %s; reset the fault first", m.State.Info().Name)
	}
	return fmt.Errorf("the sector reports unknown state %d", int(m.State))
}

// CheckOpen says whether an open command makes sense.
func CheckOpen(m Measured) error {
	if m.State == NotReady || m.State.IsError() {
		return fmt.Errorf("the sector is already open (%s)", m.State.Info().Name)
	}
	if !m.State.Valid() {
		return fmt.Errorf("the sector reports unknown state %d", int(m.State))
	}
	return nil
}

// CheckReset says whether a fault reset will be accepted. It applies the
// controller's own rule: no reset while the condition that caused the fault
// persists.
func CheckReset(m Measured, l Limits) error {
	switch m.State {
	case ErrVoltage, ErrPrechargeCurr, ErrOvercurrent:
		return nil
	case ErrUndervoltage:
		if !m.HaveUA {
			return fmt.Errorf("the bus voltage UA is unknown, so the undervoltage cannot be confirmed gone")
		}
		if m.UA < l.Umin {
			return fmt.Errorf("UA is %.1f V, still below Umin %.0f V; the controller would refuse the reset", m.UA, l.Umin)
		}
		return nil
	case ErrOvervoltage:
		if !m.HaveUA {
			return fmt.Errorf("the bus voltage UA is unknown, so the overvoltage cannot be confirmed gone")
		}
		if m.UA >= l.Umax {
			return fmt.Errorf("UA is %.1f V, still at or above Umax %.0f V; the controller would refuse the reset", m.UA, l.Umax)
		}
		return nil
	case ErrOvertemperature:
		if l.Tmax != nil && m.HaveTemp && m.Temperature >= *l.Tmax {
			return fmt.Errorf("the pre-charge resistor is at %.1f °C, not yet below Tmax %.0f °C", m.Temperature, *l.Tmax)
		}
		return nil
	}
	return fmt.Errorf("there is no fault to reset (%s)", m.State.Info().Name)
}
