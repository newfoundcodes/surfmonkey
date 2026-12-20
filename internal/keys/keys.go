// Package keys manages named API keys: scopes, expiry, hashed storage,
// rotation with a grace period and last-used tracking. Keys come from the
// configuration (read-only, reloaded on SIGHUP) and from a JSON file under
// the data directory that the admin endpoints write.
package keys

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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

// Scopes a key may hold.
const (
	ScopeCapture  = "capture"  // one-shot renders, batches, automation, jobs
	ScopeSessions = "sessions" // sessions and pages
	ScopeAdmin    = "admin"    // /api/v1/admin and other operator endpoints
	ScopeCDP      = "cdp"      // raw DevTools passthrough
)

// AllScopes lists every scope.
var AllScopes = []string{ScopeCapture, ScopeSessions, ScopeAdmin, ScopeCDP}

// DefaultScopes are granted to a named key that lists none.
var DefaultScopes = []string{ScopeCapture, ScopeSessions}

// Prefix opens every secret minted here, so leaked keys are recognisable.
const Prefix = "sm_"

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$`)

// ValidName reports whether a key name is acceptable.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// ValidScope reports whether s is a known scope.
func ValidScope(s string) bool {
	for _, k := range AllScopes {
		if k == s {
			return true
		}
	}
	return false
}

// NormaliseScopes lower-cases, de-duplicates and validates scopes.
func NormaliseScopes(in []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		if !ValidScope(s) {
			return nil, fmt.Errorf("unknown scope %q (valid: %s)", s, strings.Join(AllScopes, ", "))
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out, nil
}

// Generate mints a new secret: the prefix and 32 random bytes.
func Generate() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return Prefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// Hash returns the storable form of a secret: "sha256:<hex>".
func Hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ParseHash accepts "sha256:<hex>" (or a bare 64-hex digest).
func ParseHash(h string) ([32]byte, error) {
	var out [32]byte
	h = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(h), "sha256:"))
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 32 {
		return out, errors.New("hash must be sha256:<64 hex digits>")
	}
	copy(out[:], b)
	return out, nil
}

func digest(secret string) [32]byte { return sha256.Sum256([]byte(secret)) }

// hint is the recognisable, non-secret part of a key shown in listings.
func hint(secret string) string {
	if len(secret) <= 8 {
		return ""
	}
	return secret[:8] + "…"
}

// Spec describes a key as configured or created.
type Spec struct {
	Name         string            `json:"name" doc:"Unique name of the key (letters, digits, dot, dash, underscore, @)."`
	Scopes       []string          `json:"scopes,omitempty" doc:"What the key may do: capture, sessions, cdp, admin. Capture and sessions when empty."`
	ExpiresAt    *time.Time        `json:"expiresAt,omitempty" doc:"When the key stops working (RFC 3339); it does not expire when absent."`
	AllowedHosts []string          `json:"allowedHosts,omitempty" doc:"Host globs that the key may navigate to; any host that the URL policy allows when empty."`
	Tenant       string            `json:"tenant,omitempty" doc:"Tenant that the key belongs to."`
	Disabled     bool              `json:"disabled,omitempty" doc:"The key is refused without having been deleted."`
	Metadata     map[string]string `json:"metadata,omitempty" doc:"Labels kept with the key, such as the team or the purpose."`
}

// Key is one named key with its secret material.
type Key struct {
	Spec
	Source    string     `json:"source"` // config | file
	Hint      string     `json:"hint,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	RotatedAt *time.Time `json:"rotatedAt,omitempty"`
	// Previous holds the secret retired by a rotation until Until.
	Previous *Retired `json:"previous,omitempty"`

	hash     [32]byte
	lastUsed Usage
}

// Retired is a rotated-out secret still accepted for a while.
type Retired struct {
	Hash  string    `json:"hash"`
	Until time.Time `json:"until"`
	hash  [32]byte
}

// Usage is last-used bookkeeping.
type Usage struct {
	At   time.Time `json:"at"`
	From string    `json:"from,omitempty"`
	Op   string    `json:"op,omitempty"`
}

// Info is the admin view of a key: everything but the secret material.
type Info struct {
	Spec
	Source          string     `json:"source" doc:"config (security.keys) or file (created through the API)."`
	Hint            string     `json:"hint,omitempty" doc:"First characters of the secret, to recognise it."`
	CreatedAt       time.Time  `json:"createdAt" doc:"When the key was created."`
	RotatedAt       *time.Time `json:"rotatedAt,omitempty" doc:"When the secret of the key was last rotated; absent when it never was."`
	PreviousUntil   *time.Time `json:"previousUntil,omitempty" doc:"The rotated-out secret is still accepted until this time."`
	LastUsedAt      *time.Time `json:"lastUsedAt,omitempty" doc:"When the key last authenticated a request; absent when it never has."`
	LastUsedFrom    string     `json:"lastUsedFrom,omitempty" doc:"Address of the client that the key was last used from."`
	LastUsedOp      string     `json:"lastUsedOp,omitempty" doc:"The operationId of the last request that the key authenticated."`
	Expired         bool       `json:"expired" doc:"expiresAt lies in the past."`
	EffectiveScopes []string   `json:"effectiveScopes" doc:"Scopes after defaults."`
}

