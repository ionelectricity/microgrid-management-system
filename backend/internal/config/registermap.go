package config

import (
	"fmt"
	"os"
	"strings"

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

// RegisterMap describes the registers of one device model. It lives in its
// own YAML file so that several devices of the same model share it.
type RegisterMap struct {
	Model string `yaml:"model"`
	Note  string `yaml:"note"`
	// ByteOrder is the byte order inside a 16-bit register: big (the
	// Modbus default) or little.
	ByteOrder string `yaml:"byte_order"`
	// WordOrder is the register order of 32- and 64-bit values:
	// high_first (default) or low_first.
	WordOrder string            `yaml:"word_order"`
	Points    []RegisterPoint   `yaml:"points"`
	Commands  []RegisterCommand `yaml:"commands"`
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
	Writable bool     `yaml:"writable"`
	Min      *float64 `yaml:"min"`
	Max      *float64 `yaml:"max"`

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
	// Write is the register write that carries out the command.
	Write RegisterWrite `yaml:"write"`
}

// RegisterWrite is a fixed write.
type RegisterWrite struct {
	Register int     `yaml:"register"`
	Type     string  `yaml:"type"`
	Value    float64 `yaml:"value"`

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
		if p.Addr > 0 && int(p.Addr)+p.Words() > 65536 {
			v.add(path, "runs past the end of the table")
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
		if err := resolveLocation(c.Write.Register, "", nil, &c.Write.T, &c.Write.Addr); err != nil {
			v.add(path+".write", "%v", err)
			continue
		}
		if c.Write.T == TableDiscrete || c.Write.T == TableInput {
			v.add(path+".write", "%s tables are read-only", c.Write.T)
		}
		if c.Write.Type == "" {
			if c.Write.T == TableCoil {
				c.Write.Type = "bool"
			} else {
				c.Write.Type = "uint16"
			}
		}
		if !registerTypes[c.Write.Type] || (c.Write.Type == "bool") != (c.Write.T == TableCoil) {
			v.add(path+".write.type", "must be bool for a coil and a register type otherwise")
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
	return out
}
