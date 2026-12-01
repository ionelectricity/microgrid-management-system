// Package journal records events: device communication, alarms, commands,
// logins, notifications and configuration changes. Entries are written in
// the background so that callers on the polling path never wait for the
// disk.
//
// The journal is also the audit trail. Every entry carries a hash of the
// previous entry's hash and its own content (SHA-256, or HMAC-SHA-256 when
// an audit key is configured), so the entries form a chain: changing,
// removing or reordering a stored entry breaks the chain at that point,
// and Verify finds it.
package journal

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

// Kinds of events.
const (
	KindSystem       = "system"
	KindDevice       = "device"
	KindAlarm        = "alarm"
	KindCommand      = "command"
	KindAuth         = "auth"
	KindConfig       = "config"
	KindNotification = "notification"
	KindTrap         = "trap"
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
	// Hash is the entry's link in the audit chain, in hex.
	Hash string `json:"hash,omitempty"`
}

// kv keys of the audit chain.
const (
	kvKey   = "audit.key"   // fingerprint of the key in use, or "none"
	kvStart = "audit.start" // {"id","hash"}: the chain resumes after this entry
)

// Journal writes and reads events.
type Journal struct {
	db     *db.DB
	log    *slog.Logger
	queue  chan Event
	wg     sync.WaitGroup
	notify func(Event)

	key []byte

	mu     sync.Mutex
	inited bool
	last   []byte // hash of the newest stored entry
	lastID int64

	dropped, failed atomic.Int64
}

// New returns a journal. Call Run to start the writer.
func New(d *db.DB, log *slog.Logger) *Journal {
	return &Journal{db: d, log: log, queue: make(chan Event, 4096)}
}

// SetKey sets the audit key: entries are then chained with HMAC-SHA-256
// instead of SHA-256, so that only a holder of the key can forge a chain.
// Call it before Init.
func (j *Journal) SetKey(key []byte) { j.key = key }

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
		j.dropped.Add(1)
		j.log.Warn("journal queue full, event not stored", "kind", e.Kind, "message", e.Message)
	}
}

// Stats are counters for self-monitoring.
type Stats struct {
	Dropped int64 `json:"dropped"`
	Failed  int64 `json:"failed"`
}

// Stats returns the number of events dropped (queue full) and lost to
// write errors since the start.
func (j *Journal) Stats() Stats { return Stats{Dropped: j.dropped.Load(), Failed: j.failed.Load()} }

func (j *Journal) fingerprint() string {
	if len(j.key) == 0 {
		return "none"
	}
	s := sha256.Sum256(j.key)
	return hex.EncodeToString(s[:8])
}

// Init loads the head of the audit chain. If the audit key changed since
// the last run, the chain restarts after the newest entry and an event says
// so: older entries then only verify with the old key.
func (j *Journal) Init(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.initLocked(ctx)
}

func (j *Journal) initLocked(ctx context.Context) error {
	if j.inited {
		return nil
	}
	var id int64
	var h []byte
	err := j.db.W.QueryRowContext(ctx, `SELECT id, hash FROM events WHERE hash IS NOT NULL ORDER BY id DESC LIMIT 1`).Scan(&id, &h)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if st, ok, err := j.start(ctx); err != nil {
			return err
		} else if ok {
			id, h = st.ID, st.hash
		}
	case err != nil:
		return err
	}
	fp := j.fingerprint()
	prevFP, ok, err := j.db.GetKV(ctx, kvKey)
	if err != nil {
		return err
	}
	if ok && prevFP != fp && h != nil {
		b, _ := json.Marshal(startPoint{ID: id, Hash: hex.EncodeToString(h)})
		if err := j.db.SetKV(ctx, kvStart, string(b)); err != nil {
			return err
		}
		j.log.Warn("the audit key changed; the audit chain restarts", "after_event", id)
		j.Post(Event{Kind: KindConfig, Severity: Warning, Source: "audit",
			Message: fmt.Sprintf("the audit key changed: events up to %d verify only with the previous key", id)})
	}
	if !ok || prevFP != fp {
		if err := j.db.SetKV(ctx, kvKey, fp); err != nil {
			return err
		}
	}
	j.last, j.lastID, j.inited = h, id, true
	return nil
}

type startPoint struct {
	ID   int64  `json:"id"`
	Hash string `json:"hash"`
	hash []byte
}

