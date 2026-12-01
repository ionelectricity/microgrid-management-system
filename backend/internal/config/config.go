// Package config reads, completes and validates config.yaml, the single
// configuration file of dc-ems, and the secrets file it points to.
//
// Unknown keys are errors, so that a typo never silently disables a setting.
// Validation reports every problem at once, each with its path in the file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Config is the content of config.yaml.
type Config struct {
	Site    Site        `yaml:"site"`
	Server  Server      `yaml:"server"`
	Storage Storage     `yaml:"storage"`
	Auth    Auth        `yaml:"auth"`
	Poll    Poll        `yaml:"poll"`
	Log     Log         `yaml:"log"`
	Devices []Device    `yaml:"devices"`
	Alarms  []AlarmRule `yaml:"alarms"`
	// DCGrid enables the DC microgrid module. Leave it out to run without
	// any DC microgrid features.
	DCGrid *DCGrid `yaml:"dcgrid"`
	// EnvMon enables the environment monitoring module (zones, dew point,
	// PUE).
	EnvMon *EnvMon `yaml:"envmon"`
	// Notifications deliver alarms by e-mail, SMS, webhook and SNMP trap.
	Notifications *Notifications `yaml:"notifications"`
	// AlarmSchedules ignore or silence chosen alarms at set times.
	AlarmSchedules []AlarmSchedule `yaml:"alarm_schedules"`
	// Timers send commands at set times.
	Timers []Timer `yaml:"timers"`
	// SNMP enables the SNMP agent and the trap receiver.
	SNMP *SNMP `yaml:"snmp"`
	// SNTP enables the time server, the clock monitor and the relays'
	// time settings.
	SNTP   *SNTP  `yaml:"sntp"`
	Audit  Audit  `yaml:"audit"`
	System System `yaml:"system"`
	// Energy configures the 15-minute energy accounting.
	Energy Energy `yaml:"energy"`
	// Tariffs price the grid energy; Plans run loads in the cheapest
	// slots.
	Tariffs *Tariffs `yaml:"tariffs"`
	Plans   []Plan   `yaml:"plans"`
	// OCPP is the central system for charge points (driver ocpp).
	OCPP *OCPP `yaml:"ocpp"`
	// Circuits cap the charge points and loadpoints under their ratings.
	Circuits []Circuit `yaml:"circuits"`
	// FloorPlans are drawings with live markers.
	FloorPlans []FloorPlan `yaml:"floorplans"`
	// Reports schedules the site report.
	Reports *Reports `yaml:"reports"`
	// SecretsFile holds device passcodes and the first administrator's
	// password. It lives outside the repository, readable only by the
	// service user.
	SecretsFile string `yaml:"secrets_file"`

	// Dir is the directory of the config file; relative paths resolve
	// against it.
	Dir string `yaml:"-"`
	// Secrets is the parsed secrets file.
	Secrets Secrets `yaml:"-"`
}

// Site identifies the installation.
type Site struct {
	ID       string `yaml:"id" json:"id"`
	Name     string `yaml:"name" json:"name"`
	Timezone string `yaml:"timezone" json:"timezone"`
}

// Server configures the HTTPS listener.
type Server struct {
	// Listen lists host:port addresses. Each host must be an address of the
	// plant LAN interface.
	Listen []string `yaml:"listen"`
	// Interface binds to every address of a network interface, such as
	// "eth0", on Port. Use it or Listen.
	Interface string `yaml:"interface"`
	Port      int    `yaml:"port"`
	// AllowWildcard permits 0.0.0.0 and [::]. Off by default, because the
	// service must never be reachable from outside the plant network.
	AllowWildcard bool       `yaml:"allow_wildcard"`
	TLS           TLS        `yaml:"tls"`
	Web           []WebMount `yaml:"web"`
	// TrustedOrigins are extra browser origins, such as a development
	// server, allowed to send commands and open the WebSocket.
	TrustedOrigins []string `yaml:"trusted_origins"`
	// MetricsAllow lists the networks allowed to read /metrics without a
	// session. Loopback is always allowed.
	MetricsAllow []string `yaml:"metrics_allow"`
}

// TLS modes.
const (
	TLSSelfSigned = "self_signed"
	TLSFiles      = "files"
	TLSOff        = "off"
)

