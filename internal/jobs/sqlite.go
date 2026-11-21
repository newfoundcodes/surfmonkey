package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	// Pure Go SQLite driver; the binary is built without cgo.
	_ "modernc.org/sqlite"
)

// SQLiteStore keeps job records and webhook attempts in an embedded SQLite
// database. Records are stored as JSON documents next to the columns the
// queue needs for recovery and housekeeping, so new fields never require a
// migration. The database uses WAL mode, which lets the queue read while a
// worker writes and survives power loss without a long recovery.
type SQLiteStore struct {
	db     *sql.DB
	path   string
	mu     sync.RWMutex
	closed bool
}

// NewSQLiteStore opens (and creates) the database at path. The parent
// directory is created with mode 0700 and the file with mode 0600, because
// job requests may contain credentials and callback secrets.
func NewSQLiteStore(path string) (*SQLiteStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("sqlite path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	// Create the file ourselves so its permissions are ours, not the umask's.
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, fmt.Errorf("create %s: %w", path, err)
		}
		_ = f.Close()
	}
	dsn := "file:" + filepath.ToSlash(path) + "?" + url.Values{
		"_pragma":      []string{"journal_mode(WAL)", "synchronous(NORMAL)", "busy_timeout(5000)", "foreign_keys(ON)"},
		"_time_format": []string{"sqlite"},
	}.Encode()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	// SQLite serialises writers; a single connection avoids SQLITE_BUSY churn
	// between the workers and still lets the reader side use WAL snapshots.
	db.SetMaxOpenConns(1)
	db.SetConnMaxIdleTime(5 * time.Minute)
	st := &SQLiteStore{db: db, path: path}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := st.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return st, nil
}

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS jobs (
	id         TEXT PRIMARY KEY,
	type       TEXT NOT NULL,
	status     TEXT NOT NULL,
	version    INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	expires_at INTEGER,
	record     BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS jobs_status ON jobs(status);
CREATE INDEX IF NOT EXISTS jobs_expires_at ON jobs(expires_at);
CREATE TABLE IF NOT EXISTS webhook_attempts (
	job_id      TEXT NOT NULL,
	attempt     INTEGER NOT NULL,
	at          INTEGER NOT NULL,
	status      INTEGER NOT NULL DEFAULT 0,
	error       TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	delivered   INTEGER NOT NULL DEFAULT 0,
	replayed    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (job_id, attempt)
);
CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL);
`

func (s *SQLiteStore) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, sqliteSchema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version`).Scan(&n); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if n == 0 {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version(version) VALUES (1)`); err != nil {
			return fmt.Errorf("write schema version: %w", err)
		}
	}
	return nil
}

// Name reports the backend.
func (s *SQLiteStore) Name() string { return "sqlite" }

// Path returns the database file.
func (s *SQLiteStore) Path() string { return s.path }

func (s *SQLiteStore) guard() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrStoreClosed
	}
	return nil
}

// Save inserts or replaces a record unless the stored version is newer.
func (s *SQLiteStore) Save(ctx context.Context, rec *Record) error {
	if err := s.guard(); err != nil {
		return err
	}
	if rec == nil || rec.Job == nil {
		return errors.New("record without job")
	}
	b, err := encodeRecord(rec)
	if err != nil {
		return err
	}
	var expires *int64
	if rec.Job.ExpiresAt != nil {
		v := rec.Job.ExpiresAt.UnixMilli()
		expires = &v
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO jobs (id, type, status, version, created_at, expires_at, record)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	status = excluded.status,
	version = excluded.version,
	expires_at = excluded.expires_at,
	record = excluded.record
WHERE excluded.version >= jobs.version`,
		rec.Job.ID, rec.Job.Type, string(rec.Job.Status), rec.Version, rec.Job.CreatedAt.UnixMilli(), expires, b)
	if err != nil {
		return fmt.Errorf("save job %s: %w", rec.Job.ID, err)
	}
	return nil
}

// Delete removes a job and its attempts.
func (s *SQLiteStore) Delete(ctx context.Context, id string) error {
	if err := s.guard(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM webhook_attempts WHERE job_id = ?`, id); err != nil {
		return fmt.Errorf("delete attempts of %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete job %s: %w", id, err)
	}
	return tx.Commit()
}

// Load returns every record, oldest first.
func (s *SQLiteStore) Load(ctx context.Context) ([]*Record, error) {
	if err := s.guard(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, record FROM jobs ORDER BY created_at ASC`)
	if err != nil {
		return nil, fmt.Errorf("load jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*Record
	var broken []string
	for rows.Next() {
		var id string
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		rec, err := decodeRecord(b)
		if err != nil {
			broken = append(broken, id)
			continue
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Unreadable rows cannot be resumed; drop them so they do not fail every start.
	for _, id := range broken {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id)
	}
	return out, nil
}

// RecordAttempt appends a webhook delivery attempt.
func (s *SQLiteStore) RecordAttempt(ctx context.Context, a *Attempt) error {
	if err := s.guard(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO webhook_attempts (job_id, attempt, at, status, error, duration_ms, delivered, replayed)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(job_id, attempt) DO UPDATE SET
	at = excluded.at, status = excluded.status, error = excluded.error,
	duration_ms = excluded.duration_ms, delivered = excluded.delivered, replayed = excluded.replayed`,
		a.JobID, a.Attempt, a.At.UnixMilli(), a.Status, a.Error, a.DurationMs, boolInt(a.Delivered), boolInt(a.Replayed))
	if err != nil {
		return fmt.Errorf("record attempt %d of %s: %w", a.Attempt, a.JobID, err)
	}
	return nil
}

// Attempts lists the attempts of a job, oldest first.
func (s *SQLiteStore) Attempts(ctx context.Context, id string) ([]*Attempt, error) {
	if err := s.guard(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT attempt, at, status, error, duration_ms, delivered, replayed FROM webhook_attempts WHERE job_id = ? ORDER BY attempt ASC`, id)
	if err != nil {
		return nil, fmt.Errorf("load attempts of %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	out := []*Attempt{}
	for rows.Next() {
		var a Attempt
		var at int64
		var delivered, replayed int
		if err := rows.Scan(&a.Attempt, &at, &a.Status, &a.Error, &a.DurationMs, &delivered, &replayed); err != nil {
			return nil, err
		}
		a.JobID = id
		a.At = time.UnixMilli(at)
		a.Delivered = delivered != 0
		a.Replayed = replayed != 0
		out = append(out, &a)
	}
	return out, rows.Err()
}

// Count returns the number of stored jobs (for diagnostics and tests).
func (s *SQLiteStore) Count(ctx context.Context) (int, error) {
	if err := s.guard(); err != nil {
		return 0, err
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs`).Scan(&n)
	return n, err
}

// Close closes the database.
func (s *SQLiteStore) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	return s.db.Close()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
