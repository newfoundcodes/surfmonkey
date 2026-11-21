// Package scripts holds the JavaScript an operator pre-registers on the
// server (security.scripts.dir), so clients can run vetted code by id while
// security.disableEvaluate keeps arbitrary client JavaScript out.
package scripts

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned for an unknown script id.
var ErrNotFound = errors.New("script not found")

// idRe is the shape of a script id: the file name without the .js suffix.
var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidID reports whether id can name a script.
func ValidID(id string) bool { return idRe.MatchString(id) }

// Script is one registered script.
type Script struct {
	ID          string    `json:"id" doc:"Script id: the file name without .js."`
	Description string    `json:"description,omitempty" doc:"First comment line of the file."`
	Size        int       `json:"size" doc:"Source size in bytes."`
	SHA256      string    `json:"sha256" doc:"Hex SHA-256 of the source."`
	Modified    time.Time `json:"modified" doc:"Modification time of the file."`
	Function    bool      `json:"function" doc:"The source is a function expression and accepts arguments."`
	source      string
}

// Source returns the script's JavaScript.
func (s Script) Source() string { return s.source }

// Store loads scripts from a directory. It is safe for concurrent use;
// Reload swaps the set atomically.
type Store struct {
	dir     string
	maxSize int
	mu      sync.RWMutex
	scripts map[string]Script
	loaded  time.Time
}

// New creates a store for dir and loads it. An empty dir yields an empty
// store that never errors.
func New(dir string, maxSize int) (*Store, error) {
	s := &Store{dir: dir, maxSize: maxSize, scripts: map[string]Script{}}
	if dir == "" {
		return s, nil
	}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir returns the configured directory.
func (s *Store) Dir() string { return s.dir }

// MaxSize returns the current size limit.
func (s *Store) MaxSize() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.maxSize
}

// SetMaxSize changes the size limit applied by the next Reload
// (limits.maxScriptLength after a configuration reload).
func (s *Store) SetMaxSize(n int) {
	s.mu.Lock()
	s.maxSize = n
	s.mu.Unlock()
}

// Reload reads every *.js file of the directory. Files that do not parse as
// a script id, exceed maxSize or cannot be read fail the whole reload, so a
// typo never silently drops a script clients rely on.
func (s *Store) Reload() error {
	if s.dir == "" {
		return nil
	}
	next, err := s.read(s.MaxSize())
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.scripts = next
	s.loaded = time.Now()
	s.mu.Unlock()
	return nil
}

// Check reads the directory the way Reload would with a size limit of
// maxSize, without changing the store. It returns how many scripts a reload
// would register, or what would fail it.
func (s *Store) Check(maxSize int) (int, error) {
	if s.dir == "" {
		return s.Count(), nil
	}
	next, err := s.read(maxSize)
	return len(next), err
}

// read loads every script of the directory.
func (s *Store) read(maxSize int) (map[string]Script, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("security.scripts.dir: %w", err)
	}
	next := make(map[string]Script, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".js") || strings.HasPrefix(name, ".") {
			continue
		}
		id := strings.TrimSuffix(name, ".js")
		if !ValidID(id) {
			return nil, fmt.Errorf("security.scripts.dir: %q is not a valid script id (letters, digits, dot, underscore, hyphen)", name)
		}
		path := filepath.Join(s.dir, name)
		info, err := e.Info()
		if err != nil {
			return nil, fmt.Errorf("security.scripts.dir: %s: %w", name, err)
		}
		if maxSize > 0 && info.Size() > int64(maxSize) {
			return nil, fmt.Errorf("security.scripts.dir: %s is %d bytes, more than limits.maxScriptLength (%d)", name, info.Size(), maxSize)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("security.scripts.dir: %s: %w", name, err)
		}
		raw := strings.TrimSpace(string(data))
		// The leading comment block documents the script; the code that
		// runs starts after it, so a comment can never turn a function into
		// an expression for the evaluator.
		src := stripLeadingComments(raw)
		if src == "" {
			return nil, fmt.Errorf("security.scripts.dir: %s holds no code", name)
		}
		sum := sha256.Sum256([]byte(src))
		next[id] = Script{
			ID:          id,
			Description: description(raw),
			Size:        len(src),
			SHA256:      hex.EncodeToString(sum[:]),
			Modified:    info.ModTime().UTC(),
			Function:    LooksLikeFunction(src),
			source:      src,
		}
	}
	return next, nil
}

// description extracts the first comment line of a script.
func description(src string) string {
	sc := bufio.NewScanner(strings.NewReader(src))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "//"):
			return strings.TrimSpace(strings.TrimPrefix(line, "//"))
		case strings.HasPrefix(line, "/*"):
			line = strings.TrimPrefix(line, "/*")
			line = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), "*/"))
			return strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(line, "*")), " ")
		}
		return ""
	}
	return ""
}

// stripLeadingComments removes comments and blank lines before the code.
func stripLeadingComments(src string) string {
	s := strings.TrimSpace(src)
	for {
		switch {
		case strings.HasPrefix(s, "//"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = strings.TrimSpace(s[i+1:])
			} else {
				return ""
			}
		case strings.HasPrefix(s, "/*"):
			if i := strings.Index(s, "*/"); i >= 0 {
				s = strings.TrimSpace(s[i+2:])
			} else {
				return ""
			}
		default:
			return s
		}
	}
}

// LooksLikeFunction reports whether src is a function expression (so it can
// take arguments) rather than an expression or statements.
func LooksLikeFunction(src string) bool {
	s := stripLeadingComments(src)
	if strings.HasPrefix(s, "function") || strings.HasPrefix(s, "async function") || strings.HasPrefix(s, "async (") || strings.HasPrefix(s, "async ") && strings.Contains(s, "=>") {
		return true
	}
	if strings.HasPrefix(s, "(") {
		if i := strings.Index(s, ")"); i > 0 {
			rest := strings.TrimSpace(s[i+1:])
			return strings.HasPrefix(rest, "=>")
		}
	}
	// `x => ...`
	if i := strings.Index(s, "=>"); i > 0 && i < 80 {
		head := strings.TrimSpace(s[:i])
		return regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`).MatchString(head)
	}
	return false
}

// Get returns a script by id.
func (s *Store) Get(id string) (Script, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sc, ok := s.scripts[id]
	if !ok {
		return Script{}, ErrNotFound
	}
	return sc, nil
}

// List returns every script sorted by id, without sources.
func (s *Store) List() []Script {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Script, 0, len(s.scripts))
	for _, sc := range s.scripts {
		sc.source = ""
		out = append(out, sc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Count returns how many scripts are registered.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.scripts)
}

// Loaded returns when the directory was last read.
func (s *Store) Loaded() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loaded
}
