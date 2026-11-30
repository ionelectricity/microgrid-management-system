// Package circuit keeps charge points and loadpoints within the ratings of
// the circuits they hang from: the grid connection, a feeder, a DC sector.
//
// It is evcc's circuit tree (github.com/evcc-io/evcc, core/circuit, MIT
// License, Copyright (c) evcc.io (andig, naltatis, premultiply)): every
// second each circuit is measured, by its meter or as the sum of its
// loads and the circuits under it; a load may only grow into the headroom
// of its circuit and of every circuit above it (ValidateCurrent and
// ValidatePower: an increase is capped at old + headroom, a decrease
// always passes); a circuit over its limit cuts its loads back by the
// excess; and a meter value older than the circuit's timeout counts as an
// overload, so the loads are cut back to nothing.
//
// Four things differ from evcc. A load is validated from the current it
// draws, not from its last limit, so a station that draws less than it
// may cannot later jump into headroom that is gone. Each circuit's room
// is shared max-min fairly by the connected loads under it, so a car that
// plugs in is not starved by one already charging: the one over its share
// is cut at once, the other grows as the meters show the room. The
// headroom an increase takes, and the excess a cut removes, is shared by
// the loads in the same second, so two loads do not both take it. And a
// connector without a vehicle waits at its minimum current, or at nothing
// when even that does not fit, so a vehicle that plugs in starts low.
//
// Limits go to the loads through the command service, as circuit:<id>
// with the operator role: ocpp.set_current for a connector (0 pauses it
// below the station's minimum), evcc.max_current for a loadpoint (never
// below evcc's minimum current). A cut is sent at once when a circuit is
// over its limit, or when it is 1 A or more; other changes at most every
// 30 seconds; and the limit is sent again every minute, so a station that
// restarted and forgot it gets it back.
package circuit

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Device is the id the circuits' points are published under.
const Device = "circuit"

// Voltage is the phase voltage loads' currents are converted to power at,
// as evcc does.
const Voltage = 230.0

const (
	changeEvery   = 30 * time.Second
	reassertEvery = time.Minute
	retryAfter    = 15 * time.Second
)

// Hub is the live table; *hub.Hub is one.
type Hub interface {
	Get(model.PointKey) (model.PointState, bool)
	Publish([]model.Sample)
	Describe(...model.PointMeta)
}

// Executor runs commands; *command.Service is one.
type Executor interface {
	Execute(ctx context.Context, sess *auth.Session, remote string, req command.Request) (command.Record, error)
}

type load struct {
	cfg    config.CircuitLoad
	idx    int
	node   *node
	evcc   bool
	action string
	ch     int
	phases int // configured; evcc's active phases override it
	minA   float64
	maxA   float64
	power  model.PointKey
	amps   []model.PointKey
	limit  model.PointKey // the limit the device reports
	minKey model.PointKey
	phKey  model.PointKey
	conn   model.PointKey // whether a vehicle is connected

	// set by the controller
	active  bool
	over    bool    // a circuit above it is over its limit
	want    float64 // the limit computed this second
	sent    *float64
	sentAt  time.Time
	changed time.Time
	pending bool
	retryAt time.Time
	lastErr string
}

type node struct {
	cfg      config.Circuit
	parent   *node
	children []*node
	loads    []*load
	timeout  time.Duration

	maxP, maxI         float64 // in force: the rating or an operator's lower limit
	power, current     float64 // measured, kW and A
	meterOK            bool
	potP, potI         float64 // headroom left this second
	cutP, cutI         float64 // cuts planned this second
	remaining          int     // connected loads under it still to be validated
	powerAt, currentAt time.Time
}

// Service runs the circuits.
type Service struct {
	nodes []*node // in configuration order
	byID  map[string]*node
	loads []*load
	hub   Hub
	exec  Executor
	db    *db.DB
	log   *slog.Logger
	now   func() time.Time
	mu    sync.Mutex
	wg    sync.WaitGroup
}

