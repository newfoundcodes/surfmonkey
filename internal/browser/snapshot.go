package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// SessionSnapshot is the serialisable state of a session: what it was
// created with, the cookies and web storage it accumulated, and the pages
// it had open. It is what sessions.persistence writes at shutdown and
// restores at start, so long-lived automation survives a restart with the
// same ids.
type SessionSnapshot struct {
	ID           string         `json:"id"`
	Name         string         `json:"name,omitempty"`
	Owner        string         `json:"owner,omitempty"`
	CreatedAt    time.Time      `json:"createdAt"`
	LastActivity time.Time      `json:"lastActivity"`
	TTLMs        int64          `json:"ttlMs"`
	Options      SessionOptions `json:"options"`
	Storage      *StorageState  `json:"storage,omitempty"`
	Pages        []PageSnapshot `json:"pages,omitempty"`
	Error        string         `json:"error,omitempty"` // what could not be captured
	Instance     int            `json:"-"`
}

// PageSnapshot is one open page of a snapshot.
type PageSnapshot struct {
	ID            string            `json:"id"`
	URL           string            `json:"url,omitempty"`
	Emulation     *EmulationOptions `json:"emulation,omitempty"`
	DialogPolicy  *DialogPolicy     `json:"dialogPolicy,omitempty"`
	RecordNetwork *bool             `json:"recordNetwork,omitempty"`
	RecordConsole *bool             `json:"recordConsole,omitempty"`
}

// SnapshotOptions tune Snapshot.
type SnapshotOptions struct {
	// PerSession bounds the time spent exporting one session's storage.
	PerSession time.Duration
	// IncludeSessionStorage also exports sessionStorage of open pages.
	IncludeSessionStorage bool
}

// Snapshot captures every live, non-ephemeral session. Sessions whose
// storage cannot be exported are still listed, with Error set, so at least
// their identity and pages come back.
func (m *SessionManager) Snapshot(ctx context.Context, opts SnapshotOptions) []SessionSnapshot {
	if opts.PerSession <= 0 {
		opts.PerSession = 10 * time.Second
	}
	var out []SessionSnapshot
	for _, s := range m.List(false) {
		snap, ok := s.snapshot(ctx, opts)
		if ok {
			out = append(out, snap)
		}
	}
	return out
}

func (s *Session) snapshot(ctx context.Context, opts SnapshotOptions) (SessionSnapshot, bool) {
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return SessionSnapshot{}, false
	}
	snap := SessionSnapshot{ID: s.ID, Name: s.Name, Owner: s.Owner, CreatedAt: s.CreatedAt, LastActivity: s.lastActivity, TTLMs: s.ttl.Milliseconds(), Options: s.Options, Instance: s.inst.ID}
	pages := make([]*Page, 0, len(s.order))
	for _, id := range s.order {
		if p, ok := s.pages[id]; ok {
			pages = append(pages, p)
		}
	}
	s.mu.RUnlock()
	// The seed state and first-page shortcuts were consumed at creation.
	snap.Options.StorageState, snap.Options.OpenPage, snap.Options.URL = nil, false, ""
	snap.Options.TTL = Millis(snap.TTLMs)
	for _, p := range pages {
		ps := PageSnapshot{ID: p.ID, URL: p.CurrentURL()}
		if em := p.Emulation(); !emulationIsZero(em) {
			e := em
			ps.Emulation = &e
		}
		p.evMu.Lock()
		dp := p.dialogPolicy
		rn, rc := p.recordNetwork, p.recordConsole
		p.evMu.Unlock()
		if dp.Action != "" && dp.Action != "accept" {
			d := dp
			ps.DialogPolicy = &d
		}
		if !rn {
			ps.RecordNetwork = &rn
		}
		if !rc {
			ps.RecordConsole = &rc
		}
		snap.Pages = append(snap.Pages, ps)
	}
	sctx, cancel := context.WithTimeout(ctx, opts.PerSession)
	defer cancel()
	state, err := s.StorageState(sctx, StorageStateOptions{IncludeSessionStorage: opts.IncludeSessionStorage})
	if err != nil {
		snap.Error = "storage not exported: " + err.Error()
	} else {
		snap.Storage = state
	}
	return snap, true
}

// emulationIsZero reports whether no emulation option is set.
func emulationIsZero(e EmulationOptions) bool {
	js, err := json.Marshal(e)
	return err == nil && (string(js) == "{}" || string(js) == "null")
}

