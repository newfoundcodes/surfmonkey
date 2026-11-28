package browser

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestHAREntryCarriesTheRequestAndTheResponse(t *testing.T) {
	started := time.Date(2026, 11, 26, 10, 30, 0, 500, time.FixedZone("x", 3600))
	e := NetworkEntry{
		RequestID: "r1", URL: "https://example.com/search?q=a%20b&lang=en#top", Method: "POST", ResourceType: "XHR",
		RequestHeaders: map[string]string{"Content-Type": "application/json"}, PostData: `{"a":1}`,
		Status: 302, StatusText: "Found", ResponseHeaders: map[string]string{"location": "/next"}, MimeType: "text/html",
		RemoteIP: "93.184.216.34", Protocol: "h2", FromCache: true, EncodedDataLength: 321, DurationMs: 12.5, StartedAt: started,
		Timing: json.RawMessage(`{"requestTime":1}`),
	}
	got := harEntryFor(e, &ResponseBody{Body: "AAEC", Base64: true, Size: 3}, nil)
	if got.StartedDateTime != "2026-11-26T09:30:00.0000005Z" || got.Time != 12.5 || got.Timings["wait"] != 12.5 {
		t.Errorf("times: %q, %v, %v", got.StartedDateTime, got.Time, got.Timings)
	}
	if got.Request.Method != "POST" || got.Request.HTTPVersion != "h2" || got.Request.BodySize != 7 || got.Request.PostData == nil || got.Request.PostData.MimeType != "application/json" {
		t.Errorf("request: %+v", got.Request)
	}
	if want := []HARHeader{{Name: "q", Value: "a%20b"}, {Name: "lang", Value: "en"}}; !reflect.DeepEqual(got.Request.QueryString, want) {
		t.Errorf("query: %+v", got.Request.QueryString)
	}
	r := got.Response
	if r.Status != 302 || r.RedirectURL != "/next" || r.Content.MimeType != "text/html" || r.Content.Text != "AAEC" || r.Content.Encoding != "base64" || r.Content.Size != 3 || r.BodySize != 321 {
		t.Errorf("response: %+v", r)
	}
	if got.ServerIPAddress != "93.184.216.34" || got.ResourceType != "XHR" || got.Cache["afterRequest"] == nil || string(got.Raw) != `{"requestTime":1}` {
		t.Errorf("entry: %+v", got)
	}
}

// A HAR document is written for other tools to read, so one entry that cannot be written as JSON fails them all.
func TestHAREntryIsAlwaysWritableAsJSON(t *testing.T) {
	for name, e := range map[string]NetworkEntry{
		"not a number":         {DurationMs: math.NaN()},
		"infinite":             {DurationMs: math.Inf(1)},
		"negative":             {DurationMs: -5},
		"timing is not json":   {Timing: json.RawMessage("not json")},
		"timing is cut short":  {Timing: json.RawMessage(`{"a":`)},
		"invalid text":         {URL: "https://example.com/\xff?\xfe=\xfd", PostData: "\xff", RequestHeaders: map[string]string{"\xff": "\xfe"}},
		"a year past 9999":     {StartedAt: time.Date(12000, 1, 1, 0, 0, 0, 0, time.UTC)},
		"a year before zero":   {StartedAt: time.Date(-5, 1, 1, 0, 0, 0, 0, time.UTC)},
		"empty":                {},
		"a web socket":         {ResourceType: "WebSocket"},
		"a failed request":     {Failed: true, ErrorText: "net::ERR_FAILED", Status: 0},
		"a blocked cache hit":  {FromCache: true, BlockedReason: "csp"},
		"an enormous duration": {DurationMs: math.MaxFloat64},
	} {
		entry := harEntryFor(e, nil, nil)
		doc, err := json.Marshal(HAR{Log: HARLog{Entries: []HAREntry{entry}}})
		if err != nil || !json.Valid(doc) {
			t.Errorf("%s: %v\n%s", name, err, doc)
			continue
		}
		if entry.Time < 0 || math.IsNaN(entry.Time) || math.IsInf(entry.Time, 0) {
			t.Errorf("%s: took %v ms", name, entry.Time)
		}
	}
	if got := harEntryFor(NetworkEntry{Timing: json.RawMessage("not json")}, nil, nil); got.Raw != nil {
		t.Errorf("a timing that is not JSON was kept: %q", got.Raw)
	}
}

func TestHARWebSocketEntryListsTheFramesInChromesFormat(t *testing.T) {
	at := time.Unix(1700000000, 500_000_000)
	frames := []WebSocketFrame{{Direction: "sent", Opcode: 1, Payload: "hi", Timestamp: at}, {Direction: "received", Opcode: 2, Payload: "AAE=", Timestamp: at.Add(time.Second)}}
	got := harEntryFor(NetworkEntry{ResourceType: "WebSocket", URL: "wss://example.com/s", Method: "GET"}, nil, frames)
	if got.ResourceType != "websocket" {
		t.Errorf("resource type %q", got.ResourceType)
	}
	want := []HARWebSocketMessage{{Type: "send", Time: 1700000000.5, Opcode: 1, Data: "hi"}, {Type: "receive", Time: 1700000001.5, Opcode: 2, Data: "AAE="}}
	if !reflect.DeepEqual(got.WebSocketMessages, want) {
		t.Errorf("messages: %+v", got.WebSocketMessages)
	}
	if other := harEntryFor(NetworkEntry{ResourceType: "XHR"}, nil, frames); other.WebSocketMessages != nil {
		t.Errorf("a request that is not a web socket has messages: %+v", other.WebSocketMessages)
	}
}

func TestHARQueryPairs(t *testing.T) {
	for url, want := range map[string][]HARHeader{
		"https://example.com/":                 {},
		"https://example.com/?":                {},
		"https://example.com/?a=1&b&=c&&d=e=f": {{"a", "1"}, {"b", ""}, {"", "c"}, {"d", "e=f"}},
		"https://example.com/?a=1#x&y=2":       {{"a", "1"}},
		"https://example.com/#x?y=2":           {},
		"https://example.com/?a=b?c=d&e":       {{"a", "b?c=d"}, {"e", ""}},
		"https://example.com/?%26=%23&a%3Db=c": {{"%26", "%23"}, {"a%3Db", "c"}},
		"https://example.com/?a=1&a=2":         {{"a", "1"}, {"a", "2"}},
	} {
		if got := queryPairs(url); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", url, got, want)
		}
	}
}
