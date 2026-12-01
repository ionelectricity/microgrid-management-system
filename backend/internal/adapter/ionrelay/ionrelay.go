// Package ionrelay is the adapter for the iON Smart Relay over its LAN REST
// API, using pkg/ionlan.
//
// Each poll reads the live-data page, which carries the voltage, current,
// power, energy and relay position of the four channels. Every fifth poll
// also reads the relay group map, the group modes and any pending command,
// which change rarely, to keep the device's single request queue short.
package ionrelay

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/sntp"
	"github.com/sampaio96/modsecur-ems/backend/pkg/ionlan"
)

// Actions.
const (
	ActionRelaySet  = "relay.set"
	ActionRelayMode = "relay.mode"
	// ActionSNTP pushes the site's SNTP servers and time zone to the relay.
	ActionSNTP = "relay.sntp"
	// ActionSyncClock asks the relay to synchronize its clock now.
	ActionSyncClock = "relay.sync_clock"
)

// Relay is the adapter.
type Relay struct {
	id     string
	cfg    *config.IonLAN
	client *ionlan.Client
	now    func() time.Time

	polls  int
	groups map[int]int // channel -> group
	modes  map[int]ionlan.GroupMode
	relays *ionlan.RelayState
	info   ionlan.DeviceInfo

	// Time settings, when sntp.relays is configured.
	sntp       *config.SNTPRelays
	tz         string
	clockAt    time.Time
	haveClock  bool
	clockSync  bool
	clockDrift float64 // s, relay minus EMS
}

// New returns the adapter for a device.
func New(d *config.Device, c *config.Config) (*Relay, error) {
	o := ionlan.Options{
		Passcode:           c.Secret(d.IonLAN.PasscodeSecret),
		InsecureSkipVerify: d.IonLAN.InsecureSkipVerify,
		Timeout:            d.Timeout.D(),
		UserAgent:          "dc-ems",
	}
	if f := d.IonLAN.CAFile; f != "" {
		pem, err := os.ReadFile(c.Resolve(f))
		if err != nil {
			return nil, fmt.Errorf("ca_file: %w", err)
		}
		o.CACertPEM = pem
	}
	if d.IonLAN.ClientCertFile != "" {
		cert, err := tls.LoadX509KeyPair(c.Resolve(d.IonLAN.ClientCertFile), c.Resolve(d.IonLAN.ClientKeyFile))
		if err != nil {
			return nil, fmt.Errorf("client certificate: %w", err)
		}
		o.ClientCert = &cert
	}
	cl, err := ionlan.New(d.IonLAN.URL, o)
	if err != nil {
		return nil, err
	}
	r := &Relay{id: d.ID, cfg: d.IonLAN, client: cl, now: time.Now, groups: map[int]int{}, modes: map[int]ionlan.GroupMode{}}
	if c.SNTP != nil && c.SNTP.Relays != nil {
		r.sntp = c.SNTP.Relays
		r.tz = r.sntp.TZ
		if r.tz == "" {
			// The relays take a POSIX TZ string; derive it from the site's
			// zone when the config does not give one.
			r.tz, _ = sntp.PosixTZ(c.Site.Timezone)
		}
	}
	return r, nil
}

func (r *Relay) key(q string) model.PointKey { return model.Key(r.id, q) }

func ch(n int, q string) string { return fmt.Sprintf("ch%d.%s", n, q) }

