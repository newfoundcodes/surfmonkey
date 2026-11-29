package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestAPISessionSnapshotRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "sessions.json")
	persist := func(c *config.Config) {
		c.Sessions.Persistence = config.SessionPersistenceConfig{Enabled: true, Path: path, RestorePages: true, NavigateTimeout: config.Duration(15 * time.Second)}
		c.Sessions.ReapInterval = config.Duration(time.Hour)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Snapshot</title><p>hi</p>`))
	}))
	defer site.Close()
	a := startAPIWith(t, persist)
	// A long-lived session with a page, a cookie and localStorage, and a
	// short-lived one that will have expired by the time the server is back.
	created := a.json("POST", "/api/v1/sessions", map[string]any{"name": "keep", "ttl": 3600000, "metadata": map[string]string{"team": "qa"}, "openPage": true, "url": site.URL, "emulation": map[string]any{"viewport": map[string]any{"width": 777, "height": 555}}}, 201)
	id := created["session"].(map[string]any)["id"].(string)
	pageID := created["page"].(map[string]any)["id"].(string)
	a.json("PUT", "/api/v1/sessions/"+id+"/cookies", map[string]any{"cookies": []map[string]any{{"name": "token", "value": "t-1", "url": site.URL}}}, 200)
	a.json("POST", "/api/v1/sessions/"+id+"/pages/"+pageID+"/evaluate", map[string]any{"expression": "localStorage.setItem('k', 'v'); 1"}, 200)
	short := a.json("POST", "/api/v1/sessions", map[string]any{"name": "gone", "ttl": 1200}, 201)
	shortID := short["session"].(map[string]any)["id"].(string)
	if st := a.json("GET", "/api/v1/admin/sessions/snapshot", nil, 200); st["enabled"] != true || st["path"] != path || st["lastSavedAt"] != nil {
		t.Fatalf("status before the first snapshot: %v", st)
	}
	// Shutting down writes the snapshot.
	a.shutdown()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no permission bits: every file there reads as 0666.
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode %v", info.Mode().Perm())
	}
	body := string(data)
	for _, want := range []string{`"id":"` + id + `"`, `"id":"` + pageID + `"`, `"name":"token"`, `"name":"k","value":"v"`, `"team":"qa"`, `"width":777`, `"id":"` + shortID + `"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("snapshot lacks %s: %s", want, body)
		}
	}
	time.Sleep(1300 * time.Millisecond)

	// The next server restores the live session with its ids, TTL, cookies,
	// storage and page, and drops the expired one.
	b := startAPIWith(t, persist)
	sess := b.json("GET", "/api/v1/sessions/"+id, nil, 200)
	if sess["name"] != "keep" || sess["ttlMs"].(float64) != 3600000 || sess["metadata"].(map[string]any)["team"] != "qa" {
		t.Fatalf("restored session: %v", sess)
	}
	pages := sess["pages"].([]any)
	if len(pages) != 1 || pages[0] != pageID {
		t.Fatalf("restored pages: %v", pages)
	}
	page := b.json("GET", "/api/v1/sessions/"+id+"/pages/"+pageID, nil, 200)
	if !strings.HasPrefix(page["url"].(string), site.URL) {
		t.Fatalf("page not reopened at its URL: %v", page["url"])
	}
	cookies := b.json("GET", "/api/v1/sessions/"+id+"/cookies", nil, 200)
	if cookies["count"].(float64) != 1 || cookies["cookies"].([]any)[0].(map[string]any)["value"] != "t-1" {
		t.Fatalf("cookies: %v", cookies)
	}
	ev := b.json("POST", "/api/v1/sessions/"+id+"/pages/"+pageID+"/evaluate", map[string]any{"expression": "localStorage.getItem('k') + ':' + innerWidth"}, 200)
	if ev["result"] != "v:777" {
		t.Fatalf("storage and emulation after restore: %v", ev)
	}
	b.json("GET", "/api/v1/sessions/"+shortID, nil, 404)
	st := b.json("GET", "/api/v1/admin/sessions/snapshot", nil, 200)
	rep := st["restore"].(map[string]any)
	if rep["restored"].(float64) != 1 || rep["expired"].(float64) != 1 || rep["failed"].(float64) != 0 || rep["pages"].(float64) != 1 {
		t.Fatalf("restore report: %v", rep)
	}
	// A manual snapshot refreshes the file and the status.
	st = b.json("POST", "/api/v1/admin/sessions/snapshot", nil, 200)
	if st["lastSessions"].(float64) != 1 || st["lastSavedAt"] == nil {
		t.Fatalf("manual snapshot: %v", st)
	}
	caps := b.json("GET", "/api/v1/capabilities", nil, 200)
	if !strings.Contains(mustJSONString(caps["features"]), "session-snapshots") {
		t.Fatalf("capabilities: %v", caps["features"])
	}
	// With persistence off the endpoint says so.
	c := startAPI(t)
	c.json("POST", "/api/v1/admin/sessions/snapshot", nil, 409)
}
