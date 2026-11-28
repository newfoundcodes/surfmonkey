package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // the driver, which needs no C compiler
)

// Store keeps what readers send in a SQLite file. It keeps a day and not a time, the page or the words and nothing of who sent
// them: no address, no user agent, no identifier of any kind, so that there is nothing in it to link a vote to a person, or one vote
// to another. The retention is what keeps it from growing.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS feedback (
	day     TEXT    NOT NULL,
	page    TEXT    NOT NULL,
	lang    TEXT    NOT NULL,
	helpful INTEGER NOT NULL CHECK (helpful IN (0, 1)),
	comment TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS feedback_day ON feedback(day);
CREATE INDEX IF NOT EXISTS feedback_page ON feedback(page);
CREATE TABLE IF NOT EXISTS searches (
	day     TEXT    NOT NULL,
	query   TEXT    NOT NULL,
	lang    TEXT    NOT NULL,
	results INTEGER NOT NULL CHECK (results >= 0)
);
CREATE INDEX IF NOT EXISTS searches_day ON searches(day);
CREATE INDEX IF NOT EXISTS searches_query ON searches(query);
`

// OpenStore opens the database at path and makes what it needs in it. The file is made with the permissions of its owner alone,
// whatever the umask is, since what is in it is what people typed.
func OpenStore(path string) (*Store, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if dir := filepath.Dir(path); dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create %s: %w", dir, err)
			}
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, fmt.Errorf("create %s: %w", path, err)
		}
		_ = f.Close()
	}
	dsn := "file:" + filepath.ToSlash(path) + "?" + url.Values{
		"_pragma": []string{"journal_mode(WAL)", "synchronous(NORMAL)", "busy_timeout(5000)"},
	}.Encode()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	// SQLite has one writer; one connection means no SQLITE_BUSY between the requests.
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("prepare %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// day is how a day is written: in UTC, as 2026-11-27, which sorts as it reads.
func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// AddFeedback keeps the answer of a reader to "was this page helpful".
func (s *Store) AddFeedback(ctx context.Context, d, page, lang string, helpful bool, comment string) error {
	v := 0
	if helpful {
		v = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO feedback (day, page, lang, helpful, comment) VALUES (?, ?, ?, ?, ?)`, d, page, lang, v, comment)
	return err
}

// AddSearch keeps what a reader searched for and how many results the search showed (0 when it showed none).
func (s *Store) AddSearch(ctx context.Context, d, query, lang string, results int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO searches (day, query, lang, results) VALUES (?, ?, ?, ?)`, d, query, lang, results)
	return err
}

// Purge deletes what is older than the day that it is given and says how many rows went.
func (s *Store) Purge(ctx context.Context, before string) (int64, error) {
	var total int64
	for _, table := range []string{"feedback", "searches"} {
		res, err := s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE day < ?`, before) //nolint:gosec // the table is one of two names of this file
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// Count is how many rows there are in each table.
func (s *Store) Count(ctx context.Context) (feedback, searches int, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM feedback`).Scan(&feedback); err != nil {
		return 0, 0, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM searches`).Scan(&searches)
	return feedback, searches, err
}

// Ping says whether the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
