package config

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// SNMP configures the SNMP agent (other systems read dc-ems) and the trap
// receiver (devices tell dc-ems about events).
type SNMP struct {
	Agent *SNMPAgent `yaml:"agent"`
	Traps *SNMPTraps `yaml:"traps"`
}

// SNMPUser is an SNMPv3 user (USM).
type SNMPUser struct {
	Name string `yaml:"name"`
	// Auth is sha (SHA-1), sha224, sha256, sha384, sha512 or md5.
	Auth       string `yaml:"auth"`
	AuthSecret string `yaml:"auth_secret"`
	// Priv is aes (AES-128), aes192, aes256, aes192c, aes256c, des or
	// none.
	Priv       string `yaml:"priv"`
	PrivSecret string `yaml:"priv_secret"`
}

// SNMP v3 protocol names.
var (
	SNMPAuths = map[string]bool{"md5": true, "sha": true, "sha224": true, "sha256": true, "sha384": true, "sha512": true}
	SNMPPrivs = map[string]bool{"none": true, "des": true, "aes": true, "aes192": true, "aes256": true, "aes192c": true, "aes256c": true}
)

func (u *SNMPUser) validate(v *validator, p string) {
	if u.Name == "" || len(u.Name) > 32 {
		v.add(p+".name", "is required, at most 32 characters")
	}
	if u.Auth == "" {
		u.Auth = "sha256"
	}
	if u.Priv == "" {
		u.Priv = "aes"
	}
	if !SNMPAuths[u.Auth] {
		v.add(p+".auth", "must be sha, sha224, sha256, sha384, sha512 or md5")
	}
	if !SNMPPrivs[u.Priv] {
		v.add(p+".priv", "must be aes, aes192, aes256, aes192c, aes256c, des or none")
	}
	if u.AuthSecret == "" {
		v.add(p+".auth_secret", "is required: SNMPv3 users must authenticate")
	}
	if u.Priv != "none" && u.PrivSecret == "" {
		v.add(p+".priv_secret", "is required unless priv is none")
	}
}

func checkSNMPVersion(v *validator, p, version, community string, user *SNMPUser) {
	switch version {
	case "v1", "v2c":
		if community == "" {
			v.add(p+".community_secret", "is required for %s", version)
		}
		if user != nil {
			v.add(p+".user", "only applies to v3")
		}
	case "v3":
		if user == nil {
			v.add(p+".user", "is required for v3")
		} else {
			user.validate(v, p+".user")
		}
	default:
		v.add(p+".version", "must be v1, v2c or v3")
	}
}

// SNMPAgent serves the EMS's points to SNMP managers, read-only:
// SNMPv2-MIB system group, ENTITY-MIB and ENTITY-SENSOR-MIB rows for the
// numeric sensors, and the SEMITRONICA-DC-EMS-MIB tables of every point and
// active alarm.
type SNMPAgent struct {
	// Listen is a list of host:port on the plant LAN, port 161 by
	// convention. Binding below 1024 needs CAP_NET_BIND_SERVICE.
	Listen []string `yaml:"listen"`
	// CommunitySecrets name the secrets holding v2c read-only communities.
	// Leave empty to answer SNMPv3 only.
	CommunitySecrets []string   `yaml:"community_secrets"`
	Users            []SNMPUser `yaml:"users"`
	// Allow lists the networks that may query; empty allows any source
	// that can reach the listen address.
	Allow []string `yaml:"allow"`
	// Points selects the points served, as path.Match patterns. Default
	// all.
	Points   []string `yaml:"points"`
	Contact  string   `yaml:"contact"`
	Location string   `yaml:"location"`
}

// SNMPTraps receives SNMP notifications. Every trap is journalled; rules
// turn chosen traps into points, on which ordinary alarm rules act.
type SNMPTraps struct {
	Listen           []string   `yaml:"listen"`
	CommunitySecrets []string   `yaml:"community_secrets"`
	Users            []SNMPUser `yaml:"users"`
	Allow            []string   `yaml:"allow"`
	Rules            []TrapRule `yaml:"rules"`
}