// TLS configures the server certificate.
type TLS struct {
	// Mode is self_signed (default: generated on first start and kept in
	// the storage directory), files (a site certificate), or off (plain
	// HTTP, only behind a TLS-terminating proxy on the same host).
	Mode     string `yaml:"mode"`
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// WebMount serves a built single-page application under a path.
type WebMount struct {
	Path string `yaml:"path"`
	Dir  string `yaml:"dir"`
	// App names the application, so that the apps can link to each
	// other: data-centers (this repository's app) or dc-microgrid.
	// Default: the last element of Path.
	App string `yaml:"app"`
}

// AppName returns App, or the last element of Path ("" for /).
func (m WebMount) AppName() string {
	if m.App != "" {
		return m.App
	}
	p := strings.Trim(m.Path, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	return p
}

// Storage configures the SQLite database.
type Storage struct {
	Path      string    `yaml:"path"`
	Retention Retention `yaml:"retention"`
}

// Retention says how long each kind of record is kept.
type Retention struct {
	Raw      Duration `yaml:"raw"`
	Minute   Duration `yaml:"minute"`
	Events   Duration `yaml:"events"`
	Commands Duration `yaml:"commands"`
	// Energy keeps the 15-minute energy slots. Default 10 years.
	Energy Duration `yaml:"energy"`
}

// Auth configures users, sessions and login throttling.
type Auth struct {
	SessionIdle Duration   `yaml:"session_idle"`
	SessionMax  Duration   `yaml:"session_max"`
	Argon2      Argon2     `yaml:"argon2"`
	LoginLimit  LoginLimit `yaml:"login_limit"`
}

// Argon2 holds the argon2id cost parameters for new password hashes.
type Argon2 struct {
	MemoryKiB   uint32 `yaml:"memory_kib"`
	Iterations  uint32 `yaml:"iterations"`
	Parallelism uint8  `yaml:"parallelism"`
}

// LoginLimit throttles failed logins per client address and per user name.
type LoginLimit struct {
	MaxFailures int      `yaml:"max_failures"`
	Window      Duration `yaml:"window"`
	Lockout     Duration `yaml:"lockout"`
	MaxLockout  Duration `yaml:"max_lockout"`
}

// Poll holds the defaults for device polling.
type Poll struct {
	Interval Duration `yaml:"interval"`
	Timeout  Duration `yaml:"timeout"`
	// StaleAfter marks a value stale when no fresh value has arrived for
	// this long.
	StaleAfter Duration `yaml:"stale_after"`
	// CommLossAfter declares a device down after this long without a
	// successful poll.
	CommLossAfter Duration `yaml:"comm_loss_after"`
	// CommandTTL is how long a command may wait before it is dropped.
	CommandTTL Duration `yaml:"command_ttl"`
}

// Log configures structured logging.
type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// Device drivers.
const (
	DriverIonLAN    = "ionlan"
	DriverModbus    = "modbus"
	DriverSimulator = "simulator"
	DriverSNMP      = "snmp"
	DriverSunSpec   = "sunspec"
	DriverEVCC      = "evcc"
	DriverMbmd      = "mbmd"
)

const driverList = "ionlan, modbus, sunspec, mbmd, snmp, evcc, ocpp or simulator"

// Device is one polled device.
type Device struct {
	ID     string `yaml:"id"`
	Name   string `yaml:"name"`
	Driver string `yaml:"driver"`
	// Category groups the device on the dashboard: ups, psu, pdu, relay,
	// inverter, battery, meter, sensor, io, ev, hvac, dc or other.
	Category string `yaml:"category"`
	// Location says where the device is, such as "Room 1, rack A3".
	Location     string   `yaml:"location"`
	Disabled     bool     `yaml:"disabled"`
	PollInterval Duration `yaml:"poll_interval"`
	Timeout      Duration `yaml:"timeout"`
	// CommsAlarm raises an alarm when the device stops answering. On by
	// default.
	CommsAlarm *bool `yaml:"comms_alarm"`

	IonLAN    *IonLAN        `yaml:"ionlan"`
	Modbus    *Modbus        `yaml:"modbus"`
	Simulator *Simulator     `yaml:"simulator"`
	SNMP      *SNMPDevice    `yaml:"snmp"`
	SunSpec   *SunSpecDevice `yaml:"sunspec"`
	EVCC      *EVCCDevice    `yaml:"evcc"`
	Mbmd      *MbmdDevice    `yaml:"mbmd"`
	OCPP      *OCPPDevice    `yaml:"ocpp"`
}

// CommsAlarmEnabled reports whether a comms-loss alarm is wanted.
func (d *Device) CommsAlarmEnabled() bool { return d.CommsAlarm == nil || *d.CommsAlarm }

// IonLAN configures an iON Smart Relay reached over its LAN REST API.
type IonLAN struct {
	// URL is https://<address> for units built with HTTPS, otherwise
	// http://<address>.
	URL string `yaml:"url"`
	// PasscodeSecret names the secret holding the unit's 8-digit passcode.
	PasscodeSecret string `yaml:"passcode_secret"`
	// CAFile pins the CA that signed the unit's certificate.
	CAFile string `yaml:"ca_file"`
	// ClientCertFile and ClientKeyFile authenticate to units built for
	// mutual TLS.
	ClientCertFile string `yaml:"client_cert_file"`
	ClientKeyFile  string `yaml:"client_key_file"`
	// InsecureSkipVerify accepts any server certificate. Bench use only.
	InsecureSkipVerify bool `yaml:"insecure_skip_verify"`
	// Channels names the four channels, for example "PDU A feed".
	Channels map[int]string `yaml:"channels"`
}

// Modbus configures a Modbus TCP or RTU device.
type Modbus struct {
	// URL is tcp://host:502, rtuovertcp://host:port or rtu:///dev/ttyUSB0.
	URL      string `yaml:"url"`
	UnitID   uint8  `yaml:"unit_id"`
	Speed    uint   `yaml:"speed"`
	DataBits uint   `yaml:"data_bits"`
	Parity   string `yaml:"parity"`
	StopBits uint   `yaml:"stop_bits"`
	// Map is the register map file, relative to the config directory.
	Map string `yaml:"map"`
	// Params set the map's parameters, such as a battery's minimum state
	// of charge, which its commands write.
	Params map[string]float64 `yaml:"params"`

	// RegisterMap is the loaded map.
	RegisterMap *RegisterMap `yaml:"-"`
}

// Simulator profiles.
const (
	ProfileDataCenter  = "datacenter"
	ProfileDCBus       = "dcbus"
	ProfileChargePoint = "chargepoint"
)

// Simulator configures the simulator adapter. Its values are always flagged
// as simulated.
type Simulator struct {
	Profile string `yaml:"profile"`
	Seed    int64  `yaml:"seed"`
	// Zones is the number of aisle pairs in the datacenter profile.
	Zones int `yaml:"zones"`
	// Sectors is the number of sector controllers in the dcbus profile.
	Sectors int `yaml:"sectors"`
	// Station is the ocpp device the chargepoint profile connects as, to
	// dc-ems's own central system.
	Station string `yaml:"station"`
}

// Severities.
const (
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// AlarmRule is one configured alarm.
type AlarmRule struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Point is the point key the rule watches.
	Point string `yaml:"point"`
	// High and Low raise when the value reaches a limit.
	High *Levels `yaml:"high"`
	Low  *Levels `yaml:"low"`
	// Equals raises when the value equals a given value, for example a
	// leak contact being true.
	Equals *Equals `yaml:"equals"`
	// Deadband is how far back over a limit the value must go to clear.
	Deadband float64 `yaml:"deadband"`
	// Delay is how long the condition must last before the alarm raises.
	Delay Duration `yaml:"delay"`
	// ClearDelay is how long the condition must be gone before it clears.
	ClearDelay Duration `yaml:"clear_delay"`
}

// Levels are the warning and critical limits of one side of a value.
type Levels struct {
	Warning  *float64 `yaml:"warning"`
	Critical *float64 `yaml:"critical"`
}

// Equals raises when the value equals Value.
type Equals struct {
	Value    any    `yaml:"value"`
	Severity string `yaml:"severity"`
}

// Load reads and validates the config file at path, its register maps and
// its secrets file.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(raw, filepath.Dir(abs))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse decodes, completes and validates a config. dir resolves relative
// paths.
func Parse(raw []byte, dir string) (*Config, error) {
	c := &Config{}
	if err := decodeStrict(raw, c); err != nil {
		return nil, err
	}
	c.Dir = dir
	c.applyDefaults()
	v := &validator{}
	c.validate(v)
	if err := v.err(); err != nil {
		return nil, err
	}
	if err := c.loadExternal(); err != nil {
		return nil, err
	}
	return c, nil
}

func decodeStrict(raw []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("the file is empty")
		}
		return err
	}
	return nil
}

