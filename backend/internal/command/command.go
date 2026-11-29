// Package command carries out operator commands and keeps the command log.
//
// Every command is checked before anything is sent: the user's role, an
// explicit confirmation, the parameters, the device's communication, and
// for sectors the controller's own state rules (no pre-charge outside
// Waiting, no fault reset while the fault condition persists). Every
// command, sent or not, is logged with user, time, target, value and
// result. A command lives for a limited time: if it cannot be sent in time
// it is dropped, never sent late, and nothing is retried after a
// communication loss. The backend never works around the controllers'
// local safety logic; it only asks them.
package command

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/auth"
	"github.com/sampaio96/modsecur-ems/backend/internal/collector"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/dcgrid"
	"github.com/sampaio96/modsecur-ems/backend/internal/hub"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Statuses of a logged command.
const (
	// StatusRejected: refused by the backend; nothing was sent.
	StatusRejected = "rejected"
	// StatusExpired: not sent before its deadline.
	StatusExpired = "expired"
	// StatusRefused: the device answered no.
	StatusRefused = "refused"
	// StatusFailed: sending failed, or the device's answer is unknown.
	StatusFailed = "failed"
	// StatusSent: the device accepted it; nothing to confirm it with.
	StatusSent = "sent"
	// StatusConfirmed: accepted, and the expected values were seen.
	StatusConfirmed = "confirmed"
	// StatusUnconfirmed: accepted, but the expected values were not seen
	// before the deadline.
	StatusUnconfirmed = "unconfirmed"
)

// Request is a command as clients send it.
type Request struct {
	Action string `json:"action"`
	// Target is a device id, or a sector id for sector actions.
	Target  string       `json:"target"`
	Channel int          `json:"channel,omitempty"`
	Group   int          `json:"group,omitempty"`
	Sector  int          `json:"sector,omitempty"`
	Point   string       `json:"point,omitempty"`
	Value   *model.Value `json:"value,omitempty"`
	// Confirm must be true: the user confirmed the command in the UI.
	Confirm bool   `json:"confirm"`
	Reason  string `json:"reason,omitempty"`
}

// Record is a command log entry.
type Record struct {
	ID         int64          `json:"id"`
	Time       time.Time      `json:"time"`
	User       string         `json:"user"`
	Role       string         `json:"role"`
	RemoteAddr string         `json:"remoteAddr,omitempty"`
	Action     string         `json:"action"`
	Target     string         `json:"target"`
	Params     map[string]any `json:"params"`
	Reason     string         `json:"reason,omitempty"`
	Status     string         `json:"status"`
	Message    string         `json:"message"`
	ExpiresAt  time.Time      `json:"expiresAt"`
	FinishedAt *time.Time     `json:"finishedAt,omitempty"`
}

// Accepted reports whether the device took the command.
func (r Record) Accepted() bool {
	return r.Status == StatusSent || r.Status == StatusConfirmed || r.Status == StatusUnconfirmed
}

// Service executes commands.
type Service struct {
	db        *db.DB
	hub       *hub.Hub
	collector *collector.Collector
	dc        *dcgrid.Module
	journal   *journal.Journal
	log       *slog.Logger
	ttl       time.Duration
	now       func() time.Time
	counter   metrics.Vec
}

// NewService returns the command service. dc may be nil.
func NewService(d *db.DB, h *hub.Hub, c *collector.Collector, dc *dcgrid.Module, j *journal.Journal, log *slog.Logger, reg *metrics.Registry, ttl time.Duration) *Service {
	return &Service{db: d, hub: h, collector: c, dc: dc, journal: j, log: log, ttl: ttl, now: time.Now,
		counter: reg.CounterVec("dcems_commands_total", "Commands by action and status.", "action", "status")}
}

// ErrNotConfirmed is returned when a request lacks the confirmation.
var ErrNotConfirmed = errors.New("the command was not confirmed: send confirm: true after the user confirms it")