// TrapRule maps a trap to a point.
type TrapRule struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// OID is the notification's snmpTrapOID, such as 1.3.6.1.2.1.33.2.1
	// (upsTrapOnBattery, RFC 1628).
	OID string `yaml:"oid"`
	// Source limits the rule to traps from an address or network.
	Source string `yaml:"source"`
	// Point receives true when the trap arrives. Default snmp/trap.<id>.
	Point string `yaml:"point"`
	// ClearOID sets the point back to false when it arrives.
	ClearOID string `yaml:"clear_oid"`
	// Hold sets the point back to false when no new trap arrived for this
	// long. One of clear_oid and hold is needed.
	Hold Duration `yaml:"hold"`
}

// Key returns the point the rule drives.
func (r *TrapRule) Key() model.PointKey {
	if r.Point != "" {
		return model.PointKey(r.Point)
	}
	return model.Key("snmp", "trap."+r.ID)
}

// ParseOID checks a dotted OID and returns its parts.
func ParseOID(s string) ([]uint32, error) {
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return nil, fmt.Errorf("an empty OID")
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 128 {
		return nil, fmt.Errorf("%q is not a dotted OID such as 1.3.6.1.2.1.33.2.1", s)
	}
	out := make([]uint32, len(parts))
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%q is not a dotted OID such as 1.3.6.1.2.1.33.2.1", s)
		}
		out[i] = uint32(n)
	}
	if out[0] > 2 {
		return nil, fmt.Errorf("%q: an OID starts with 0, 1 or 2", s)
	}
	return out, nil
}

func checkListen(v *validator, p string, listen []string, allowWildcard bool) {
	if len(listen) == 0 {
		v.add(p, "needs at least one host:port")
	}
	for i, l := range listen {
		host, port, err := net.SplitHostPort(l)
		if err != nil || port == "" {
			v.add(fmt.Sprintf("%s[%d]", p, i), "%q is not host:port", l)
			continue
		}
		ip := net.ParseIP(host)
		if host == "" || (ip != nil && ip.IsUnspecified()) {
			if !allowWildcard {
				v.add(fmt.Sprintf("%s[%d]", p, i), "%q listens on every interface; give the plant LAN address, or set server.allow_wildcard", l)
			}
		} else if ip == nil && host != "localhost" {
			v.add(fmt.Sprintf("%s[%d]", p, i), "%q: the host must be an IP address", l)
		}
	}
}

func checkCIDRs(v *validator, p string, nets []string) {
	for i, n := range nets {
		if _, _, err := net.ParseCIDR(n); err != nil {
			v.add(fmt.Sprintf("%s[%d]", p, i), "%q is not a CIDR network such as 192.168.10.0/24", n)
		}
	}
}

func (s *SNMP) validate(v *validator, allowWildcard bool) {
	if a := s.Agent; a != nil {
		checkListen(v, "snmp.agent.listen", a.Listen, allowWildcard)
		if len(a.CommunitySecrets) == 0 && len(a.Users) == 0 {
			v.add("snmp.agent", "needs community_secrets (v2c) or users (v3)")
		}
		for i := range a.Users {
			a.Users[i].validate(v, fmt.Sprintf("snmp.agent.users[%d]", i))
		}
		checkCIDRs(v, "snmp.agent.allow", a.Allow)
		checkPatterns(v, "snmp.agent.points", a.Points)
	}
	if t := s.Traps; t != nil {
		checkListen(v, "snmp.traps.listen", t.Listen, allowWildcard)
		if len(t.CommunitySecrets) == 0 && len(t.Users) == 0 {
			v.add("snmp.traps", "needs community_secrets (v1/v2c) or users (v3)")
		}
		for i := range t.Users {
			t.Users[i].validate(v, fmt.Sprintf("snmp.traps.users[%d]", i))
		}
		checkCIDRs(v, "snmp.traps.allow", t.Allow)
		ids := map[string]bool{}
		for i := range t.Rules {
			r := &t.Rules[i]
			p := fmt.Sprintf("snmp.traps.rules[%d]", i)
			if !model.ValidID(r.ID) {
				v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
			} else if ids[r.ID] {
				v.add(p+".id", "%q is used twice", r.ID)
			}
			ids[r.ID] = true
			if r.Name == "" {
				r.Name = r.ID
			}
			if _, err := ParseOID(r.OID); err != nil {
				v.add(p+".oid", "%v", err)
			}
			if r.ClearOID != "" {
				if _, err := ParseOID(r.ClearOID); err != nil {
					v.add(p+".clear_oid", "%v", err)
				}
			}
			if r.ClearOID == "" && r.Hold.D() <= 0 {
				v.add(p, "needs clear_oid or hold, or the point never returns to false")
			}
			if r.Point != "" {
				if _, err := model.ParseKey(r.Point); err != nil {
					v.add(p+".point", "%v", err)
				}
			}
			if r.Source != "" && net.ParseIP(r.Source) == nil {
				if _, _, err := net.ParseCIDR(r.Source); err != nil {
					v.add(p+".source", "%q is not an address or a network", r.Source)
				}
			}
		}
	}
}

