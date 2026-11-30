package config

import (
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Table is a Modbus data table.
type Table uint8

const (
	TableCoil Table = iota
	TableDiscrete
	TableInput
	TableHolding
)

func (t Table) String() string {
	return [...]string{"coil", "discrete", "input", "holding"}[t]
}

// Bits reports whether the table holds single bits rather than registers.
func (t Table) Bits() bool { return t == TableCoil || t == TableDiscrete }

// Num is a number, or "${name}": a parameter of the register map that each
// device sets in config.yaml (modbus.params) or leaves at its default.
type Num struct {
	Value float64
	Param string
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (n *Num) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected a number or \"${param}\"", node.Line)
	}
	if strings.HasPrefix(node.Value, "${") && strings.HasSuffix(node.Value, "}") {
		n.Param = strings.TrimSuffix(strings.TrimPrefix(node.Value, "${"), "}")
		if n.Param == "" {
			return fmt.Errorf("line %d: empty parameter name", node.Line)
		}
		return nil
	}
	var f float64
	if err := node.Decode(&f); err != nil {
		return fmt.Errorf("line %d: expected a number or \"${param}\"", node.Line)
	}
	n.Value = f
	return nil
}

// ParamDef is a parameter of a register map.
type ParamDef struct {
	Default     *float64 `yaml:"default"`
	Description string   `yaml:"description"`
}

// RegisterMap describes the registers of one device model. It lives in its
// own YAML file so that several devices of the same model share it.
type RegisterMap struct {
	Model string `yaml:"model"`
	Note  string `yaml:"note"`
	// Source names where the register layout comes from.
	Source string `yaml:"source"`
	// Params are values the commands and limits refer to as "${name}",
	// such as a site's minimum state of charge.
	Params map[string]ParamDef `yaml:"params"`
	// ByteOrder is the byte order inside a 16-bit register: big (the
	// Modbus default) or little.
	ByteOrder string `yaml:"byte_order"`
	// WordOrder is the register order of 32- and 64-bit values:
	// high_first (default) or low_first.
	WordOrder string            `yaml:"word_order"`
	Points    []RegisterPoint   `yaml:"points"`
	Commands  []RegisterCommand `yaml:"commands"`
	// Derived points are sums of other points of the map, such as the
	// total of four PV inputs.
	Derived []DerivedPoint `yaml:"derived"`
}

// DerivedPoint is a sum of points, each optionally negated with a leading
// '-', times a scale.
type DerivedPoint struct {
	Quantity string   `yaml:"quantity"`
	Name     string   `yaml:"name"`
	Unit     string   `yaml:"unit"`
	Sum      []string `yaml:"sum"`
	Scale    float64  `yaml:"scale"`
}

// RegisterPoint maps registers to one point.
type RegisterPoint struct {
	Quantity string `yaml:"quantity"`
	Name     string `yaml:"name"`
	Unit     string `yaml:"unit"`
	// Register is a Modicon reference: 00001 coils, 10001 discrete
	// inputs, 30001 input registers, 40001 holding registers (or the
	// six-digit forms 000001 to 465536). Alternatively give Table and the
	// zero-based Address.
	Register int    `yaml:"register"`
	Table    string `yaml:"table"`
	Address  *int   `yaml:"address"`
	// Type is bool, uint16, int16, uint32, int32, float32, uint64, int64
	// or float64.
	Type string `yaml:"type"`
	// Bit reads one bit (0-15) of a register as a boolean.
	Bit *int `yaml:"bit"`
	// Scale and Offset convert the raw value: value = raw * scale + offset.
	Scale  float64 `yaml:"scale"`
	Offset float64 `yaml:"offset"`
	// Writable allows maintenance users to write the point, within Min and
	// Max.
	Writable bool `yaml:"writable"`
	Min      *Num `yaml:"min"`
	Max      *Num `yaml:"max"`

	// Resolved location.
	T    Table  `yaml:"-"`
	Addr uint16 `yaml:"-"`
}

// Words is the number of 16-bit registers the point spans (0 for bits).
func (p *RegisterPoint) Words() int {
	if p.T.Bits() {
		return 0
	}
	switch p.Type {
	case "uint32", "int32", "float32":
		return 2
	case "uint64", "int64", "float64":
		return 4
	}
	return 1
}

// RegisterCommand maps a backend command to a register write.
type RegisterCommand struct {
	// Action is the command, such as sector.precharge, sector.open or
	// sector.reset.
	Action string `yaml:"action"`
	// Sector is the sector index the command applies to, for sector
	// actions.
	Sector int `yaml:"sector"`
	// Name and Description explain the command to operators.
	Description string `yaml:"description"`
	// MinRole is operator (default) or maintenance.
	MinRole string `yaml:"min_role"`
	// Write is the register write that carries out the command; Writes is
	// a sequence of them, written in order. Give one of the two.
	Write  *RegisterWrite  `yaml:"write"`
	Writes []RegisterWrite `yaml:"writes"`
}

