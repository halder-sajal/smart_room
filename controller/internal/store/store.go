// Package store keeps everything the controller persists in one SQLite
// database (pure Go driver, no cgo): configuration, learned cycle summaries,
// learned IR frames, and append-only history for inspection and for training
// models later.
//
// Configuration writes are synchronous and transactional. History is queued
// and written in batches by one goroutine, so the control loop and the MQTT
// handler never wait on the disk.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

// SchemaVersion is the number of migrations applied by this build.
var SchemaVersion = len(migrations)

// Each entry upgrades the schema by one version. Never edit a released
// entry; append a new one.
var migrations = []string{
	`
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);

-- configuration ------------------------------------------------------------
CREATE TABLE settings (key TEXT PRIMARY KEY, value INTEGER NOT NULL) STRICT;
CREATE TABLE boards (
	id   TEXT PRIMARY KEY,
	name TEXT NOT NULL
) STRICT;
CREATE TABLE rooms (
	id            INTEGER PRIMARY KEY,
	pos           INTEGER NOT NULL,
	name          TEXT NOT NULL,
	enabled       INTEGER NOT NULL,
	target_c      REAL NOT NULL,
	manual_locked INTEGER NOT NULL,
	sensor_board  TEXT
) STRICT;
CREATE TABLE devices (
	id             INTEGER PRIMARY KEY,
	pos            INTEGER NOT NULL,
	name           TEXT NOT NULL,
	enabled        INTEGER NOT NULL,
	room_id        INTEGER NOT NULL,
	type           TEXT NOT NULL,
	thermal_effect TEXT NOT NULL,
	ir_board       TEXT,
	generation     INTEGER NOT NULL
) STRICT;
CREATE TABLE commands (
	device_id INTEGER NOT NULL,
	pos       INTEGER NOT NULL,
	label     TEXT NOT NULL,
	frame     INTEGER NOT NULL,
	role      TEXT NOT NULL,
	level     INTEGER NOT NULL,
	symbols   INTEGER NOT NULL,
	PRIMARY KEY (device_id, pos)
) STRICT;
CREATE TABLE learning (
	identity   TEXT PRIMARY KEY,   -- device_id/thermal_effect/generation
	cycles     REAL NOT NULL,
	rate       REAL NOT NULL,
	coast      REAL NOT NULL,
	run_s      REAL NOT NULL,
	rest_s     REAL NOT NULL,
	rebound    REAL NOT NULL,
	updated_ms INTEGER NOT NULL
) STRICT;
CREATE TABLE ir_frames (
	number     INTEGER PRIMARY KEY,
	sha256     BLOB NOT NULL,
	raw        BLOB NOT NULL,       -- little-endian uint32 RMT words, 1 us ticks
	created_ms INTEGER NOT NULL
) STRICT;

-- history (append-only; ts_ms is Unix milliseconds) ---------------------------
-- Every telemetry message a board publishes (~every 15 s).
CREATE TABLE telemetry (
	ts_ms        INTEGER NOT NULL,
	board_id     TEXT NOT NULL,
	ok           INTEGER NOT NULL,
	temp_c       REAL,
	humidity_pct REAL,
	raw          TEXT NOT NULL      -- the full JSON payload
) STRICT;
CREATE INDEX telemetry_board_ts ON telemetry (board_id, ts_ms);

-- Board online/offline transitions.
CREATE TABLE board_status (
	ts_ms    INTEGER NOT NULL,
	board_id TEXT NOT NULL,
	online   INTEGER NOT NULL
) STRICT;
CREATE INDEX board_status_board_ts ON board_status (board_id, ts_ms);

-- What each room's controller saw on each 30 s pass.
CREATE TABLE room_samples (
	ts_ms              INTEGER NOT NULL,
	room_id            INTEGER NOT NULL,
	sensor_board       TEXT,
	valid              INTEGER NOT NULL,
	temp_c             REAL,
	humidity_pct       REAL,
	age_s              INTEGER,
	target_c           REAL NOT NULL,
	effective_target_c REAL,
	room_enabled       INTEGER NOT NULL,
	control_enabled    INTEGER NOT NULL,
	checking_jump      INTEGER NOT NULL
) STRICT;
CREATE INDEX room_samples_room_ts ON room_samples (room_id, ts_ms);

-- Each device's estimated state after each pass.
CREATE TABLE device_samples (
	ts_ms          INTEGER NOT NULL,
	device_id      INTEGER NOT NULL,
	room_id        INTEGER NOT NULL,
	thermal_effect TEXT NOT NULL,
	enabled        INTEGER NOT NULL,
	tracked        INTEGER NOT NULL,
	assumed_on     INTEGER NOT NULL,
	speed          INTEGER NOT NULL,
	verification   TEXT NOT NULL,
	reason         TEXT NOT NULL,
	ir_error       INTEGER NOT NULL,
	duration_s     INTEGER NOT NULL,
	last_command   TEXT NOT NULL,
	retries        INTEGER NOT NULL,
	off_retries    INTEGER NOT NULL,
	cycles         INTEGER NOT NULL,
	rate_c_h       REAL NOT NULL,
	typical_c_h    REAL NOT NULL,
	coast_c        REAL NOT NULL,
	restart_c      REAL NOT NULL,
	eta_min        REAL NOT NULL,
	delta_c        REAL,
	start_c        REAL,
	forecast_min   REAL,
	runtime_s      INTEGER NOT NULL,
	starts         INTEGER NOT NULL
) STRICT;
CREATE INDEX device_samples_device_ts ON device_samples (device_id, ts_ms);

-- Every IR send attempt.
CREATE TABLE transmissions (
	ts_ms     INTEGER NOT NULL,
	device_id INTEGER NOT NULL,
	room_id   INTEGER NOT NULL,
	board_id  TEXT,
	label     TEXT NOT NULL,
	role      TEXT NOT NULL,
	level     INTEGER NOT NULL,
	source    TEXT NOT NULL,       -- auto | manual
	ok        INTEGER NOT NULL,
	error     TEXT NOT NULL,
	latency_ms INTEGER NOT NULL,
	temp_c    REAL
) STRICT;
CREATE INDEX transmissions_device_ts ON transmissions (device_id, ts_ms);

-- The activity list.
CREATE TABLE events (
	ts_ms   INTEGER NOT NULL,
	message TEXT NOT NULL
) STRICT;
CREATE INDEX events_ts ON events (ts_ms);
`,
}