// Resolve returns p made absolute against the config directory.
func (c *Config) Resolve(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.Dir, p)
}

func (c *Config) applyDefaults() {
	if c.Site.Timezone == "" {
		c.Site.Timezone = "UTC"
	}
	if c.Server.Port == 0 {
		c.Server.Port = 8443
	}
	if c.Server.TLS.Mode == "" {
		c.Server.TLS.Mode = TLSSelfSigned
	}
	if c.Storage.Path == "" {
		c.Storage.Path = "dc-ems.db"
	}
	r := &c.Storage.Retention
	setDur(&r.Raw, 7*24*time.Hour)
	setDur(&r.Minute, 365*24*time.Hour)
	setDur(&r.Events, 2*365*24*time.Hour)
	setDur(&r.Commands, 2*365*24*time.Hour)
	setDur(&r.Energy, 10*365*24*time.Hour)

	a := &c.Auth
	setDur(&a.SessionIdle, 30*time.Minute)
	setDur(&a.SessionMax, 12*time.Hour)
	// OWASP's minimum argon2id parameters: 19 MiB, 2 passes, 1 lane.
	if a.Argon2.MemoryKiB == 0 {
		a.Argon2.MemoryKiB = 19 * 1024
	}
	if a.Argon2.Iterations == 0 {
		a.Argon2.Iterations = 2
	}
	if a.Argon2.Parallelism == 0 {
		a.Argon2.Parallelism = 1
	}
	if a.LoginLimit.MaxFailures == 0 {
		a.LoginLimit.MaxFailures = 5
	}
	setDur(&a.LoginLimit.Window, 15*time.Minute)
	setDur(&a.LoginLimit.Lockout, time.Minute)
	setDur(&a.LoginLimit.MaxLockout, 15*time.Minute)

	p := &c.Poll
	setDur(&p.Interval, time.Second)
	setDur(&p.Timeout, p.Interval.D()*8/10)
	setDur(&p.StaleAfter, 3*p.Interval.D())
	setDur(&p.CommLossAfter, 5*p.Interval.D())
	setDur(&p.CommandTTL, 10*time.Second)

	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.Format == "" {
		c.Log.Format = "json"
	}
	for i := range c.Devices {
		d := &c.Devices[i]
		if d.Name == "" {
			d.Name = d.ID
		}
		setDur(&d.PollInterval, p.Interval.D())
		setDur(&d.Timeout, min(p.Timeout.D(), d.PollInterval.D()))
		if d.Modbus != nil {
			if d.Modbus.UnitID == 0 {
				d.Modbus.UnitID = 1
			}
			if strings.HasPrefix(d.Modbus.URL, "rtu://") && d.Modbus.Speed == 0 {
				d.Modbus.Speed = 9600
			}
		}
		if s := d.SunSpec; s != nil {
			if s.UnitID == 0 {
				s.UnitID = 1
			}
			if strings.HasPrefix(s.URL, "rtu://") && s.Speed == 0 {
				s.Speed = 9600
			}
		}
		if s := d.SNMP; s != nil {
			if s.Version == "" {
				s.Version = "v2c"
			}
			if s.Retries == 0 {
				s.Retries = 1
			}
		}
		if e := d.EVCC; e != nil && len(e.Modes) == 0 {
			e.Modes = []string{"off", "smart", "now"}
		}
		if d.Driver == DriverSimulator && d.Simulator == nil {
			d.Simulator = &Simulator{Profile: ProfileDataCenter}
		}
		if d.Category == "" {
			switch {
			case d.Driver == DriverIonLAN:
				d.Category = "relay"
			case d.Driver == DriverSunSpec:
				d.Category = "inverter"
			case d.Driver == DriverEVCC:
				d.Category = "ev"
			case d.Simulator != nil && d.Simulator.Profile == ProfileDCBus:
				d.Category = "dc"
			case d.Simulator != nil:
				d.Category = "sensor"
			default:
				d.Category = "other"
			}
		}
		if d.Simulator != nil {
			if d.Simulator.Zones == 0 {
				d.Simulator.Zones = 2
			}
			if d.Simulator.Sectors == 0 {
				d.Simulator.Sectors = 3
			}
		}
	}
	for i := range c.Alarms {
		if c.Alarms[i].Name == "" {
			c.Alarms[i].Name = c.Alarms[i].ID
		}
	}
	if c.DCGrid != nil {
		c.DCGrid.applyDefaults()
	}
	if c.Notifications != nil {
		c.Notifications.applyDefaults()
	}
	if c.SNTP != nil {
		c.SNTP.applyDefaults()
	}
	for i := range c.AlarmSchedules {
		if c.AlarmSchedules[i].Name == "" {
			c.AlarmSchedules[i].Name = c.AlarmSchedules[i].ID
		}
	}
	c.System.applyDefaults()
}

