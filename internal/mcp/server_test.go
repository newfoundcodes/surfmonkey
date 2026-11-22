package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// textAnswer is the answer of the text operation for a page.
func textAnswer(content string) (*Response, error) {
	return json200(map[string]any{"content": content, "length": len(content), "meta": map[string]any{"navigation": map[string]any{"url": "https://example.test/", "title": "Example", "status": 200}}})
}

func okCaller() *fakeCaller {
	return &fakeCaller{answer: func(_ context.Context, _ string, _ map[string]any) (*Response, error) {
		return textAnswer("hello")
	}}
}

func TestDiscover(t *testing.T) {
	c := start(t, newServer(okCaller()))
	res := resultOf(t, c.request("d1", "server/discover", modern(nil)))
	if res["resultType"] != "complete" {
		t.Errorf("resultType = %v", res["resultType"])
	}
	supported, _ := res["supportedVersions"].([]any)
	want := SupportedVersions()
	if len(supported) != len(want) {
		t.Fatalf("supportedVersions = %v, want %v", supported, want)
	}
	for i, v := range want {
		if supported[i] != v {
			t.Errorf("supportedVersions[%d] = %v, want %v", i, supported[i], v)
		}
	}
	if supported[0] != ProtocolStateless {
		t.Errorf("the newest revision is not first: %v", supported)
	}
	caps, _ := res["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Errorf("capabilities = %v, want tools", caps)
	}
	if _, ok := caps["resources"]; ok {
		t.Errorf("the server declares resources, which it does not have: %v", caps)
	}
	meta, _ := res["_meta"].(map[string]any)
	info, _ := meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
	if info["name"] != "surfmonkey" || info["version"] != "1.2.3" || info["title"] != "Surfmonkey" {
		t.Errorf("serverInfo = %v", info)
	}
	if s, _ := res["instructions"].(string); !strings.Contains(s, "untrusted") {
		t.Errorf("instructions = %q, want the warning about page content", s)
	}
	if ttl, ok := res["ttlMs"].(float64); !ok || ttl < 0 {
		t.Errorf("ttlMs = %v", res["ttlMs"])
	}
	if res["cacheScope"] != "public" {
		t.Errorf("cacheScope = %v", res["cacheScope"])
	}
}

func TestToolsListModern(t *testing.T) {
	c := start(t, newServer(okCaller()))
	first := c.request(1, "tools/list", modern(nil))
	res := resultOf(t, first)
	if res["resultType"] != "complete" || res["cacheScope"] != "public" {
		t.Errorf("result = %v", res)
	}
	if ttl, ok := res["ttlMs"].(float64); !ok || ttl <= 0 {
		t.Errorf("ttlMs = %v, want a positive number (the list does not change)", res["ttlMs"])
	}
	tools, _ := res["tools"].([]any)
	names := make([]string, 0, len(tools))
	for _, raw := range tools {
		tool := raw.(map[string]any)
		name := tool["name"].(string)
		names = append(names, name)
		if len(name) > 64 || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
			t.Errorf("tool name %q is not portable (letters, digits, _ and -, 64 at most)", name)
		}
		if d, _ := tool["description"].(string); len(d) < 100 {
			t.Errorf("%s: description %q is too short to guide a model", name, d)
		}
		if tool["title"] == "" || tool["title"] == nil {
			t.Errorf("%s: no title", name)
		}
		schema, _ := tool["inputSchema"].(map[string]any)
		if schema["type"] != "object" {
			t.Errorf("%s: inputSchema type = %v", name, schema["type"])
		}
		if _, ok := schema["properties"].(map[string]any); !ok {
			t.Errorf("%s: inputSchema has no properties", name)
		}
		ann, _ := tool["annotations"].(map[string]any)
		if ann["openWorldHint"] != true {
			t.Errorf("%s: a tool that opens web pages is open world: %v", name, ann)
		}
	}
	if want := []string{"screenshot", "page_text", "extract", "automate"}; !reflect.DeepEqual(names, want) {
		t.Errorf("tools = %v, want %v", names, want)
	}
	// Only the tools that look are marked read only.
	byName := map[string]map[string]any{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		byName[tool["name"].(string)] = tool["annotations"].(map[string]any)
	}
	for _, name := range []string{"screenshot", "page_text", "extract"} {
		if byName[name]["readOnlyHint"] != true {
			t.Errorf("%s should be read only: %v", name, byName[name])
		}
	}
	if a := byName["automate"]; a["readOnlyHint"] != false || a["destructiveHint"] != true {
		t.Errorf("automate clicks and submits, so it is neither read only nor harmless: %v", a)
	}
	// The same list every time: clients cache it and prompts that contain it
	// are cached by models.
	second := c.request(2, "tools/list", modern(nil))
	a, _ := json.Marshal(first["result"])
	b, _ := json.Marshal(second["result"])
	if string(a) != string(b) {
		t.Error("two calls of tools/list gave different lists")
	}
	if e := errorOf(t, c.request(3, "tools/list", modern(map[string]any{"cursor": "page-2"}))); e["code"] != float64(codeInvalidParams) {
		t.Errorf("a cursor of a list that has one page: %v", e)
	}
}