func agentComms(a *SNMPAgent) []string {
	if a == nil {
		return nil
	}
	return a.CommunitySecrets
}

func agentUsers(a *SNMPAgent) []SNMPUser {
	if a == nil {
		return nil
	}
	return a.Users
}

func trapComms(t *SNMPTraps) []string {
	if t == nil {
		return nil
	}
	return t.CommunitySecrets
}

func trapUsers(t *SNMPTraps) []SNMPUser {
	if t == nil {
		return nil
	}
	return t.Users
}

// SNMPDevice polls a device over SNMP with an OID map.
type SNMPDevice struct {
	// Target is host or host:port (port 161 by default).
	Target string `yaml:"target"`
	// Version is v2c (default), v1 or v3.
	Version         string    `yaml:"version"`
	CommunitySecret string    `yaml:"community_secret"`
	User            *SNMPUser `yaml:"user"`
	// Map is the OID map file, relative to the config directory.
	Map string `yaml:"map"`
	// Retries per request. Default 1.
	Retries int `yaml:"retries"`

	OIDMap *OIDMap `yaml:"-"`
}

// OIDMap describes the OIDs of one device model, like a register map.
type OIDMap struct {
	Model string `yaml:"model"`
	Note  string `yaml:"note"`
	// Source names the MIB the OIDs come from.
	Source string     `yaml:"source"`
	Points []OIDPoint `yaml:"points"`
	// Tables are read row by row: phases, banks, outlets, probes.
	Tables []OIDTable `yaml:"tables"`
}

// OIDTable is an SNMP table. Its rows are found when the device connects,
// by walking one column; every row then gives a point per column.
type OIDTable struct {
	// Name says what the rows are, for logs: outlets, phases.
	Name string `yaml:"name"`
	// Entry is the table's row OID, such as 1.3.6.1.4.1.318.1.1.26.6.3.1
	// (rPDU2PhaseStatusEntry).
	Entry string `yaml:"entry"`
	// Walk is the column walked to find the rows. It must be readable:
	// many MIBs make the index columns not-accessible.
	Walk int `yaml:"walk"`
	// Where keeps only the rows whose index parts have these values:
	// {3: 5} keeps the rows whose third index part is 5.
	Where map[int]int `yaml:"where"`
	// Label is the OID of a column, of this table or another, whose value
	// names the row: {label} in point names. LabelIndex lists the index
	// parts that make its instance; default the whole index.
	Label      string `yaml:"label"`
	LabelIndex []int  `yaml:"label_index"`
	// MaxRows bounds the rows read. Default 128.
	MaxRows int         `yaml:"max_rows"`
	Columns []OIDColumn `yaml:"columns"`
}

// OIDColumn is a column of a table, published once per row.
type OIDColumn struct {
	Column int `yaml:"column"`
	// Quantity and Name are templates: {1}, {2} and so on are the parts of
	// the row's index, {index} the whole index joined by '_'. Name may
	// also use {label}.
	Quantity string `yaml:"quantity"`
	Name     string `yaml:"name"`
	Unit     string `yaml:"unit"`
	// Type, Scale, Offset, States and True are as for a point.
	Type   string         `yaml:"type"`
	Scale  float64        `yaml:"scale"`
	Offset float64        `yaml:"offset"`
	States map[int]string `yaml:"states"`
	True   []int          `yaml:"true"`
	// Where keeps only the rows whose index parts have these values, for
	// this column.
	Where map[int]int `yaml:"where"`
	// Digits is the OID of a column, with the same index, holding the
	// number of decimal digits of the value: value = raw × scale ÷
	// 10^digits (Raritan's *SensorDecimalDigits). It is read on connect.
	Digits string `yaml:"digits"`
	// Fahrenheit converts the readings from °F to °C when the device
	// reports them in °F.
	Fahrenheit *FahrenheitSwitch `yaml:"fahrenheit"`
	// Invalid and InvalidBelow are as for a point.
	Invalid      []int64  `yaml:"invalid"`
	InvalidBelow *float64 `yaml:"invalid_below"`
	// Require publishes the column for a row only if these objects have
	// one of the values given, such as a sensor type or a unit; they are
	// read on connect.
	Require []OIDRequire `yaml:"require"`
}