func (j *Journal) start(ctx context.Context) (startPoint, bool, error) {
	v, ok, err := j.db.GetKV(ctx, kvStart)
	if err != nil || !ok {
		return startPoint{}, false, err
	}
	var s startPoint
	if err := json.Unmarshal([]byte(v), &s); err != nil {
		return s, false, fmt.Errorf("audit start point: %w", err)
	}
	if s.hash, err = hex.DecodeString(s.Hash); err != nil {
		return s, false, fmt.Errorf("audit start point: %w", err)
	}
	return s, true, nil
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
			j.failed.Add(int64(len(batch)))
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

func (j *Journal) newHash() hash.Hash {
	if len(j.key) > 0 {
		return hmac.New(sha256.New, j.key)
	}
	return sha256.New()
}

// link computes an entry's hash from the previous hash and its stored
// fields. Every field is length-prefixed, so no two different entries
// encode the same way.
func (j *Journal) link(prev []byte, ts int64, kind, severity, source, actor, message, data string) []byte {
	h := j.newHash()
	if prev == nil {
		prev = make([]byte, sha256.Size)
	}
	h.Write([]byte("dc-ems audit v1"))
	h.Write(prev)
	var n [4]byte
	for _, f := range []string{strconv.FormatInt(ts, 10), kind, severity, source, actor, message, data} {
		binary.BigEndian.PutUint32(n[:], uint32(len(f)))
		h.Write(n[:])
		h.Write([]byte(f))
	}
	return h.Sum(nil)
}

func (j *Journal) write(ctx context.Context, batch []Event) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.initLocked(ctx); err != nil {
		return err
	}
	prev, prevID := j.last, j.lastID
	err := j.db.Tx(ctx, func(tx *sql.Tx) error {
		st, err := tx.PrepareContext(ctx, `INSERT INTO events (ts, kind, severity, source, actor, message, data, hash) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, e := range batch {
			var data any
			dataStr := ""
			if len(e.Data) > 0 {
				b, err := json.Marshal(e.Data)
				if err != nil {
					return err
				}
				dataStr = string(b)
				data = dataStr
			}
			ts := db.Millis(e.Time)
			h := j.link(prev, ts, e.Kind, e.Severity, e.Source, e.Actor, e.Message, dataStr)
			res, err := st.ExecContext(ctx, ts, e.Kind, e.Severity, e.Source, e.Actor, e.Message, data, h)
			if err != nil {
				return err
			}
			prev = h
			prevID, _ = res.LastInsertId()
		}
		return nil
	})
	if err == nil {
		j.last, j.lastID = prev, prevID
	}
	return err
}

// Head is the newest link of the audit chain.
type Head struct {
	ID   int64  `json:"id"`
	Hash string `json:"hash"`
	// Keyed is true when the chain uses HMAC with the audit key.
	Keyed bool `json:"keyed"`
}

// Head returns the newest link the journal wrote. Record it outside the
// system now and then: a later verification that ends at the same hash
// proves nothing before it was changed.
func (j *Journal) Head() Head {
	j.mu.Lock()
	defer j.mu.Unlock()
	return Head{ID: j.lastID, Hash: hex.EncodeToString(j.last), Keyed: len(j.key) > 0}
}

// VerifyResult is the outcome of an audit chain check.
type VerifyResult struct {
	OK bool `json:"ok"`
	// Checked is the number of entries whose link was recomputed.
	Checked int `json:"checked"`
	// Legacy entries predate the audit chain and carry no hash.
	Legacy int `json:"legacy"`
	// StartAfter is the entry the chain resumes after (retention or a key
	// change), 0 for the beginning.
	StartAfter int64  `json:"startAfter"`
	FirstID    int64  `json:"firstId,omitempty"`
	LastID     int64  `json:"lastId,omitempty"`
	Head       string `json:"head,omitempty"`
	// BrokenAt is the first entry whose link does not match.
	BrokenAt int64  `json:"brokenAt,omitempty"`
	Problem  string `json:"problem,omitempty"`
	Keyed    bool   `json:"keyed"`
	Duration string `json:"duration"`
}

// Verify recomputes the audit chain from its start and reports the first
// entry that does not match: a changed, removed or inserted entry.
func (j *Journal) Verify(ctx context.Context) (VerifyResult, error) {
	t0 := time.Now()
	res := VerifyResult{Keyed: len(j.key) > 0}
	// Everything the journal wrote up to now is committed, so the query
	// below must see it.
	j.mu.Lock()
	headID, headHash := j.lastID, j.last
	j.mu.Unlock()
	st, haveStart, err := j.start(ctx)
	if err != nil {
		return res, err
	}
	var prev []byte
	if haveStart {
		res.StartAfter, prev = st.ID, st.hash
	}
	rows, err := j.db.R.QueryContext(ctx, `SELECT id, ts, kind, severity, source, actor, message, data, hash FROM events WHERE id > ? ORDER BY id`, res.StartAfter)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	chained := haveStart
	for rows.Next() {
		var id, ts int64
		var kind, sev, source, actor, msg string
		var data sql.NullString
		var h []byte
		if err := rows.Scan(&id, &ts, &kind, &sev, &source, &actor, &msg, &data, &h); err != nil {
			return res, err
		}
		if h == nil {
			if !chained {
				res.Legacy++
				continue
			}
			res.BrokenAt, res.Problem = id, fmt.Sprintf("event %d has no hash inside the chain", id)
			break
		}
		chained = true
		if res.FirstID == 0 {
			res.FirstID = id
		}
		want := j.link(prev, ts, kind, sev, source, actor, msg, data.String)
		if !hmac.Equal(want, h) {
			res.BrokenAt = id
			res.Problem = fmt.Sprintf("event %d does not match the chain: it, or an event before it, was changed, removed or inserted", id)
			break
		}
		prev = h
		res.LastID = id
		res.Checked++
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	res.Head = hex.EncodeToString(prev)
	if res.BrokenAt == 0 && headID > res.StartAfter {
		switch {
		case headID > res.LastID:
			res.BrokenAt = res.LastID + 1
			res.Problem = fmt.Sprintf("the newest events were removed: the journal wrote up to %d, the database ends at %d", headID, res.LastID)
		case headID == res.LastID && !bytes.Equal(prev, headHash):
			res.BrokenAt = res.LastID
			res.Problem = "the newest event differs from the one the journal wrote"
		}
	}
	res.OK = res.BrokenAt == 0
	res.Duration = time.Since(t0).Round(time.Millisecond).String()
	return res, nil
}

// Filter selects events.
type Filter struct {
	From, To time.Time
	Kinds    []string
	Source   string
	// Actor selects the events of one user: logins, commands,
	// acknowledgements, changes.
	Actor string
	Limit int
	// Before returns events with an id below it, for paging back.
	Before int64
}

// List returns events, newest first.
func (j *Journal) List(ctx context.Context, f Filter) ([]Event, error) {
	q := strings.Builder{}
	q.WriteString(`SELECT id, ts, kind, severity, source, actor, message, data, hash FROM events WHERE 1=1`)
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
	if f.Actor != "" {
		q.WriteString(` AND actor = ?`)
		args = append(args, f.Actor)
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
		var h []byte
		if err := rows.Scan(&e.ID, &ts, &e.Kind, &e.Severity, &e.Source, &e.Actor, &e.Message, &data, &h); err != nil {
			return nil, err
		}
		e.Time = db.FromMillis(ts)
		if data.Valid {
			_ = json.Unmarshal([]byte(data.String), &e.Data)
		}
		if h != nil {
			e.Hash = hex.EncodeToString(h)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Prune deletes events older than the cutoff. The chain then resumes after
// the newest deleted event, whose hash is kept, so the remaining entries
// still verify.
func (j *Journal) Prune(ctx context.Context, before time.Time) (int64, error) {
	var n int64
	err := j.db.Tx(ctx, func(tx *sql.Tx) error {
		var id int64
		var h []byte
		err := tx.QueryRowContext(ctx, `SELECT id, hash FROM events WHERE ts < ? ORDER BY id DESC LIMIT 1`, db.Millis(before)).Scan(&id, &h)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM events WHERE id <= ?`, id)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		if h == nil {
			return nil
		}
		b, _ := json.Marshal(startPoint{ID: id, Hash: hex.EncodeToString(h)})
		var cur string
		switch err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k = ?`, kvStart).Scan(&cur); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			var s startPoint
			if json.Unmarshal([]byte(cur), &s) == nil && s.ID > id {
				return nil
			}
		}
		return db.SetKVTx(ctx, tx, kvStart, string(b))
	})
	return n, err
}
