// Package historian stores point values in SQLite and answers trend
// queries.
//
// Two tiers exist. The raw tier keeps every good or simulated sample at the
// poll rate (seven days by default). Every minute the finished minutes are
// rolled up into the one-minute tier (min, max, mean and count; one year by
// default). Queries pick the tier from the requested resolution and fill the
// gap after the last roll-up from the raw tier, so trends are complete up to
// the latest sample.
package historian

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/metrics"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

const watermarkKey = "rollup_1m_until"

// Options configures the historian.
type Options struct {
	RawRetention    time.Duration
	MinuteRetention time.Duration
	FlushEvery      time.Duration
	// Historize decides whether a point is stored. Nil stores every
	// numeric and boolean point.
	Historize func(model.PointKey) bool
}

// Historian writes samples in the background and answers queries.
type Historian struct {
	db   *db.DB
	log  *slog.Logger
	opts Options

	queue chan []model.Sample

	idMu sync.RWMutex
	ids  map[model.PointKey]int64

	written, dropped *metrics.Value
	flushSeconds     *metrics.Value
	wg               sync.WaitGroup
}

// New returns a historian. Call Run to start writing.
func New(d *db.DB, log *slog.Logger, reg *metrics.Registry, o Options) *Historian {
	if o.FlushEvery == 0 {
		o.FlushEvery = time.Second
	}
	if o.RawRetention == 0 {
		o.RawRetention = 7 * 24 * time.Hour
	}
	if o.MinuteRetention == 0 {
		o.MinuteRetention = 365 * 24 * time.Hour
	}
	return &Historian{
		db: d, log: log, opts: o,
		queue:        make(chan []model.Sample, 512),
		ids:          map[model.PointKey]int64{},
		written:      reg.Counter("dcems_historian_samples_written_total", "Samples written to the raw tier."),
		dropped:      reg.Counter("dcems_historian_samples_dropped_total", "Samples dropped because the write queue was full."),
		flushSeconds: reg.Gauge("dcems_historian_last_flush_seconds", "Duration of the last write transaction."),
	}
}

// Write queues a batch for storage. It never blocks: if the queue is full
// the batch is dropped and counted.
func (h *Historian) Write(batch []model.Sample) {
	keep := make([]model.Sample, 0, len(batch))
	for _, s := range batch {
		if s.Value.Kind() == model.KindString || !s.Quality.Usable() {
			continue
		}
		if f, _ := s.Value.Float(); math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		if h.opts.Historize != nil && !h.opts.Historize(s.Key) {
			continue
		}
		keep = append(keep, s)
	}
	if len(keep) == 0 {
		return
	}
	select {
	case h.queue <- keep:
	default:
		h.dropped.Add(float64(len(keep)))
	}
}

// Run writes queued samples, rolls up minutes and applies retention until
// ctx ends. Pending samples are written before it returns.
func (h *Historian) Run(ctx context.Context) {
	h.wg.Add(1)
	defer h.wg.Done()
	flush := time.NewTicker(h.opts.FlushEvery)
	defer flush.Stop()
	rollup := time.NewTicker(time.Minute)
	defer rollup.Stop()
	retention := time.NewTicker(time.Hour)
	defer retention.Stop()

	if err := h.Rollup(ctx, time.Now()); err != nil && ctx.Err() == nil {
		h.log.Error("historian roll-up failed", "err", err)
	}
	var pending []model.Sample
	for {
		select {
		case b := <-h.queue:
			pending = append(pending, b...)
			if len(pending) >= 20000 {
				pending = h.flush(pending)
			}
		case <-flush.C:
			pending = h.flush(pending)
		case now := <-rollup.C:
			pending = h.flush(pending)
			if err := h.Rollup(ctx, now); err != nil && ctx.Err() == nil {
				h.log.Error("historian roll-up failed", "err", err)
			}
		case now := <-retention.C:
			if err := h.Prune(ctx, now); err != nil && ctx.Err() == nil {
				h.log.Error("historian retention failed", "err", err)
			}
		case <-ctx.Done():
			for {
				select {
				case b := <-h.queue:
					pending = append(pending, b...)
				default:
					h.flush(pending)
					return
				}
			}
		}
	}
}

// Wait blocks until Run has returned.
func (h *Historian) Wait() { h.wg.Wait() }

// Dropped returns the number of samples lost since the start: the write
// queue was full, or a write failed.
func (h *Historian) Dropped() float64 { return h.dropped.Get() }

