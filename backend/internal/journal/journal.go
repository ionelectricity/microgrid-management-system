// Package journal records events: device communication, alarms, commands,
// logins and configuration changes. Entries are written in the background so
// that callers on the polling path never wait for the disk.
package journal

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

// Kinds of events.
const (
	KindSystem  = "system"
	KindDevice  = "device"
	KindAlarm   = "alarm"
	KindCommand = "command"
	KindAuth    = "auth"
	KindConfig  = "config"
)

// Severities.
const (
	Info     = "info"
	Warning  = "warning"
	Critical = "critical"
)

// Event is one journal entry.
type Event struct {
	ID       int64          `json:"id"`
	Time     time.Time      `json:"time"`
	Kind     string         `json:"kind"`
	Severity string         `json:"severity"`
	Source   string         `json:"source,omitempty"`
	Actor    string         `json:"actor,omitempty"`
	Message  string         `json:"message"`
	Data     map[string]any `json:"data,omitempty"`
}

// Journal writes and reads events.
type Journal struct {
	db     *db.DB
	log    *slog.Logger
	queue  chan Event
	wg     sync.WaitGroup
	notify func(Event)
}

// New returns a journal. Call Run to start the writer.
func New(d *db.DB, log *slog.Logger) *Journal {
	return &Journal{db: d, log: log, queue: make(chan Event, 4096)}
}

// OnEvent sets a function called for every event as it is posted, for live
// delivery to clients. Set it before Run.
func (j *Journal) OnEvent(fn func(Event)) { j.notify = fn }

// Post queues an event. If the queue is full the event goes to the log only.
func (j *Journal) Post(e Event) {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if j.notify != nil {
		j.notify(e)
	}
	select {
	case j.queue <- e:
	default:
		j.log.Warn("journal queue full, event not stored", "kind", e.Kind, "message", e.Message)
	}
}

// Run writes queued events until ctx ends, then drains the queue.
func (j *Journal) Run(ctx context.Context) {
	j.wg.Add(1)
	defer j.wg.Done()
	batch := make([]Event, 0, 64)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := j.write(context.Background(), batch); err != nil {
			j.log.Error("journal write failed", "err", err, "events", len(batch))
		}
		batch = batch[:0]
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case e := <-j.queue:
			batch = append(batch, e)
			if len(batch) == cap(batch) {
				flush()
			}
		case <-tick.C:
			flush()
		case <-ctx.Done():
			for {
				select {
				case e := <-j.queue:
					batch = append(batch, e)
				default:
					flush()
					return
				}
			}
		}
	}
}

// Wait blocks until Run has returned.
func (j *Journal) Wait() { j.wg.Wait() }

func (j *Journal) write(ctx context.Context, batch []Event) error {
	return j.db.Tx(ctx, func(tx *sql.Tx) error {
		st, err := tx.PrepareContext(ctx, `INSERT INTO events (ts, kind, severity, source, actor, message, data) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, e := range batch {
			var data any
			if len(e.Data) > 0 {
				b, err := json.Marshal(e.Data)
				if err != nil {
					return err
				}
				data = string(b)
			}
			if _, err := st.ExecContext(ctx, db.Millis(e.Time), e.Kind, e.Severity, e.Source, e.Actor, e.Message, data); err != nil {
				return err
			}
		}
		return nil
	})
}

// Filter selects events.
type Filter struct {
	From, To time.Time
	Kinds    []string
	Source   string
	Limit    int
	// Before returns events with an id below it, for paging back.
	Before int64
}

// List returns events, newest first.
func (j *Journal) List(ctx context.Context, f Filter) ([]Event, error) {
	q := strings.Builder{}
	q.WriteString(`SELECT id, ts, kind, severity, source, actor, message, data FROM events WHERE 1=1`)
	var args []any
	if !f.From.IsZero() {
		q.WriteString(` AND ts >= ?`)
		args = append(args, db.Millis(f.From))
	}
	if !f.To.IsZero() {
		q.WriteString(` AND ts < ?`)
		args = append(args, db.Millis(f.To))
	}
	if len(f.Kinds) > 0 {
		q.WriteString(` AND kind IN (?` + strings.Repeat(",?", len(f.Kinds)-1) + `)`)
		for _, k := range f.Kinds {
			args = append(args, k)
		}
	}
	if f.Source != "" {
		q.WriteString(` AND source = ?`)
		args = append(args, f.Source)
	}
	if f.Before > 0 {
		q.WriteString(` AND id < ?`)
		args = append(args, f.Before)
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	q.WriteString(` ORDER BY id DESC LIMIT ?`)
	args = append(args, f.Limit)
	rows, err := j.db.R.QueryContext(ctx, q.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var ts int64
		var data sql.NullString
		if err := rows.Scan(&e.ID, &ts, &e.Kind, &e.Severity, &e.Source, &e.Actor, &e.Message, &data); err != nil {
			return nil, err
		}
		e.Time = db.FromMillis(ts)
		if data.Valid {
			_ = json.Unmarshal([]byte(data.String), &e.Data)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Prune deletes events older than the cutoff.
func (j *Journal) Prune(ctx context.Context, before time.Time) (int64, error) {
	res, err := j.db.W.ExecContext(ctx, `DELETE FROM events WHERE ts < ?`, db.Millis(before))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