func TestModernRequestValidation(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		code   int
		msg    string
	}{
		{"no metadata at all", nil, codeInvalidParams, "initialize"},
		{"no version", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/clientCapabilities": map[string]any{}}}, codeInvalidParams, "protocolVersion"},
		{"version that is not a string", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": 20260728, "io.modelcontextprotocol/clientCapabilities": map[string]any{}}}, codeInvalidParams, "string"},
		{"no capabilities", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": ProtocolStateless}}, codeInvalidParams, "clientCapabilities"},
		{"capabilities that are not an object", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": ProtocolStateless, "io.modelcontextprotocol/clientCapabilities": "none"}}, codeInvalidParams, "clientCapabilities"},
		{"a version that does not exist", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "1900-01-01", "io.modelcontextprotocol/clientCapabilities": map[string]any{}}}, codeUnsupportedVersion, "Unsupported protocol version"},
		{"an older version in the metadata", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2025-11-25", "io.modelcontextprotocol/clientCapabilities": map[string]any{}}}, codeUnsupportedVersion, "initialize"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := start(t, newServer(okCaller()))
			for _, method := range []string{"tools/list", "server/discover"} {
				e := errorOf(t, c.request(7, method, tc.params))
				if e["code"] != float64(tc.code) {
					t.Errorf("%s: code = %v, want %d (%v)", method, e["code"], tc.code, e["message"])
				}
				if !strings.Contains(fmt.Sprint(e["message"]), tc.msg) {
					t.Errorf("%s: message %q does not mention %q", method, e["message"], tc.msg)
				}
				if tc.code == codeUnsupportedVersion {
					data, _ := e["data"].(map[string]any)
					supported, _ := data["supported"].([]any)
					if len(supported) != len(SupportedVersions()) || data["requested"] == nil {
						t.Errorf("%s: data = %v, want the supported versions and the requested one", method, data)
					}
				}
			}
		})
	}
}

func TestHandshakeNegotiation(t *testing.T) {
	cases := []struct{ asked, agreed string }{
		{"2025-11-25", "2025-11-25"},
		{"2025-06-18", "2025-06-18"},
		{"2025-03-26", "2025-03-26"},
		{"2024-11-05", "2024-11-05"},
		{"2099-01-01", "2025-11-25"}, // newer than any it knows: its newest
		{"2026-07-28", "2025-11-25"}, // initialize does not exist there
		{"2023-01-01", "2025-11-25"},
	}
	for _, tc := range cases {
		t.Run(tc.asked, func(t *testing.T) {
			c := start(t, newServer(okCaller()))
			res := resultOf(t, c.request(1, "initialize", map[string]any{"protocolVersion": tc.asked, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "1"}}))
			if res["protocolVersion"] != tc.agreed {
				t.Errorf("protocolVersion = %v, want %s", res["protocolVersion"], tc.agreed)
			}
			caps, _ := res["capabilities"].(map[string]any)
			tools, _ := caps["tools"].(map[string]any)
			if tools == nil || tools["listChanged"] != false {
				t.Errorf("capabilities = %v", caps)
			}
			info, _ := res["serverInfo"].(map[string]any)
			if info["name"] != "surfmonkey" || info["version"] != "1.2.3" {
				t.Errorf("serverInfo = %v", info)
			}
			if res["instructions"] == "" || res["instructions"] == nil {
				t.Error("no instructions")
			}
			if _, ok := res["resultType"]; ok {
				t.Error("a result of the handshake era carries resultType, which does not exist there")
			}
		})
	}
	c := start(t, newServer(okCaller()))
	if e := errorOf(t, c.request(1, "initialize", map[string]any{})); e["code"] != float64(codeInvalidParams) {
		t.Errorf("initialize without a version: %v", e)
	}
}