// New builds the circuits of a configuration.
func New(cfg *config.Config, h Hub, exec Executor, d *db.DB, log *slog.Logger) *Service {
	s := &Service{byID: map[string]*node{}, hub: h, exec: exec, db: d, log: log, now: time.Now}
	for _, c := range cfg.Circuits {
		n := &node{cfg: c, maxP: c.MaxPower, maxI: c.MaxCurrent, timeout: c.Timeout.D(), meterOK: true}
		s.nodes = append(s.nodes, n)
		s.byID[c.ID] = n
	}
	for _, n := range s.nodes {
		if p := s.byID[n.cfg.Parent]; p != nil {
			n.parent = p
			p.children = append(p.children, n)
		}
		for i, lc := range n.cfg.Loads {
			l := &load{cfg: lc, idx: i + 1, node: n, maxA: lc.MaxCurrent, phases: 3}
			dev := cfg.Device(lc.Device)
			if dev == nil {
				continue
			}
			k := func(q string) model.PointKey { return model.Key(dev.ID, q) }
			if dev.Driver == config.DriverEVCC {
				l.evcc, l.action, l.ch, l.minA = true, "evcc.max_current", lc.Loadpoint, 6
				p := fmt.Sprintf("lp%d.", lc.Loadpoint)
				l.power, l.limit, l.minKey, l.phKey = k(p+"charge_power"), k(p+"max_current"), k(p+"min_current"), k(p+"phases")
				l.conn = k(p + "connected")
				l.amps = []model.PointKey{k(p + "current_l1"), k(p + "current_l2"), k(p + "current_l3")}
			} else {
				l.action, l.ch = "ocpp.set_current", lc.Connector
				if dev.OCPP != nil {
					l.minA, l.phases = dev.OCPP.MinCurrent, dev.OCPP.Phases
				}
				p := fmt.Sprintf("c%d.", lc.Connector)
				l.power, l.limit, l.conn = k(p+"power"), k(p+"limit"), k(p+"connected")
				l.amps = []model.PointKey{k(p + "current_l1"), k(p + "current_l2"), k(p + "current_l3")}
			}
			n.loads = append(n.loads, l)
			s.loads = append(s.loads, l)
		}
	}
	return s
}

func key(id, q string) model.PointKey { return model.Key(Device, id+"."+q) }

// Meta describes the circuits' points.
func (s *Service) Meta() []model.PointMeta {
	var out []model.PointMeta
	num := func(k model.PointKey, name, unit string) model.PointMeta {
		return model.PointMeta{Key: k, Name: name, Unit: unit, Kind: model.KindNumber, Historize: true}
	}
	for _, n := range s.nodes {
		id, name := n.cfg.ID, n.cfg.Name
		out = append(out,
			num(key(id, "power"), name+" power", "kW"),
			num(key(id, "current"), name+" current", "A"),
			num(key(id, "max_power"), name+" power limit", "kW"),
			num(key(id, "max_current"), name+" current limit", "A"),
			num(key(id, "headroom_power"), name+" power headroom", "kW"),
			num(key(id, "headroom_current"), name+" current headroom", "A"),
			model.PointMeta{Key: key(id, "overload"), Name: name + " over its limit", Kind: model.KindBool, Historize: true},
			model.PointMeta{Key: key(id, "meter_ok"), Name: name + " meter answering", Kind: model.KindBool, Historize: true},
		)
		for _, l := range n.loads {
			out = append(out, num(key(id, fmt.Sprintf("load%d.limit", l.idx)), fmt.Sprintf("%s load %d (%s) limit", name, l.idx, l.cfg.Device), "A"))
		}
	}
	return out
}

