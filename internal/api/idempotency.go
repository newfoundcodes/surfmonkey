package api

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// idempotencyHeader carries the client chosen key.
const idempotencyHeader = "Idempotency-Key"

// storedResponse is a replayable response.
type storedResponse struct {
	status  int
	header  http.Header
	body    []byte
	expires time.Time
}

type idemEntry struct {
	key         string
	fingerprint string
	inflight    bool
	resp        *storedResponse
	expires     time.Time
	elem        *list.Element
}

// idempotencyStore remembers responses by (client, key) for a while.
type idempotencyStore struct {
	mu         sync.Mutex
	entries    map[string]*idemEntry
	order      *list.List // oldest first
	ttl        time.Duration
	maxEntries int
	maxBody    int
}

func newIdempotencyStore(ttl time.Duration, maxEntries, maxBody int) *idempotencyStore {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	if maxEntries <= 0 {
		maxEntries = 10000
	}
	if maxBody <= 0 {
		maxBody = 1 << 20
	}
	return &idempotencyStore{entries: map[string]*idemEntry{}, order: list.New(), ttl: ttl, maxEntries: maxEntries, maxBody: maxBody}
}

// begin registers a request. It returns the stored response for a replay,
// an error when the key is in use with a different payload or still in
// flight, or nil/nil when the request should run.
func (st *idempotencyStore) begin(scope, key, fingerprint string) (*storedResponse, *APIError) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.evict(time.Now())
	id := scope + "\x00" + key
	if e, ok := st.entries[id]; ok {
		if e.fingerprint != fingerprint {
			return nil, Errorf(http.StatusUnprocessableEntity, "idempotency_key_reused", "Idempotency-Key %q was already used with a different request", key)
		}
		if e.inflight {
			return nil, Errorf(http.StatusConflict, "idempotency_in_progress", "a request with Idempotency-Key %q is still being processed", key)
		}
		if e.resp != nil {
			return e.resp, nil
		}
		// Previous attempt failed to be stored (too large): run again.
	}
	e := &idemEntry{key: key, fingerprint: fingerprint, inflight: true, expires: time.Now().Add(st.ttl)}
	e.elem = st.order.PushBack(id)
	st.entries[id] = e
	for st.order.Len() > st.maxEntries {
		oldest := st.order.Front()
		st.order.Remove(oldest)
		delete(st.entries, oldest.Value.(string))
	}
	return nil, nil
}

// finish records the outcome of an in-flight request. Server errors are not
// stored so a retry can succeed.
func (st *idempotencyStore) finish(scope, key string, status int, header http.Header, body []byte) {
	st.mu.Lock()
	defer st.mu.Unlock()
	id := scope + "\x00" + key
	e, ok := st.entries[id]
	if !ok {
		return
	}
	e.inflight = false
	if status >= 500 || len(body) > st.maxBody {
		st.order.Remove(e.elem)
		delete(st.entries, id)
		return
	}
	h := http.Header{}
	for _, name := range []string{"Content-Type", "Location", "X-Surfmonkey-Duration"} {
		if v := header.Get(name); v != "" {
			h.Set(name, v)
		}
	}
	e.resp = &storedResponse{status: status, header: h, body: body, expires: e.expires}
}

// abandon drops an in-flight entry (the handler panicked or the client went
// away before a response existed).
func (st *idempotencyStore) abandon(scope, key string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	id := scope + "\x00" + key
	if e, ok := st.entries[id]; ok && e.inflight {
		st.order.Remove(e.elem)
		delete(st.entries, id)
	}
}

// evict removes expired entries. Callers hold mu.
func (st *idempotencyStore) evict(now time.Time) {
	for el := st.order.Front(); el != nil; {
		next := el.Next()
		id := el.Value.(string)
		if e, ok := st.entries[id]; ok && !e.inflight && now.After(e.expires) {
			st.order.Remove(el)
			delete(st.entries, id)
		}
		el = next
	}
}

// Len reports stored keys (for stats).
func (st *idempotencyStore) Len() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.entries)
}

// responseRecorder passes a response on and keeps a copy of it, up to a limit, so that it can be stored: the replay
// of an Idempotency-Key and the render cache both do.
type responseRecorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
	limit  int
	over   bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if !r.over {
		if r.body.Len()+len(b) > r.limit {
			r.over = true
			r.body.Reset()
		} else {
			r.body.Write(b)
		}
	}
	return r.ResponseWriter.Write(b)
}

func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// idempotent wraps a handler so repeated POSTs with the same
// Idempotency-Key return the first response.
func (s *Server) idempotent(c *Ctx, next func(*Ctx) error) error {
	if s.idem == nil || c.R.Method != http.MethodPost {
		return next(c)
	}
	key := strings.TrimSpace(c.R.Header.Get(idempotencyHeader))
	if key == "" {
		return next(c)
	}
	if len(key) > 255 {
		return BadRequest("Idempotency-Key must be at most 255 characters")
	}
	body, err := io.ReadAll(c.R.Body)
	if err != nil {
		return BadRequest("read body: %v", err)
	}
	c.R.Body = io.NopCloser(bytes.NewReader(body))
	sum := sha256.Sum256(append([]byte(c.R.Method+" "+c.R.URL.RequestURI()+"\n"), body...))
	fingerprint := hex.EncodeToString(sum[:])
	scope := c.callerID()
	if replay, apiErr := s.idem.begin(scope, key, fingerprint); apiErr != nil {
		return apiErr
	} else if replay != nil {
		h := c.W.Header()
		for name, vals := range replay.header {
			for _, v := range vals {
				h.Set(name, v)
			}
		}
		h.Set("Idempotency-Replayed", "true")
		h.Set(idempotencyHeader, key)
		c.W.WriteHeader(replay.status)
		_, err := c.W.Write(replay.body)
		return err
	}
	rec := &responseRecorder{ResponseWriter: c.W, limit: s.idem.maxBody}
	c.W = rec
	c.W.Header().Set(idempotencyHeader, key)
	stored := false
	defer func() {
		if !stored {
			s.idem.abandon(scope, key)
		}
	}()
	if err := next(c); err != nil {
		// Let the usual error writer render the problem, then store it so
		// the client sees the same failure on replay (4xx only).
		s.writeError(c, err)
		if rec.status >= 400 && rec.status < 500 && !rec.over {
			s.idem.finish(scope, key, rec.status, rec.Header(), rec.body.Bytes())
			stored = true
		}
		return nil
	}
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	if !rec.over {
		s.idem.finish(scope, key, rec.status, rec.Header(), rec.body.Bytes())
		stored = true
	}
	return nil
}
