package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ResultStore keeps binary job results outside the job record.
type ResultStore interface {
	// Put stores data for job id and returns a reference the other methods
	// accept (a key, path or id depending on the backend).
	Put(ctx context.Context, id string, data []byte, contentType, extension string) (string, error)
	// Get returns the stored bytes and content type for a reference.
	Get(ctx context.Context, ref string) ([]byte, string, error)
	// Delete removes a stored result (missing results are not an error).
	Delete(ctx context.Context, ref string) error
	// URL returns a link clients can fetch the result from directly, when
	// the backend can produce one (pre-signed object URLs).
	URL(ctx context.Context, ref string, ttl time.Duration) (string, bool)
	// Name identifies the backend.
	Name() string
}

// ErrResultMissing is returned when a stored result cannot be found.
var ErrResultMissing = errors.New("result not found in storage")

// memoryStore keeps results in process memory.
type memoryStore struct {
	mu      sync.RWMutex
	results map[string]memResult
}

type memResult struct {
	data        []byte
	contentType string
}

// NewMemoryStore returns the default in-memory store.
func NewMemoryStore() ResultStore { return &memoryStore{results: map[string]memResult{}} }

func (m *memoryStore) Put(_ context.Context, id string, data []byte, contentType, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results[id] = memResult{data: data, contentType: contentType}
	return id, nil
}

func (m *memoryStore) Get(_ context.Context, id string) ([]byte, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.results[id]
	if !ok {
		return nil, "", ErrResultMissing
	}
	return r.data, r.contentType, nil
}

func (m *memoryStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.results, id)
	return nil
}

func (m *memoryStore) URL(context.Context, string, time.Duration) (string, bool) { return "", false }
func (m *memoryStore) Name() string                                              { return "memory" }

// dirStore writes results to a directory, one file per job plus a small
// JSON sidecar with the content type.
type dirStore struct {
	dir string
}

// NewDirStore stores results as files under dir.
func NewDirStore(dir string) (ResultStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("results directory is required")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create results directory: %w", err)
	}
	return &dirStore{dir: dir}, nil
}

type sidecar struct {
	ContentType string `json:"contentType"`
	File        string `json:"file"`
	Size        int    `json:"size"`
	StoredAt    string `json:"storedAt"`
}

func (d *dirStore) paths(id string) (string, string) {
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, id)
	return filepath.Join(d.dir, safe+".json"), safe
}

func (d *dirStore) Put(_ context.Context, id string, data []byte, contentType, extension string) (string, error) {
	meta, base := d.paths(id)
	if extension == "" {
		extension = "bin"
	}
	file := filepath.Join(d.dir, base+"."+extension)
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return "", fmt.Errorf("write result: %w", err)
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("store result: %w", err)
	}
	sc, _ := json.Marshal(sidecar{ContentType: contentType, File: filepath.Base(file), Size: len(data), StoredAt: time.Now().UTC().Format(time.RFC3339)})
	if err := os.WriteFile(meta, sc, 0o640); err != nil {
		_ = os.Remove(file)
		return "", fmt.Errorf("write result metadata: %w", err)
	}
	return id, nil
}

func (d *dirStore) Get(_ context.Context, id string) ([]byte, string, error) {
	meta, _ := d.paths(id)
	raw, err := os.ReadFile(meta)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", ErrResultMissing
		}
		return nil, "", err
	}
	var sc sidecar
	if err := json.Unmarshal(raw, &sc); err != nil {
		return nil, "", fmt.Errorf("result metadata: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(d.dir, filepath.Base(sc.File)))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", ErrResultMissing
		}
		return nil, "", err
	}
	return data, sc.ContentType, nil
}

func (d *dirStore) Delete(_ context.Context, id string) error {
	meta, _ := d.paths(id)
	raw, err := os.ReadFile(meta)
	if err == nil {
		var sc sidecar
		if json.Unmarshal(raw, &sc) == nil && sc.File != "" {
			_ = os.Remove(filepath.Join(d.dir, filepath.Base(sc.File)))
		}
	}
	if err := os.Remove(meta); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (d *dirStore) URL(context.Context, string, time.Duration) (string, bool) { return "", false }
func (d *dirStore) Name() string                                              { return "dir" }