// AlarmRules are an overload and a silent meter, per circuit.
func (s *Service) AlarmRules() []alarm.Rule {
	var out []alarm.Rule
	for _, n := range s.nodes {
		n := n
		out = append(out,
			alarm.Rule{ID: "circuit-" + n.cfg.ID + "-overload", Name: n.cfg.Name + " overload", Key: key(n.cfg.ID, "overload"), Builtin: true,
				Equals: &alarm.Match{Value: model.Bool(true), Severity: alarm.Warning}, Delay: 10 * time.Second,
				Describe: func(model.Value, alarm.Severity) string {
					return n.cfg.Name + " is over its limit; its controllable loads are cut back"
				}},
			alarm.Rule{ID: "circuit-" + n.cfg.ID + "-meter", Name: n.cfg.Name + " meter", Key: key(n.cfg.ID, "meter_ok"), Builtin: true,
				Equals: &alarm.Match{Value: model.Bool(false), Severity: alarm.Critical},
				Describe: func(model.Value, alarm.Severity) string {
					return n.cfg.Name + ": no current meter values; its loads are held at nothing until they return"
				}},
		)
	}
	return out
}

func kvKey(id string) string { return "circuit." + id + ".limits" }

type limits struct {
	MaxPower   float64 `json:"maxPower"`
	MaxCurrent float64 `json:"maxCurrent"`
}

// Run controls the loads until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if len(s.nodes) == 0 {
		return
	}
	for _, n := range s.nodes {
		if v, ok, err := s.db.GetKV(ctx, kvKey(n.cfg.ID)); err == nil && ok {
			var l limits
			if json.Unmarshal([]byte(v), &l) == nil {
				s.mu.Lock()
				n.maxP, n.maxI = clampLimit(l.MaxPower, n.cfg.MaxPower), clampLimit(l.MaxCurrent, n.cfg.MaxCurrent)
				s.mu.Unlock()
			}
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-tick.C:
			s.Step(ctx, s.now())
		}
	}
}

// clampLimit keeps an operator's limit at or below the rating; zero is
// the rating.
func clampLimit(v, rating float64) float64 {
	if v <= 0 || (rating > 0 && v > rating) {
		return rating
	}
	return v
}

// SetLimits lowers (or restores, with zero) a circuit's limits.
func (s *Service) SetLimits(ctx context.Context, id string, maxPower, maxCurrent float64) (Status, error) {
	n := s.byID[id]
	if n == nil {
		return Status{}, fmt.Errorf("no circuit %q", id)
	}
	if maxPower < 0 || maxCurrent < 0 || (n.cfg.MaxPower > 0 && maxPower > n.cfg.MaxPower) || (n.cfg.MaxCurrent > 0 && maxCurrent > n.cfg.MaxCurrent) {
		return Status{}, &LimitError{fmt.Sprintf("the limits may only be lowered: at most %g kW and %g A", n.cfg.MaxPower, n.cfg.MaxCurrent)}
	}
	if (n.cfg.MaxPower == 0 && maxPower > 0) || (n.cfg.MaxCurrent == 0 && maxCurrent > 0) {
		return Status{}, &LimitError{"the circuit has no rating of that kind to lower"}
	}
	b, _ := json.Marshal(limits{maxPower, maxCurrent})
	if err := s.db.SetKV(ctx, kvKey(id), string(b)); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	n.maxP, n.maxI = clampLimit(maxPower, n.cfg.MaxPower), clampLimit(maxCurrent, n.cfg.MaxCurrent)
	s.mu.Unlock()
	return s.status(n), nil
}

// SetExecutor sets where the limits are sent: the command service, built
// after the alarm engine that needs the circuits' rules.
func (s *Service) SetExecutor(e Executor) { s.exec = e }

// LimitError is a limit operators may not set.
type LimitError struct{ msg string }

func (e *LimitError) Error() string { return e.msg }

