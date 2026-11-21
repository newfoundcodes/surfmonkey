package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Store persists job records and webhook delivery attempts so that the
// queue survives a restart. The queue keeps every retained job in memory and
// writes through to the store on each state change; Load is read once at
// start to rebuild the in-memory state.
//
// Implementations must be safe for concurrent use. Save must be an
// insert-or-replace keyed by the job id that ignores records older than the
// stored one (version), because state changes of one job can be written from
// several goroutines.
type Store interface {
	// Name reports the backend (memory, sqlite).
	Name() string
	// Save writes the full record.
	Save(ctx context.Context, rec *Record) error
	// Delete removes a job and its attempts; unknown ids are not an error.
	Delete(ctx context.Context, id string) error
	// Load returns every stored record.
	Load(ctx context.Context) ([]*Record, error)
	// RecordAttempt appends a webhook delivery attempt.
	RecordAttempt(ctx context.Context, a *Attempt) error
	// Attempts lists the delivery attempts of a job, oldest first.
	Attempts(ctx context.Context, id string) ([]*Attempt, error)
	// Close releases the backend.
	Close() error
}

// Record is the persisted form of a job: the public document plus the
// fields the queue needs to resume it.
type Record struct {
	Job            *Job   `json:"job"`
	Version        int64  `json:"version"`
	ResultRef      string `json:"resultRef,omitempty"`
	Extension      string `json:"extension,omitempty"`
	CallbackSecret string `json:"callbackSecret,omitempty"`
}

// Attempt is one webhook delivery attempt.
type Attempt struct {
	JobID      string    `json:"jobId" doc:"Job the webhook belongs to."`
	Attempt    int       `json:"attempt" doc:"Attempt number, starting at 1; matches the Surfmonkey-Webhook-Id suffix."`
	At         time.Time `json:"at" doc:"When the attempt was made."`
	Status     int       `json:"status,omitempty" doc:"HTTP status returned by the receiver, 0 when the request failed before a response."`
	Error      string    `json:"error,omitempty" doc:"Transport or status error."`
	DurationMs int64     `json:"durationMs" doc:"Round-trip time."`
	Delivered  bool      `json:"delivered" doc:"The receiver accepted the notification (2xx)."`
	Replayed   bool      `json:"replayed,omitempty" doc:"The attempt was made after a restart replayed the pending delivery."`
}

// ErrStoreClosed is returned by stores after Close.
var ErrStoreClosed = errors.New("job store is closed")

// record builds the persisted form of a job; the caller holds q.mu.
func (q *Queue) record(j *Job) *Record {
	j.version++
	return &Record{Job: j.snapshot(), Version: j.version, ResultRef: j.resultRef, Extension: j.extension, CallbackSecret: j.callbackSecret}
}

// save writes a record and logs failures; it is called without q.mu held.
func (q *Queue) save(rec *Record) {
	if rec == nil {
		return
	}
	q.mu.RLock()
	store := q.persist
	q.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := store.Save(ctx, rec); err != nil {
		q.persistErrors.Add(1)
		q.log.Warn("could not persist job", "job", rec.Job.ID, "status", rec.Job.Status, "error", err)
	}
}

// forget removes a job from the store.
func (q *Queue) forget(id string) {
	q.mu.RLock()
	store := q.persist
	q.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := store.Delete(ctx, id); err != nil {
		q.persistErrors.Add(1)
		q.log.Warn("could not delete persisted job", "job", id, "error", err)
	}
}

// SetStore installs the persistence backend. It must be called before Start;
// Start loads the stored jobs from it.
func (q *Queue) SetStore(store Store) {
	if store == nil {
		return
	}
	q.mu.Lock()
	q.persist = store
	q.mu.Unlock()
}

// StoreName reports the persistence backend.
func (q *Queue) StoreName() string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	return q.persist.Name()
}

// PersistErrors counts failed writes to the store since start.
func (q *Queue) PersistErrors() int64 { return q.persistErrors.Load() }

// Attempts returns the webhook delivery log of a job.
func (q *Queue) Attempts(ctx context.Context, id string) ([]*Attempt, error) {
	q.mu.RLock()
	_, ok := q.jobs[id]
	store := q.persist
	q.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return store.Attempts(ctx, id)
}

// Recovered describes what Start rebuilt from the store.
type Recovered struct {
	Loaded      int `json:"loaded" doc:"Records read from the store."`
	Requeued    int `json:"requeued" doc:"Queued and scheduled jobs put back on the queue."`
	Interrupted int `json:"interrupted" doc:"Jobs that were running when the previous process stopped."`
	Replayed    int `json:"replayed" doc:"Pending webhook deliveries that were replayed."`
	Expired     int `json:"expired" doc:"Records dropped because their retention had passed."`
	ResultsLost int `json:"resultsLost" doc:"Succeeded jobs whose binary result lived in a memory result store of the previous process."`
}

