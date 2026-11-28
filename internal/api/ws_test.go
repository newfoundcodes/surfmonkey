package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A plain GET is not a handshake. The document says what it gets: a 400 and a problem, where the library that
// upgrades the connection would have answered 426 in plain text.
func TestAPIWebSocketRefusesARequestThatIsNotAHandshake(t *testing.T) {
	h := startAPI(t)
	created := h.json("POST", "/api/v1/sessions", map[string]any{}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	problem := h.json("GET", "/api/v1/sessions/"+sid+"/ws", nil, 400)
	if problem["code"] != "invalid_argument" || !strings.Contains(problem["detail"].(string), "WebSocket handshake") {
		t.Fatalf("problem: %v", problem)
	}
}

func TestAPIWebSocket(t *testing.T) {
	h := startAPI(t)
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(h.base, "http") + "/api/v1/sessions/" + sid + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: h.client})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(32 << 20)
	read := func() map[string]any {
		t.Helper()
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("frame %s: %v", data, err)
		}
		return m
	}
	send := func(v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	// Hello frame first.
	hello := read()
	if hello["kind"] != "hello" || hello["hello"].(map[string]any)["session"].(map[string]any)["id"] != sid {
		t.Fatalf("hello: %v", hello)
	}
	ops := hello["hello"].(map[string]any)["operations"].([]any)
	found := false
	for _, op := range ops {
		if op == "click" {
			found = true
		}
	}
	if !found {
		t.Fatalf("operations missing click: %d ops", len(ops))
	}
	// Collect frames until a result with the given id arrives.
	waitResult := func(id string) (map[string]any, []map[string]any) {
		t.Helper()
		var others []map[string]any
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			m := read()
			if m["kind"] == "result" && m["id"] == id {
				return m, others
			}
			others = append(others, m)
		}
		t.Fatalf("no result for %s", id)
		return nil, nil
	}
	// A REST operation by id with a page route.
	send(map[string]any{"id": "1", "op": "click", "pageId": pid, "params": map[string]any{"selector": "#b"}})
	res, _ := waitResult("1")
	if res["ok"] != true || res["status"] != float64(200) {
		t.Fatalf("click: %v", res)
	}
	send(map[string]any{"id": "2", "op": "getText", "pageId": pid, "params": map[string]any{"selector": "#h"}})
	res, _ = waitResult("2")
	if res["ok"] != true || !strings.Contains(res["result"].(map[string]any)["content"].(string), "Clicked") {
		t.Fatalf("text after click: %v", res)
	}
	// Binary results arrive as envelopes.
	send(map[string]any{"id": "3", "op": "pageScreenshot", "pageId": pid, "params": map[string]any{"format": "png"}})
	res, _ = waitResult("3")
	if res["ok"] != true || res["result"].(map[string]any)["data"] == nil {
		t.Fatalf("screenshot: %v", res)
	}
	// Path parameters from params, GET routes from query.
	send(map[string]any{"id": "4", "op": "getConsole", "pageId": pid, "params": map[string]any{"limit": 5}})
	res, _ = waitResult("4")
	if res["ok"] != true || res["result"].(map[string]any)["entries"] == nil {
		t.Fatalf("console: %v", res)
	}
	send(map[string]any{"id": "5", "op": "getRequest", "pageId": pid, "params": map[string]any{"requestId": "nope"}})
	res, _ = waitResult("5")
	if res["ok"] != false || res["status"] != float64(404) || res["error"] == nil {
		t.Fatalf("missing request: %v", res)
	}
	// Errors for unknown operations and missing page ids.
	send(map[string]any{"id": "6", "op": "doesNotExist"})
	res, _ = waitResult("6")
	if res["status"] != float64(404) {
		t.Fatalf("unknown op: %v", res)
	}
	send(map[string]any{"id": "7", "op": "click", "params": map[string]any{"selector": "#b"}})
	res, _ = waitResult("7")
	if res["status"] != float64(400) {
		t.Fatalf("missing pageId: %v", res)
	}
	// Subscriptions deliver console events produced by later commands.
	send(map[string]any{"id": "8", "op": "subscribe", "pageId": pid, "types": []string{"console"}})
	res, _ = waitResult("8")
	if res["ok"] != true {
		t.Fatalf("subscribe: %v", res)
	}
	send(map[string]any{"id": "9", "op": "pageEvaluate", "pageId": pid, "params": map[string]any{"expression": "console.log('over the socket'); 1"}})
	res, others := waitResult("9")
	if res["ok"] != true {
		t.Fatalf("evaluate: %v", res)
	}
	gotEvent := false
	for _, m := range others {
		if m["kind"] == "event" && strings.Contains(string(jsonBytes(m["event"])), "over the socket") {
			gotEvent = true
		}
	}
	if !gotEvent {
		// The event may arrive after the result.
		deadline := time.Now().Add(5 * time.Second)
		for !gotEvent && time.Now().Before(deadline) {
			m := read()
			if m["kind"] == "event" && strings.Contains(string(jsonBytes(m["event"])), "over the socket") {
				gotEvent = true
			}
		}
	}
	if !gotEvent {
		t.Fatal("subscribed event not delivered")
	}
	// Screencast frames over the socket.
	send(map[string]any{"id": "10", "op": "screencast.start", "pageId": pid, "params": map[string]any{"maxWidth": 200}})
	res, _ = waitResult("10")
	if res["ok"] != true {
		t.Fatalf("screencast start: %v", res)
	}
	send(map[string]any{"id": "11", "op": "pageEvaluate", "pageId": pid, "params": map[string]any{"expression": "document.body.style.background='red'; window.scrollTo(0, 300); 1"}})
	gotFrame := false
	deadline := time.Now().Add(15 * time.Second)
	for !gotFrame && time.Now().Before(deadline) {
		m := read()
		if m["kind"] == "frame" && m["frame"].(map[string]any)["data"] != "" {
			gotFrame = true
		}
	}
	if !gotFrame {
		t.Fatal("no screencast frame over the socket")
	}
	send(map[string]any{"id": "12", "op": "screencast.stop", "pageId": pid})
	send(map[string]any{"id": "13", "op": "ping"})
	// Drain until the pong/results show up.
	sawPong := false
	deadline = time.Now().Add(10 * time.Second)
	for !sawPong && time.Now().Before(deadline) {
		m := read()
		if m["kind"] == "pong" {
			sawPong = true
		}
	}
	if !sawPong {
		t.Fatal("no pong")
	}
}