// Store holds every key.
type Store struct {
	mu     sync.RWMutex
	byName map[string]*Key
	byHash map[[32]byte]*Key
	file   string
	dirty  bool
	now    func() time.Time
	usage  map[string]Usage // for config keys, persisted in the file too
}

// Errors reported by Authenticate.
var (
	ErrUnknown  = errors.New("unknown key")
	ErrExpired  = errors.New("key expired")
	ErrDisabled = errors.New("key disabled")
	ErrNotFound = errors.New("no such key")
	ErrExists   = errors.New("a key with that name exists")
	ErrConfig   = errors.New("defined in the configuration; change it there and reload")
)

// Config describes a key as it appears in the configuration file.
type Config struct {
	Spec
	Key  string // secret in the clear
	Hash string // or its sha256
}

// New builds a store from configured keys and the keys file (which may not
// exist yet). An empty file path keeps everything in memory.
func New(file string, configured []Config) (*Store, error) {
	s := &Store{byName: map[string]*Key{}, byHash: map[[32]byte]*Key{}, file: file, now: time.Now, usage: map[string]Usage{}}
	if err := s.Reload(configured); err != nil {
		return nil, err
	}
	return s, nil
}

// File returns the keys file path.
func (s *Store) File() string { return s.file }

// Reload replaces the configured keys and re-reads the file, keeping the
// in-memory last-used data.
func (s *Store) Reload(configured []Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fresh, usage, err := s.build(configured)
	if err != nil {
		return err
	}
	for name, u := range usage {
		if cur, ok := s.usage[name]; !ok || u.At.After(cur.At) {
			s.usage[name] = u
		}
	}
	// Carry last-used over.
	for name, k := range fresh {
		if old, ok := s.byName[name]; ok && old.lastUsed.At.After(k.lastUsed.At) {
			k.lastUsed = old.lastUsed
		}
		if u, ok := s.usage[name]; ok && u.At.After(k.lastUsed.At) {
			k.lastUsed = u
		}
	}
	s.byName = fresh
	s.byHash = map[[32]byte]*Key{}
	for _, k := range fresh {
		s.byHash[k.hash] = k
	}
	return nil
}

// Check builds the keys Reload would for the configured ones, without
// changing anything. It returns how many keys a reload would leave, or what
// would fail it.
func (s *Store) Check(configured []Config) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fresh, _, err := s.build(configured)
	return len(fresh), err
}

// build assembles the keys of a reload: the configured ones and the keys
// file, with the usage the file recorded.
func (s *Store) build(configured []Config) (map[string]*Key, map[string]Usage, error) {
	fresh := map[string]*Key{}
	for _, c := range configured {
		k, err := fromConfig(c)
		if err != nil {
			return nil, nil, err
		}
		if _, dup := fresh[k.Name]; dup {
			return nil, nil, fmt.Errorf("security.keys: duplicate key name %q", k.Name)
		}
		fresh[k.Name] = k
	}
	var usage map[string]Usage
	if s.file != "" {
		fileKeys, u, err := readFile(s.file)
		if err != nil {
			return nil, nil, err
		}
		usage = u
		for _, k := range fileKeys {
			if _, dup := fresh[k.Name]; dup {
				return nil, nil, fmt.Errorf("key %q is defined both in security.keys and in %s", k.Name, s.file)
			}
			fresh[k.Name] = k
		}
	}
	return fresh, usage, nil
}

func fromConfig(c Config) (*Key, error) {
	if !ValidName(c.Name) {
		return nil, fmt.Errorf("security.keys: invalid key name %q", c.Name)
	}
	scopes, err := NormaliseScopes(c.Scopes)
	if err != nil {
		return nil, fmt.Errorf("security.keys[%s]: %w", c.Name, err)
	}
	k := &Key{Spec: c.Spec, Source: "config", CreatedAt: time.Time{}}
	k.Scopes = scopes
	switch {
	case c.Key != "" && c.Hash != "":
		return nil, fmt.Errorf("security.keys[%s]: set key or hash, not both", c.Name)
	case c.Key != "":
		if len(c.Key) < 16 {
			return nil, fmt.Errorf("security.keys[%s]: keys must be at least 16 characters", c.Name)
		}
		k.hash = digest(c.Key)
		k.Hint = hint(c.Key)
	case c.Hash != "":
		h, err := ParseHash(c.Hash)
		if err != nil {
			return nil, fmt.Errorf("security.keys[%s]: %w", c.Name, err)
		}
		k.hash = h
	default:
		return nil, fmt.Errorf("security.keys[%s]: key or hash is required", c.Name)
	}
	return k, nil
}

