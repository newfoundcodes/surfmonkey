package keys

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "state", "keys.json")
	now := time.Date(2026, 11, 21, 23, 0, 0, 0, time.UTC)
	cfgSecret := "config-secret-0123456789"
	st, err := New(file, []Config{
		{Spec: Spec{Name: "ci", Scopes: []string{"capture"}}, Key: cfgSecret},
		{Spec: Spec{Name: "ops", Scopes: []string{"admin", "sessions"}}, Hash: Hash("ops-secret-0123456789")},
	})
	if err != nil {
		t.Fatal(err)
	}
	st.SetClock(func() time.Time { return now })

	// Configured keys authenticate by secret or by hash.
	k, err := st.Authenticate(cfgSecret)
	if err != nil || k.Name != "ci" || !k.Has("capture") || k.Has("sessions") {
		t.Fatalf("config key: %v %+v", err, k)
	}
	if k, err := st.Authenticate("ops-secret-0123456789"); err != nil || !k.Has("admin") {
		t.Fatalf("hashed key: %v", err)
	}
	if _, err := st.Authenticate("nope"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown: %v", err)
	}

	// Created keys get a recognisable secret, defaults scopes and live in the file.
	exp := now.Add(time.Hour)
	secret, info, err := st.Create(Spec{Name: "acme-ci", ExpiresAt: &exp, Metadata: map[string]string{"team": "qa"}})
	if err != nil || !strings.HasPrefix(secret, Prefix) || len(secret) < 40 {
		t.Fatalf("create: %v %q", err, secret)
	}
	if info.Source != "file" || strings.Join(info.EffectiveScopes, ",") != "capture,sessions" || info.Hint == "" {
		t.Fatalf("info: %+v", info)
	}
	if _, _, err := st.Create(Spec{Name: "acme-ci"}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, _, err := st.Create(Spec{Name: "bad name!"}); err == nil {
		t.Fatal("bad name accepted")
	}
	if _, _, err := st.Create(Spec{Name: "x", Scopes: []string{"root"}}); err == nil {
		t.Fatal("bad scope accepted")
	}
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), secret) || !strings.Contains(string(data), `"hash": "sha256:`) {
		t.Fatalf("file stores the secret in the clear: %s", data)
	}
	// Windows has no permission bits: every file there reads as 0666.
	if fi, _ := os.Stat(file); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", fi.Mode().Perm())
	}
	k, err = st.Authenticate(secret)
	if err != nil || k.Name != "acme-ci" {
		t.Fatalf("created key: %v", err)
	}
	st.Touch(k, "10.0.0.9", "screenshot")
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}

	// Expiry and disabling are enforced; the reason is distinguishable.
	now = now.Add(2 * time.Hour)
	if _, err := st.Authenticate(secret); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
	if got, _ := st.Get("acme-ci"); !got.Expired || got.LastUsedFrom != "10.0.0.9" {
		t.Fatalf("expired info: %+v", got)
	}
	if _, err := st.Update("acme-ci", Update{ClearExpiry: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate(secret); err != nil {
		t.Fatalf("after clearing expiry: %v", err)
	}
	off := true
	if _, err := st.Update("acme-ci", Update{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate(secret); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	on := false
	scopes := []string{"cdp", "sessions"}
	if info, err := st.Update("acme-ci", Update{Disabled: &on, Scopes: &scopes}); err != nil || strings.Join(info.EffectiveScopes, ",") != "cdp,sessions" {
		t.Fatalf("update: %v %+v", err, info)
	}

	// Rotation: new secret works, the old one until the grace period ends.
	rotated, info, err := st.Rotate("acme-ci", 10*time.Minute)
	if err != nil || rotated == secret || info.PreviousUntil == nil {
		t.Fatalf("rotate: %v %+v", err, info)
	}
	if k, err := st.Authenticate(secret); err != nil || k.Name != "acme-ci" {
		t.Fatalf("old secret within grace: %v", err)
	}
	if k, err := st.Authenticate(rotated); err != nil || k.Name != "acme-ci" {
		t.Fatalf("new secret: %v", err)
	}
	now = now.Add(11 * time.Minute)
	if _, err := st.Authenticate(secret); !errors.Is(err, ErrUnknown) {
		t.Fatalf("old secret after grace: %v", err)
	}
	// Config keys cannot be changed through the store.
	if _, _, err := st.Rotate("ci", 0); !errors.Is(err, ErrConfig) {
		t.Fatalf("rotate config key: %v", err)
	}
	if err := st.Revoke("ops"); !errors.Is(err, ErrConfig) {
		t.Fatalf("revoke config key: %v", err)
	}

	// A fresh store on the same file sees the created key, its rotation and
	// usage; configured keys and their usage survive the reload.
	st.Touch(k, "10.0.0.10", "pdf")
	if ck, err := st.Authenticate(cfgSecret); err == nil {
		st.Touch(ck, "10.0.0.11", "content")
	}
	_ = st.Flush()
	again, err := New(file, []Config{{Spec: Spec{Name: "ci"}, Key: cfgSecret}})
	if err != nil {
		t.Fatal(err)
	}
	again.SetClock(func() time.Time { return now })
	if k, err := again.Authenticate(rotated); err != nil || k.Name != "acme-ci" || !k.Has("cdp") {
		t.Fatalf("reloaded key: %v", err)
	}
	list := again.List()
	if len(list) != 2 || list[0].Name != "acme-ci" || list[0].LastUsedFrom != "10.0.0.10" || list[1].Name != "ci" || list[1].LastUsedAt == nil {
		t.Fatalf("list after reload: %+v", list)
	}
	if err := again.Revoke("acme-ci"); err != nil {
		t.Fatal(err)
	}
	if _, err := again.Authenticate(rotated); !errors.Is(err, ErrUnknown) {
		t.Fatal("revoked key still works")
	}
	// Name clashes between the file and the configuration are refused.
	if _, _, err := again.Create(Spec{Name: "clash"}); err != nil {
		t.Fatal(err)
	}
	if err := again.Reload([]Config{{Spec: Spec{Name: "clash"}, Key: "clash-secret-0123456789"}}); err == nil {
		t.Fatal("clash accepted")
	}
}

func TestHashAndGenerate(t *testing.T) {
	s, err := Generate()
	if err != nil || !strings.HasPrefix(s, Prefix) {
		t.Fatal(err)
	}
	h := Hash(s)
	if !strings.HasPrefix(h, "sha256:") || len(h) != 7+64 {
		t.Fatalf("hash: %s", h)
	}
	if _, err := ParseHash(h); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseHash("md5:abc"); err == nil {
		t.Fatal("bad hash accepted")
	}
	if scopes, err := NormaliseScopes([]string{"Sessions", "capture", "capture"}); err != nil || strings.Join(scopes, ",") != "capture,sessions" {
		t.Fatalf("normalise: %v %v", scopes, err)
	}
}

// TestCheck builds the keys of a reload without applying them.
func TestCheck(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "keys.json")
	st, err := New(file, []Config{{Spec: Spec{Name: "ci"}, Key: "config-secret-0123456789"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Create(Spec{Name: "made"}); err != nil {
		t.Fatal(err)
	}
	next := []Config{
		{Spec: Spec{Name: "ci"}, Key: "config-secret-0123456789"},
		{Spec: Spec{Name: "ops", Scopes: []string{"admin"}}, Key: "ops-secret-0123456789012"},
	}
	if n, err := st.Check(next); err != nil || n != 3 {
		t.Fatalf("check: %d %v", n, err)
	}
	if _, err := st.Authenticate("ops-secret-0123456789012"); !errors.Is(err, ErrUnknown) {
		t.Fatal("check applied the new key")
	}
	if _, err := st.Check(append(next, Config{Spec: Spec{Name: "made"}, Key: "another-secret-0123456789"})); err == nil || !strings.Contains(err.Error(), "defined both") {
		t.Fatalf("clash with a key of the file: %v", err)
	}
	if _, err := st.Check(append(next, next[0])); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := st.Check([]Config{{Spec: Spec{Name: "bad name"}, Key: "x-secret-0123456789012345"}}); err == nil {
		t.Fatal("invalid name accepted")
	}
	if err := st.Reload(next); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate("ops-secret-0123456789012"); err != nil {
		t.Fatalf("reload after check: %v", err)
	}
}