// value reads a usable point no older than maxAge.
func (s *Service) value(k model.PointKey, now time.Time, maxAge time.Duration) (float64, time.Time, bool) {
	st, ok := s.hub.Get(k)
	if !ok || !st.Quality.Usable() {
		return 0, time.Time{}, false
	}
	f, ok := st.Value.Float()
	at := time.UnixMilli(st.TS)
	if !ok || math.IsNaN(f) || (maxAge > 0 && now.Sub(at) > maxAge) {
		return 0, time.Time{}, false
	}
	return f, at, true
}

// measure updates a circuit and the circuits under it.
func (s *Service) measure(n *node, now time.Time) {
	for _, ch := range n.children {
		s.measure(ch, now)
	}
	n.meterOK = true
	if n.cfg.Power == "" && len(n.cfg.Currents) == 0 {
		n.power, n.current = 0, 0
		for _, l := range n.loads {
			p, i := s.loadUse(l, now)
			n.power += p
			n.current += i
		}
		for _, ch := range n.children {
			n.power += ch.power
			n.current += ch.current
			n.meterOK = n.meterOK && ch.meterOK
		}
		return
	}
	if n.cfg.Power != "" {
		if p, _, ok := s.value(model.PointKey(n.cfg.Power), now, n.timeout); ok {
			n.power, n.powerAt = p, now
		} else if n.powerAt.IsZero() || now.Sub(n.powerAt) > n.timeout {
			n.power, n.meterOK = math.Inf(1), false
		}
	}
	if len(n.cfg.Currents) > 0 {
		best, all := math.Inf(-1), true
		for _, k := range n.cfg.Currents {
			i, _, ok := s.value(model.PointKey(k), now, n.timeout)
			if !ok {
				all = false
				break
			}
			best = max(best, i)
		}
		if all {
			n.current, n.currentAt = best, now
		} else if n.currentAt.IsZero() || now.Sub(n.currentAt) > n.timeout {
			n.current, n.meterOK = math.Inf(1), false
		}
	}
}

// loadUse is a load's power (kW) and largest phase current (A): nothing
// without a vehicle; unknown values count as the load's maximum, which is
// safe for the circuits above it.
func (s *Service) loadUse(l *load, now time.Time) (float64, float64) {
	if !s.active(l, now) {
		return 0, 0
	}
	toKW := Voltage * float64(s.phases(l, now)) / 1000
	i, okI := s.draw(l, now)
	p, _, okP := s.value(l.power, now, 2*time.Minute)
	switch {
	case okP && okI:
		return p, i
	case okI:
		return i * toKW, i
	}
	return l.maxA * toKW, l.maxA
}

func (s *Service) phases(l *load, now time.Time) int {
	if l.phKey != "" {
		if v, _, ok := s.value(l.phKey, now, 0); ok && v >= 1 && v <= 3 {
			return int(v)
		}
	}
	return l.phases
}

