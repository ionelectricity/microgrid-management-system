package dcgrid

import (
	"strings"
	"testing"
	"time"
)

func TestTable71Variants(t *testing.T) {
	cases := []struct {
		variant int
		u       float64
		want    Band
	}{
		{540, 0, B1}, {540, 399.9, B1}, {540, 400, B2}, {540, 484.9, B2}, {540, 485, B3}, {540, 557, B3}, {540, 691, B3},
		{540, 750, B4}, {540, 800, B5}, {540, 880, B6}, {540, 2000, B7},
		{650, 485, B2}, {650, 619.9, B2}, {650, 620, B3},
	}
	for _, c := range cases {
		if got := ThresholdsFor(c.variant).Band(c.u); got != c.want {
			t.Errorf("variant %d, %v V: got %s, want %s", c.variant, c.u, got, c.want)
		}
	}
	// The battery range of the bench bus is nominal in the 540 V variant.
	th := ThresholdsFor(540)
	if th.Band(557) != B3 || th.Band(691) != B3 {
		t.Error("557-691 V must be B3 in the 540 V variant")
	}
}

func TestTable72(t *testing.T) {
	cases := []struct {
		b    Band
		t    time.Duration
		want OperatingState
	}{
		{B1, 10 * time.Microsecond, A4}, {B1, 500 * time.Microsecond, A2}, {B1, 2 * time.Second, A1},
		{B2, time.Millisecond, A4}, {B2, 2 * time.Second, A2},
		{B3, 0, A3}, {B3, time.Hour, A3},
		{B4, 5 * time.Second, A3}, {B4, 30 * time.Second, A4}, {B4, 61 * time.Second, A5},
		{B5, 0, A4}, {B5, 2 * time.Second, A5}, {B5, 6 * time.Second, A7},
		{B6, 0, A6}, {B6, time.Second, A7}, {B7, 0, A7},
	}
	for _, c := range cases {
		if got := StateOf(c.b, c.t); got != c.want {
			t.Errorf("%s for %s: got %s, want %s", c.b, c.t, got, c.want)
		}
	}
}

// runFSM ticks the state machine every 10 ms like the C example, for d,
// with constant inputs.
type bench struct {
	f   *FSM
	now time.Duration
}

func (b *bench) run(d time.Duration, ua, ub, i, temp float64) {
	for end := b.now + d; b.now < end; b.now += 10 * time.Millisecond {
		b.f.Tick(b.now, ua, ub, i, temp)
	}
}

var cfg = FSMConfig{U1: 260, Umin: 200, Umax: 400, Imax: 100, IVmax: 10, Tmax: 85, DeltaU: 5,
	T1: 5 * time.Second, T2: 3500 * time.Millisecond, T3: time.Second}

func TestFSMNormalSequence(t *testing.T) {
	b := &bench{f: NewFSM(cfg)}
	b.run(time.Second, 100, 0, 0, 25)
	if b.f.State() != NotReady || !b.f.Discharge {
		t.Fatalf("below U1: state %d", b.f.State())
	}
	b.run(100*time.Millisecond, 320, 0, 0, 25)
	if b.f.State() != Waiting {
		t.Fatalf("at UA >= U1 the sector must wait, got %d", b.f.State())
	}
	// A start before T1 stays latched; pre-charge begins once T1 passed.
	b.f.StartCmd = true
	b.run(2*time.Second, 320, 0, 0, 25)
	if b.f.State() != Waiting {
		t.Fatalf("pre-charge must not start before T1, got %d", b.f.State())
	}
	b.run(3100*time.Millisecond, 320, 0, 1, 25)
	if b.f.State() != Precharging || !b.f.SV || b.f.SE || b.f.Discharge {
		t.Fatalf("after T1: state %d SV %v SE %v", b.f.State(), b.f.SV, b.f.SE)
	}
	b.run(100*time.Millisecond, 320, 317, 0.3, 25)
	if b.f.State() != MainCharging || !b.f.SV || !b.f.SE {
		t.Fatalf("|UA-UB| <= ΔU must close SE: state %d", b.f.State())
	}
	b.run(1100*time.Millisecond, 320, 320, 2, 25)
	if b.f.State() != Normal || b.f.SV || !b.f.SE {
		t.Fatalf("after T3 SV opens: state %d SV %v SE %v", b.f.State(), b.f.SV, b.f.SE)
	}
}