// RegisterWrite is a fixed write.
type RegisterWrite struct {
	Register int    `yaml:"register"`
	Table    string `yaml:"table"`
	Address  *int   `yaml:"address"`
	Type     string `yaml:"type"`
	Value    Num    `yaml:"value"`
	Note     string `yaml:"note"`

	T    Table  `yaml:"-"`
	Addr uint16 `yaml:"-"`
}

var registerTypes = map[string]bool{
	"bool": true, "uint16": true, "int16": true, "uint32": true, "int32": true,
	"float32": true, "uint64": true, "int64": true, "float64": true,
}

// LoadRegisterMap reads and checks a register map file.
func LoadRegisterMap(path string) (*RegisterMap, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := &RegisterMap{}
	if err := decodeStrict(raw, m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := m.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// ParseRegisterMap decodes and checks a register map held in memory.
func ParseRegisterMap(raw []byte) (*RegisterMap, error) {
	m := &RegisterMap{}
	if err := decodeStrict(raw, m); err != nil {
		return nil, err
	}
	return m, m.check()
}

// ParseModicon splits a Modicon reference into its table and zero-based
// address.
func ParseModicon(ref int) (Table, uint16, error) {
	var prefix, offset int
	if ref >= 100000 {
		prefix, offset = ref/100000, ref%100000
	} else {
		prefix, offset = ref/10000, ref%10000
	}
	if offset < 1 || offset > 65536 {
		return 0, 0, fmt.Errorf("register %d: the address part must be 1-65536", ref)
	}
	var t Table
	switch prefix {
	case 0:
		t = TableCoil
	case 1:
		t = TableDiscrete
	case 3:
		t = TableInput
	case 4:
		t = TableHolding
	default:
		return 0, 0, fmt.Errorf("register %d: the first digit must be 0, 1, 3 or 4", ref)
	}
	return t, uint16(offset - 1), nil
}

func (m *RegisterMap) check() error {
	v := &validator{}
	switch m.ByteOrder {
	case "":
		m.ByteOrder = "big"
	case "big", "little":
	default:
		v.add("byte_order", "must be big or little")
	}
	switch m.WordOrder {
	case "":
		m.WordOrder = "high_first"
	case "high_first", "low_first":
	default:
		v.add("word_order", "must be high_first or low_first")
	}
	if len(m.Points) == 0 {
		v.add("points", "the map has no points")
	}
	seen := map[string]bool{}
	for i := range m.Points {
		p := &m.Points[i]
		path := fmt.Sprintf("points[%d]", i)
		if p.Quantity == "" || strings.ContainsAny(p.Quantity, "/ \t") {
			v.add(path+".quantity", "is required and may not contain '/' or spaces")
		} else if seen[p.Quantity] {
			v.add(path+".quantity", "%q is used twice", p.Quantity)
		}
		seen[p.Quantity] = true
		if err := resolveLocation(p.Register, p.Table, p.Address, &p.T, &p.Addr); err != nil {
			v.add(path, "%v", err)
			continue
		}
		if p.Type == "" {
			if p.T.Bits() || p.Bit != nil {
				p.Type = "bool"
			} else {
				p.Type = "uint16"
			}
		}
		if !registerTypes[p.Type] {
			v.add(path+".type", "%q is not one of bool, uint16, int16, uint32, int32, float32, uint64, int64, float64", p.Type)
		}
		if p.T.Bits() && p.Type != "bool" {
			v.add(path+".type", "a %s holds a single bit, so the type must be bool", p.T)
		}
		if p.Bit != nil {
			if p.T.Bits() || *p.Bit < 0 || *p.Bit > 15 || p.Type != "bool" {
				v.add(path+".bit", "applies to bool points in registers and must be 0-15")
			}
		}
		if !p.T.Bits() && p.Type == "bool" && p.Bit == nil {
			v.add(path+".bit", "a bool point in a register needs the bit number")
		}
		if p.Scale == 0 {
			p.Scale = 1
		}
		if p.Writable && (p.T == TableDiscrete || p.T == TableInput) {
			v.add(path+".writable", "%s tables are read-only", p.T)
		}
		if p.Writable && p.Type != "bool" && (p.Min == nil || p.Max == nil) {
			v.add(path, "a writable number needs min and max")
		}
		for _, n := range []*Num{p.Min, p.Max} {
			if n != nil && n.Param != "" {
				if _, ok := m.Params[n.Param]; !ok {
					v.add(path, "refers to ${%s}, which is not in params", n.Param)
				}
			}
		}
		if p.Addr > 0 && int(p.Addr)+p.Words() > 65536 {
			v.add(path, "runs past the end of the table")
		}
	}
	for i := range m.Derived {
		dp := &m.Derived[i]
		path := fmt.Sprintf("derived[%d]", i)
		if dp.Quantity == "" || strings.ContainsAny(dp.Quantity, "/ \t") || seen[dp.Quantity] {
			v.add(path+".quantity", "is required, unique, and may not contain '/' or spaces")
		}
		seen[dp.Quantity] = true
		if len(dp.Sum) == 0 {
			v.add(path+".sum", "needs at least one point")
		}
		for _, term := range dp.Sum {
			q := strings.TrimPrefix(term, "-")
			found := false
			for _, p := range m.Points {
				found = found || p.Quantity == q
			}
			if !found {
				v.add(path+".sum", "%q is not a point of the map", q)
			}
		}
		if dp.Scale == 0 {
			dp.Scale = 1
		}
	}
	for i := range m.Commands {
		c := &m.Commands[i]
		path := fmt.Sprintf("commands[%d]", i)
		if c.Action == "" {
			v.add(path+".action", "is required")
		}
		if strings.HasPrefix(c.Action, "sector.") && c.Sector < 1 {
			v.add(path+".sector", "sector commands need the sector index")
		}
		switch c.MinRole {
		case "":
			c.MinRole = "operator"
		case "operator", "maintenance":
		default:
			v.add(path+".min_role", "must be operator or maintenance")
		}
		if (c.Write == nil) == (len(c.Writes) == 0) {
			v.add(path, "give write or writes")
			continue
		}
		if c.Write != nil {
			c.Writes = []RegisterWrite{*c.Write}
			c.Write = nil
		}
		for j := range c.Writes {
			w := &c.Writes[j]
			wp := fmt.Sprintf("%s.writes[%d]", path, j)
			if err := resolveLocation(w.Register, w.Table, w.Address, &w.T, &w.Addr); err != nil {
				v.add(wp, "%v", err)
				continue
			}
			if w.T == TableDiscrete || w.T == TableInput {
				v.add(wp, "%s tables are read-only", w.T)
			}
			if w.Type == "" {
				if w.T == TableCoil {
					w.Type = "bool"
				} else {
					w.Type = "uint16"
				}
			}
			if !registerTypes[w.Type] || (w.Type == "bool") != (w.T == TableCoil) {
				v.add(wp+".type", "must be bool for a coil and a register type otherwise")
			}
			if w.Value.Param != "" {
				if _, ok := m.Params[w.Value.Param]; !ok {
					v.add(wp+".value", "refers to ${%s}, which is not in params", w.Value.Param)
				}
			}
		}
	}
	return v.err()
}

// Resolve fills the "${name}" values from a device's parameters, falling
// back to the map's defaults.
func (m *RegisterMap) Resolve(params map[string]float64) error {
	v := &validator{}
	for name := range params {
		if _, ok := m.Params[name]; !ok {
			v.add("params."+name, "the register map %q has no such parameter", m.Model)
		}
	}
	get := func(at string, n *Num) {
		if n == nil || n.Param == "" {
			return
		}
		if x, ok := params[n.Param]; ok {
			n.Value = x
			return
		}
		if d := m.Params[n.Param].Default; d != nil {
			n.Value = *d
			return
		}
		v.add("params."+n.Param, "is required by %s of the register map %q", at, m.Model)
	}
	for i := range m.Points {
		get(m.Points[i].Quantity, m.Points[i].Min)
		get(m.Points[i].Quantity, m.Points[i].Max)
	}
	for i := range m.Commands {
		for j := range m.Commands[i].Writes {
			get(m.Commands[i].Action, &m.Commands[i].Writes[j].Value)
		}
	}
	return v.err()
}

func resolveLocation(register int, table string, address *int, t *Table, addr *uint16) error {
	if address != nil {
		if register != 0 {
			return fmt.Errorf("give register, or table and address, not both")
		}
		switch table {
		case "coil":
			*t = TableCoil
		case "discrete":
			*t = TableDiscrete
		case "input":
			*t = TableInput
		case "holding":
			*t = TableHolding
		default:
			return fmt.Errorf("table must be coil, discrete, input or holding")
		}
		if *address < 0 || *address > 65535 {
			return fmt.Errorf("address must be 0-65535")
		}
		*addr = uint16(*address)
		return nil
	}
	if table != "" {
		return fmt.Errorf("table needs address")
	}
	if register == 0 {
		return fmt.Errorf("needs register (Modicon reference such as 40001), or table and address")
	}
	var err error
	*t, *addr, err = ParseModicon(register)
	return err
}

// Meta returns the point metadata of a register map for a device.
func (m *RegisterMap) Meta(device string) []model.PointMeta {
	out := make([]model.PointMeta, 0, len(m.Points))
	for _, p := range m.Points {
		kind := model.KindNumber
		if p.Type == "bool" {
			kind = model.KindBool
		}
		out = append(out, model.PointMeta{
			Key: model.Key(device, p.Quantity), Name: p.Name, Unit: p.Unit,
			Kind: kind, Writable: p.Writable, Historize: true,
		})
	}
	for _, dp := range m.Derived {
		out = append(out, model.PointMeta{Key: model.Key(device, dp.Quantity), Name: dp.Name, Unit: dp.Unit, Kind: model.KindNumber, Historize: true})
	}
	return out
}