// OIDRequire is an object that must have one of some values.
type OIDRequire struct {
	// OID and Index make the instance, as for FahrenheitSwitch.
	OID    string `yaml:"oid"`
	Index  []int  `yaml:"index"`
	Equals []int  `yaml:"equals"`
}

// FahrenheitSwitch is the object that says a device reports °F.
type FahrenheitSwitch struct {
	// OID is the object; Index lists the index parts of the row that make
	// its instance; none makes it a scalar (.0).
	OID   string `yaml:"oid"`
	Index []int  `yaml:"index"`
	// Value is the value that means Fahrenheit.
	Value int `yaml:"value"`
}

// OID point types.
var oidTypes = map[string]bool{"number": true, "bool": true, "enum": true, "string": true}

// OIDPoint maps one OID to a point.
type OIDPoint struct {
	Quantity string `yaml:"quantity"`
	Name     string `yaml:"name"`
	Unit     string `yaml:"unit"`
	// OID is the full instance, such as 1.3.6.1.2.1.33.1.2.4.0.
	OID string `yaml:"oid"`
	// Type is number (default), bool, enum or string.
	Type   string  `yaml:"type"`
	Scale  float64 `yaml:"scale"`
	Offset float64 `yaml:"offset"`
	// States names the values of an enum, such as 2: batteryNormal; the
	// point then reads the name. A bool reads true for the values in
	// True.
	States map[int]string `yaml:"states"`
	True   []int          `yaml:"true"`
	// Invalid lists raw values that mean "no reading", such as -1 for a
	// measurement the model does not support; InvalidBelow marks every
	// raw value below it so. Those readings are bad.
	Invalid      []int64  `yaml:"invalid"`
	InvalidBelow *float64 `yaml:"invalid_below"`

	// FromFahrenheit converts the reading to °C; set for table points
	// whose device reports °F.
	FromFahrenheit bool `yaml:"-"`
}

