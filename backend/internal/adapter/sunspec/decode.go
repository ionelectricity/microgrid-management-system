package sunspec

import (
	"math"
	"strconv"
	"strings"
)

type decoded struct {
	lp     layoutPoint
	value  float64
	text   string
	isText bool
}

// raw reads a point's registers. ok is false for the values SunSpec uses
// to mark a point as not implemented.
func raw(typ string, r []uint16) (float64, bool) {
	u32 := func() uint32 { return uint32(r[0])<<16 | uint32(r[1]) }
	u64 := func() uint64 { return uint64(r[0])<<48 | uint64(r[1])<<32 | uint64(r[2])<<16 | uint64(r[3]) }
	switch typ {
	case "int16", "sunssf":
		return float64(int16(r[0])), r[0] != 0x8000
	case "uint16", "enum16", "bitfield16", "count":
		return float64(r[0]), r[0] != 0xffff
	case "acc16":
		return float64(r[0]), r[0] != 0
	case "int32":
		return float64(int32(u32())), u32() != 0x80000000
	case "uint32", "enum32", "bitfield32":
		return float64(u32()), u32() != 0xffffffff
	case "acc32":
		return float64(u32()), u32() != 0
	case "float32":
		f := float64(math.Float32frombits(u32()))
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case "int64":
		return float64(int64(u64())), u64() != 0x8000000000000000
	case "uint64", "acc64":
		v := u64()
		if typ == "acc64" {
			return float64(v), v != 0
		}
		return float64(v), v != 0xffffffffffffffff
	case "float64":
		f := math.Float64frombits(u64())
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

func text(r []uint16) string {
	b := make([]byte, 0, 2*len(r))
	for _, w := range r {
		b = append(b, byte(w>>8), byte(w))
	}
	return strings.TrimRight(strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < 32 || c > 126 {
			return -1
		}
		return c
	}, string(b))), " ")
}

// decodeBlock decodes the points of a block, applying scale factors. The
// scale factor of a point in a repeating group may live in the group or in
// the model's fixed part.
func decodeBlock(b block, regs []uint16) []decoded {
	sfs := map[string]float64{} // "<instance>/<name>"
	for _, lp := range b.points {
		if lp.def.Type != "sunssf" || lp.offset+1 > len(regs) {
			continue
		}
		if v, ok := raw("sunssf", regs[lp.offset:lp.offset+1]); ok {
			sfs[sfKey(lp.instance, lp.def.Name)] = v
		}
	}
	var out []decoded
	for _, lp := range b.points {
		if skip(lp.def) || lp.offset+lp.def.Size > len(regs) {
			continue
		}
		r := regs[lp.offset : lp.offset+lp.def.Size]
		if lp.def.Type == "string" {
			if s := text(r); s != "" {
				out = append(out, decoded{lp: lp, text: s, isText: true})
			}
			continue
		}
		v, ok := raw(lp.def.Type, r)
		if !ok {
			continue
		}
		if name, fixed, has := lp.def.sf(); has {
			exp := float64(fixed)
			if name != "" {
				e, found := sfs[sfKey(lp.instance, name)]
				if !found {
					e, found = sfs[sfKey(0, name)]
				}
				if !found {
					continue // the scale factor is not implemented
				}
				exp = e
			}
			v *= math.Pow(10, exp)
		}
		out = append(out, decoded{lp: lp, value: math.Round(v*1e9) / 1e9})
	}
	return out
}

func sfKey(instance int, name string) string { return strconv.Itoa(instance) + "/" + name }
