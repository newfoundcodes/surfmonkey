package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// Session snapshots (sessions.persistence): the engine serialises sessions,
// this file owns the snapshot file, the restore at start, the periodic
// writer and the admin endpoints.

const snapshotVersion = 1

type snapshotFile struct {
	Version  int                       `json:"version"`
	Node     string                    `json:"node,omitempty"`
	SavedAt  time.Time                 `json:"savedAt"`
	Sessions []browser.SessionSnapshot `json:"sessions"`
}

type snapshotState struct {
	mu          sync.Mutex
	lastSavedAt time.Time
	lastCount   int
	lastError   string
	lastTook    time.Duration
	restoredAt  time.Time
	restore     *browser.RestoreReport
	stop        chan struct{}
	done        chan struct{}
}

// SnapshotStatus is the admin view of session persistence.
type SnapshotStatus struct {
	Enabled      bool                   `json:"enabled" doc:"sessions.persistence.enabled."`
	Path         string                 `json:"path,omitempty" doc:"Snapshot file."`
	Interval     string                 `json:"interval,omitempty" doc:"Periodic snapshot interval, when set."`
	RestorePages bool                   `json:"restorePages" doc:"Pages are reopened at their last URL."`
	LastSavedAt  *time.Time             `json:"lastSavedAt,omitempty" doc:"When the file was last written by this process."`
	LastSessions int                    `json:"lastSessions" doc:"Sessions in the last snapshot."`
	LastTookMs   int64                  `json:"lastTookMs,omitempty" doc:"How long the last snapshot took."`
	LastError    string                 `json:"lastError,omitempty" doc:"Error of the last snapshot attempt."`
	RestoredAt   *time.Time             `json:"restoredAt,omitempty" doc:"When sessions were restored at start."`
	Restore      *browser.RestoreReport `json:"restore,omitempty" doc:"Outcome of the restore at start."`
}

func (s *Server) snapshotsEnabled() bool { return s.cfg.Sessions.Persistence.Enabled }

// writeSnapshot captures every session and writes the file atomically.
func (s *Server) writeSnapshot(ctx context.Context) (int, error) {
	cfg := s.cfg.Sessions.Persistence
	start := time.Now()
	snaps := s.engine.Sessions.Snapshot(ctx, browser.SnapshotOptions{PerSession: cfg.NavigateTimeout.Std(), IncludeSessionStorage: cfg.IncludeSessionStorage})
	file := snapshotFile{Version: snapshotVersion, Node: s.node, SavedAt: time.Now().UTC(), Sessions: snaps}
	if file.Sessions == nil {
		file.Sessions = []browser.SessionSnapshot{}
	}
	path := s.cfg.SessionSnapshotPath()
	err := writeFileAtomic(path, file)
	s.snapshots.mu.Lock()
	s.snapshots.lastTook = time.Since(start)
	if err != nil {
		s.snapshots.lastError = err.Error()
	} else {
		s.snapshots.lastError = ""
		s.snapshots.lastSavedAt = file.SavedAt
		s.snapshots.lastCount = len(snaps)
	}
	s.snapshots.mu.Unlock()
	if err != nil {
		return 0, err
	}
	s.log.Info("session snapshot written", "path", path, "sessions", len(snaps), "took", time.Since(start).Round(time.Millisecond))
	return len(snaps), nil
}

func writeFileAtomic(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sessions-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// restoreSnapshot recreates the sessions of the snapshot file, if any.
func (s *Server) restoreSnapshot(ctx context.Context) {
	cfg := s.cfg.Sessions.Persistence
	path := s.cfg.SessionSnapshotPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.log.Warn("session snapshot not readable", "path", path, "error", err)
		}
		return
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		s.log.Warn("session snapshot ignored: not valid JSON", "path", path, "error", err)
		return
	}
	if file.Version != snapshotVersion {
		s.log.Warn("session snapshot ignored: unknown version", "path", path, "version", file.Version)
		return
	}
	if len(file.Sessions) == 0 {
		return
	}
	start := time.Now()
	rep := s.engine.Sessions.Restore(ctx, file.Sessions, browser.RestoreOptions{Pages: cfg.RestorePages, NavigateTimeout: cfg.NavigateTimeout.Std()})
	s.snapshots.mu.Lock()
	s.snapshots.restore = &rep
	s.snapshots.restoredAt = time.Now().UTC()
	s.snapshots.mu.Unlock()
	s.log.Info("sessions restored from snapshot", "path", path, "savedAt", file.SavedAt, "restored", rep.Restored, "expired", rep.Expired, "failed", rep.Failed, "pages", rep.Pages, "pagesFailed", rep.PagesFailed, "took", time.Since(start).Round(time.Millisecond))
	for _, e := range rep.Errors {
		s.log.Warn("session restore", "detail", e)
	}
}