func (h *Historian) flush(pending []model.Sample) []model.Sample {
	if len(pending) == 0 {
		return pending
	}
	start := time.Now()
	err := h.db.Tx(context.Background(), func(tx *sql.Tx) error {
		st, err := tx.Prepare(`INSERT OR REPLACE INTO samples_raw (point_id, ts, value, quality) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, s := range pending {
			id, err := h.pointID(tx, s.Key)
			if err != nil {
				return err
			}
			f, _ := s.Value.Float()
			if _, err := st.Exec(id, db.Millis(s.Time), f, int(s.Quality)); err != nil {
				return err
			}
		}
		return nil
	})
	h.flushSeconds.Set(time.Since(start).Seconds())
	if err != nil {
		h.log.Error("historian write failed", "err", err, "samples", len(pending))
		h.dropped.Add(float64(len(pending)))
	} else {
		h.written.Add(float64(len(pending)))
	}
	return pending[:0]
}

// pointID returns the id of a point, creating it inside tx.
func (h *Historian) pointID(tx *sql.Tx, k model.PointKey) (int64, error) {
	h.idMu.RLock()
	id, ok := h.ids[k]
	h.idMu.RUnlock()
	if ok {
		return id, nil
	}
	if err := tx.QueryRow(`SELECT id FROM points WHERE key = ?`, string(k)).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		res, err := tx.Exec(`INSERT INTO points (key) VALUES (?)`, string(k))
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	}
	h.idMu.Lock()
	h.ids[k] = id
	h.idMu.Unlock()
	return id, nil
}

// lookupIDs returns the ids of existing points.
func (h *Historian) lookupIDs(ctx context.Context, keys []model.PointKey) (map[model.PointKey]int64, error) {
	out := map[model.PointKey]int64{}
	for _, k := range keys {
		h.idMu.RLock()
		id, ok := h.ids[k]
		h.idMu.RUnlock()
		if !ok {
			err := h.db.R.QueryRowContext(ctx, `SELECT id FROM points WHERE key = ?`, string(k)).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		out[k] = id
	}
	return out, nil
}

// Watermark returns the end of the rolled-up range.
func (h *Historian) Watermark(ctx context.Context) (time.Time, error) {
	var v string
	err := h.db.R.QueryRowContext(ctx, `SELECT v FROM kv WHERE k = ?`, watermarkKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return db.FromMillis(ms), nil
}

// Rollup aggregates every finished minute after the watermark into the
// one-minute tier. A minute counts as finished ten seconds after it ends,
// so late samples of the last poll still make it in.
func (h *Historian) Rollup(ctx context.Context, now time.Time) error {
	until := now.Add(-10 * time.Second).Truncate(time.Minute)
	return h.db.Tx(ctx, func(tx *sql.Tx) error {
		setMark := func(ms int64) error {
			_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO kv (k, v) VALUES (?, ?)`, watermarkKey, strconv.FormatInt(ms, 10))
			return err
		}
		var from int64
		var v string
		err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k = ?`, watermarkKey).Scan(&v)
		firstRun := errors.Is(err, sql.ErrNoRows)
		switch {
		case firstRun:
			// Start at the minute of the oldest raw sample, or now.
			var first sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT MIN(ts) FROM samples_raw`).Scan(&first); err != nil {
				return err
			}
			from = db.Millis(until)
			if first.Valid {
				from = first.Int64 - first.Int64%60000
			}
		case err != nil:
			return err
		default:
			if from, err = strconv.ParseInt(v, 10, 64); err != nil {
				return err
			}
		}
		to := db.Millis(until)
		if to <= from {
			if firstRun {
				return setMark(from)
			}
			return nil
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO samples_1m (point_id, ts, vmin, vmax, vavg, n)
			SELECT point_id, ts - ts % 60000, MIN(value), MAX(value), AVG(value), COUNT(*)
			FROM samples_raw WHERE ts >= ? AND ts < ?
			GROUP BY point_id, ts - ts % 60000`, from, to); err != nil {
			return err
		}
		return setMark(to)
	})
}

// Prune deletes samples past their retention, one point at a time so that
// no single transaction holds the writer for long.
func (h *Historian) Prune(ctx context.Context, now time.Time) error {
	rows, err := h.db.R.QueryContext(ctx, `SELECT id FROM points`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	rawCut := db.Millis(now.Add(-h.opts.RawRetention))
	minCut := db.Millis(now.Add(-h.opts.MinuteRetention))
	for _, id := range ids {
		if _, err := h.db.W.ExecContext(ctx, `DELETE FROM samples_raw WHERE point_id = ? AND ts < ?`, id, rawCut); err != nil {
			return err
		}
		if _, err := h.db.W.ExecContext(ctx, `DELETE FROM samples_1m WHERE point_id = ? AND ts < ?`, id, minCut); err != nil {
			return err
		}
	}
	return nil
}