var historyTables = []string{"telemetry", "board_status", "room_samples", "device_samples", "transmissions", "events"}

type Store struct {
	db   *sql.DB
	path string
	now  func() time.Time
	log  func(string)

	queue   chan row
	done    chan struct{}
	closeMu sync.Once
	dropped atomic.Int64
}

// Open opens (creating if needed) the database and applies migrations.
func Open(path string, log func(string)) (*Store, error) {
	q := url.Values{}
	for _, p := range []string{"busy_timeout(10000)", "journal_mode(WAL)", "synchronous(FULL)", "foreign_keys(ON)"} {
		q.Add("_pragma", p)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, path: path, now: time.Now, log: log, queue: make(chan row, 20000), done: make(chan struct{})}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	go s.writer()
	return s, nil
}

func (s *Store) migrate() error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var version int
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database schema v%d is newer than this controller (v%d)", version, len(migrations))
	}
	for v := version; v < len(migrations); v++ {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close flushes queued history and closes the database.
func (s *Store) Close() error {
	s.closeMu.Do(func() {
		close(s.queue)
		<-s.done
	})
	return s.db.Close()
}

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) nowMS() int64 { return s.now().UnixMilli() }

func (s *Store) meta(key string) (string, bool) {
	var v string
	err := s.db.QueryRow("SELECT value FROM meta WHERE key = ?", key).Scan(&v)
	return v, err == nil
}

func (s *Store) setMeta(tx *sql.Tx, key, value string) error {
	_, err := tx.Exec("INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// ---- IR frames ---------------------------------------------------------------

var ErrDamaged = errors.New("Damaged IR recording")

func (s *Store) Save(n int, raw []byte) error {
	sum := sha256.Sum256(raw)
	_, err := s.db.Exec(`INSERT INTO ir_frames (number, sha256, raw, created_ms) VALUES (?, ?, ?, ?)
		ON CONFLICT (number) DO UPDATE SET sha256 = excluded.sha256, raw = excluded.raw, created_ms = excluded.created_ms`,
		n, sum[:], raw, s.nowMS())
	return err
}

func (s *Store) Load(n int) ([]byte, error) {
	var sum, raw []byte
	err := s.db.QueryRow("SELECT sha256, raw FROM ir_frames WHERE number = ?", n).Scan(&sum, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("IR frame %d: %w", n, os.ErrNotExist)
	}
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(raw); string(got[:]) != string(sum) {
		return nil, ErrDamaged
	}
	return raw, nil
}

func (s *Store) Discard(n int) {
	if _, err := s.db.Exec("DELETE FROM ir_frames WHERE number = ?", n); err != nil {
		s.log("Could not delete IR frame: " + err.Error())
	}
}

// ---- learning ------------------------------------------------------------------

func (s *Store) LoadLearning() (map[string][]float64, error) {
	rows, err := s.db.Query("SELECT identity, cycles, rate, coast, run_s, rest_s, rebound FROM learning")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]float64{}
	for rows.Next() {
		var id string
		v := make([]float64, 6)
		if err := rows.Scan(&id, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5]); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

func (s *Store) SaveLearning(rows map[string][]float64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM learning"); err != nil {
		return err
	}
	now := s.nowMS()
	for id, v := range rows {
		if len(v) != 6 {
			continue
		}
		if _, err := tx.Exec("INSERT INTO learning VALUES (?, ?, ?, ?, ?, ?, ?, ?)", id, v[0], v[1], v[2], v[3], v[4], v[5], now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- maintenance ---------------------------------------------------------------

// Prune deletes history older than the given age. Configuration is never pruned.
func (s *Store) Prune(older time.Duration) (int64, error) {
	cutoff := s.now().Add(-older).UnixMilli()
	var total int64
	for _, t := range historyTables {
		res, err := s.db.Exec("DELETE FROM "+t+" WHERE ts_ms < ?", cutoff)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

// Snapshot writes a consistent copy of the whole database to path (which must
// not exist), safe to take while the controller is running.
func (s *Store) Snapshot(path string) error {
	_, err := s.db.Exec("VACUUM INTO ?", path)
	return err
}