// Step measures the circuits, computes the loads' limits, publishes the
// points and sends the limits that are due.
func (s *Service) Step(ctx context.Context, now time.Time) {
	s.mu.Lock()
	for _, n := range s.nodes {
		if n.parent == nil {
			s.measure(n, now)
		}
	}
	for _, n := range s.nodes {
		n.potP, n.potI, n.remaining = math.Inf(1), math.Inf(1), 0
		n.cutP, n.cutI = 0, 0
		if n.maxP > 0 {
			n.potP = n.maxP - n.power
		}
		if n.maxI > 0 {
			n.potI = n.maxI - n.current
		}
	}
	for _, l := range s.loads {
		l.active = s.active(l, now)
		if l.active {
			for c := l.node; c != nil; c = c.parent {
				c.remaining++
			}
		}
	}
	target := s.targets(now)
	var due []*load
	for _, l := range s.loads {
		toKW := Voltage * float64(s.phases(l, now)) / 1000
		minA := l.minA
		if l.minKey != "" {
			if v, _, ok := s.value(l.minKey, now, 0); ok && v > 0 {
				minA = v
			}
		}
		var a float64
		if !l.active {
			// No vehicle: wait at the minimum current, if the circuits
			// have room for it, so that one that plugs in starts low.
			a = minA
			for c := l.node; c != nil; c = c.parent {
				if c.maxI > 0 && minA > c.potI || c.maxP > 0 && minA*toKW > c.potP {
					a = 0
				}
			}
		} else {
			old, _ := s.draw(l, now)
			a = min(l.maxA, target[l])
			for c := l.node; c != nil; c = c.parent {
				a = capAt(c, old, a, toKW)
			}
			a = math.Floor(a*10+1e-9) / 10
			if a < minA {
				a = 0
			}
			l.over = false
			for c := l.node; c != nil; c = c.parent {
				l.over = l.over || c.maxI > 0 && c.potI < 0 || c.maxP > 0 && c.potP < 0
				// An increase takes headroom at once; a cut only counts
				// towards an excess, and frees nothing until the load
				// has followed it.
				c.potI -= max(0, a-old)
				c.potP -= max(0, a-old) * toKW
				c.cutI += max(0, old-a)
				c.cutP += max(0, old-a) * toKW
				c.remaining--
			}
		}
		if a == 0 && l.evcc {
			a = minA // evcc refuses less; its own circuits must do the rest
		}
		l.want = a
		if s.isDue(l, now) {
			l.pending = true
			due = append(due, l)
		}
	}
	samples := s.samples(now)
	s.mu.Unlock()
	s.hub.Publish(samples)
	for _, l := range due {
		s.wg.Add(1)
		go s.send(ctx, l, l.want, now)
	}
}

// targets shares each circuit's room for its connected loads, what its
// limit leaves after the rest of its use, max-min fairly: the loads are
// raised together until one reaches its maximum or a circuit its limit,
// then the others go on. The caller holds mu.
func (s *Service) targets(now time.Time) map[*load]float64 {
	type room struct{ amps, kw float64 }
	var act []*load
	toKW := map[*load]float64{}
	use := map[*node]room{} // the connected loads' draw under each circuit
	for _, l := range s.loads {
		if !l.active {
			continue
		}
		act = append(act, l)
		toKW[l] = Voltage * float64(s.phases(l, now)) / 1000
		d, _ := s.draw(l, now)
		for c := l.node; c != nil; c = c.parent {
			u := use[c]
			use[c] = room{u.amps + d, u.kw + d*toKW[l]}
		}
	}
	capOf := map[*node]room{}
	for _, c := range s.nodes {
		r := room{math.Inf(1), math.Inf(1)}
		if c.maxI > 0 {
			r.amps = c.maxI - (c.current - use[c].amps)
		}
		if c.maxP > 0 {
			r.kw = c.maxP - (c.power - use[c].kw)
		}
		capOf[c] = r
	}
	alloc := make(map[*load]float64, len(act))
	frozen := map[*load]bool{}
	under := func(l *load, c *node) bool {
		for n := l.node; n != nil; n = n.parent {
			if n == c {
				return true
			}
		}
		return false
	}
	for range len(act) + len(s.nodes) + 1 {
		inc := math.Inf(1)
		for _, l := range act {
			if !frozen[l] {
				inc = min(inc, l.maxA-alloc[l])
			}
		}
		if math.IsInf(inc, 1) {
			break // every load is frozen
		}
		tight := map[*node]bool{}
		for _, c := range s.nodes {
			var n, w, usedA, usedKW float64
			for _, l := range act {
				if !under(l, c) {
					continue
				}
				usedA += alloc[l]
				usedKW += alloc[l] * toKW[l]
				if !frozen[l] {
					n++
					w += toKW[l]
				}
			}
			if n == 0 {
				continue
			}
			r := capOf[c]
			slackA, slackKW := (r.amps-usedA)/n, (r.kw-usedKW)/w
			inc = min(inc, slackA, slackKW)
			if slackA <= 1e-9 || slackKW <= 1e-9 {
				tight[c] = true
			}
		}
		if inc > 1e-9 {
			for _, l := range act {
				if !frozen[l] {
					alloc[l] += inc
				}
			}
			continue
		}
		// Freeze the loads at their maximum or under a full circuit.
		more := false
		for _, l := range act {
			if frozen[l] {
				continue
			}
			full := alloc[l] >= l.maxA-1e-9
			for c := l.node; c != nil && !full; c = c.parent {
				full = tight[c]
			}
			if full {
				frozen[l], more = true, true
			}
		}
		if !more {
			break
		}
	}
	return alloc
}