// startSnapshots restores and starts the periodic writer; it is called from
// Start before the listener opens.
func (s *Server) startSnapshots() {
	if !s.snapshotsEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	s.restoreSnapshot(ctx)
	cancel()
	interval := s.cfg.Sessions.Persistence.Interval.Std()
	if interval <= 0 {
		return
	}
	s.snapshots.stop = make(chan struct{})
	s.snapshots.done = make(chan struct{})
	go func() {
		defer close(s.snapshots.done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-s.snapshots.stop:
				return
			case <-t.C:
				ctx, cancel := context.WithTimeout(context.Background(), interval)
				if _, err := s.writeSnapshot(ctx); err != nil {
					s.log.Warn("periodic session snapshot failed", "error", err)
				}
				cancel()
			}
		}
	}()
}

// stopSnapshots ends the periodic writer and writes the final snapshot.
func (s *Server) stopSnapshots(ctx context.Context) error {
	if !s.snapshotsEnabled() {
		return nil
	}
	if s.snapshots.stop != nil {
		close(s.snapshots.stop)
		<-s.snapshots.done
		s.snapshots.stop = nil
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := s.writeSnapshot(sctx)
	if err != nil {
		return fmt.Errorf("session snapshot: %w", err)
	}
	return nil
}

func (s *Server) snapshotStatus() SnapshotStatus {
	cfg := s.cfg.Sessions.Persistence
	st := SnapshotStatus{Enabled: cfg.Enabled, RestorePages: cfg.RestorePages}
	if !cfg.Enabled {
		return st
	}
	st.Path = s.cfg.SessionSnapshotPath()
	if cfg.Interval > 0 {
		st.Interval = cfg.Interval.Std().String()
	}
	s.snapshots.mu.Lock()
	defer s.snapshots.mu.Unlock()
	if !s.snapshots.lastSavedAt.IsZero() {
		t := s.snapshots.lastSavedAt
		st.LastSavedAt = &t
	}
	st.LastSessions = s.snapshots.lastCount
	st.LastTookMs = s.snapshots.lastTook.Milliseconds()
	st.LastError = s.snapshots.lastError
	if !s.snapshots.restoredAt.IsZero() {
		t := s.snapshots.restoredAt
		st.RestoredAt = &t
	}
	st.Restore = s.snapshots.restore
	return st
}

func (s *Server) registerSnapshotRoutes(r *Router) {
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/sessions/snapshot", func(c *Ctx) error {
		return c.OK(s.snapshotStatus())
	}, openapi.Op{ID: "adminSnapshotStatus", Summary: "Session snapshot status", Description: "Whether sessions are persisted across restarts (sessions.persistence), when the snapshot was last written and how the restore at start went.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Status.", Body: SnapshotStatus{}}}})
	r.Handle("POST", "/api/v1/admin/sessions/snapshot", func(c *Ctx) error {
		if !s.snapshotsEnabled() {
			return Errorf(http.StatusConflict, "conflict", "session persistence is disabled (sessions.persistence.enabled)")
		}
		ctx, cancel := context.WithTimeout(c.R.Context(), 60*time.Second)
		defer cancel()
		if _, err := s.writeSnapshot(ctx); err != nil {
			return Errorf(http.StatusInternalServerError, "internal_error", "snapshot failed: %v", err)
		}
		return c.OK(s.snapshotStatus())
	}, openapi.Op{ID: "adminSnapshotNow", Summary: "Snapshot sessions now", Description: "Writes the snapshot file at once, for example before a planned restart.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Status after the write.", Body: SnapshotStatus{}}, {Status: 409, Description: "Persistence is disabled.", Body: Problem{}}}})
}