func TestHandshakeSession(t *testing.T) {
	f := okCaller()
	c := start(t, newServer(f))
	c.request(1, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "1"}})
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	c.silent(50 * time.Millisecond)

	if res := resultOf(t, c.request(2, "ping", nil)); len(res) != 0 {
		t.Errorf("ping = %v, want {}", res)
	}
	list := resultOf(t, c.request(3, "tools/list", nil))
	for _, k := range []string{"resultType", "ttlMs", "cacheScope", "_meta"} {
		if _, ok := list[k]; ok {
			t.Errorf("tools/list of the handshake era carries %s", k)
		}
	}
	if tools, _ := list["tools"].([]any); len(tools) != 4 {
		t.Errorf("tools = %d, want 4", len(tools))
	}
	res := resultOf(t, c.request(4, "tools/call", map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}}))
	for _, k := range []string{"resultType", "_meta"} {
		if _, ok := res[k]; ok {
			t.Errorf("tools/call of the handshake era carries %s", k)
		}
	}
	all, _ := texts(t, res)
	if len(all) != 2 || all[1] != "hello" {
		t.Errorf("content = %v", all)
	}
	// server/discover belongs to the other family.
	if e := errorOf(t, c.request(5, "server/discover", nil)); e["code"] != float64(codeMethodNotFound) {
		t.Errorf("server/discover in a handshake session: %v", e)
	}
}

func TestRequestBeforeInitialize(t *testing.T) {
	c := start(t, newServer(okCaller()))
	e := errorOf(t, c.request(1, "tools/list", nil))
	if e["code"] != float64(codeInvalidParams) {
		t.Fatalf("error = %v", e)
	}
	msg := fmt.Sprint(e["message"])
	for _, want := range []string{"protocolVersion", "initialize", ProtocolStateless, "2025-11-25"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message %q does not mention %s: someone who types a request by hand needs both ways", msg, want)
		}
	}
	// ping is allowed before initialize.
	if res := resultOf(t, c.request(2, "ping", nil)); len(res) != 0 {
		t.Errorf("ping = %v", res)
	}
}

func TestBothEraSideBySide(t *testing.T) {
	c := start(t, newServer(okCaller()))
	c.request(1, "initialize", map[string]any{"protocolVersion": "2025-11-25"})
	// A request that names its version is served that way, even after an
	// initialize.
	if res := resultOf(t, c.request(2, "tools/list", modern(nil))); res["resultType"] != "complete" {
		t.Errorf("a request with per-request metadata was served as the old revision: %v", res)
	}
	if res := resultOf(t, c.request(3, "tools/list", nil)); res["resultType"] != nil {
		t.Errorf("a request without it was served as the new revision: %v", res)
	}
	// ping does not exist in the new one.
	if e := errorOf(t, c.request(4, "ping", modern(nil))); e["code"] != float64(codeMethodNotFound) {
		t.Errorf("ping with per-request metadata: %v", e)
	}
}

func TestUnknownMethods(t *testing.T) {
	c := start(t, newServer(okCaller()))
	for _, method := range []string{"resources/list", "prompts/list", "logging/setLevel", "completion/complete", "subscriptions/listen", "tasks/get", "nope"} {
		if e := errorOf(t, c.request(method, method, modern(nil))); e["code"] != float64(codeMethodNotFound) {
			t.Errorf("%s: %v", method, e)
		}
	}
}