func TestAPISchemasAndAsyncAPI(t *testing.T) {
	h := startAPI(t)
	resp, data := h.do("GET", "/api/v1/reference/actions.schema.json", nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/schema+json") {
		t.Fatalf("schema: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	defs := schema["$defs"].(map[string]any)
	step := defs["Step"].(map[string]any)
	if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" || schema["type"] != "array" || len(step["allOf"].([]any)) < 10 {
		t.Fatalf("schema shape: %v", schema["$schema"])
	}
	if _, ok := defs["ClickOptions"]; !ok {
		t.Fatal("ClickOptions missing from $defs")
	}
	if strings.Contains(string(data), "#/components/schemas/") {
		t.Fatal("unrewritten reference in schema")
	}
	resp, data = h.do("GET", "/asyncapi.json", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("asyncapi: %d", resp.StatusCode)
	}
	var async map[string]any
	if err := json.Unmarshal(data, &async); err != nil {
		t.Fatal(err)
	}
	channels := async["channels"].(map[string]any)
	if async["asyncapi"] != "3.0.0" || channels["sessionSocket"] == nil || channels["pageEvents"] == nil {
		t.Fatalf("asyncapi shape: %v", async["asyncapi"])
	}
	schemas := async["components"].(map[string]any)["schemas"].(map[string]any)
	for _, name := range []string{"Event", "ScreencastFrame", "WSCommand", "WSResult", "WSEvent", "StreamLine"} {
		if schemas[name] == nil {
			t.Fatalf("asyncapi schema %s missing", name)
		}
	}
	root := h.json("GET", "/", nil, 200)
	if links := root["links"].(map[string]any); links["asyncapi"] == nil || links["actionsSchema"] == nil {
		t.Fatalf("root links: %v", links)
	}
}

func jsonBytes(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestAPICapabilitiesAndVersionHeaders(t *testing.T) {
	h := startAPI(t)
	caps := h.json("GET", "/api/v1/capabilities", nil, 200)
	if caps["apiVersion"] != float64(1) {
		t.Fatalf("apiVersion: %v", caps["apiVersion"])
	}
	br := caps["browser"].(map[string]any)
	if br["product"] == "" || br["screencast"] != true || br["frames"] != true {
		t.Fatalf("browser caps: %v", br)
	}
	tr := caps["transport"].(map[string]any)
	if tr["webSocket"] != true || tr["idempotencyKeys"] != true || tr["pagination"] != "cursor" {
		t.Fatalf("transport caps: %v", tr)
	}
	if engines := caps["selectorEngines"].([]any); len(engines) < 10 {
		t.Fatalf("selector engines: %v", engines)
	}
	if _, ok := br["recording"]; !ok {
		t.Fatal("recording capability not probed")
	}
	resp, _ := h.do("GET", "/api/v1/version", nil)
	if resp.Header.Get("Surfmonkey-API-Version") != "1" {
		t.Fatalf("api version header: %v", resp.Header)
	}
}
