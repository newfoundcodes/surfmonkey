package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// The answers that carry a code of their own, against a real server and browser. The table of codes and the
// tests next to it say that a code has one status; these say that the places that need one send it.

func TestAnAnswerThatIsNotAProblemStandsForItsFailedStep(t *testing.T) {
	problem := `{"type":"x","title":"Not Found","status":404,"detail":"no such page","code":"not_found"}`
	if e := errorOfAnswer(404, []byte(problem)); e.Status != 404 || e.Code != "not_found" || e.Message != "no such page" {
		t.Fatalf("a problem document: %+v", e)
	}
	run := `{"ok":false,"steps":[{"index":0,"type":"navigate","ok":true},{"index":1,"type":"click","ok":false,"error":{"status":504,"code":"timeout","detail":"waited too long"}},{"index":2,"type":"type","skipped":true}]}`
	e := errorOfAnswer(504, []byte(run))
	details, _ := e.Details.(map[string]any)
	if e.Status != 504 || e.Code != "step_failed" || !strings.Contains(e.Message, "step 1 (click) failed: waited too long") || details["step"] != 1 {
		t.Fatalf("a run that stopped at its second step: %+v", e)
	}
	for _, body := range []string{"", "teapot", `{"ok":true}`, `{"steps":[]}`} {
		if e := errorOfAnswer(418, []byte(body)); e.Status != 500 || e.Code != browser.CodeInternal {
			t.Fatalf("an answer that does not say why (%q): %+v", body, e)
		}
	}
}

// A body of another type than JSON is refused with a code of its own.
func TestABodyThatIsNotJSONIsRefusedAs415(t *testing.T) {
	h := startAPI(t)
	resp, data := h.call("POST", "/api/v1/content", `<url>`+h.site+`</url>`, "Content-Type", "text/xml")
	var p Problem
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	if resp.StatusCode != http.StatusUnsupportedMediaType || p.Code != "unsupported_media_type" || p.Runbook == "" {
		t.Fatalf("%d %+v", resp.StatusCode, p)
	}
}

// A job that ran steps and stopped at one fails with the code of a failed step, with the step and its own
// error in the details, and not with an empty error.
func TestAJobThatRanStepsFailsWithTheStepThatFailed(t *testing.T) {
	h := startAPI(t)
	job := h.json("POST", "/api/v1/jobs", map[string]any{"type": "automate", "request": map[string]any{
		"url":   h.site,
		"steps": []map[string]any{{"type": "assert", "expression": "true"}, {"type": "assert", "expression": "false", "message": "nope"}},
	}}, 202)
	var got map[string]any
	for i := 0; i < 100; i++ {
		got = h.json("GET", "/api/v1/jobs/"+job["id"].(string), nil, 200)
		if got["status"] == "failed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	failure, _ := got["error"].(map[string]any)
	if got["status"] != "failed" || failure == nil || failure["code"] != "step_failed" || !strings.Contains(failure["message"].(string), "step 1 (assert) failed") {
		t.Fatalf("the job: %v", got)
	}
	details, _ := failure["details"].(map[string]any)
	inner, _ := details["error"].(map[string]any)
	if details["step"] != float64(1) || inner["code"] != "assertion_failed" || inner["status"] != float64(422) {
		t.Fatalf("the details: %v", details)
	}
	if _, known := errorsByCode[failure["code"].(string)]; !known {
		t.Fatalf("%v is not a code of the table", failure["code"])
	}
}

// A message of the websocket that runs steps and fails answers with the document of the run as its detail, as
// before, and says which code and step the failure was.
func TestTheWebSocketSaysWhichStepFailed(t *testing.T) {
	h := startAPI(t)
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(h.base, "http")+"/api/v1/sessions/"+sid+"/ws", &websocket.DialOptions{HTTPClient: h.client})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(32 << 20)
	msg, _ := json.Marshal(map[string]any{"id": "1", "op": "runActions", "pageId": pid, "params": map[string]any{"steps": []map[string]any{{"type": "assert", "expression": "false"}}}})
	if err := conn.Write(ctx, websocket.MessageText, msg); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		if m["kind"] != "result" || m["id"] != "1" {
			continue
		}
		e, _ := m["error"].(map[string]any)
		if m["ok"] != false || m["status"] != float64(422) || e == nil || e["code"] != "step_failed" || e["status"] != float64(422) || !strings.Contains(e["detail"].(string), `"steps"`) {
			t.Fatalf("the failed run: %v", m)
		}
		if d, _ := e["details"].(map[string]any); d["step"] != float64(0) {
			t.Fatalf("the details of the failed run: %v", e["details"])
		}
		return
	}
}

// Two images that cover more pixels than limits.maxImageDiffPixels are refused as images that are too
// large, and not as a limit that frees up when capacity does.
func TestImagesThatAreTooLargeToCompareHaveACodeOfTheirOwn(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Limits.MaxImageDiffPixels = 100 })
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	img := base64.StdEncoding.EncodeToString(buf.Bytes())
	resp, data := h.call("POST", "/api/v1/compare", map[string]any{"beforeImage": img, "afterImage": img})
	var p Problem
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	if resp.StatusCode != http.StatusRequestEntityTooLarge || p.Code != "image_too_large" {
		t.Fatalf("%d %+v", resp.StatusCode, p)
	}
}

// A file that is larger than limits.maxDownloadBytes is not sent, and the answer says that it is the file.
func TestADownloadThatIsTooLargeHasACodeOfItsOwn(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Limits.MaxDownloadBytes = 100 })
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file.bin" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="file.bin"`)
			_, _ = w.Write(bytes.Repeat([]byte("x"), 4096))
			return
		}
		fmt.Fprint(w, `<!doctype html><title>d</title><a id="dl" href="/file.bin" download>file</a>`)
	}))
	t.Cleanup(site.Close)
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": site.URL + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	page := "/api/v1/sessions/" + sid + "/pages/" + pid
	h.json("POST", page+"/click", map[string]any{"selector": "#dl"}, 200)
	var guid string
	for i := 0; i < 100 && guid == ""; i++ {
		list := h.json("GET", page+"/downloads", nil, 200)
		for _, d := range list["downloads"].([]any) {
			if e := d.(map[string]any); e["state"] == "completed" {
				guid = e["guid"].(string)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if guid == "" {
		t.Fatal("the download did not complete")
	}
	resp, data := h.do("GET", page+"/downloads/"+guid+"/file", nil)
	var p Problem
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	if resp.StatusCode != http.StatusRequestEntityTooLarge || p.Code != "download_too_large" {
		t.Fatalf("%d %+v", resp.StatusCode, p)
	}
}