// Execute checks, sends and logs a command. The returned record says what
// happened; the error is set only when the command could not be logged.
func (s *Service) Execute(ctx context.Context, sess *auth.Session, remote string, req Request) (Record, error) {
	now := s.now()
	rec := Record{Time: now, User: sess.User.Username, Role: string(sess.User.Role), RemoteAddr: remote,
		Action: req.Action, Target: req.Target, Params: params(req), Reason: truncate(req.Reason, 500),
		ExpiresAt: now.Add(s.ttl)}

	device, cmd, expect, err := s.resolve(req)
	if err == nil {
		err = s.authorise(sess, device, req.Action)
	}
	if err == nil && !req.Confirm {
		err = ErrNotConfirmed
	}
	if err == nil && strings.HasPrefix(req.Action, "sector.") {
		// resolve only lets sector actions through for configured
		// sectors, so this check always applies to them.
		err = s.dc.Check(req.Target, req.Action)
	}
	if err != nil {
		rec.Status, rec.Message = StatusRejected, err.Error()
		return s.finish(ctx, rec, false)
	}

	if rec.ID, err = s.insert(ctx, rec); err != nil {
		return rec, err
	}
	// The command's own deadline bounds it, not the client's request: a
	// client that goes away must not cut a command short half-way.
	cctx, cancel := context.WithDeadline(context.Background(), rec.ExpiresAt)
	defer cancel()
	res, err := s.collector.Execute(cctx, device, cmd)
	var inv *adapter.InvalidError
	var ref *adapter.RejectedError
	switch {
	case errors.Is(err, collector.ErrExpired):
		rec.Status, rec.Message = StatusExpired, err.Error()
	case errors.Is(err, collector.ErrOffline), errors.Is(err, collector.ErrDisabled), errors.Is(err, adapter.ErrUnsupported), errors.As(err, &inv):
		rec.Status, rec.Message = StatusRejected, err.Error()
	case errors.As(err, &ref):
		rec.Status, rec.Message = StatusRefused, ref.Reason
	case err != nil:
		rec.Status, rec.Message = StatusFailed, err.Error()
	default:
		expect = append(expect, res.Expect...)
		rec.Message = res.Message
		rec.Status = StatusSent
		if len(expect) > 0 {
			if s.await(cctx, expect) {
				rec.Status = StatusConfirmed
			} else {
				rec.Status = StatusUnconfirmed
				rec.Message = strings.TrimPrefix(rec.Message+"; ", "; ") + "the expected state was not reported before the deadline"
			}
		}
	}
	return s.finish(ctx, rec, true)
}

// resolve maps a request to a device command, and adds the expectations a
// sector command has by Table 9.1.
func (s *Service) resolve(req Request) (string, adapter.Command, []adapter.Expectation, error) {
	if req.Action == "" || req.Target == "" {
		return "", adapter.Command{}, nil, errors.New("a command needs an action and a target")
	}
	cmd := adapter.Command{Action: req.Action, Channel: req.Channel, Group: req.Group, Sector: req.Sector, Point: req.Point}
	if req.Value != nil {
		cmd.Value = *req.Value
	}
	if strings.HasPrefix(req.Action, "sector.") {
		// Sector commands are only accepted for configured sectors, so
		// that the Table 9.1 checks always run before anything is sent.
		if s.dc == nil {
			return "", cmd, nil, errors.New("sector commands need the dcgrid module in config.yaml")
		}
		sec, ok := s.dc.Sector(req.Target)
		if !ok {
			return "", cmd, nil, fmt.Errorf("no sector %q; address sector commands to a sector id from dcgrid.sectors", req.Target)
		}
		cmd.Sector = sec.Index
		var want []dcgrid.SectorState
		switch req.Action {
		case dcgrid.ActionPrecharge:
			want = []dcgrid.SectorState{dcgrid.Precharging, dcgrid.MainCharging, dcgrid.Normal}
		case dcgrid.ActionOpen, dcgrid.ActionReset:
			want = []dcgrid.SectorState{dcgrid.NotReady, dcgrid.Waiting}
		default:
			return "", cmd, nil, fmt.Errorf("unknown sector action %q", req.Action)
		}
		e := adapter.Expectation{Key: sec.Key("state")}
		for _, w := range want {
			e.AnyOf = append(e.AnyOf, model.Number(float64(w)))
		}
		return sec.Device, cmd, []adapter.Expectation{e}, nil
	}
	if _, ok := s.collector.DeviceHealth(req.Target); !ok {
		return "", cmd, nil, fmt.Errorf("no device or sector %q", req.Target)
	}
	return req.Target, cmd, nil, nil
}

func (s *Service) authorise(sess *auth.Session, device, action string) error {
	a, ok := s.collector.Action(device, action)
	if !ok {
		return fmt.Errorf("device %s has no command %q", device, action)
	}
	min, err := auth.ParseRole(a.MinRole)
	if err != nil {
		min = auth.RoleAdmin
	}
	if !sess.User.Role.AtLeast(min) {
		return fmt.Errorf("%s needs the %s role or higher", action, min)
	}
	return nil
}