func TestFSMFaultsAndResets(t *testing.T) {
	toNormal := func() *bench {
		b := &bench{f: NewFSM(cfg)}
		b.run(100*time.Millisecond, 320, 0, 0, 25)
		b.f.StartCmd = true
		b.run(5100*time.Millisecond, 320, 0, 0, 25)
		b.run(100*time.Millisecond, 320, 320, 0, 25)
		b.run(1100*time.Millisecond, 320, 320, 0, 25)
		if b.f.State() != Normal {
			t.Fatalf("setup: state %d", b.f.State())
		}
		return b
	}

	// Pre-charge timeout (5): UB never reaches UA.
	b := &bench{f: NewFSM(cfg)}
	b.run(100*time.Millisecond, 320, 0, 0, 25)
	b.f.StartCmd = true
	b.run(5100*time.Millisecond, 320, 0, 0, 25)
	b.run(3600*time.Millisecond, 320, 250, 0.7, 25)
	if b.f.State() != ErrVoltage {
		t.Fatalf("want state 5 after T2, got %d", b.f.State())
	}
	b.f.ResetCmd = true
	b.run(20*time.Millisecond, 320, 0, 0, 25)
	if b.f.State() != NotReady && b.f.State() != Waiting {
		t.Fatalf("reset from 5 must return to 0, got %d", b.f.State())
	}

	// Undervoltage (7): a reset is refused, and consumed, while UA <= Umin.
	b = toNormal()
	b.run(20*time.Millisecond, 190, 190, 0, 25)
	if b.f.State() != ErrUndervoltage || b.f.SE {
		t.Fatalf("want state 7 with SE open, got %d", b.f.State())
	}
	b.f.ResetCmd = true
	b.run(20*time.Millisecond, 190, 0, 0, 25)
	if b.f.State() != ErrUndervoltage || b.f.ResetCmd {
		t.Fatalf("a reset under Umin must be refused and consumed: state %d cmd %v", b.f.State(), b.f.ResetCmd)
	}
	b.f.ResetCmd = true
	b.run(20*time.Millisecond, 320, 0, 0, 25)
	if b.f.State() == ErrUndervoltage {
		t.Fatal("a reset once UA >= Umin must be accepted")
	}

	// Overvoltage (8) is checked in any state but 0.
	b = toNormal()
	b.run(20*time.Millisecond, 400, 400, 0, 25)
	if b.f.State() != ErrOvervoltage {
		t.Fatalf("want 8, got %d", b.f.State())
	}

	// Overcurrent (9) in operation.
	b = toNormal()
	b.run(10*time.Millisecond, 320, 320, 101, 25)
	if b.f.State() != ErrOvercurrent || b.f.SE {
		t.Fatalf("want 9, got %d", b.f.State())
	}

	// Overtemperature (10) leaves SE unchanged.
	b = toNormal()
	b.run(10*time.Millisecond, 320, 320, 0, 90)
	if b.f.State() != ErrOvertemperature || !b.f.SE || b.f.SV {
		t.Fatalf("want 10 with SE unchanged: state %d SE %v", b.f.State(), b.f.SE)
	}
}

func TestChecksFollowTheControllerRules(t *testing.T) {
	tmax := 85.0
	l := Limits{U1: 260, Umin: 200, Umax: 400, Tmax: &tmax}
	ok := func(err error) bool { return err == nil }
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"start from waiting", CheckStart(Measured{State: Waiting}), true},
		{"start from not ready", CheckStart(Measured{State: NotReady}), false},
		{"start when closed", CheckStart(Measured{State: Normal}), false},
		{"start in error", CheckStart(Measured{State: ErrOvercurrent}), false},
		{"open when closed", CheckOpen(Measured{State: Normal}), true},
		{"open when open", CheckOpen(Measured{State: NotReady}), false},
		{"reset without fault", CheckReset(Measured{State: Normal}, l), false},
		{"reset timeout", CheckReset(Measured{State: ErrVoltage}, l), true},
		{"reset undervoltage persisting", CheckReset(Measured{State: ErrUndervoltage, UA: 150, HaveUA: true}, l), false},
		{"reset undervoltage cleared", CheckReset(Measured{State: ErrUndervoltage, UA: 300, HaveUA: true}, l), true},
		{"reset undervoltage unknown UA", CheckReset(Measured{State: ErrUndervoltage}, l), false},
		{"reset overvoltage persisting", CheckReset(Measured{State: ErrOvervoltage, UA: 400, HaveUA: true}, l), false},
		{"reset overvoltage cleared", CheckReset(Measured{State: ErrOvervoltage, UA: 350, HaveUA: true}, l), true},
		{"reset overtemperature hot", CheckReset(Measured{State: ErrOvertemperature, Temperature: 90, HaveTemp: true}, l), false},
		{"reset overtemperature cooled", CheckReset(Measured{State: ErrOvertemperature, Temperature: 60, HaveTemp: true}, l), true},
		{"reset overtemperature, Tmax unknown", CheckReset(Measured{State: ErrOvertemperature, Temperature: 90, HaveTemp: true}, Limits{Umin: 200, Umax: 400}), true},
	}
	for _, c := range cases {
		if ok(c.err) != c.want {
			t.Errorf("%s: allowed %v, want %v (%v)", c.name, ok(c.err), c.want, c.err)
		}
	}
	if err := CheckReset(Measured{State: ErrUndervoltage, UA: 150, HaveUA: true}, l); !strings.Contains(err.Error(), "Umin") {
		t.Errorf("the refusal should say why: %v", err)
	}
}