// Points implements adapter.Adapter.
func (r *Relay) Points() []model.PointMeta {
	var out []model.PointMeta
	num := func(q, name, unit string) {
		out = append(out, model.PointMeta{Key: r.key(q), Name: name, Unit: unit, Kind: model.KindNumber, Historize: true})
	}
	for n := 1; n <= ionlan.Channels; n++ {
		label := fmt.Sprintf("Channel %d", n)
		if s := r.cfg.Channels[n]; s != "" {
			label = s
		}
		num(ch(n, "voltage"), label+" voltage", "V")
		num(ch(n, "current"), label+" current", "A")
		num(ch(n, "power"), label+" active power", "W")
		num(ch(n, "apparent_power"), label+" apparent power", "VA")
		num(ch(n, "power_factor"), label+" power factor", "")
		num(ch(n, "frequency"), label+" frequency", "Hz")
		num(ch(n, "energy_import"), label+" energy imported", "Wh")
		num(ch(n, "energy_export"), label+" energy exported", "Wh")
		num(ch(n, "voltage_thd"), label+" voltage THD", "%")
		num(ch(n, "current_thd"), label+" current THD", "%")
		out = append(out,
			model.PointMeta{Key: r.key(ch(n, "relay")), Name: label + " relay on", Kind: model.KindBool, Historize: true},
			model.PointMeta{Key: r.key(ch(n, "relay_pending")), Name: label + " relay command pending", Kind: model.KindBool},
			model.PointMeta{Key: r.key(ch(n, "group")), Name: label + " relay group", Kind: model.KindNumber},
			model.PointMeta{Key: r.key(ch(n, "mode")), Name: label + " mode (timetable or manual)", Kind: model.KindString},
		)
	}
	for g := 1; g <= ionlan.Channels; g++ {
		out = append(out, model.PointMeta{Key: r.key(fmt.Sprintf("group%d.mode", g)), Name: fmt.Sprintf("Group %d mode", g), Kind: model.KindString})
	}
	num("neutral_earth_voltage", "Neutral to earth voltage", "V")
	out = append(out, model.PointMeta{Key: r.key("meter_stale"), Name: "Metering data stale", Kind: model.KindBool, Historize: true})
	if r.checksClock() {
		num("clock.offset", "Relay clock offset to the EMS", "s")
		num("clock.offset_abs", "Relay clock offset to the EMS, magnitude", "s")
		out = append(out, model.PointMeta{Key: r.key("clock.synced"), Name: "Relay clock synchronized (SNTP)", Kind: model.KindBool, Historize: true})
	}
	return out
}

func (r *Relay) checksClock() bool {
	return r.sntp != nil && r.sntp.CheckEvery != nil && r.sntp.CheckEvery.D() > 0
}

// Actions implements adapter.Adapter.
func (r *Relay) Actions() []adapter.Action {
	out := []adapter.Action{
		{Name: ActionRelaySet, MinRole: "operator", Description: "Switch a relay channel or group on or off. The whole group follows."},
		{Name: ActionRelayMode, MinRole: "maintenance", Description: "Set a relay group's mode: managed, unlock, schedule or manual_override."},
		{Name: ActionSyncClock, MinRole: "maintenance", Description: "Synchronize the relay's clock with its SNTP servers now."},
	}
	if r.sntp != nil {
		out = append(out, adapter.Action{Name: ActionSNTP, MinRole: "maintenance",
			Description: fmt.Sprintf("Set the relay's SNTP servers to %s and its time zone to %s.", strings.Join(r.sntp.Servers, ", "), r.tz)})
	}
	return out
}

// Connect implements adapter.Adapter.
func (r *Relay) Connect(ctx context.Context) error {
	info, err := r.client.DeviceInfo(ctx)
	if err != nil {
		return err
	}
	if info.AuthEnabled && r.cfg.PasscodeSecret == "" {
		return errors.New("the relay requires its passcode; set ionlan.passcode_secret")
	}
	r.info = info
	r.polls = 0
	return r.refreshSlow(ctx)
}

// refreshSlow reads what changes rarely: groups, modes and pending commands.
func (r *Relay) refreshSlow(ctx context.Context) error {
	groups, err := r.client.RelayGroups(ctx)
	if err != nil {
		if errors.Is(err, ionlan.ErrUnsupported) {
			// Older firmware without groups: every channel alone.
			r.groups = map[int]int{1: 1, 2: 2, 3: 3, 4: 4}
			return nil
		}
		return err
	}
	r.groups = groups
	if modes, err := r.client.RelayModes(ctx); err == nil {
		r.modes = modes
	} else if !errors.Is(err, ionlan.ErrUnsupported) {
		return err
	}
	if st, err := r.client.Relays(ctx); err == nil {
		r.relays = &st
	} else if !errors.Is(err, ionlan.ErrUnsupported) {
		return err
	}
	return nil
}

