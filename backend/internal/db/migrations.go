package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// migrations are applied in order, each once, each in its own transaction.
// Never edit a migration that has shipped; add a new one.
var migrations = []string{
	// 1: the initial schema.
	`
CREATE TABLE points (
	id   INTEGER PRIMARY KEY,
	key  TEXT NOT NULL UNIQUE,
	unit TEXT NOT NULL DEFAULT ''
);

-- Raw samples at the poll rate. Times are Unix milliseconds.
CREATE TABLE samples_raw (
	point_id INTEGER NOT NULL,
	ts       INTEGER NOT NULL,
	value    REAL    NOT NULL,
	quality  INTEGER NOT NULL,
	PRIMARY KEY (point_id, ts)
) WITHOUT ROWID;

-- One-minute aggregates; ts is the start of the minute.
CREATE TABLE samples_1m (
	point_id INTEGER NOT NULL,
	ts       INTEGER NOT NULL,
	vmin     REAL    NOT NULL,
	vmax     REAL    NOT NULL,
	vavg     REAL    NOT NULL,
	n        INTEGER NOT NULL,
	PRIMARY KEY (point_id, ts)
) WITHOUT ROWID;

CREATE TABLE kv (
	k TEXT PRIMARY KEY,
	v TEXT NOT NULL
);

-- The event journal: system, device, alarm, command, auth and config events.
CREATE TABLE events (
	id       INTEGER PRIMARY KEY,
	ts       INTEGER NOT NULL,
	kind     TEXT NOT NULL,
	severity TEXT NOT NULL,
	source   TEXT NOT NULL DEFAULT '',
	actor    TEXT NOT NULL DEFAULT '',
	message  TEXT NOT NULL,
	data     TEXT
);
CREATE INDEX events_ts ON events (ts);

-- One row per alarm occurrence, from raise to clear and acknowledgement.
CREATE TABLE alarms (
	id            INTEGER PRIMARY KEY,
	alarm_key     TEXT NOT NULL,
	rule_id       TEXT NOT NULL,
	name          TEXT NOT NULL,
	source        TEXT NOT NULL,
	severity      TEXT NOT NULL,
	message       TEXT NOT NULL,
	value         REAL,
	limit_value   REAL,
	raised_at     INTEGER NOT NULL,
	cleared_at    INTEGER,
	acked_at      INTEGER,
	acked_by      TEXT,
	ack_comment   TEXT,
	shelved_until INTEGER,
	shelved_by    TEXT,
	shelve_reason TEXT
);
CREATE INDEX alarms_raised ON alarms (raised_at);
CREATE INDEX alarms_open ON alarms (alarm_key) WHERE cleared_at IS NULL OR acked_at IS NULL;

-- The command log: who asked for what, when, and what happened.
CREATE TABLE commands (
	id          INTEGER PRIMARY KEY,
	ts          INTEGER NOT NULL,
	username    TEXT NOT NULL,
	role        TEXT NOT NULL,
	remote_addr TEXT NOT NULL DEFAULT '',
	action      TEXT NOT NULL,
	target      TEXT NOT NULL,
	params      TEXT NOT NULL DEFAULT '{}',
	reason      TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL,
	message     TEXT NOT NULL DEFAULT '',
	expires_at  INTEGER NOT NULL,
	finished_at INTEGER
);
CREATE INDEX commands_ts ON commands (ts);

CREATE TABLE users (
	id                   INTEGER PRIMARY KEY,
	username             TEXT NOT NULL UNIQUE COLLATE NOCASE,
	display_name         TEXT NOT NULL DEFAULT '',
	email                TEXT NOT NULL DEFAULT '',
	role                 TEXT NOT NULL,
	password_hash        TEXT NOT NULL,
	disabled             INTEGER NOT NULL DEFAULT 0,
	must_change_password INTEGER NOT NULL DEFAULT 0,
	created_at           INTEGER NOT NULL,
	updated_at           INTEGER NOT NULL,
	last_login_at        INTEGER
);

-- Sessions store a SHA-256 of the token, never the token itself.
CREATE TABLE sessions (
	token_hash   BLOB PRIMARY KEY,
	user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	csrf         TEXT NOT NULL,
	created_at   INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL,
	expires_at   INTEGER NOT NULL,
	remote_addr  TEXT NOT NULL DEFAULT '',
	user_agent   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions (user_id);
`,
	// 2: the audit chain over the journal, and the notification log.
	`
-- hash is SHA-256 (or HMAC-SHA-256 with the audit key) of the previous
-- event's hash and this event's content: the journal is a hash chain.
-- Events written before this migration have no hash.
ALTER TABLE events ADD COLUMN hash BLOB;
CREATE INDEX events_actor ON events (actor, ts);

-- Every notification the backend sent, tried to send, or held back.
CREATE TABLE notifications (
	id         INTEGER PRIMARY KEY,
	ts         INTEGER NOT NULL,
	alarm_key  TEXT NOT NULL DEFAULT '',
	alarm_id   INTEGER,
	event      TEXT NOT NULL,
	policy     TEXT NOT NULL DEFAULT '',
	level      INTEGER NOT NULL DEFAULT 0,
	channel    TEXT NOT NULL,
	recipients TEXT NOT NULL DEFAULT '',
	subject    TEXT NOT NULL,
	body       TEXT NOT NULL,
	status     TEXT NOT NULL,
	error      TEXT NOT NULL DEFAULT '',
	attempts   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX notifications_ts ON notifications (ts);
CREATE INDEX notifications_alarm ON notifications (alarm_key, ts);
`,
	// 3: energy accounting in 15-minute slots, and tariff prices per slot.
	`
-- A meter of the energy accounting. state is its checkpoint (JSON): the
-- last counter readings and the slot in progress, written with every
-- stored slot and every minute, so that a restart neither loses the slot
-- nor counts energy twice.
CREATE TABLE energy_meters (
	id    TEXT PRIMARY KEY,
	grp   TEXT NOT NULL,
	title TEXT NOT NULL,
	state TEXT
);

-- kWh per meter and slot. ts is the slot start in Unix seconds. energy is
-- the main direction (import, charge, production, consumption),
-- return_energy the other. partial marks a slot the meter was not
-- followed for all of, recovered one that also holds energy from before
-- its start (a counter's increase over a gap or a restart).
CREATE TABLE energy_slots (
	meter         TEXT NOT NULL,
	ts            INTEGER NOT NULL,
	energy        REAL NOT NULL,
	return_energy REAL NOT NULL,
	partial       INTEGER NOT NULL DEFAULT 0,
	recovered     INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (meter, ts)
) WITHOUT ROWID;
CREATE INDEX energy_slots_ts ON energy_slots (ts);

-- The grid tariff in force at each slot, in currency per kWh, so that
-- costs stay right after the tariff changes.
CREATE TABLE tariff_slots (
	ts     INTEGER PRIMARY KEY,
	grid   REAL,
	feedin REAL
) WITHOUT ROWID;
`,
}

func migrate(ctx context.Context, w *sql.DB) error {
	if _, err := w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	var current int
	if err := w.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return err
	}
	if current > len(migrations) {
		return fmt.Errorf("the database has schema version %d, newer than this program knows (%d); install the newer dc-ems", current, len(migrations))
	}
	for v := current + 1; v <= len(migrations); v++ {
		tx, err := w.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[v-1]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", v, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, v, time.Now().UnixMilli()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// SchemaVersion returns the applied schema version.
func (d *DB) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := d.R.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}
