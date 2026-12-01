package snmp

import (
	"context"
	"log/slog"
	"slices"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
)

// Object is a fixed object instance for a static agent.
type Object struct {
	Type  gosnmp.Asn1BER
	Value any
}

// StaticAgent serves a fixed set of objects over v2c. It stands in for a
// UPS or a PDU in tests and demos; it is never started by dc-ems itself.
type StaticAgent struct {
	*Agent
	objects map[string]Object
}

type staticSource struct{ t *tree }

func (s staticSource) current() *tree { return s.t }

// NewStaticAgent returns an agent on listen with one community.
func NewStaticAgent(listen, community string, objects map[string]Object) *StaticAgent {
	var vbs []varbind
	for o, v := range objects {
		vbs = append(vbs, varbind{oid: MustOID(o), typ: v.Type, val: v.Value})
	}
	slices.SortFunc(vbs, func(a, b varbind) int { return Compare(a.oid, b.oid) })
	cfg := &config.SNMPAgent{Listen: []string{listen}}
	a := &Agent{cfg: cfg, root: &config.Config{}, log: slog.New(slog.DiscardHandler), comms: [][]byte{[]byte(community)},
		users: map[string]config.SNMPUser{}, salt: newSalt(), limiter: newLimiter(1e6, 1e6), static: staticSource{&tree{vbs: vbs}}}
	a.glog = gosnmp.NewLogger(quietLogger())
	a.v2 = &gosnmp.GoSNMP{Version: gosnmp.Version2c, Logger: a.glog}
	return &StaticAgent{Agent: a, objects: objects}
}

// Start serves until ctx ends.
func (s *StaticAgent) Start(ctx context.Context) error { return s.Agent.Start(ctx) }