// capAt is evcc's ValidateCurrent and ValidatePower at one circuit, with
// the headroom shared by the loads still to be validated: a load may grow
// by its share of the headroom; a circuit over its limit cuts each load
// by its share of the excess.
func capAt(c *node, old, new, toKW float64) float64 {
	n := float64(max(c.remaining, 1))
	room := func(pot, cut float64) float64 {
		if pot < 0 {
			return min(0, pot+cut) // the excess the planned cuts leave
		}
		return pot
	}
	if c.maxI > 0 {
		if share := room(c.potI, c.cutI) / n; new-old > share {
			new = min(new, max(0, old+share))
		}
	}
	if c.maxP > 0 {
		if share := room(c.potP, c.cutP) / n; (new-old)*toKW > share {
			new = min(new, max(0, old+share/toKW))
		}
	}
	return new
}

// active reports whether a vehicle is connected to the load; unknown
// counts as connected.
func (s *Service) active(l *load, now time.Time) bool {
	st, ok := s.hub.Get(l.conn)
	if !ok || !st.Quality.Usable() || st.Value.Kind() != model.KindBool {
		return true
	}
	return st.Value.IsTrue()
}

// draw is the current a load draws now, its largest phase current or its
// power converted; zero when unknown, so that it may only take the
// headroom.
func (s *Service) draw(l *load, now time.Time) (float64, bool) {
	best, okI := 0.0, true
	for _, k := range l.amps {
		i, _, ok := s.value(k, now, 2*time.Minute)
		if !ok {
			okI = false
			break
		}
		best = max(best, i)
	}
	if okI {
		return best, true
	}
	if p, _, ok := s.value(l.power, now, 2*time.Minute); ok {
		return p * 1000 / (Voltage * float64(s.phases(l, now))), true
	}
	return 0, false
}

// isDue reports whether a load's limit is to be sent now: a cut at once
// when a circuit is over its limit or the cut is 1 A or more, other
// changes of 0.5 A or more at most every 30 seconds, and the same limit
// again every minute. The caller holds mu.
func (s *Service) isDue(l *load, now time.Time) bool {
	switch {
	case l.pending, now.Before(l.retryAt):
		return false
	case l.sent == nil:
		return true
	case l.want < *l.sent && (l.over || l.want <= *l.sent-1 || l.want == 0):
		return true
	case math.Abs(l.want-*l.sent) >= 0.5 && now.Sub(l.changed) >= changeEvery:
		return true
	}
	return now.Sub(l.sentAt) >= reassertEvery
}

func (s *Service) send(ctx context.Context, l *load, a float64, now time.Time) {
	defer s.wg.Done()
	v := model.Number(a)
	req := command.Request{Action: l.action, Target: l.cfg.Device, Channel: l.ch, Value: &v, Confirm: true,
		Reason: fmt.Sprintf("circuit %s: keep within %s", l.node.cfg.ID, l.node.cfg.Name)}
	sess := &auth.Session{User: auth.User{Username: "circuit:" + l.node.cfg.ID, Role: auth.RoleOperator}}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	rec, err := s.exec.Execute(cctx, sess, "circuit", req)
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	l.pending = false
	ok := err == nil && (rec.Status == command.StatusSent || rec.Status == command.StatusConfirmed || rec.Status == command.StatusUnconfirmed)
	if !ok {
		l.sent, l.retryAt = nil, now.Add(retryAfter)
		l.lastErr = rec.Message
		if err != nil {
			l.lastErr = err.Error()
		}
		if s.log != nil {
			s.log.Warn("circuit could not limit a load", "circuit", l.node.cfg.ID, "device", l.cfg.Device, "amps", a, "err", l.lastErr)
		}
		return
	}
	if l.sent == nil || a != *l.sent {
		l.changed = now
	}
	l.sent, l.sentAt, l.lastErr = &a, now, ""
}

