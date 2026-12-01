package notification

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

// Statuses of a notification record.
const (
	StatusSent   = "sent"
	StatusFailed = "failed"
	StatusDryRun = "dry_run"
)

// Events of a notification record.
const (
	EventRaise      = "raise"
	EventRepeat     = "repeat"
	EventEscalate   = "escalate"
	EventDeescalate = "deescalate"
	EventAck        = "ack"
	EventClear      = "clear"
	EventTest       = "test"
	EventReport     = "report"
)

// Record is an entry of the notification log: tender item 27 asks to see
// every send, to validate them.
type Record struct {
	ID         int64     `json:"id"`
	Time       time.Time `json:"time"`
	AlarmKey   string    `json:"alarmKey,omitempty"`
	AlarmID    int64     `json:"alarmId,omitempty"`
	Event      string    `json:"event"`
	Policy     string    `json:"policy,omitempty"`
	Level      int       `json:"level"`
	Channel    string    `json:"channel"`
	Recipients string    `json:"recipients,omitempty"`
	Subject    string    `json:"subject"`
	Body       string    `json:"body"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	Attempts   int       `json:"attempts"`
}

// Store keeps the notification log.
type Store struct{ db *db.DB }

// NewStore returns the store.
func NewStore(d *db.DB) *Store { return &Store{db: d} }

// Insert writes a record and returns its id.
func (s *Store) Insert(ctx context.Context, r Record) (int64, error) {
	var alarmID any
	if r.AlarmID > 0 {
		alarmID = r.AlarmID
	}
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO notifications (ts, alarm_key, alarm_id, event, policy, level, channel, recipients, subject, body, status, error, attempts)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		db.Millis(r.Time), r.AlarmKey, alarmID, r.Event, r.Policy, r.Level, r.Channel, r.Recipients, r.Subject, r.Body, r.Status, r.Error, r.Attempts)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Filter selects records.
type Filter struct {
	From, To time.Time
	AlarmKey string
	Channel  string
	Status   string
	Limit    int
	Before   int64
}

// List returns records, newest first.
func (s *Store) List(ctx context.Context, f Filter) ([]Record, error) {
	q := strings.Builder{}
	q.WriteString(`SELECT id, ts, alarm_key, alarm_id, event, policy, level, channel, recipients, subject, body, status, error, attempts FROM notifications WHERE 1=1`)
	var args []any
	add := func(cond string, v any) {
		q.WriteString(cond)
		args = append(args, v)
	}
	if !f.From.IsZero() {
		add(` AND ts >= ?`, db.Millis(f.From))
	}
	if !f.To.IsZero() {
		add(` AND ts < ?`, db.Millis(f.To))
	}
	if f.AlarmKey != "" {
		add(` AND alarm_key = ?`, f.AlarmKey)
	}
	if f.Channel != "" {
		add(` AND channel = ?`, f.Channel)
	}
	if f.Status != "" {
		add(` AND status = ?`, f.Status)
	}
	if f.Before > 0 {
		add(` AND id < ?`, f.Before)
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	add(` ORDER BY id DESC LIMIT ?`, f.Limit)
	rows, err := s.db.R.QueryContext(ctx, q.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		var r Record
		var ts int64
		var alarmID sql.NullInt64
		if err := rows.Scan(&r.ID, &ts, &r.AlarmKey, &alarmID, &r.Event, &r.Policy, &r.Level, &r.Channel, &r.Recipients,
			&r.Subject, &r.Body, &r.Status, &r.Error, &r.Attempts); err != nil {
			return nil, err
		}
		r.Time, r.AlarmID = db.FromMillis(ts), alarmID.Int64
		out = append(out, r)
	}
	return out, rows.Err()
}

// progress is what was already sent for an alarm occurrence, so that a
// restart neither repeats the first message nor forgets the escalation.
type progress struct {
	level    int
	lastSent time.Time
	repeats  int
	channels []string
}

func (s *Store) progress(ctx context.Context, alarmID int64) (progress, bool, error) {
	p := progress{level: -1}
	rows, err := s.db.R.QueryContext(ctx, `SELECT ts, event, level, channel FROM notifications WHERE alarm_id = ? AND event IN ('raise', 'escalate', 'repeat') ORDER BY id`, alarmID)
	if err != nil {
		return p, false, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	repeats := map[int64]bool{} // one repeat reaches several channels at the same time stamp
	found := false
	for rows.Next() {
		var ts int64
		var ev, ch string
		var level int
		if err := rows.Scan(&ts, &ev, &level, &ch); err != nil {
			return p, false, err
		}
		found = true
		p.level = max(p.level, level-1) // records count levels from 1
		t := db.FromMillis(ts)
		if t.After(p.lastSent) {
			p.lastSent = t
		}
		if ev == EventRepeat && !repeats[ts] {
			repeats[ts] = true
			p.repeats++
		}
		if !seen[ch] {
			seen[ch] = true
			p.channels = append(p.channels, ch)
		}
	}
	return p, found, rows.Err()
}

// Prune deletes records older than the cutoff.
func (s *Store) Prune(ctx context.Context, before time.Time) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM notifications WHERE ts < ?`, db.Millis(before))
	return err
}
