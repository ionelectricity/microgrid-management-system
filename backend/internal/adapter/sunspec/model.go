package sunspec

import (
	"embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

//go:embed models/*.json
var modelFiles embed.FS

// pointDef is a point of a SunSpec model definition.
type pointDef struct {
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	Size    int             `json:"size"`
	SF      json.RawMessage `json:"sf"`
	Units   string          `json:"units"`
	Label   string          `json:"label"`
	Access  string          `json:"access"`
	Symbols []struct {
		Name  string `json:"name"`
		Value int    `json:"value"`
	} `json:"symbols"`
}

// sfName returns the scale-factor point's name, or a fixed exponent.
func (p *pointDef) sf() (name string, fixed int, ok bool) {
	if len(p.SF) == 0 {
		return "", 0, false
	}
	var s string
	if json.Unmarshal(p.SF, &s) == nil {
		return s, 0, true
	}
	var n int
	if json.Unmarshal(p.SF, &n) == nil {
		return "", n, true
	}
	return "", 0, false
}

type groupDef struct {
	Name   string          `json:"name"`
	Count  json.RawMessage `json:"count"`
	Points []pointDef      `json:"points"`
	Groups []groupDef      `json:"groups"`
}

type modelDef struct {
	ID    int      `json:"id"`
	Group groupDef `json:"group"`
}

// size is the number of registers of a group's own points.
func (g *groupDef) size() int {
	n := 0
	for _, p := range g.Points {
		n += p.Size
	}
	return n
}

// models are the definitions this adapter knows, by id.
var models = func() map[int]*modelDef {
	out := map[int]*modelDef{}
	entries, err := modelFiles.ReadDir("models")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := modelFiles.ReadFile("models/" + e.Name())
		if err != nil {
			panic(err)
		}
		var m modelDef
		if err := json.Unmarshal(raw, &m); err != nil {
			panic(fmt.Sprintf("%s: %v", e.Name(), err))
		}
		out[m.ID] = &m
	}
	return out
}()

// Supported returns the ids of the known models.
func Supported() []int {
	var out []int
	for id := range models {
		out = append(out, id)
	}
	return out
}

// layoutPoint is a point at a register offset of a model block.
type layoutPoint struct {
	def      *pointDef
	offset   int // registers from the start of the block (the ID register)
	instance int // repeating group instance, 1-based; 0 in the fixed part
	group    *groupDef
	// single is true in a group that occurs once (no count): its points
	// are named by the group, m704.PFWInj.PF.
	single bool
}

// layout places a model's points in a block of length registers (the L
// register plus two).
func layout(m *modelDef, length int) []layoutPoint {
	var out []layoutPoint
	off := 0
	for i := range m.Group.Points {
		p := &m.Group.Points[i]
		out = append(out, layoutPoint{def: p, offset: off, group: &m.Group})
		off += p.Size
	}
	for gi := range m.Group.Groups {
		g := &m.Group.Groups[gi]
		gs := g.size()
		if gs == 0 {
			continue
		}
		count := 0
		var name string
		switch {
		case len(g.Count) == 0:
			// A group without a count occurs once, such as the
			// power factor settings of model 704.
			count = 1
		case json.Unmarshal(g.Count, &name) == nil && name != "":
			count = -1 // decided from the count point below
		default:
			_ = json.Unmarshal(g.Count, &count)
		}
		if count <= 0 {
			// The repeats fill the rest of the block.
			count = max(0, (length-off)/gs)
		}
		single := len(g.Count) == 0
		for n := 1; n <= count && off+gs <= length; n++ {
			for i := range g.Points {
				p := &g.Points[i]
				out = append(out, layoutPoint{def: p, offset: off, instance: n, group: g, single: single})
				off += p.Size
			}
		}
	}
	return out
}

// quantity names a point: m<model>.<Point>, with the repeat in between for
// repeating groups, m160.2.DCW.
func quantity(model, nth int, lp layoutPoint) string {
	prefix := "m" + strconv.Itoa(model)
	if nth > 1 {
		prefix += "_" + strconv.Itoa(nth)
	}
	if lp.single {
		return prefix + "." + lp.group.Name + "." + lp.def.Name
	}
	if lp.instance > 0 {
		return prefix + "." + strconv.Itoa(lp.instance) + "." + lp.def.Name
	}
	return prefix + "." + lp.def.Name
}