// --- file ------------------------------------------------------------------

type fileFormat struct {
	Version int              `json:"version"`
	Keys    []fileKey        `json:"keys"`
	Usage   map[string]Usage `json:"usage,omitempty"`
}

type fileKey struct {
	Spec
	Hash      string     `json:"hash"`
	Hint      string     `json:"hint,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	RotatedAt *time.Time `json:"rotatedAt,omitempty"`
	Previous  *Retired   `json:"previous,omitempty"`
	LastUsed  *Usage     `json:"lastUsed,omitempty"`
}

func readFile(path string) ([]*Key, map[string]Usage, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("keys file: %w", err)
	}
	var f fileFormat
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, nil, fmt.Errorf("keys file %s: %w", path, err)
	}
	if f.Version != 1 {
		return nil, nil, fmt.Errorf("keys file %s: unsupported version %d", path, f.Version)
	}
	out := make([]*Key, 0, len(f.Keys))
	for _, fk := range f.Keys {
		h, err := ParseHash(fk.Hash)
		if err != nil {
			return nil, nil, fmt.Errorf("keys file %s: key %q: %w", path, fk.Name, err)
		}
		k := &Key{Spec: fk.Spec, Source: "file", Hint: fk.Hint, CreatedAt: fk.CreatedAt, RotatedAt: fk.RotatedAt, hash: h}
		if fk.Previous != nil {
			ph, err := ParseHash(fk.Previous.Hash)
			if err == nil {
				k.Previous = &Retired{Hash: fk.Previous.Hash, Until: fk.Previous.Until, hash: ph}
			}
		}
		if fk.LastUsed != nil {
			k.lastUsed = *fk.LastUsed
		}
		out = append(out, k)
	}
	return out, f.Usage, nil
}

// save writes the file atomically; callers hold the lock.
func (s *Store) save() error {
	if s.file == "" {
		s.dirty = false
		return nil
	}
	f := fileFormat{Version: 1, Keys: []fileKey{}, Usage: map[string]Usage{}}
	names := make([]string, 0, len(s.byName))
	for n := range s.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		k := s.byName[n]
		if k.Source != "file" {
			if !k.lastUsed.At.IsZero() {
				f.Usage[n] = k.lastUsed
			}
			continue
		}
		fk := fileKey{Spec: k.Spec, Hash: "sha256:" + hex.EncodeToString(k.hash[:]), Hint: k.Hint, CreatedAt: k.CreatedAt, RotatedAt: k.RotatedAt, Previous: k.Previous}
		if !k.lastUsed.At.IsZero() {
			u := k.lastUsed
			fk.LastUsed = &u
		}
		f.Keys = append(f.Keys, fk)
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.file); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	s.dirty = false
	return nil
}

// Flush persists pending last-used updates.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	return s.save()
}

// --- authentication --------------------------------------------------------

// Authenticate resolves a secret to its key. The error tells why a key is
// refused; callers should not pass the reason to clients beyond "invalid".
func (s *Store) Authenticate(secret string) (*Key, error) {
	if secret == "" {
		return nil, ErrUnknown
	}
	h := digest(secret)
	now := s.now()
	s.mu.RLock()
	k := s.byHash[h]
	if k == nil {
		// A rotated-out secret inside its grace period.
		for _, cand := range s.byName {
			if cand.Previous != nil && now.Before(cand.Previous.Until) && subtle.ConstantTimeCompare(cand.Previous.hash[:], h[:]) == 1 {
				k = cand
				break
			}
		}
	}
	s.mu.RUnlock()
	if k == nil {
		return nil, ErrUnknown
	}
	if k.Disabled {
		return k, ErrDisabled
	}
	if k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return k, ErrExpired
	}
	return k, nil
}

// EffectiveScopes returns the scopes of a key after defaults.
func (k *Key) EffectiveScopes() []string {
	if len(k.Scopes) == 0 {
		return append([]string{}, DefaultScopes...)
	}
	return append([]string{}, k.Scopes...)
}

// Has reports whether the key holds a scope.
func (k *Key) Has(scope string) bool {
	for _, s := range k.EffectiveScopes() {
		if s == scope {
			return true
		}
	}
	return false
}

// Touch records a use.
func (s *Store) Touch(k *Key, from, op string) {
	if k == nil {
		return
	}
	now := s.now()
	s.mu.Lock()
	k.lastUsed = Usage{At: now, From: from, Op: op}
	s.dirty = true
	s.mu.Unlock()
}

// Count reports how many keys exist (any source).
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.byName)
}

// --- management ------------------------------------------------------------

// Create adds a file-backed key and returns its secret, shown once.
func (s *Store) Create(spec Spec) (string, Info, error) {
	if !ValidName(spec.Name) {
		return "", Info{}, fmt.Errorf("invalid key name %q: 1-64 letters, digits, dots, underscores, hyphens or @", spec.Name)
	}
	scopes, err := NormaliseScopes(spec.Scopes)
	if err != nil {
		return "", Info{}, err
	}
	spec.Scopes = scopes
	secret, err := Generate()
	if err != nil {
		return "", Info{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.byName[spec.Name]; dup {
		return "", Info{}, ErrExists
	}
	k := &Key{Spec: spec, Source: "file", Hint: hint(secret), CreatedAt: s.now().UTC(), hash: digest(secret)}
	s.byName[k.Name] = k
	s.byHash[k.hash] = k
	if err := s.save(); err != nil {
		delete(s.byName, k.Name)
		delete(s.byHash, k.hash)
		return "", Info{}, err
	}
	return secret, s.info(k), nil
}

// Rotate replaces the secret of a file-backed key; the old one stays valid
// for grace.
func (s *Store) Rotate(name string, grace time.Duration) (string, Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.byName[name]
	if k == nil {
		return "", Info{}, ErrNotFound
	}
	if k.Source != "file" {
		return "", Info{}, ErrConfig
	}
	secret, err := Generate()
	if err != nil {
		return "", Info{}, err
	}
	now := s.now().UTC()
	oldHash := k.hash
	if grace > 0 {
		k.Previous = &Retired{Hash: "sha256:" + hex.EncodeToString(oldHash[:]), Until: now.Add(grace), hash: oldHash}
	} else {
		k.Previous = nil
	}
	delete(s.byHash, oldHash)
	k.hash = digest(secret)
	k.Hint = hint(secret)
	k.RotatedAt = &now
	s.byHash[k.hash] = k
	if err := s.save(); err != nil {
		return "", Info{}, err
	}
	return secret, s.info(k), nil
}

// Update changes the mutable attributes of a file-backed key.
type Update struct {
	Scopes       *[]string
	ExpiresAt    *time.Time
	ClearExpiry  bool
	AllowedHosts *[]string
	Disabled     *bool
	Metadata     *map[string]string
}

// Update applies an update.
func (s *Store) Update(name string, u Update) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.byName[name]
	if k == nil {
		return Info{}, ErrNotFound
	}
	if k.Source != "file" {
		return Info{}, ErrConfig
	}
	if u.Scopes != nil {
		scopes, err := NormaliseScopes(*u.Scopes)
		if err != nil {
			return Info{}, err
		}
		k.Scopes = scopes
	}
	if u.ClearExpiry {
		k.ExpiresAt = nil
	} else if u.ExpiresAt != nil {
		t := u.ExpiresAt.UTC()
		k.ExpiresAt = &t
	}
	if u.AllowedHosts != nil {
		k.AllowedHosts = *u.AllowedHosts
	}
	if u.Disabled != nil {
		k.Disabled = *u.Disabled
	}
	if u.Metadata != nil {
		k.Metadata = *u.Metadata
	}
	if err := s.save(); err != nil {
		return Info{}, err
	}
	return s.info(k), nil
}

// Revoke deletes a file-backed key.
func (s *Store) Revoke(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.byName[name]
	if k == nil {
		return ErrNotFound
	}
	if k.Source != "file" {
		return ErrConfig
	}
	delete(s.byName, name)
	delete(s.byHash, k.hash)
	return s.save()
}

// Get returns the admin view of one key.
func (s *Store) Get(name string) (Info, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k := s.byName[name]
	if k == nil {
		return Info{}, false
	}
	return s.info(k), true
}

// List returns every key, sorted by name.
func (s *Store) List() []Info {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Info, 0, len(s.byName))
	for _, k := range s.byName {
		out = append(out, s.info(k))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) info(k *Key) Info {
	now := s.now()
	in := Info{Spec: k.Spec, Source: k.Source, Hint: k.Hint, CreatedAt: k.CreatedAt, RotatedAt: k.RotatedAt, EffectiveScopes: k.EffectiveScopes()}
	if k.Previous != nil && now.Before(k.Previous.Until) {
		t := k.Previous.Until
		in.PreviousUntil = &t
	}
	if !k.lastUsed.At.IsZero() {
		t := k.lastUsed.At
		in.LastUsedAt, in.LastUsedFrom, in.LastUsedOp = &t, k.lastUsed.From, k.lastUsed.Op
	}
	in.Expired = k.ExpiresAt != nil && !now.Before(*k.ExpiresAt)
	return in
}

// SetClock replaces the clock (tests).
func (s *Store) SetClock(now func() time.Time) { s.now = now }