func TestToolsCallProtocolErrors(t *testing.T) {
	f := okCaller()
	c := start(t, newServer(f))
	cases := []struct {
		name   string
		params map[string]any
		msg    string
	}{
		{"no name", map[string]any{"arguments": map[string]any{}}, "name"},
		{"unknown tool", map[string]any{"name": "teleport", "arguments": map[string]any{}}, "Unknown tool: teleport"},
		{"arguments that are not an object", map[string]any{"name": "page_text", "arguments": []any{1}}, "arguments"},
		{"arguments that are a string", map[string]any{"name": "page_text", "arguments": "url=x"}, "arguments"},
	}
	for _, tc := range cases {
		e := errorOf(t, c.request(tc.name, "tools/call", modern(tc.params)))
		if e["code"] != float64(codeInvalidParams) || !strings.Contains(fmt.Sprint(e["message"]), tc.msg) {
			t.Errorf("%s: %v", tc.name, e)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("a malformed call reached the API: %v", f.calls)
	}
	// Missing arguments are an empty object: the API says what is missing and
	// the model reads it.
	f.answer = func(context.Context, string, map[string]any) (*Response, error) {
		return problemResponse(400, "invalid_argument", "url or html is required")
	}
	res := toolResult(t, c, "noargs", "screenshot", nil)
	all, _ := texts(t, res)
	if res["isError"] != true || len(all) != 1 || !strings.Contains(all[0], "url or html is required") {
		t.Errorf("result = %v", res)
	}
}

func TestIDsKeepTheirType(t *testing.T) {
	c := start(t, newServer(okCaller()))
	for _, id := range []any{1, "1", 0, "", "a b", 4000000000, -5} {
		m := c.request(id, "tools/list", modern(nil))
		a, _ := json.Marshal(m["id"])
		b, _ := json.Marshal(id)
		if string(a) != string(b) {
			t.Errorf("id %s came back as %s", b, a)
		}
	}
}

func TestMalformedInput(t *testing.T) {
	c := start(t, newServer(okCaller()))
	cases := []struct {
		name string
		line string
		code int
		id   string // the id of the answer: the request's own when it can be read, else null
	}{
		{"not json", `{"jsonrpc": "2.0", "id": 1, "method": `, codeParseError, "null"},
		{"not a message", `42`, codeParseError, "null"},
		{"wrong version", `{"jsonrpc":"1.0","id":1,"method":"tools/list"}`, codeInvalidRequest, "1"},
		{"no method", `{"jsonrpc":"2.0","id":"x"}`, codeInvalidRequest, `"x"`},
		{"null id", `{"jsonrpc":"2.0","id":null,"method":"tools/list"}`, codeInvalidRequest, "null"},
		{"id of the wrong type", `{"jsonrpc":"2.0","id":true,"method":"tools/list"}`, codeInvalidRequest, "null"},
		{"id that is an object", `{"jsonrpc":"2.0","id":{},"method":"tools/list"}`, codeInvalidRequest, "null"},
		{"empty batch", `[]`, codeInvalidRequest, "null"},
		{"broken batch", `[{"jsonrpc":"2.0",`, codeParseError, "null"},
	}
	for _, tc := range cases {
		c.send(tc.line)
		m := c.readMap()
		if e := errorOf(t, m); e["code"] != float64(tc.code) {
			t.Errorf("%s: error = %v, want code %d", tc.name, e, tc.code)
		}
		if id, _ := json.Marshal(m["id"]); string(id) != tc.id {
			t.Errorf("%s: id = %s, want %s", tc.name, id, tc.id)
		}
	}
	// Blank lines are ignored, and the server still works afterwards.
	c.send("")
	c.send("   ")
	c.silent(30 * time.Millisecond)
	if res := resultOf(t, c.request(1, "tools/list", modern(nil))); res["tools"] == nil {
		t.Error("the server stopped working after bad input")
	}
}

func TestNotificationsAndResponsesGetNoAnswer(t *testing.T) {
	c := start(t, newServer(okCaller()))
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/roots/list_changed"})
	c.send(map[string]any{"jsonrpc": "2.0", "method": "some/unknown/notification", "params": map[string]any{"a": 1}})
	c.send(map[string]any{"jsonrpc": "2.0", "id": 99, "result": map[string]any{}}) // an answer to a request the server never made
	c.send(map[string]any{"jsonrpc": "2.0", "id": 98, "error": map[string]any{"code": 1, "message": "x"}})
	c.silent(80 * time.Millisecond)
}

func TestBatch(t *testing.T) {
	c := start(t, newServer(okCaller()))
	c.request(0, "initialize", map[string]any{"protocolVersion": "2025-03-26"})
	c.send([]any{
		map[string]any{"jsonrpc": "2.0", "id": "a", "method": "ping"},
		map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"},
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "nope"},
		map[string]any{"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}}},
		map[string]any{"foo": "bar"},
	})
	line := c.read()
	var batch []map[string]any
	if err := json.Unmarshal([]byte(line), &batch); err != nil {
		t.Fatalf("the answer to a batch is not an array: %v\n%s", err, line)
	}
	if len(batch) != 5 {
		t.Fatalf("answers = %d, want 5 (the notification has none):\n%s", len(batch), line)
	}
	ids := make([]string, len(batch))
	for i, m := range batch {
		b, _ := json.Marshal(m["id"])
		ids[i] = string(b)
	}
	if want := []string{`"a"`, `2`, `3`, `4`, `null`}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v (in the order of the requests)", ids, want)
	}
	if batch[3]["result"] == nil || batch[2]["error"] == nil || batch[4]["error"] == nil {
		t.Errorf("batch = %s", line)
	}
	// A batch of notifications gets no answer at all.
	c.send([]any{map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}})
	c.silent(50 * time.Millisecond)
}