// Poll implements adapter.Adapter.
func (r *Relay) Poll(ctx context.Context) ([]model.Sample, error) {
	r.polls++
	if r.polls%5 == 0 {
		if err := r.refreshSlow(ctx); err != nil {
			return nil, err
		}
	}
	m, err := r.client.Measurements(ctx)
	if err != nil {
		return nil, err
	}
	at := r.now()
	q := model.QualityGood
	if m.Stale {
		// The metering chip's data is old: an internal fault. The values
		// are kept but flagged bad.
		q = model.QualityBad
	}
	out := make([]model.Sample, 0, 64)
	add := func(k string, v model.Value, qq model.Quality) {
		out = append(out, model.Sample{Key: r.key(k), Value: v, Time: at, Quality: qq})
	}
	for _, c := range m.Channels {
		n := c.Channel
		add(ch(n, "voltage"), model.Number(c.Voltage), q)
		add(ch(n, "current"), model.Number(c.Current), q)
		add(ch(n, "power"), model.Number(c.ActivePower), q)
		add(ch(n, "apparent_power"), model.Number(c.ApparentPower), q)
		add(ch(n, "power_factor"), model.Number(c.PowerFactor), q)
		add(ch(n, "frequency"), model.Number(c.Frequency), q)
		add(ch(n, "energy_import"), model.Number(c.EnergyImported), q)
		add(ch(n, "energy_export"), model.Number(c.EnergyExported), q)
		add(ch(n, "voltage_thd"), model.Number(c.VoltageTHD*100), q)
		add(ch(n, "current_thd"), model.Number(c.CurrentTHD*100), q)
		// The relay position comes from the relay controller, not the
		// metering chip, so it stays good when the meter is stale.
		add(ch(n, "relay"), model.Bool(c.RelayOn), model.QualityGood)
		if c.Mode != "" {
			add(ch(n, "mode"), model.String(c.Mode), model.QualityGood)
		}
		if g, ok := r.groups[n]; ok {
			add(ch(n, "group"), model.Number(float64(g)), model.QualityGood)
		}
		if r.relays != nil {
			add(ch(n, "relay_pending"), model.Bool(r.relays.Desired[n-1] != nil), model.QualityGood)
		}
	}
	for g, mode := range r.modes {
		add(fmt.Sprintf("group%d.mode", g), model.String(mode.Reported), model.QualityGood)
	}
	add("neutral_earth_voltage", model.Number(m.NeutralEarthVoltage), q)
	add("meter_stale", model.Bool(m.Stale), model.QualityGood)
	if r.checksClock() {
		if at.Sub(r.clockAt) >= r.sntp.CheckEvery.D() {
			r.checkClock(ctx)
		}
		if r.haveClock {
			add("clock.offset", model.Number(r.clockDrift), model.QualityGood)
			add("clock.offset_abs", model.Number(math.Abs(r.clockDrift)), model.QualityGood)
			add("clock.synced", model.Bool(r.clockSync), model.QualityGood)
		}
	}
	return out, nil
}

// checkClock reads the relay's clock. The relay reports whole seconds, so
// the offset is good to about a second, which is what a timetable needs.
func (r *Relay) checkClock(ctx context.Context) {
	t0 := r.now()
	tm, err := r.client.Time(ctx)
	t1 := r.now()
	r.clockAt = t1
	if err != nil {
		return
	}
	mid := t0.Add(t1.Sub(t0) / 2)
	r.clockDrift = math.Round(float64(tm.Epoch-mid.UnixMilli())/100) / 10
	r.clockSync, r.haveClock = tm.Synced, true
}