// await waits until every expectation is met or ctx ends.
func (s *Service) await(ctx context.Context, expect []adapter.Expectation) bool {
	met := func() bool {
		for _, e := range expect {
			st, ok := s.hub.Get(e.Key)
			if !ok || !st.Quality.Usable() || !e.Met(st.Value) {
				return false
			}
		}
		return true
	}
	ch, cancel := s.hub.Subscribe()
	defer cancel()
	for {
		if met() {
			return true
		}
		select {
		case <-ctx.Done():
			return met()
		case <-ch:
		}
	}
}

func params(r Request) map[string]any {
	p := map[string]any{}
	if r.Channel != 0 {
		p["channel"] = r.Channel
	}
	if r.Group != 0 {
		p["group"] = r.Group
	}
	if r.Sector != 0 {
		p["sector"] = r.Sector
	}
	if r.Point != "" {
		p["point"] = r.Point
	}
	if r.Value != nil {
		p["value"] = *r.Value
	}
	return p
}

func (s *Service) insert(ctx context.Context, r Record) (int64, error) {
	pj, _ := json.Marshal(r.Params)
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO commands (ts, username, role, remote_addr, action, target, params, reason, status, message, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'pending', '', ?)`, db.Millis(r.Time), r.User, r.Role, r.RemoteAddr, r.Action, r.Target, string(pj), r.Reason, db.Millis(r.ExpiresAt))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// finish stores the outcome, journals it and counts it.
func (s *Service) finish(_ context.Context, r Record, inserted bool) (Record, error) {
	end := s.now()
	r.FinishedAt = &end
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var err error
	if inserted {
		_, err = s.db.W.ExecContext(ctx, `UPDATE commands SET status = ?, message = ?, finished_at = ? WHERE id = ?`,
			r.Status, r.Message, db.Millis(end), r.ID)
	} else {
		r.ID, err = s.insert(ctx, r)
		if err == nil {
			_, err = s.db.W.ExecContext(ctx, `UPDATE commands SET status = ?, message = ?, finished_at = ? WHERE id = ?`,
				r.Status, r.Message, db.Millis(end), r.ID)
		}
	}
	sev := journal.Info
	if !r.Accepted() {
		sev = journal.Warning
	}
	s.journal.Post(journal.Event{Kind: journal.KindCommand, Severity: sev, Source: r.Target, Actor: r.User,
		Message: fmt.Sprintf("%s %s: %s", r.Action, r.Status, r.Message),
		Data:    map[string]any{"command": r.ID, "params": r.Params, "reason": r.Reason}})
	s.counter.With(r.Action, r.Status).Inc()
	if err != nil {
		s.log.Error("command log write failed", "err", err, "action", r.Action, "target", r.Target)
	}
	return r, err
}

// Filter selects log entries.
type Filter struct {
	From, To time.Time
	Target   string
	Limit    int
	Before   int64
}

// List returns log entries, newest first.
func (s *Service) List(ctx context.Context, f Filter) ([]Record, error) {
	q := `SELECT id, ts, username, role, remote_addr, action, target, params, reason, status, message, expires_at, finished_at FROM commands WHERE 1=1`
	var args []any
	if !f.From.IsZero() {
		q += ` AND ts >= ?`
		args = append(args, db.Millis(f.From))
	}
	if !f.To.IsZero() {
		q += ` AND ts < ?`
		args = append(args, db.Millis(f.To))
	}
	if f.Target != "" {
		q += ` AND target = ?`
		args = append(args, f.Target)
	}
	if f.Before > 0 {
		q += ` AND id < ?`
		args = append(args, f.Before)
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		var r Record
		var ts, exp int64
		var fin sql.NullInt64
		var pj string
		if err := rows.Scan(&r.ID, &ts, &r.User, &r.Role, &r.RemoteAddr, &r.Action, &r.Target, &pj, &r.Reason, &r.Status, &r.Message, &exp, &fin); err != nil {
			return nil, err
		}
		r.Time, r.ExpiresAt, r.FinishedAt = db.FromMillis(ts), db.FromMillis(exp), db.NullMillis(fin)
		_ = json.Unmarshal([]byte(pj), &r.Params)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Prune deletes entries older than the cutoff.
func (s *Service) Prune(ctx context.Context, before time.Time) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM commands WHERE ts < ?`, db.Millis(before))
	return err
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
