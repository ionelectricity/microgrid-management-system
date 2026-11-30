package config

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/volkszaehler/mbmd/meters"
	"github.com/volkszaehler/mbmd/meters/rs485"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Device categories group devices on the dashboard.
var DeviceCategories = map[string]bool{
	"ups": true, "psu": true, "pdu": true, "relay": true, "inverter": true, "battery": true, "meter": true,
	"sensor": true, "io": true, "ev": true, "hvac": true, "dc": true, "other": true,
}

// SunSpecDevice reads a SunSpec device (inverter, meter, battery) over
// Modbus TCP or RTU. The models are found by walking the device's model
// list from the "SunS" marker.
type SunSpecDevice struct {
	URL      string `yaml:"url"`
	UnitID   uint8  `yaml:"unit_id"`
	Speed    uint   `yaml:"speed"`
	DataBits uint   `yaml:"data_bits"`
	Parity   string `yaml:"parity"`
	StopBits uint   `yaml:"stop_bits"`
	// Base is the zero-based register address of "SunS". Default: try
	// 40000, 0 and 50000.
	Base *int `yaml:"base"`
	// Models limits the models read, by id. Default every supported model
	// the device has.
	Models []int `yaml:"models"`
	// Aliases publish further points computed from SunSpec points, such
	// as pv.power from two MPPT inputs. Keys are quantities.
	Aliases map[string]Alias `yaml:"aliases"`

	// PowerLimit adds sunspec.power_limit: the active power limit, in % of
	// WMax, through model 704 (DER AC Controls) or 123 (Immediate
	// Controls), the sequence of evcc's curtailable SunSpec templates.
	PowerLimit bool `yaml:"power_limit"`
	// PowerLimitRevert is written to the limit's revert time, so the
	// inverter drops the limit by itself if it is not renewed. 0 writes
	// none.
	PowerLimitRevert Duration `yaml:"power_limit_revert"`
	// BatteryControl adds battery.mode.normal, hold and charge through
	// model 124 (Storage), with the writes of evcc's Fronius GEN24
	// template.
	BatteryControl bool `yaml:"battery_control"`
	// MaxChargeRate is the grid charging rate of battery.mode.charge, in %
	// of WChaMax. Required with battery_control.
	MaxChargeRate float64 `yaml:"max_charge_rate"`
	// Writable lists the RW points that maintenance users may write with
	// point.write, such as m124.MinRsvPct. Default none.
	Writable []string `yaml:"writable"`
}

// Alias is a sum of points, each optionally negated with a leading '-',
// times a scale.
type Alias struct {
	Sum   []string `yaml:"sum"`
	Scale float64  `yaml:"scale"`
	Unit  string   `yaml:"unit"`
	Name  string   `yaml:"name"`
}

// MbmdDevice reads an energy meter that mbmd (volkszaehler/mbmd) knows by
// model, such as the Eastron SDM630 (SDM), Janitza (JANITZA), ABB (ABB) or
// Siemens PAC2200 (PAC2200), over Modbus RTU or TCP. mbmd's register
// definitions name the registers; dc-ems reads them.
type MbmdDevice struct {
	URL      string `yaml:"url"`
	UnitID   uint8  `yaml:"unit_id"`
	Speed    uint   `yaml:"speed"`
	DataBits uint   `yaml:"data_bits"`
	Parity   string `yaml:"parity"`
	StopBits uint   `yaml:"stop_bits"`
	// Model is the mbmd meter type, such as SDM, SDM220, JANITZA, DZG.
	Model string `yaml:"model"`
	// Role prefixes the quantities: grid publishes grid.power,
	// grid.import_energy and so on, as the dashboard expects for the grid
	// connection; pv, battery, home, load or meter (the default) for
	// others.
	Role string `yaml:"role"`
	// Measurements limits what is read, by mbmd measurement name (Power,
	// Import, Export, VoltageL1, CurrentL1, ...). Default everything the
	// model has.
	Measurements []string `yaml:"measurements"`
	// Invert flips the sign of power, for a meter installed the other way
	// round, and swaps import and export.
	Invert bool `yaml:"invert"`
}