// recover rebuilds the queue from the store. It runs once, from Start,
// before the workers are launched.
func (q *Queue) recover(ctx context.Context) (Recovered, error) {
	var rec Recovered
	q.mu.RLock()
	store := q.persist
	q.mu.RUnlock()
	records, err := store.Load(ctx)
	if err != nil {
		return rec, err
	}
	rec.Loaded = len(records)
	now := time.Now()
	retention := q.cfg.Retention.Std()
	maxAttempts := q.cfg.CallbackRetries + 1
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	var (
		saves    []*Record
		forgets  []string
		replays  []*Job
		dropRefs []string
	)
	q.mu.Lock()
	for _, r := range records {
		j := r.Job
		if j == nil || j.ID == "" {
			continue
		}
		j.version = r.Version
		j.resultRef = r.ResultRef
		j.extension = r.Extension
		j.callbackSecret = r.CallbackSecret
		if j.ExpiresAt != nil && now.After(*j.ExpiresAt) {
			rec.Expired++
			forgets = append(forgets, j.ID)
			if j.resultRef != "" {
				dropRefs = append(dropRefs, j.resultRef)
			}
			continue
		}
		if _, dup := q.jobs[j.ID]; dup {
			continue
		}
		switch j.Status {
		case StatusQueued:
			rec.Requeued++
			q.jobs[j.ID] = j
			q.pending = append(q.pending, j)
		case StatusRunning:
			rec.Interrupted++
			j.StartedAt = nil
			j.Interruptions++
			if q.cfg.Persistence.RequeueInterrupted && j.Interruptions <= maxInterruptions {
				j.Status = StatusQueued
				q.jobs[j.ID] = j
				q.pending = append(q.pending, j)
				rec.Requeued++
			} else {
				j.finish(StatusFailed, nil, &ErrorInfo{Code: "interrupted", Message: "the server stopped while the job was running"}, retention)
				q.jobs[j.ID] = j
				if j.CallbackURL != "" {
					replays = append(replays, j)
				}
			}
			saves = append(saves, q.record(j))
		default:
			// Finished: keep for retention, and note results that did not
			// survive because they lived in the previous process's memory.
			if j.Status == StatusSucceeded && j.resultRef != "" && j.ResultStore == "memory" {
				j.resultRef = ""
				j.ResultExpired = true
				j.ResultURL = ""
				rec.ResultsLost++
				saves = append(saves, q.record(j))
			}
			q.jobs[j.ID] = j
			if j.CallbackURL != "" && (j.Callback == nil || (!j.Callback.Delivered && j.Callback.Attempts < maxAttempts)) {
				replays = append(replays, j)
			}
		}
	}
	sort.SliceStable(q.pending, func(i, k int) bool {
		if q.pending[i].Priority != q.pending[k].Priority {
			return q.pending[i].Priority > q.pending[k].Priority
		}
		return q.pending[i].CreatedAt.Before(q.pending[k].CreatedAt)
	})
	rec.Replayed = len(replays)
	snapshots := make([]*Job, len(replays))
	for i, j := range replays {
		snapshots[i] = j.snapshot()
	}
	q.mu.Unlock()
	for _, r := range saves {
		q.save(r)
	}
	for _, id := range forgets {
		q.forget(id)
	}
	for _, ref := range dropRefs {
		go q.dropResult(ref) //nolint:gosec // deletes outlive the recovery context on purpose
	}
	for i, j := range replays {
		q.wg.Add(1)
		go func(job, snap *Job) {
			defer q.wg.Done()
			q.deliverFrom(job, snap, true)
		}(j, snapshots[i])
	}
	if rec.Loaded > 0 {
		q.log.Info("job queue restored", "loaded", rec.Loaded, "requeued", rec.Requeued, "interrupted", rec.Interrupted, "replayedCallbacks", rec.Replayed, "expired", rec.Expired, "resultsLost", rec.ResultsLost, "store", store.Name())
	}
	return rec, nil
}

// maxInterruptions bounds how often an interrupted job is put back on the
// queue before it fails for good.
const maxInterruptions = 2

// memoryJobStore keeps nothing between restarts; it exists so the queue has a
// store to log attempts into when persistence is disabled.
type memoryJobStore struct {
	mu       sync.Mutex
	attempts map[string][]*Attempt
	closed   bool
}

// NewMemoryJobStore returns a store that forgets everything on restart but
// keeps the webhook delivery log for the lifetime of the process.
func NewMemoryJobStore() Store { return &memoryJobStore{attempts: map[string][]*Attempt{}} }

func (m *memoryJobStore) Name() string { return "memory" }

func (m *memoryJobStore) Save(context.Context, *Record) error { return nil }

func (m *memoryJobStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	delete(m.attempts, id)
	m.mu.Unlock()
	return nil
}

func (m *memoryJobStore) Load(context.Context) ([]*Record, error) { return nil, nil }

func (m *memoryJobStore) RecordAttempt(_ context.Context, a *Attempt) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrStoreClosed
	}
	cp := *a
	m.attempts[a.JobID] = append(m.attempts[a.JobID], &cp)
	return nil
}

func (m *memoryJobStore) Attempts(_ context.Context, id string) ([]*Attempt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Attempt, len(m.attempts[id]))
	for i, a := range m.attempts[id] {
		cp := *a
		out[i] = &cp
	}
	return out, nil
}

func (m *memoryJobStore) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}

// encodeRecord serialises a record for document stores.
func encodeRecord(rec *Record) ([]byte, error) {
	b, err := json.Marshal(rec)
	if err != nil {
		return nil, fmt.Errorf("encode job %s: %w", rec.Job.ID, err)
	}
	return b, nil
}

// decodeRecord parses a serialised record.
func decodeRecord(b []byte) (*Record, error) {
	var rec Record
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, err
	}
	if rec.Job == nil {
		return nil, errors.New("record without job")
	}
	return &rec, nil
}
