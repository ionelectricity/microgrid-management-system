package alarm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/notify"
)

// States of an alarm in the list.
const (
	StateActiveUnacked  = "active_unacked"
	StateActiveAcked    = "active_acked"
	StateClearedUnacked = "cleared_unacked"
	StateShelved        = "shelved"
)

// MaxShelve is the longest an alarm may be shelved.
const MaxShelve = 24 * time.Hour

// Alarm is an entry of the alarm list, or of the history.
type Alarm struct {
	ID           int64          `json:"id,omitempty"`
	Key          string         `json:"key"`
	RuleID       string         `json:"ruleId"`
	Name         string         `json:"name"`
	Point        model.PointKey `json:"point"`
	Severity     Severity       `json:"severity"`
	State        string         `json:"state"`
	Message      string         `json:"message"`
	Value        *model.Value   `json:"value,omitempty"`
	Limit        *float64       `json:"limit,omitempty"`
	RaisedAt     time.Time      `json:"raisedAt"`
	ClearedAt    *time.Time     `json:"clearedAt,omitempty"`
	AckedAt      *time.Time     `json:"ackedAt,omitempty"`
	AckedBy      string         `json:"ackedBy,omitempty"`
	AckComment   string         `json:"ackComment,omitempty"`
	ShelvedUntil *time.Time     `json:"shelvedUntil,omitempty"`
	ShelvedBy    string         `json:"shelvedBy,omitempty"`
	ShelveReason string         `json:"shelveReason,omitempty"`
}

func (a *Alarm) state(now time.Time) string {
	switch {
	case a.ShelvedUntil != nil && a.ShelvedUntil.After(now):
		return StateShelved
	case a.ClearedAt != nil:
		return StateClearedUnacked
	case a.AckedAt != nil:
		return StateActiveAcked
	}
	return StateActiveUnacked
}

type ruleState struct {
	rule    Rule
	level   Severity // the level in force
	side    side     // the limit side of the level in force
	pending Severity // a level waiting for its delay
	since   time.Time
}

// Transition kinds.
const (
	TRaise      = "raise"
	TEscalate   = "escalate"   // a worse severity
	TDeescalate = "deescalate" // a milder severity, still active
	TReturn     = "return"     // cleared, not yet acknowledged, and active again
	TClear      = "clear"
	TAck        = "ack"
	TShelve     = "shelve"
	TUnshelve   = "unshelve"
	TClose      = "close" // left the list: cleared and acknowledged
)

// Transition is a change of an alarm, for notifications.
type Transition struct {
	Kind  string
	Alarm Alarm
	Prev  Severity
	Actor string
	Time  time.Time
}

// Engine evaluates rules and holds the alarm list. It is safe for
// concurrent use.
type Engine struct {
	mu       sync.Mutex
	byKey    map[model.PointKey][]*ruleState
	rules    map[string]*ruleState
	active   map[string]*Alarm
	rowID    map[string]int64
	db       *db.DB
	journal  *journal.Journal
	log      *slog.Logger
	now      func() time.Time
	changes  notify.Notifier
	version  uint64
	gauge    metrics.Vec
	hooks    []func(Transition)
	suppress func(r *Rule, at time.Time) bool
}

// OnTransition adds a function called on every change of an alarm. It runs
// under the engine's lock, so it must not block or call the engine. Set it
// before samples arrive.
func (e *Engine) OnTransition(fn func(Transition)) { e.hooks = append(e.hooks, fn) }

// SetSuppressor sets a function that holds back raising a rule while it
// returns true, such as during a schedule that ignores the alarm.
func (e *Engine) SetSuppressor(fn func(r *Rule, at time.Time) bool) { e.suppress = fn }

func (e *Engine) emitLocked(kind string, a *Alarm, prev Severity, actor string, at time.Time) {
	if len(e.hooks) == 0 {
		return
	}
	c := *a
	c.State = a.state(at)
	if kind == TClose {
		c.State = "closed"
	}
	t := Transition{Kind: kind, Alarm: c, Prev: prev, Actor: actor, Time: at}
	for _, h := range e.hooks {
		h(t)
	}
}

// Errors.
var (
	ErrNoAlarm     = errors.New("no such alarm in the list")
	ErrNotUnacked  = errors.New("the alarm is already acknowledged")
	ErrBadDuration = fmt.Errorf("shelve for between 1 minute and %s", MaxShelve)
)