// EVCCDevice reads an evcc instance's state over its REST API and sets
// loadpoint and battery modes.
type EVCCDevice struct {
	// URL is the evcc address, such as http://192.168.10.30:7070.
	URL string `yaml:"url"`
	// TokenSecret names the secret holding an evcc API key (evcc_...).
	TokenSecret string `yaml:"token_secret"`
	// Modes are the loadpoint modes operators may choose. Default off,
	// smart and now; older evcc releases use off, now, minpv and pv.
	Modes []string `yaml:"modes"`
	// BatteryModes are the home battery modes operators may choose, such
	// as normal, holddischarge and charge. Empty disables the command.
	BatteryModes       []string `yaml:"battery_modes"`
	CAFile             string   `yaml:"ca_file"`
	InsecureSkipVerify bool     `yaml:"insecure_skip_verify"`
}

func (s *SunSpecDevice) validate(v *validator, p string) {
	checkModbusURL(v, p+".url", s.URL)
	switch s.Parity {
	case "", "none", "even", "odd":
	default:
		v.add(p+".parity", "must be none, even or odd")
	}
	if s.UnitID > 247 {
		v.add(p+".unit_id", "must be 0-247")
	}
	if s.Base != nil && (*s.Base < 0 || *s.Base > 65000) {
		v.add(p+".base", "must be a register address, 0-65000")
	}
	for q, a := range s.Aliases {
		ap := p + ".aliases." + q
		if q == "" || strings.ContainsAny(q, "/ \t") {
			v.add(ap, "the quantity may not contain '/' or spaces")
		}
		if len(a.Sum) == 0 {
			v.add(ap+".sum", "needs at least one point, such as m160.1.DCW")
		}
		for _, term := range a.Sum {
			if !strings.HasPrefix(strings.TrimPrefix(term, "-"), "m") {
				v.add(ap+".sum", "%q is not a SunSpec point such as m103.W or m160.1.DCW", term)
			}
		}
	}
	if s.BatteryControl && (s.MaxChargeRate <= 0 || s.MaxChargeRate > 100) {
		v.add(p+".max_charge_rate", "battery_control needs the grid charging rate, 1-100 %% of WChaMax")
	}
	if s.PowerLimitRevert.D() < 0 || s.PowerLimitRevert.D() > 18*time.Hour {
		v.add(p+".power_limit_revert", "must be 0 (none) to 18h")
	}
	for i, w := range s.Writable {
		parts := strings.Split(w, ".")
		if !strings.HasPrefix(w, "m") || len(parts) < 2 || len(parts) > 3 {
			v.add(fmt.Sprintf("%s.writable[%d]", p, i), "%q is not a SunSpec point such as m124.MinRsvPct", w)
		}
	}
}

// MbmdRoles are the quantity prefixes of mbmd meters.
var MbmdRoles = map[string]bool{"grid": true, "pv": true, "battery": true, "home": true, "load": true, "meter": true}

func (m *MbmdDevice) validate(v *validator, p string) {
	checkModbusURL(v, p+".url", m.URL)
	switch m.Parity {
	case "", "none", "even", "odd":
	default:
		v.add(p+".parity", "must be none, even or odd")
	}
	if m.UnitID > 247 {
		v.add(p+".unit_id", "must be 0-247")
	}
	if m.Role == "" {
		m.Role = "meter"
	}
	if !MbmdRoles[m.Role] {
		v.add(p+".role", "must be grid, pv, battery, home, load or meter")
	}
	ops, err := MbmdOperations(m.Model)
	if err != nil {
		v.add(p+".model", "%v", err)
		return
	}
	for i, name := range m.Measurements {
		meas, err := meters.MeasurementString(name)
		if err != nil {
			v.add(fmt.Sprintf("%s.measurements[%d]", p, i), "%q is not an mbmd measurement, such as Power, Import or VoltageL1", name)
			continue
		}
		if !slices.ContainsFunc(ops, func(o rs485.Operation) bool { return o.IEC61850 == meas }) {
			v.add(fmt.Sprintf("%s.measurements[%d]", p, i), "the %s meter has no %s", m.Model, name)
		}
	}
}

// MbmdOperations returns the register reads mbmd defines for a meter
// type, matching the name without regard to case.
func MbmdOperations(model string) ([]rs485.Operation, error) {
	if model == "" {
		return nil, fmt.Errorf("is required: an mbmd meter type, such as SDM, SDM220, JANITZA or DZG")
	}
	for t, factory := range rs485.Producers {
		if strings.EqualFold(t, model) {
			return factory().Produce(), nil
		}
	}
	names := make([]string, 0, len(rs485.Producers))
	for t := range rs485.Producers {
		names = append(names, t)
	}
	slices.Sort(names)
	return nil, fmt.Errorf("%q is not an mbmd meter type; use one of %s", model, strings.Join(names, ", "))
}