// Location returns the site's time zone.
func (c *Config) Location() *time.Location {
	loc, err := time.LoadLocation(c.Site.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

func setDur(d *Duration, def time.Duration) {
	if *d == 0 {
		*d = Duration(def)
	}
}

func (c *Config) validate(v *validator) {
	if !model.ValidID(c.Site.ID) {
		v.add("site.id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
	}
	if c.Site.Name == "" {
		v.add("site.name", "is required")
	}
	if _, err := time.LoadLocation(c.Site.Timezone); err != nil {
		v.add("site.timezone", "%q is not an IANA time zone such as Europe/Lisbon", c.Site.Timezone)
	}
	c.validateServer(v)
	if c.Storage.Path == "" {
		v.add("storage.path", "is required")
	}
	if c.Storage.Retention.Raw.D() < time.Hour {
		v.add("storage.retention.raw", "must be at least 1h")
	}
	if c.Storage.Retention.Minute.D() < c.Storage.Retention.Raw.D() {
		v.add("storage.retention.minute", "must be at least as long as storage.retention.raw")
	}
	if c.Auth.SessionIdle.D() < time.Minute || c.Auth.SessionMax.D() < c.Auth.SessionIdle.D() {
		v.add("auth", "session_idle must be at least 1m and session_max at least session_idle")
	}
	if c.Auth.Argon2.MemoryKiB < 8*1024 || c.Auth.Argon2.Iterations < 1 {
		v.add("auth.argon2", "memory_kib must be at least 8192 and iterations at least 1")
	}
	if c.Poll.Interval.D() < 100*time.Millisecond {
		v.add("poll.interval", "must be at least 100ms")
	}
	if c.Poll.StaleAfter.D() < c.Poll.Interval.D() {
		v.add("poll.stale_after", "must be at least poll.interval")
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		v.add("log.level", "must be debug, info, warn or error")
	}
	switch c.Log.Format {
	case "json", "text":
	default:
		v.add("log.format", "must be json or text")
	}

	ids := map[string]bool{}
	for id := range ReservedIDs {
		ids[id] = true
	}
	for i := range c.Devices {
		d := &c.Devices[i]
		path := fmt.Sprintf("devices[%d]", i)
		if !model.ValidID(d.ID) {
			v.add(path+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if ids[d.ID] {
			v.add(path+".id", "%q is used twice or is reserved (dc, env, site, snmp)", d.ID)
		}
		ids[d.ID] = true
		d.validate(v, path)
	}
	loc, err := time.LoadLocation(c.Site.Timezone)
	if err != nil {
		loc = time.UTC
	}
	schedIDs := map[string]bool{}
	for i := range c.AlarmSchedules {
		s := &c.AlarmSchedules[i]
		p := fmt.Sprintf("alarm_schedules[%d]", i)
		if schedIDs[s.ID] {
			v.add(p+".id", "%q is used twice", s.ID)
		}
		schedIDs[s.ID] = true
		s.validate(v, p, loc)
	}
	timerIDs := map[string]bool{}
	for i := range c.Timers {
		t := &c.Timers[i]
		p := fmt.Sprintf("timers[%d]", i)
		if timerIDs[t.ID] {
			v.add(p+".id", "%q is used twice", t.ID)
		}
		timerIDs[t.ID] = true
		t.validate(v, p, loc)
	}
	if c.Notifications != nil {
		c.Notifications.validate(v)
	}
	if c.SNMP != nil {
		c.SNMP.validate(v, c.Server.AllowWildcard)
	}
	if c.SNTP != nil {
		c.SNTP.validate(v, c.Server.AllowWildcard)
	}
	c.System.validate(v)
	c.Energy.validate(v)
	stations := map[string]string{}
	for i := range c.Devices {
		d := &c.Devices[i]
		if d.Driver != DriverOCPP || d.OCPP == nil {
			continue
		}
		if c.OCPP == nil {
			v.add(fmt.Sprintf("devices[%d]", i), "driver ocpp needs the ocpp section, where the stations connect")
		}
		if other, ok := stations[d.OCPP.StationID]; ok {
			v.add(fmt.Sprintf("devices[%d].ocpp.station_id", i), "%q is also %s's", d.OCPP.StationID, other)
		}
		stations[d.OCPP.StationID] = d.ID
	}
	if c.OCPP != nil {
		c.OCPP.validate(v, c.Server.AllowWildcard)
		if c.OCPP.TLS && c.Server.TLS.Mode == TLSOff {
			v.add("ocpp.tls", "needs the server's certificate: server.tls.mode self_signed or files")
		}
	}
	validateCircuits(v, c)
	validateFloorPlans(v, c)
	if c.Reports != nil {
		c.Reports.validate(v, c)
	}
	if c.Tariffs != nil {
		c.Tariffs.validate(v, c)
	}
	planIDs := map[string]bool{}
	for i := range c.Plans {
		p := fmt.Sprintf("plans[%d]", i)
		if planIDs[c.Plans[i].ID] {
			v.add(p+".id", "%q is used twice", c.Plans[i].ID)
		}
		planIDs[c.Plans[i].ID] = true
		c.Plans[i].validate(v, p, c)
	}
	ruleIDs := map[string]bool{}
	for i := range c.Alarms {
		path := fmt.Sprintf("alarms[%d]", i)
		r := &c.Alarms[i]
		if !model.ValidID(r.ID) {
			v.add(path+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if ruleIDs[r.ID] {
			v.add(path+".id", "%q is used twice", r.ID)
		}
		ruleIDs[r.ID] = true
		r.validate(v, path)
	}
	if c.DCGrid != nil {
		c.DCGrid.validate(v)
	}
	if c.EnvMon != nil {
		c.EnvMon.validate(v)
	}
}

func (c *Config) validateServer(v *validator) {
	s := &c.Server
	if len(s.Listen) == 0 && s.Interface == "" {
		v.add("server", "set listen (host:port on the plant LAN) or interface (for example eth0)")
	}
	if len(s.Listen) > 0 && s.Interface != "" {
		v.add("server", "set listen or interface, not both")
	}
	for i, l := range s.Listen {
		host, port, err := net.SplitHostPort(l)
		if err != nil || port == "" {
			v.add(fmt.Sprintf("server.listen[%d]", i), "%q is not host:port", l)
			continue
		}
		ip := net.ParseIP(host)
		if host == "" || (ip != nil && ip.IsUnspecified()) {
			if !s.AllowWildcard {
				v.add(fmt.Sprintf("server.listen[%d]", i), "%q listens on every interface; give the plant LAN address, or set allow_wildcard", l)
			}
		} else if ip == nil && host != "localhost" {
			v.add(fmt.Sprintf("server.listen[%d]", i), "%q: the host must be an IP address", l)
		}
	}
	if s.Port < 1 || s.Port > 65535 {
		v.add("server.port", "must be 1-65535")
	}
	switch s.TLS.Mode {
	case TLSSelfSigned, TLSOff:
	case TLSFiles:
		if s.TLS.CertFile == "" || s.TLS.KeyFile == "" {
			v.add("server.tls", "mode files needs cert_file and key_file")
		}
	default:
		v.add("server.tls.mode", "must be self_signed, files or off")
	}
	for i, w := range s.Web {
		p := fmt.Sprintf("server.web[%d]", i)
		if !strings.HasPrefix(w.Path, "/") || !strings.HasSuffix(w.Path, "/") {
			v.add(p+".path", "must start and end with /, for example /data-centers/")
		}
		if strings.HasPrefix(w.Path, "/api/") || w.Path == "/health/" || w.Path == "/metrics/" {
			v.add(p+".path", "%q is reserved", w.Path)
		}
		if w.Dir == "" {
			v.add(p+".dir", "is required")
		}
	}
	for i, o := range s.TrustedOrigins {
		if !strings.HasPrefix(o, "http://") && !strings.HasPrefix(o, "https://") {
			v.add(fmt.Sprintf("server.trusted_origins[%d]", i), "%q must be an origin such as https://host:port", o)
		}
	}
	for i, n := range s.MetricsAllow {
		if _, _, err := net.ParseCIDR(n); err != nil {
			v.add(fmt.Sprintf("server.metrics_allow[%d]", i), "%q is not a CIDR network such as 192.168.10.0/24", n)
		}
	}
}

// ReservedIDs are device ids the modules publish under.
var ReservedIDs = map[string]bool{"dc": true, "env": true, "site": true, "snmp": true, "circuit": true}

func (d *Device) validate(v *validator, path string) {
	blocks := 0
	for _, b := range []bool{d.IonLAN != nil, d.Modbus != nil, d.Simulator != nil, d.SNMP != nil, d.SunSpec != nil, d.EVCC != nil, d.Mbmd != nil, d.OCPP != nil} {
		if b {
			blocks++
		}
	}
	if blocks > 1 {
		v.add(path, "has settings for more than one driver")
	}
	if d.PollInterval.D() < 100*time.Millisecond {
		v.add(path+".poll_interval", "must be at least 100ms")
	}
	if d.Category != "" && !DeviceCategories[d.Category] {
		v.add(path+".category", "%q is not one of ups, psu, pdu, relay, inverter, battery, meter, sensor, io, ev, hvac, dc, other", d.Category)
	}
	switch d.Driver {
	case DriverSNMP:
		s := d.SNMP
		if s == nil {
			v.add(path+".snmp", "is required for driver snmp")
			return
		}
		if s.Target == "" {
			v.add(path+".snmp.target", "is required: host or host:port")
		}
		checkSNMPVersion(v, path+".snmp", s.Version, s.CommunitySecret, s.User)
		if s.Map == "" {
			v.add(path+".snmp.map", "is required: the OID map file of the device model")
		}
		if s.Retries < 0 || s.Retries > 5 {
			v.add(path+".snmp.retries", "must be 0-5")
		}
		if d.PollInterval.D() < time.Second {
			v.add(path+".poll_interval", "SNMP devices are polled at most once a second")
		}
		return
	case DriverSunSpec:
		if d.SunSpec == nil {
			v.add(path+".sunspec", "is required for driver sunspec")
			return
		}
		d.SunSpec.validate(v, path+".sunspec")
		return
	case DriverMbmd:
		if d.Mbmd == nil {
			v.add(path+".mbmd", "is required for driver mbmd")
			return
		}
		d.Mbmd.validate(v, path+".mbmd")
		return
	case DriverOCPP:
		if d.OCPP == nil {
			d.OCPP = &OCPPDevice{}
		}
		d.OCPP.validate(v, path+".ocpp", d.ID)
		return
	case DriverEVCC:
		if d.EVCC == nil {
			v.add(path+".evcc", "is required for driver evcc")
			return
		}
		d.EVCC.validate(v, path+".evcc")
		if d.PollInterval.D() < time.Second {
			v.add(path+".poll_interval", "evcc is read at most once a second")
		}
		return
	}
	switch d.Driver {
	case DriverIonLAN:
		if d.IonLAN == nil {
			v.add(path+".ionlan", "is required for driver ionlan")
			return
		}
		u := d.IonLAN.URL
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			v.add(path+".ionlan.url", "must start with https:// or http://")
		}
		if (d.IonLAN.ClientCertFile == "") != (d.IonLAN.ClientKeyFile == "") {
			v.add(path+".ionlan", "client_cert_file and client_key_file go together")
		}
		for ch := range d.IonLAN.Channels {
			if ch < 1 || ch > 4 {
				v.add(path+".ionlan.channels", "channel %d does not exist; channels are 1-4", ch)
			}
		}
	case DriverModbus:
		if d.Modbus == nil {
			v.add(path+".modbus", "is required for driver modbus")
			return
		}
		m := d.Modbus
		switch {
		case strings.HasPrefix(m.URL, "tcp://"), strings.HasPrefix(m.URL, "rtuovertcp://"):
		case strings.HasPrefix(m.URL, "rtu://"):
		default:
			v.add(path+".modbus.url", "must be tcp://host:port, rtuovertcp://host:port or rtu:///dev/tty...")
		}
		switch m.Parity {
		case "", "none", "even", "odd":
		default:
			v.add(path+".modbus.parity", "must be none, even or odd")
		}
		if m.UnitID > 247 {
			v.add(path+".modbus.unit_id", "must be 0-247")
		}
		if m.Map == "" {
			v.add(path+".modbus.map", "is required: the register map file of the device model")
		}
	case DriverSimulator:
		switch d.Simulator.Profile {
		case ProfileDataCenter, ProfileDCBus:
		case ProfileChargePoint:
			if d.Simulator.Station == "" {
				v.add(path+".simulator.station", "names the ocpp device the simulated charge point connects as")
			}
		default:
			v.add(path+".simulator.profile", "must be datacenter, dcbus or chargepoint")
		}
		if d.Simulator.Zones < 1 || d.Simulator.Zones > 32 {
			v.add(path+".simulator.zones", "must be 1-32")
		}
		if d.Simulator.Sectors < 1 || d.Simulator.Sectors > 16 {
			v.add(path+".simulator.sectors", "must be 1-16")
		}
	case "":
		v.add(path+".driver", "is required: "+driverList)
	default:
		v.add(path+".driver", "%q is unknown; use "+driverList, d.Driver)
	}
}

func (r *AlarmRule) validate(v *validator, path string) {
	if _, err := model.ParseKey(r.Point); err != nil {
		v.add(path+".point", "%v", err)
	}
	kinds := 0
	if r.High != nil || r.Low != nil {
		kinds++
	}
	if r.Equals != nil {
		kinds++
	}
	if kinds != 1 {
		v.add(path, "needs high and/or low limits, or equals")
	}
	checkLevels := func(name string, l *Levels, higherIsWorse bool) {
		if l == nil {
			return
		}
		if l.Warning == nil && l.Critical == nil {
			v.add(path+"."+name, "needs warning and/or critical")
		}
		if l.Warning != nil && l.Critical != nil {
			if higherIsWorse && *l.Critical < *l.Warning {
				v.add(path+"."+name, "critical must be at or above warning")
			}
			if !higherIsWorse && *l.Critical > *l.Warning {
				v.add(path+"."+name, "critical must be at or below warning")
			}
		}
	}
	checkLevels("high", r.High, true)
	checkLevels("low", r.Low, false)
	if r.Deadband < 0 {
		v.add(path+".deadband", "must not be negative")
	}
	if r.Equals != nil {
		switch r.Equals.Value.(type) {
		case bool, int, float64, string:
		default:
			v.add(path+".equals.value", "must be a boolean, a number or a string")
		}
		switch r.Equals.Severity {
		case "":
			r.Equals.Severity = SeverityCritical
		case SeverityWarning, SeverityCritical:
		default:
			v.add(path+".equals.severity", "must be warning or critical")
		}
	}
}

// loadExternal reads the register maps and the secrets file.
func (c *Config) loadExternal() error {
	v := &validator{}
	for i := range c.Devices {
		d := &c.Devices[i]
		if d.SNMP != nil {
			m, err := LoadOIDMap(c.Resolve(d.SNMP.Map))
			if err != nil {
				v.add(fmt.Sprintf("devices[%d].snmp.map", i), "%v", err)
			} else {
				d.SNMP.OIDMap = m
			}
		}
		if d.Modbus == nil {
			continue
		}
		m, err := LoadRegisterMap(c.Resolve(d.Modbus.Map))
		if err != nil {
			v.add(fmt.Sprintf("devices[%d].modbus.map", i), "%v", err)
			continue
		}
		if err := m.Resolve(d.Modbus.Params); err != nil {
			v.add(fmt.Sprintf("devices[%d].modbus", i), "%v", err)
			continue
		}
		d.Modbus.RegisterMap = m
	}
	c.loadFloorPlans(v)
	if c.SecretsFile != "" {
		s, err := LoadSecrets(c.Resolve(c.SecretsFile))
		if err != nil {
			v.add("secrets_file", "%v", err)
		} else {
			c.Secrets = *s
		}
	}
	need := func(at, name string) {
		if name == "" {
			return
		}
		if _, ok := c.Secrets.Values[name]; !ok {
			v.add(at, "secret %q is not in the secrets file", name)
		}
	}
	// RFC 3414 section 11.2: SNMPv3 passphrases have at least 8
	// characters; net-snmp and most managers refuse shorter ones.
	pass := func(at, name string) {
		need(at, name)
		if val, ok := c.Secrets.Values[name]; ok && len(val) < 8 {
			v.add(at, "secret %q is shorter than 8 characters, the SNMPv3 minimum", name)
		}
	}
	user := func(at string, u *SNMPUser) {
		if u == nil {
			return
		}
		pass(at+".auth_secret", u.AuthSecret)
		if u.Priv != "none" {
			pass(at+".priv_secret", u.PrivSecret)
		}
	}
	for i := range c.Devices {
		d := &c.Devices[i]
		p := fmt.Sprintf("devices[%d]", i)
		if d.IonLAN != nil {
			need(p+".ionlan.passcode_secret", d.IonLAN.PasscodeSecret)
		}
		if d.SNMP != nil {
			need(p+".snmp.community_secret", d.SNMP.CommunitySecret)
			user(p+".snmp.user", d.SNMP.User)
		}
		if d.EVCC != nil {
			need(p+".evcc.token_secret", d.EVCC.TokenSecret)
		}
		if d.OCPP != nil {
			need(p+".ocpp.password_secret", d.OCPP.PasswordSecret)
		}
	}
	if n := c.Notifications; n != nil {
		for i := range n.Channels {
			ch := &n.Channels[i]
			p := fmt.Sprintf("notifications.channels[%d]", i)
			switch {
			case ch.Email != nil:
				need(p+".email.password_secret", ch.Email.PasswordSecret)
			case ch.SMS != nil:
				for h, s := range ch.SMS.HeaderSecrets {
					need(p+".sms.header_secrets."+h, s)
				}
			case ch.Webhook != nil:
				need(p+".webhook.signing_secret", ch.Webhook.SigningSecret)
				for h, s := range ch.Webhook.HeaderSecrets {
					need(p+".webhook.header_secrets."+h, s)
				}
			case ch.SNMPTrap != nil:
				need(p+".snmp_trap.community_secret", ch.SNMPTrap.CommunitySecret)
				user(p+".snmp_trap.user", ch.SNMPTrap.User)
			}
		}
	}
	if c.SNMP != nil {
		for _, l := range []struct {
			at    string
			comms []string
			users []SNMPUser
		}{
			{"snmp.agent", agentComms(c.SNMP.Agent), agentUsers(c.SNMP.Agent)},
			{"snmp.traps", trapComms(c.SNMP.Traps), trapUsers(c.SNMP.Traps)},
		} {
			for i, name := range l.comms {
				need(fmt.Sprintf("%s.community_secrets[%d]", l.at, i), name)
			}
			for i := range l.users {
				user(fmt.Sprintf("%s.users[%d]", l.at, i), &l.users[i])
			}
		}
	}
	need("audit.key_secret", c.Audit.KeySecret)
	return v.err()
}

// Device returns the device with the given id.
func (c *Config) Device(id string) *Device {
	for i := range c.Devices {
		if c.Devices[i].ID == id {
			return &c.Devices[i]
		}
	}
	return nil
}

// validator collects problems with their paths.
type validator struct{ problems []string }

func (v *validator) add(path, format string, args ...any) {
	v.problems = append(v.problems, path+": "+fmt.Sprintf(format, args...))
}

func (v *validator) err() error {
	if len(v.problems) == 0 {
		return nil
	}
	return &ValidationError{Problems: v.problems}
}

// ValidationError lists every problem found in a config.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	if len(e.Problems) == 1 {
		return "invalid config: " + e.Problems[0]
	}
	return fmt.Sprintf("invalid config, %d problems:\n  %s", len(e.Problems), strings.Join(e.Problems, "\n  "))
}