// RestoreOptions tune Restore.
type RestoreOptions struct {
	// Pages reopens the pages at their last URL; otherwise they come back
	// blank with their ids.
	Pages bool
	// NavigateTimeout bounds each page's navigation.
	NavigateTimeout time.Duration
	// Now is the time the TTLs are judged against (time.Now when zero).
	Now time.Time
}

// RestoreReport summarises a restore.
type RestoreReport struct {
	Restored      int      `json:"restored" doc:"Sessions recreated with their ids."`
	Expired       int      `json:"expired" doc:"Sessions whose idle TTL had run out while the server was down."`
	Failed        int      `json:"failed" doc:"Sessions that could not be recreated."`
	Pages         int      `json:"pages" doc:"Pages reopened."`
	PagesFailed   int      `json:"pagesFailed" doc:"Pages that could not be reopened or navigated (they are open and blank)."`
	Errors        []string `json:"errors,omitempty" doc:"What went wrong, at most 20 entries."`
	StorageErrors int      `json:"storageErrors" doc:"Sessions whose cookies or storage did not import completely."`
}

func (r *RestoreReport) addError(err string) {
	if len(r.Errors) < 20 {
		r.Errors = append(r.Errors, err)
	}
}

// Restore recreates snapshotted sessions. Sessions whose TTL ran out are
// skipped; everything else is best effort: a session whose storage or pages
// fail to come back is still restored.
func (m *SessionManager) Restore(ctx context.Context, snaps []SessionSnapshot, opts RestoreOptions) RestoreReport {
	var rep RestoreReport
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if opts.NavigateTimeout <= 0 {
		opts.NavigateTimeout = 10 * time.Second
	}
	for _, snap := range snaps {
		if snap.ID == "" || !strings.HasPrefix(snap.ID, "ses_") {
			rep.Failed++
			rep.addError("snapshot without a session id skipped")
			continue
		}
		ttl := time.Duration(snap.TTLMs) * time.Millisecond
		if ttl > 0 && !snap.LastActivity.IsZero() && now.After(snap.LastActivity.Add(ttl)) {
			rep.Expired++
			continue
		}
		if ctx.Err() != nil {
			rep.Failed++
			rep.addError("restore interrupted: " + ctx.Err().Error())
			continue
		}
		sess, err := m.create(ctx, snap.Options, false, snap.ID)
		if err != nil {
			rep.Failed++
			rep.addError(snap.ID + ": " + err.Error())
			continue
		}
		rep.Restored++
		sess.mu.Lock()
		if !snap.CreatedAt.IsZero() {
			sess.CreatedAt = snap.CreatedAt
		}
		if !snap.LastActivity.IsZero() {
			sess.lastActivity = snap.LastActivity
		}
		sess.mu.Unlock()
		if snap.Storage != nil && (len(snap.Storage.Cookies) > 0 || len(snap.Storage.Origins) > 0) {
			sctx, cancel := context.WithTimeout(ctx, opts.NavigateTimeout)
			if _, _, err := sess.SetStorageState(sctx, *snap.Storage, false); err != nil {
				rep.StorageErrors++
				rep.addError(snap.ID + ": storage: " + err.Error())
			}
			cancel()
		}
		for _, ps := range snap.Pages {
			if !strings.HasPrefix(ps.ID, "pg_") {
				ps.ID = ""
			}
			po := PageOptions{ID: ps.ID, Emulation: ps.Emulation, DialogPolicy: ps.DialogPolicy, RecordNetwork: ps.RecordNetwork, RecordConsole: ps.RecordConsole}
			pctx, cancel := context.WithTimeout(ctx, opts.NavigateTimeout)
			pg, err := sess.NewPage(pctx, po)
			if err != nil {
				cancel()
				rep.PagesFailed++
				rep.addError(snap.ID + "/" + ps.ID + ": " + err.Error())
				continue
			}
			if opts.Pages && restorableURL(ps.URL) {
				if _, err := pg.Navigate(pctx, NavigateOptions{URL: ps.URL, Timeout: Millis(opts.NavigateTimeout.Milliseconds())}); err != nil {
					rep.PagesFailed++
					rep.addError(snap.ID + "/" + pg.ID + ": " + err.Error())
					cancel()
					continue
				}
			}
			cancel()
			rep.Pages++
		}
		// Restoring must not count as activity: the idle clock continues
		// from the snapshot.
		sess.mu.Lock()
		if !snap.LastActivity.IsZero() {
			sess.lastActivity = snap.LastActivity
		}
		sess.mu.Unlock()
	}
	return rep
}

// restorableURL tells whether a page URL is worth navigating to again.
func restorableURL(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
}

// ErrNoSnapshot is returned by stores that have nothing to restore.
var ErrNoSnapshot = errors.New("no session snapshot")