// samples are the circuits' points. The caller holds mu.
func (s *Service) samples(now time.Time) []model.Sample {
	var out []model.Sample
	put := func(k model.PointKey, v model.Value) {
		out = append(out, model.Sample{Key: k, Value: v, Time: now, Quality: model.QualityGood})
	}
	num := func(k model.PointKey, f float64) {
		if !math.IsInf(f, 0) && !math.IsNaN(f) {
			put(k, model.Number(math.Round(f*1000)/1000))
		}
	}
	for _, n := range s.nodes {
		id := n.cfg.ID
		num(key(id, "power"), n.power)
		num(key(id, "current"), n.current)
		num(key(id, "max_power"), n.maxP)
		num(key(id, "max_current"), n.maxI)
		if n.maxP > 0 {
			num(key(id, "headroom_power"), n.maxP-n.power)
		}
		if n.maxI > 0 {
			num(key(id, "headroom_current"), n.maxI-n.current)
		}
		put(key(id, "overload"), model.Bool(n.meterOK && (n.maxP > 0 && n.power > n.maxP || n.maxI > 0 && n.current > n.maxI)))
		put(key(id, "meter_ok"), model.Bool(n.meterOK))
		for _, l := range n.loads {
			num(key(id, fmt.Sprintf("load%d.limit", l.idx)), l.want)
		}
	}
	return out
}

// Status describes a circuit for the API.
type Status struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Parent     string       `json:"parent,omitempty"`
	RatedPower float64      `json:"ratedPower,omitempty"`
	RatedAmps  float64      `json:"ratedCurrent,omitempty"`
	MaxPower   float64      `json:"maxPower,omitempty"`
	MaxCurrent float64      `json:"maxCurrent,omitempty"`
	Metered    bool         `json:"metered"`
	Loads      []LoadStatus `json:"loads"`
}

// LoadStatus is a load of a circuit.
type LoadStatus struct {
	Device     string   `json:"device"`
	Connector  int      `json:"connector,omitempty"`
	Loadpoint  int      `json:"loadpoint,omitempty"`
	MaxCurrent float64  `json:"maxCurrent"`
	Limit      float64  `json:"limit"`
	Sent       *float64 `json:"sent,omitempty"`
	Error      string   `json:"error,omitempty"`
}

func (s *Service) status(n *node) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{ID: n.cfg.ID, Name: n.cfg.Name, Parent: n.cfg.Parent, RatedPower: n.cfg.MaxPower, RatedAmps: n.cfg.MaxCurrent,
		MaxPower: n.maxP, MaxCurrent: n.maxI, Metered: n.cfg.Power != "" || len(n.cfg.Currents) > 0, Loads: []LoadStatus{}}
	for _, l := range n.loads {
		ls := LoadStatus{Device: l.cfg.Device, Connector: l.cfg.Connector, Loadpoint: l.cfg.Loadpoint, MaxCurrent: l.maxA,
			Limit: l.want, Error: l.lastErr}
		if l.sent != nil {
			v := *l.sent
			ls.Sent = &v
		}
		st.Loads = append(st.Loads, ls)
	}
	return st
}

// List returns the circuits.
func (s *Service) List() []Status {
	out := make([]Status, 0, len(s.nodes))
	for _, n := range s.nodes {
		out = append(out, s.status(n))
	}
	return out
}