// Execute implements adapter.Adapter.
func (r *Relay) Execute(ctx context.Context, c adapter.Command) (adapter.Result, error) {
	switch c.Action {
	case ActionRelaySet:
		return r.setRelay(ctx, c)
	case ActionRelayMode:
		return r.setMode(ctx, c)
	case ActionSNTP:
		if r.sntp == nil {
			return adapter.Result{}, adapter.ErrUnsupported
		}
		if err := r.client.SetSNTP(ctx, r.sntp.Servers, r.tz); err != nil {
			return adapter.Result{}, err
		}
		r.clockAt = time.Time{} // check the clock again at the next poll
		return adapter.Result{Message: fmt.Sprintf("the relay stored SNTP servers %s and time zone %s", strings.Join(r.sntp.Servers, ", "), r.tz)}, nil
	case ActionSyncClock:
		err := r.client.SyncClock(ctx)
		var conflict *ionlan.ConflictError
		if errors.As(err, &conflict) {
			return adapter.Result{}, &adapter.RejectedError{Reason: conflict.Reason}
		}
		if err != nil {
			return adapter.Result{}, err
		}
		r.clockAt = time.Time{}
		return adapter.Result{Message: "the relay started a clock synchronization"}, nil
	}
	return adapter.Result{}, adapter.ErrUnsupported
}

func (r *Relay) members(group int) []int {
	var out []int
	for chn, g := range r.groups {
		if g == group {
			out = append(out, chn)
		}
	}
	slices.Sort(out)
	return out
}

func (r *Relay) setRelay(ctx context.Context, c adapter.Command) (adapter.Result, error) {
	if c.Value.Kind() != model.KindBool {
		return adapter.Result{}, &adapter.InvalidError{Reason: "relay.set needs a boolean value: true switches on, false off"}
	}
	on := c.Value.IsTrue()
	chn := c.Channel
	switch {
	case chn == 0 && c.Group == 0:
		return adapter.Result{}, &adapter.InvalidError{Reason: "relay.set needs a channel (1-4) or a group"}
	case chn == 0:
		m := r.members(c.Group)
		if len(m) == 0 {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("group %d has no channels", c.Group)}
		}
		chn = m[0]
	case chn < 1 || chn > ionlan.Channels:
		return adapter.Result{}, &adapter.InvalidError{Reason: "channels are 1-4"}
	}
	st, err := r.client.SetRelays(ctx, map[int]bool{chn: on})
	var conflict *ionlan.ConflictError
	if errors.As(err, &conflict) {
		return adapter.Result{}, &adapter.RejectedError{Reason: conflict.Reason}
	}
	if err != nil {
		return adapter.Result{}, err
	}
	r.relays = &st
	members := r.members(r.groups[chn])
	if len(members) == 0 {
		members = []int{chn}
	}
	res := adapter.Result{}
	names := make([]string, 0, len(members))
	for _, m := range members {
		res.Expect = append(res.Expect, adapter.Expectation{Key: r.key(ch(m, "relay")), AnyOf: []model.Value{model.Bool(on)}})
		names = append(names, fmt.Sprint(m))
	}
	word := "off"
	if on {
		word = "on"
	}
	res.Message = fmt.Sprintf("the relay accepted: channel(s) %s switch %s together (group %d)", strings.Join(names, ", "), word, r.groups[chn])
	return res, nil
}

func (r *Relay) setMode(ctx context.Context, c adapter.Command) (adapter.Result, error) {
	mode := c.Value.Text()
	if c.Value.Kind() != model.KindString || !ionlan.CommandableModes[mode] {
		return adapter.Result{}, &adapter.InvalidError{Reason: "relay.mode needs one of managed, unlock, schedule, manual_override"}
	}
	if len(r.members(c.Group)) == 0 {
		return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("group %d has no channels", c.Group)}
	}
	modes, err := r.client.SetRelayModes(ctx, map[int]string{c.Group: mode})
	var conflict *ionlan.ConflictError
	if errors.As(err, &conflict) {
		return adapter.Result{}, &adapter.RejectedError{Reason: conflict.Reason}
	}
	if err != nil {
		return adapter.Result{}, err
	}
	for g, m := range modes {
		r.modes[g] = m
	}
	return adapter.Result{Message: fmt.Sprintf("the relay accepted mode %s for group %d", mode, c.Group)}, nil
}

// Close implements adapter.Adapter.
func (r *Relay) Close() error {
	r.client.Close()
	return nil
}