func TestCancellation(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan error, 1)
	f := &fakeCaller{answer: func(ctx context.Context, _ string, _ map[string]any) (*Response, error) {
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return nil, ctx.Err()
	}}
	c := start(t, newServer(f))
	c.send(map[string]any{"jsonrpc": "2.0", "id": "slow", "method": "tools/call", "params": modern(map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}})})
	<-started
	// A cancellation of an id that is not running changes nothing.
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": 12345}})
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": "sl"}})
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": "garbage"})
	select {
	case err := <-stopped:
		t.Fatalf("the call was stopped by a cancellation of another request: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": "slow", "reason": "the user pressed escape"}})
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the call ended with %v, want a cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled call kept running")
	}
	// No answer is sent for a request that was cancelled: the next message is
	// the answer to the next request.
	c.silent(100 * time.Millisecond)
	if m := c.request("next", "tools/list", modern(nil)); m["id"] != "next" {
		t.Errorf("answer = %v", m)
	}
}

func TestCancellationWithANumericID(t *testing.T) {
	started := make(chan struct{})
	f := &fakeCaller{answer: func(ctx context.Context, _ string, _ map[string]any) (*Response, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	c := start(t, newServer(f))
	c.send(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": modern(map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}})})
	<-started
	// The string "7" is not the number 7.
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": "7"}})
	c.silent(80 * time.Millisecond)
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": 7}})
	c.silent(150 * time.Millisecond)
	if m := c.request(8, "tools/list", modern(nil)); m["id"] != float64(8) {
		t.Errorf("answer = %v", m)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	var running, peak atomic.Int32
	release := make(chan struct{})
	f := &fakeCaller{answer: func(ctx context.Context, _ string, _ map[string]any) (*Response, error) {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		defer running.Add(-1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return textAnswer("done")
	}}
	s := newServer(f)
	s.Concurrency = 2
	c := start(t, s)
	for i := 0; i < 5; i++ {
		c.send(map[string]any{"jsonrpc": "2.0", "id": i, "method": "tools/call", "params": modern(map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}})})
	}
	deadline := time.Now().Add(5 * time.Second)
	for running.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // time for a third to start, if the limit were not there
	if got := running.Load(); got != 2 {
		t.Errorf("%d calls run at once, want 2", got)
	}
	// Requests that are quick are answered while the others wait.
	if m := c.request("list", "tools/list", modern(nil)); m["id"] != "list" {
		t.Errorf("answer = %v", m)
	}
	close(release)
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		m := c.readMap()
		seen[fmt.Sprint(m["id"])] = true
	}
	if len(seen) != 5 {
		t.Errorf("answers for %v, want the five calls", seen)
	}
	if p := peak.Load(); p != 2 {
		t.Errorf("at most %d calls ran at once, want 2", p)
	}
}

func TestInputEndDrainsWhatIsRunning(t *testing.T) {
	f := &fakeCaller{answer: func(ctx context.Context, _ string, _ map[string]any) (*Response, error) {
		time.Sleep(150 * time.Millisecond)
		return textAnswer("late")
	}}
	c := start(t, newServer(f))
	c.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": modern(map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}})})
	c.close() // as in: echo '{...}' | surfmonkey mcp
	res := resultOf(t, c.readMap())
	if all, _ := texts(t, res); len(all) != 2 || all[1] != "late" {
		t.Errorf("content = %v", all)
	}
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Error("the server did not stop after its input ended")
	}
}

func TestStopsWhenTheContextEnds(t *testing.T) {
	f := &fakeCaller{answer: func(ctx context.Context, _ string, _ map[string]any) (*Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	s := newServer(f)
	inR, inW := io.Pipe()
	defer inW.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, inR, io.Discard) }()
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": modern(map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}})})
	_, _ = inW.Write(append(line, '\n'))
	time.Sleep(50 * time.Millisecond)
	cancel() // a signal, while the client is silent and a call is running
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not stop when its context ended")
	}
}