// NewEngine returns an engine for the given rules. Call Restore before
// feeding samples.
func NewEngine(rules []Rule, d *db.DB, j *journal.Journal, log *slog.Logger, reg *metrics.Registry) *Engine {
	if reg == nil {
		reg = metrics.New()
	}
	e := &Engine{
		byKey: map[model.PointKey][]*ruleState{}, rules: map[string]*ruleState{},
		active: map[string]*Alarm{}, rowID: map[string]int64{},
		db: d, journal: j, log: log, now: time.Now,
		gauge: reg.GaugeVec("dcems_alarms_active", "Alarms in the list, by severity.", "severity"),
	}
	for _, r := range rules {
		rs := &ruleState{rule: r}
		e.byKey[r.Key] = append(e.byKey[r.Key], rs)
		e.rules[r.ID] = rs
	}
	return e
}

// Rules returns the rules, sorted by id.
func (e *Engine) Rules() []Rule {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Rule, 0, len(e.rules))
	for _, rs := range e.rules {
		out = append(out, rs.rule)
	}
	slices.SortFunc(out, func(a, b Rule) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// RulesFor returns the rules watching a point.
func (e *Engine) RulesFor(k model.PointKey) []Rule {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Rule
	for _, rs := range e.byKey[k] {
		out = append(out, rs.rule)
	}
	return out
}

// Subscribe returns a signal for list changes.
func (e *Engine) Subscribe() (<-chan struct{}, func()) { return e.changes.Subscribe() }

// Restore loads the open alarms of the last run.
func (e *Engine) Restore(ctx context.Context) error {
	rows, err := e.db.R.QueryContext(ctx, `SELECT `+alarmColumns+` FROM alarms WHERE cleared_at IS NULL OR acked_at IS NULL ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	e.mu.Lock()
	defer e.mu.Unlock()
	for rows.Next() {
		a, err := scanAlarm(rows)
		if err != nil {
			return err
		}
		rs, ok := e.rules[a.Key]
		if !ok {
			// The rule is gone from the config: close the alarm.
			now := e.now()
			_, _ = e.db.W.ExecContext(ctx, `UPDATE alarms SET cleared_at = COALESCE(cleared_at, ?), acked_at = COALESCE(acked_at, ?), acked_by = COALESCE(acked_by, 'system'), ack_comment = COALESCE(ack_comment, 'rule removed') WHERE id = ?`,
				db.Millis(now), db.Millis(now), a.ID)
			continue
		}
		if a.ClearedAt == nil {
			rs.level = a.Severity
		}
		e.active[a.Key] = &a
		e.rowID[a.Key] = a.ID
	}
	e.updateGaugeLocked()
	return rows.Err()
}

// OnSamples evaluates the rules of the points in a batch. It is a hub
// listener.
func (e *Engine) OnSamples(batch []model.Sample) {
	e.mu.Lock()
	changed := false
	for _, s := range batch {
		for _, rs := range e.byKey[s.Key] {
			if !s.Quality.Usable() {
				continue
			}
			if e.evaluateLocked(rs, s.Value, s.Time) {
				changed = true
			}
		}
	}
	if changed {
		e.changedLocked()
	}
	e.mu.Unlock()
}

// evaluateLocked moves a rule towards the level a value calls for, honouring
// the raise and clear delays. It reports whether the list changed.
func (e *Engine) evaluateLocked(rs *ruleState, v model.Value, at time.Time) bool {
	want, wantSide := rs.rule.level(v, rs.level)
	if want == rs.level {
		rs.pending = rs.level
		e.refreshLocked(rs, v)
		return false
	}
	delay := rs.rule.Delay
	if want.rank() < rs.level.rank() {
		delay = rs.rule.ClearDelay
	}
	if delay > 0 {
		if rs.pending != want {
			rs.pending, rs.since = want, at
			return false
		}
		if at.Sub(rs.since) < delay {
			return false
		}
	}
	if want.rank() > rs.level.rank() && e.suppress != nil && e.suppress(&rs.rule, at) {
		// Ignored for now; once the schedule ends, the next sample raises
		// it if the condition still holds.
		if rs.pending != want {
			rs.pending, rs.since = want, at
		}
		return false
	}
	prev, prevSide := rs.level, rs.side
	rs.level, rs.side, rs.pending = want, wantSide, want
	return e.transitionLocked(rs, prev, prevSide, v, at)
}

// refreshLocked keeps the value of an active alarm current.
func (e *Engine) refreshLocked(rs *ruleState, v model.Value) {
	if a, ok := e.active[rs.rule.ID]; ok && a.ClearedAt == nil {
		vv := v
		a.Value = &vv
	}
}

func (e *Engine) transitionLocked(rs *ruleState, prev Severity, prevSide side, v model.Value, at time.Time) bool {
	r := &rs.rule
	a := e.active[r.ID]
	vv := v
	switch {
	case rs.level == None:
		if a == nil || a.ClearedAt != nil {
			return false
		}
		a.ClearedAt = &at
		a.Value = &vv
		e.post(journal.Info, r, "cleared: "+r.message(v, prev, prevSide), "")
		e.emitLocked(TClear, a, prev, "", at)
		if a.AckedAt != nil || a.state(at) == StateShelved {
			e.closeLocked(a)
			e.emitLocked(TClose, a, prev, "", at)
		} else {
			e.persist(a, "clear")
		}
	case a == nil:
		a = &Alarm{Key: r.ID, RuleID: r.ID, Name: r.Name, Point: r.Key, Severity: rs.level,
			Message: r.message(v, rs.level, rs.side), Value: &vv, Limit: r.limit(rs.level, rs.side), RaisedAt: at}
		e.active[r.ID] = a
		e.persist(a, "raise")
		e.post(severityToJournal(rs.level), r, "raised: "+a.Message, "")
		e.emitLocked(TRaise, a, None, "", at)
	default:
		// Escalation, de-escalation, or a return before acknowledgement.
		returned := a.ClearedAt != nil
		a.ClearedAt = nil
		a.Severity = rs.level
		a.Message = r.message(v, rs.level, rs.side)
		a.Value = &vv
		a.Limit = r.limit(rs.level, rs.side)
		if rs.level.rank() > prev.rank() {
			// A worse level needs a fresh acknowledgement.
			a.AckedAt, a.AckedBy, a.AckComment = nil, "", ""
		}
		e.persist(a, "update")
		word, kind := "changed", TDeescalate
		if returned {
			word, kind = "returned", TReturn
		} else if rs.level.rank() > prev.rank() {
			word, kind = "escalated", TEscalate
		}
		e.post(severityToJournal(rs.level), r, word+": "+a.Message, "")
		e.emitLocked(kind, a, prev, "", at)
	}
	return true
}

func severityToJournal(s Severity) string {
	if s == Critical {
		return journal.Critical
	}
	return journal.Warning
}

func (e *Engine) post(sev string, r *Rule, msg, actor string) {
	if e.journal == nil {
		return
	}
	e.journal.Post(journal.Event{Kind: journal.KindAlarm, Severity: sev, Source: string(r.Key), Actor: actor, Message: msg,
		Data: map[string]any{"rule": r.ID}})
}

func (e *Engine) closeLocked(a *Alarm) {
	e.persist(a, "close")
	delete(e.active, a.Key)
}

func (e *Engine) changedLocked() {
	e.version++
	e.updateGaugeLocked()
	e.changes.Notify()
}

func (e *Engine) updateGaugeLocked() {
	counts := map[Severity]int{Warning: 0, Critical: 0}
	for _, a := range e.active {
		counts[a.Severity]++
	}
	for s, n := range counts {
		e.gauge.With(string(s)).Set(float64(n))
	}
}

// Tick ends expired shelving. Call it about once a second.
func (e *Engine) Tick(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	changed := false
	for _, a := range e.active {
		if a.ShelvedUntil == nil || a.ShelvedUntil.After(now) {
			continue
		}
		changed = true
		a.ShelvedUntil, a.ShelvedBy, a.ShelveReason = nil, "", ""
		rs := e.rules[a.Key]
		if a.ClearedAt != nil {
			e.closeLocked(a)
			e.emitLocked(TClose, a, a.Severity, "", now)
		} else {
			// Back on the list: it needs acknowledging again.
			a.AckedAt, a.AckedBy, a.AckComment = nil, "", ""
			e.persist(a, "update")
			e.emitLocked(TUnshelve, a, a.Severity, "", now)
		}
		if rs != nil {
			e.post(journal.Info, &rs.rule, "shelving ended", "")
		}
	}
	if changed {
		e.changedLocked()
	}
}

// List returns the alarm list: active and unacknowledged first, then by
// severity and time.
func (e *Engine) List() []Alarm {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	out := make([]Alarm, 0, len(e.active))
	for _, a := range e.active {
		c := *a
		c.State = a.state(now)
		out = append(out, c)
	}
	order := map[string]int{StateActiveUnacked: 0, StateClearedUnacked: 1, StateActiveAcked: 2, StateShelved: 3}
	slices.SortFunc(out, func(a, b Alarm) int {
		if d := order[a.State] - order[b.State]; d != 0 {
			return d
		}
		if d := b.Severity.rank() - a.Severity.rank(); d != 0 {
			return d
		}
		return b.RaisedAt.Compare(a.RaisedAt)
	})
	return out
}

// Version changes whenever the list changes.
func (e *Engine) Version() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.version
}

// Acknowledge acknowledges an alarm.
func (e *Engine) Acknowledge(key, user, comment string) (Alarm, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.active[key]
	if !ok {
		return Alarm{}, ErrNoAlarm
	}
	if a.AckedAt != nil {
		return Alarm{}, ErrNotUnacked
	}
	now := e.now()
	a.AckedAt, a.AckedBy, a.AckComment = &now, user, truncate(comment, 500)
	rs := e.rules[key]
	if rs != nil {
		e.post(journal.Info, &rs.rule, "acknowledged", user)
	}
	c := *a
	c.State = a.state(now)
	e.emitLocked(TAck, a, a.Severity, user, now)
	if a.ClearedAt != nil {
		e.closeLocked(a)
		e.emitLocked(TClose, a, a.Severity, user, now)
		c.State = "closed"
	} else {
		e.persist(a, "update")
	}
	e.changedLocked()
	return c, nil
}

// Shelve hides an alarm for d.
func (e *Engine) Shelve(key, user, reason string, d time.Duration) (Alarm, error) {
	if d < time.Minute || d > MaxShelve {
		return Alarm{}, ErrBadDuration
	}
	if strings.TrimSpace(reason) == "" {
		return Alarm{}, errors.New("give a reason for shelving")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.active[key]
	if !ok {
		return Alarm{}, ErrNoAlarm
	}
	now := e.now()
	until := now.Add(d)
	a.ShelvedUntil, a.ShelvedBy, a.ShelveReason = &until, user, truncate(reason, 500)
	e.persist(a, "update")
	e.emitLocked(TShelve, a, a.Severity, user, now)
	if rs := e.rules[key]; rs != nil {
		e.post(journal.Info, &rs.rule, fmt.Sprintf("shelved for %s: %s", d, a.ShelveReason), user)
	}
	e.changedLocked()
	c := *a
	c.State = StateShelved
	return c, nil
}

// Unshelve puts a shelved alarm back on the list.
func (e *Engine) Unshelve(key, user string) (Alarm, error) {
	e.mu.Lock()
	a, ok := e.active[key]
	if !ok || a.ShelvedUntil == nil {
		e.mu.Unlock()
		return Alarm{}, ErrNoAlarm
	}
	past := e.now().Add(-time.Millisecond)
	a.ShelvedUntil = &past
	if rs := e.rules[key]; rs != nil {
		e.post(journal.Info, &rs.rule, "unshelved", user)
	}
	e.mu.Unlock()
	e.Tick(e.now())
	e.mu.Lock()
	defer e.mu.Unlock()
	if a, ok := e.active[key]; ok {
		c := *a
		c.State = a.state(e.now())
		return c, nil
	}
	return Alarm{Key: key, State: "closed"}, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

const alarmColumns = `id, alarm_key, rule_id, name, source, severity, message, value, limit_value, raised_at, cleared_at, acked_at, acked_by, ack_comment, shelved_until, shelved_by, shelve_reason`

func scanAlarm(row interface{ Scan(...any) error }) (Alarm, error) {
	var a Alarm
	var source, sev string
	var value, limit sql.NullFloat64
	var raised int64
	var cleared, acked, shelved sql.NullInt64
	var ackedBy, ackComment, shelvedBy, shelveReason sql.NullString
	if err := row.Scan(&a.ID, &a.Key, &a.RuleID, &a.Name, &source, &sev, &a.Message, &value, &limit, &raised,
		&cleared, &acked, &ackedBy, &ackComment, &shelved, &shelvedBy, &shelveReason); err != nil {
		return a, err
	}
	a.Point, a.Severity = model.PointKey(source), Severity(sev)
	if value.Valid {
		v := model.Number(value.Float64)
		a.Value = &v
	}
	if limit.Valid {
		a.Limit = &limit.Float64
	}
	a.RaisedAt = db.FromMillis(raised)
	a.ClearedAt, a.AckedAt, a.ShelvedUntil = db.NullMillis(cleared), db.NullMillis(acked), db.NullMillis(shelved)
	a.AckedBy, a.AckComment, a.ShelvedBy, a.ShelveReason = ackedBy.String, ackComment.String, shelvedBy.String, shelveReason.String
	return a, nil
}

// persist writes an alarm row. It runs under the engine lock, on the
// writer connection; alarm changes are rare enough for that.
func (e *Engine) persist(a *Alarm, op string) {
	if e.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var value any
	if a.Value != nil {
		if f, ok := a.Value.Float(); ok && !math.IsNaN(f) {
			value = f
		}
	}
	var limit any
	if a.Limit != nil {
		limit = *a.Limit
	}
	ms := func(t *time.Time) any {
		if t == nil {
			return nil
		}
		return db.Millis(*t)
	}
	str := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	id, ok := e.rowID[a.Key]
	if !ok || op == "raise" {
		res, err := e.db.W.ExecContext(ctx, `INSERT INTO alarms (alarm_key, rule_id, name, source, severity, message, value, limit_value, raised_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.Key, a.RuleID, a.Name, string(a.Point), string(a.Severity), a.Message, value, limit, db.Millis(a.RaisedAt))
		if err != nil {
			e.log.Error("alarm write failed", "alarm", a.Key, "err", err)
			return
		}
		id, _ = res.LastInsertId()
		e.rowID[a.Key] = id
		a.ID = id
		return
	}
	_, err := e.db.W.ExecContext(ctx, `UPDATE alarms SET severity = ?, message = ?, value = ?, limit_value = ?, cleared_at = ?, acked_at = ?, acked_by = ?,
		ack_comment = ?, shelved_until = ?, shelved_by = ?, shelve_reason = ? WHERE id = ?`,
		string(a.Severity), a.Message, value, limit, ms(a.ClearedAt), ms(a.AckedAt), str(a.AckedBy), str(a.AckComment),
		ms(a.ShelvedUntil), str(a.ShelvedBy), str(a.ShelveReason), id)
	if err != nil {
		e.log.Error("alarm write failed", "alarm", a.Key, "err", err)
	}
	if op == "close" {
		// A closed alarm must read as acknowledged and cleared in the
		// history even when shelving closed it.
		now := e.now()
		_, _ = e.db.W.ExecContext(ctx, `UPDATE alarms SET cleared_at = COALESCE(cleared_at, ?), acked_at = COALESCE(acked_at, ?),
			acked_by = COALESCE(acked_by, 'system') WHERE id = ?`, db.Millis(now), db.Millis(now), id)
		delete(e.rowID, a.Key)
	}
}

// HistoryFilter selects past alarms.
type HistoryFilter struct {
	From, To time.Time
	Severity Severity
	Point    string
	Limit    int
}

// History returns alarm occurrences raised in a range, newest first.
func (e *Engine) History(ctx context.Context, f HistoryFilter) ([]Alarm, error) {
	q := `SELECT ` + alarmColumns + ` FROM alarms WHERE 1=1`
	var args []any
	if !f.From.IsZero() {
		q += ` AND raised_at >= ?`
		args = append(args, db.Millis(f.From))
	}
	if !f.To.IsZero() {
		q += ` AND raised_at < ?`
		args = append(args, db.Millis(f.To))
	}
	if f.Severity != None {
		q += ` AND severity = ?`
		args = append(args, string(f.Severity))
	}
	if f.Point != "" {
		q += ` AND source = ?`
		args = append(args, f.Point)
	}
	if f.Limit <= 0 || f.Limit > 2000 {
		f.Limit = 500
	}
	q += ` ORDER BY raised_at DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := e.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alarm{}
	now := e.now()
	for rows.Next() {
		a, err := scanAlarm(rows)
		if err != nil {
			return nil, err
		}
		if a.ClearedAt != nil && a.AckedAt != nil {
			a.State = "closed"
		} else {
			a.State = a.state(now)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Prune deletes closed alarms raised before the cutoff.
func (e *Engine) Prune(ctx context.Context, before time.Time) error {
	_, err := e.db.W.ExecContext(ctx, `DELETE FROM alarms WHERE raised_at < ? AND cleared_at IS NOT NULL AND acked_at IS NOT NULL`, db.Millis(before))
	return err
}