func checkModbusURL(v *validator, at, u string) {
	switch {
	case strings.HasPrefix(u, "tcp://"), strings.HasPrefix(u, "rtuovertcp://"), strings.HasPrefix(u, "rtu://"):
	default:
		v.add(at, "must be tcp://host:port, rtuovertcp://host:port or rtu:///dev/tty...")
	}
}

func (e *EVCCDevice) validate(v *validator, p string) {
	checkURL(v, p+".url", e.URL)
	for i, m := range e.Modes {
		if m == "" || strings.ContainsAny(m, "/ ") {
			v.add(fmt.Sprintf("%s.modes[%d]", p, i), "%q is not a mode name", m)
		}
	}
	for i, m := range e.BatteryModes {
		if m == "" || strings.ContainsAny(m, "/ ") {
			v.add(fmt.Sprintf("%s.battery_modes[%d]", p, i), "%q is not a mode name", m)
		}
	}
}

// SNTP configures time service: a server for the plant LAN, a monitor of
// the host clock against upstream servers, and the iON Smart Relays'
// own SNTP settings.
type SNTP struct {
	Server  *SNTPServer  `yaml:"server"`
	Monitor *SNTPMonitor `yaml:"monitor"`
	Relays  *SNTPRelays  `yaml:"relays"`
}

// SNTPServer answers SNTP (RFC 4330) and NTP client requests.
type SNTPServer struct {
	// Listen is host:port, port 123 by convention (needs
	// CAP_NET_BIND_SERVICE).
	Listen []string `yaml:"listen"`
	Allow  []string `yaml:"allow"`
	// Stratum served while the host clock is synchronized. Default: the
	// monitored upstream's stratum plus one, or 3 without a monitor.
	Stratum int `yaml:"stratum"`
	// LocalStratum serves the host clock as an uncalibrated local clock
	// (reference LOCL) while it is not synchronized: on an isolated LAN
	// it is the only common time. 0 answers "not synchronized" instead.
	// Default 10.
	LocalStratum *int `yaml:"local_stratum"`
}

// SNTPMonitor measures the host clock against upstream servers.
type SNTPMonitor struct {
	// Servers are host or host:port of NTP or SNTP servers.
	Servers  []string `yaml:"servers"`
	Interval Duration `yaml:"interval"`
}

// SNTPRelays configures the iON Smart Relays' SNTP client.
type SNTPRelays struct {
	// Servers are pushed to the relays by the relay.sntp command, up to
	// three. Default the first SNTP server listen address.
	Servers []string `yaml:"servers"`
	// TZ is the POSIX time zone string pushed with them, such as
	// WET0WEST,M3.5.0/1,M10.5.0. Default: from site.timezone.
	TZ string `yaml:"tz"`
	// CheckEvery reads each relay's clock this often and publishes
	// clock.offset and clock.synced. Default 1m; 0 turns it off.
	CheckEvery *Duration `yaml:"check_every"`
	// MaxOffset raises a warning when a relay clock is further off.
	// Default 5s.
	MaxOffset Duration `yaml:"max_offset"`
}

func (s *SNTP) applyDefaults() {
	if s.Server != nil && s.Server.LocalStratum == nil {
		ten := 10
		s.Server.LocalStratum = &ten
	}
	if s.Monitor != nil {
		setDur(&s.Monitor.Interval, 5*time.Minute)
	}
	if r := s.Relays; r != nil {
		if r.CheckEvery == nil {
			d := Duration(time.Minute)
			r.CheckEvery = &d
		}
		setDur(&r.MaxOffset, 5*time.Second)
		if len(r.Servers) == 0 && s.Server != nil && len(s.Server.Listen) > 0 {
			host, port, err := splitHostPortLoose(s.Server.Listen[0])
			if err == nil {
				if port == "123" || port == "" {
					r.Servers = []string{host}
				} else {
					r.Servers = []string{host + ":" + port}
				}
			}
		}
	}
}