func TestStopsWhenTheClientIsGone(t *testing.T) {
	s := newServer(okCaller())
	inR, inW := io.Pipe()
	defer inW.Close()
	outR, outW := io.Pipe()
	_ = outR.Close() // nobody reads
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), inR, outW) }()
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": modern(nil)})
	_, _ = inW.Write(append(line, '\n'))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the server kept running after its output was closed")
	}
}

func TestToolThatPanics(t *testing.T) {
	s := newServer(okCaller())
	s.Tools = []*Tool{{Name: "boom", Title: "Boom", Description: strings.Repeat("x", 120), InputSchema: map[string]any{"type": "object"},
		run: func(context.Context, *Env, map[string]any) *Result { panic("kaboom") }}}
	c := start(t, s)
	res := toolResult(t, c, 1, "boom", nil)
	all, _ := texts(t, res)
	if res["isError"] != true || len(all) != 1 || !strings.Contains(all[0], "boom") || strings.Contains(all[0], "kaboom") {
		t.Errorf("result = %v", res)
	}
	if m := c.request(2, "tools/list", modern(nil)); m["error"] != nil {
		t.Errorf("the server did not survive: %v", m)
	}
}

func TestCallTimeout(t *testing.T) {
	f := &fakeCaller{answer: func(ctx context.Context, _ string, _ map[string]any) (*Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	s := newServer(f)
	s.CallTimeout = 50 * time.Millisecond
	c := start(t, s)
	res := toolResult(t, c, 1, "page_text", map[string]any{"url": "https://example.test/"})
	all, _ := texts(t, res)
	if res["isError"] != true || len(all) != 1 || !strings.Contains(all[0], "time limit") {
		t.Errorf("result = %v", res)
	}
}

func TestLargeMessage(t *testing.T) {
	c := start(t, newServer(okCaller()))
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"` + strings.Repeat("a", maxMessageBytes) + `"}}`
	c.send(big)
	m := c.readMap()
	if e := errorOf(t, m); e["code"] != float64(codeInvalidRequest) || !strings.Contains(fmt.Sprint(e["message"]), "larger") {
		t.Errorf("error = %v", e)
	}
	// The line was skipped whole, and the next one is read normally.
	if res := resultOf(t, c.request(2, "tools/list", modern(nil))); res["tools"] == nil {
		t.Errorf("result = %v", res)
	}
}

func TestOutputIsOneMessagePerLine(t *testing.T) {
	// Text with every character that could break the framing.
	nasty := "a\nb\r\nc d e\x00f\"g\\h</script>&"
	f := &fakeCaller{answer: func(context.Context, string, map[string]any) (*Response, error) { return textAnswer(nasty) }}
	c := start(t, newServer(f))
	line := func() string {
		c.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": modern(map[string]any{"name": "page_text", "arguments": map[string]any{"url": "https://example.test/"}})})
		return c.read()
	}()
	if strings.ContainsAny(line, "\n\r") {
		t.Fatalf("the message contains a line break: %q", line)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatal(err)
	}
	all, _ := texts(t, resultOf(t, m))
	if len(all) != 2 || all[1] != nasty {
		t.Errorf("the text changed on its way: %q", all)
	}
	if strings.Contains(line, "u003c") || strings.Contains(line, "u0026") {
		t.Error("markup characters are escaped, which makes the text harder to read for no reason")
	}
}

func TestManyRequestsInParallel(t *testing.T) {
	f := okCaller()
	s := newServer(f)
	s.Concurrency = 8
	c := start(t, s)
	const n = 40
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < n; i++ {
			c.send(map[string]any{"jsonrpc": "2.0", "id": i, "method": "tools/call", "params": modern(map[string]any{"name": "page_text", "arguments": map[string]any{"url": fmt.Sprintf("https://example.test/%d", i)}})})
		}
	}()
	seen := map[string]bool{}
	for i := 0; i < n; i++ {
		m := c.readMap()
		if m["error"] != nil {
			t.Fatalf("error: %v", m)
		}
		seen[fmt.Sprint(m["id"])] = true
	}
	wg.Wait()
	if len(seen) != n {
		t.Errorf("answers for %d requests, want %d", len(seen), n)
	}
}