// LoadOIDMap reads and checks an OID map file.
func LoadOIDMap(path string) (*OIDMap, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := &OIDMap{}
	if err := decodeStrict(raw, m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := m.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

func (m *OIDMap) check() error {
	v := &validator{}
	if len(m.Points) == 0 && len(m.Tables) == 0 {
		v.add("points", "the map has no points and no tables")
	}
	seen := map[string]bool{}
	for i := range m.Points {
		p := &m.Points[i]
		at := fmt.Sprintf("points[%d]", i)
		if p.Quantity == "" || strings.ContainsAny(p.Quantity, "/ \t") {
			v.add(at+".quantity", "is required and may not contain '/' or spaces")
		} else if seen[p.Quantity] {
			v.add(at+".quantity", "%q is used twice", p.Quantity)
		}
		seen[p.Quantity] = true
		if _, err := ParseOID(p.OID); err != nil {
			v.add(at+".oid", "%v", err)
		}
		checkValueType(v, at, &p.Type, &p.Scale, p.States, p.True)
	}
	for i := range m.Tables {
		t := &m.Tables[i]
		at := fmt.Sprintf("tables[%d]", i)
		if _, err := ParseOID(t.Entry); err != nil {
			v.add(at+".entry", "%v", err)
		}
		if t.Walk <= 0 {
			v.add(at+".walk", "is required: a readable column of the table, to find its rows")
		}
		if t.MaxRows == 0 {
			t.MaxRows = 128
		}
		if t.MaxRows < 1 || t.MaxRows > 1024 {
			v.add(at+".max_rows", "must be 1-1024")
		}
		if t.Label != "" {
			if _, err := ParseOID(t.Label); err != nil {
				v.add(at+".label", "%v", err)
			}
		}
		checkWhere(v, at+".where", t.Where)
		if len(t.Columns) == 0 {
			v.add(at+".columns", "a table needs columns")
		}
		for j := range t.Columns {
			c := &t.Columns[j]
			cat := fmt.Sprintf("%s.columns[%d]", at, j)
			if c.Column <= 0 {
				v.add(cat+".column", "is required: the column number")
			}
			if c.Quantity == "" || strings.ContainsAny(c.Quantity, "/ \t") || strings.Contains(c.Quantity, "{label}") {
				v.add(cat+".quantity", "is required, may not contain '/' or spaces, and may not use {label}")
			} else if !rowPlaceholder.MatchString(c.Quantity) {
				v.add(cat+".quantity", "%q needs a row placeholder such as {1} or {index}, or every row gets the same name", c.Quantity)
			}
			checkWhere(v, cat+".where", c.Where)
			if c.Digits != "" {
				if _, err := ParseOID(c.Digits); err != nil {
					v.add(cat+".digits", "%v", err)
				}
			}
			if f := c.Fahrenheit; f != nil {
				if _, err := ParseOID(f.OID); err != nil {
					v.add(cat+".fahrenheit.oid", "%v", err)
				}
			}
			for k, r := range c.Require {
				if _, err := ParseOID(r.OID); err != nil {
					v.add(fmt.Sprintf("%s.require[%d].oid", cat, k), "%v", err)
				}
				if len(r.Equals) == 0 {
					v.add(fmt.Sprintf("%s.require[%d].equals", cat, k), "needs the values to accept")
				}
			}
			checkValueType(v, cat, &c.Type, &c.Scale, c.States, c.True)
		}
	}
	return v.err()
}

var rowPlaceholder = regexp.MustCompile(`\{([1-9]|index)\}`)

func checkWhere(v *validator, at string, w map[int]int) {
	for part := range w {
		if part < 1 || part > 16 {
			v.add(at, "index part %d does not exist; parts count from 1", part)
		}
	}
}

func checkValueType(v *validator, at string, typ *string, scale *float64, states map[int]string, trueVals []int) {
	if *typ == "" {
		*typ = "number"
	}
	if !oidTypes[*typ] {
		v.add(at+".type", "must be number, bool, enum or string")
	}
	if *scale == 0 {
		*scale = 1
	}
	if *typ == "enum" && len(states) == 0 {
		v.add(at+".states", "an enum needs its states")
	}
	if *typ == "bool" && len(trueVals) == 0 {
		v.add(at+".true", "a bool needs the values that mean true")
	}
}

// RowValues are the parts of a table row's index.
type RowValues []uint32

// Expand fills a quantity or name template for a row.
func (r RowValues) Expand(tmpl, label string) string {
	parts := make([]string, len(r))
	for i, p := range r {
		parts[i] = strconv.FormatUint(uint64(p), 10)
	}
	out := strings.ReplaceAll(tmpl, "{index}", strings.Join(parts, "_"))
	out = strings.ReplaceAll(out, "{label}", label)
	for i := len(parts); i >= 1; i-- {
		out = strings.ReplaceAll(out, "{"+strconv.Itoa(i)+"}", parts[i-1])
	}
	return out
}

// Matches reports whether the row passes a where filter.
func (r RowValues) Matches(where map[int]int) bool {
	for part, want := range where {
		if part > len(r) || int64(r[part-1]) != int64(want) {
			return false
		}
	}
	return true
}

// Pick returns the instance suffix made of the given index parts (all of
// them when parts is empty).
func (r RowValues) Pick(parts []int) string {
	if len(parts) == 0 {
		out := make([]string, len(r))
		for i, p := range r {
			out[i] = strconv.FormatUint(uint64(p), 10)
		}
		return strings.Join(out, ".")
	}
	out := make([]string, 0, len(parts))
	for _, i := range parts {
		if i >= 1 && i <= len(r) {
			out = append(out, strconv.FormatUint(uint64(r[i-1]), 10))
		}
	}
	return strings.Join(out, ".")
}

// Meta returns the point metadata of an OID map for a device.
func (m *OIDMap) Meta(device string) []model.PointMeta {
	out := make([]model.PointMeta, 0, len(m.Points))
	for _, p := range m.Points {
		meta := model.PointMeta{Key: model.Key(device, p.Quantity), Name: p.Name, Unit: p.Unit, Kind: model.KindNumber, Historize: true}
		switch p.Type {
		case "bool":
			meta.Kind = model.KindBool
		case "enum", "string":
			meta.Kind, meta.Historize = model.KindString, false
		}
		out = append(out, meta)
	}
	return out
}