func (s *SNTP) validate(v *validator, allowWildcard bool) {
	if sv := s.Server; sv != nil {
		checkListen(v, "sntp.server.listen", sv.Listen, allowWildcard)
		checkCIDRs(v, "sntp.server.allow", sv.Allow)
		if sv.Stratum < 0 || sv.Stratum > 15 {
			v.add("sntp.server.stratum", "must be 1-15, or 0 for automatic")
		}
		if *sv.LocalStratum < 0 || *sv.LocalStratum > 15 {
			v.add("sntp.server.local_stratum", "must be 0-15")
		}
	}
	if m := s.Monitor; m != nil {
		if len(m.Servers) == 0 {
			v.add("sntp.monitor.servers", "needs at least one server")
		}
		if m.Interval.D() < 16*time.Second {
			v.add("sntp.monitor.interval", "must be at least 16s, to spare the servers (RFC 4330 section 10)")
		}
	}
	if r := s.Relays; r != nil {
		if len(r.Servers) == 0 {
			v.add("sntp.relays.servers", "is required when there is no sntp.server")
		}
		if len(r.Servers) > 3 {
			v.add("sntp.relays.servers", "the relays take at most three servers")
		}
		for i, sv := range r.Servers {
			if len(sv) == 0 || len(sv) > 63 || strings.ContainsAny(sv, " /\"\\") {
				v.add(fmt.Sprintf("sntp.relays.servers[%d]", i), "%q is not a host name or address", sv)
			}
		}
		if r.TZ != "" && (len(r.TZ) > 63 || strings.ContainsAny(r.TZ, " \"\\")) {
			v.add("sntp.relays.tz", "%q is not a POSIX TZ string such as WET0WEST,M3.5.0/1,M10.5.0", r.TZ)
		}
	}
}

func splitHostPortLoose(s string) (string, string, error) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, "", nil
	}
	host, port := s[:i], s[i+1:]
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return host, port, nil
}

// Timer runs a command at set times: switching outputs on a schedule,
// such as lights or a ventilation stage.
type Timer struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// At is the local time of day, HH:MM, on Days.
	At   string   `yaml:"at"`
	Days []string `yaml:"days"`
	// Dates are one-off local times, 2026-12-24T08:00.
	Dates []string `yaml:"dates"`
	// Role is the role the command runs with: operator (default) or
	// maintenance. The command passes every check a user's would.
	Role     string       `yaml:"role"`
	Disabled bool         `yaml:"disabled"`
	Command  TimerCommand `yaml:"command"`
}

// TimerCommand is the command a timer sends.
type TimerCommand struct {
	Action  string `yaml:"action"`
	Target  string `yaml:"target"`
	Channel int    `yaml:"channel"`
	Group   int    `yaml:"group"`
	Sector  int    `yaml:"sector"`
	Point   string `yaml:"point"`
	Value   any    `yaml:"value"`
}

// ToValue converts a YAML scalar to a point value.
func ToValue(x any) (model.Value, bool) {
	switch v := x.(type) {
	case nil:
		return model.Value{}, false
	case bool:
		return model.Bool(v), true
	case int:
		return model.Number(float64(v)), true
	case float64:
		return model.Number(v), true
	case string:
		return model.String(v), true
	}
	return model.Value{}, false
}

func (t *Timer) validate(v *validator, p string, loc *time.Location) {
	if !model.ValidID(t.ID) {
		v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
	}
	if t.Name == "" {
		t.Name = t.ID
	}
	if t.At == "" && len(t.Dates) == 0 {
		v.add(p, "needs at (with days) or dates")
	}
	if t.At != "" {
		if m, err := ParseClock(t.At); err != nil || m >= 24*60 {
			v.add(p+".at", "%q is not a time of day such as 07:30", t.At)
		}
		if _, err := ParseDays(t.Days); err != nil || len(t.Days) == 0 {
			v.add(p+".days", "needs days: mon-sun, weekdays, weekends or daily")
		}
	}
	for i, d := range t.Dates {
		if _, err := ParseLocalTime(d, loc); err != nil || !strings.Contains(d, "T") {
			v.add(fmt.Sprintf("%s.dates[%d]", p, i), "%q is not a local time such as 2026-12-24T08:00", d)
		}
	}
	switch t.Role {
	case "":
		t.Role = "operator"
	case "operator", "maintenance":
	default:
		v.add(p+".role", "must be operator or maintenance")
	}
	c := t.Command
	if c.Action == "" || c.Target == "" {
		v.add(p+".command", "needs action and target")
	}
	if c.Value != nil {
		if _, ok := ToValue(c.Value); !ok {
			v.add(p+".command.value", "must be a boolean, a number or a string")
		}
	}
}
