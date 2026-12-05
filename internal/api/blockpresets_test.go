package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// harStatus returns the status that the HAR of a request records for the request to path, or -1 when there is none.
func harStatus(t *testing.T, har map[string]any, path string) int {
	t.Helper()
	log, _ := har["har"].(map[string]any)["log"].(map[string]any)
	entries, _ := log["entries"].([]any)
	for _, e := range entries {
		entry := e.(map[string]any)
		if strings.HasSuffix(entry["request"].(map[string]any)["url"].(string), path) {
			return int(entry["response"].(map[string]any)["status"].(float64))
		}
	}
	return -1
}

func TestIntegrationBlockPresets(t *testing.T) {
	h := startAPI(t)
	// A page that asks for one picture. The address of the picture answers with JSON, which is no picture, but the
	// request is the request of an image all the same, which is what the preset looks at.
	page := `<h1 id="h">Hi</h1><img src="` + h.site + `/api" width="4" height="4">`
	request := func(extra map[string]any) map[string]any {
		body := map[string]any{"html": page, "baseUrl": h.site, "waitUntil": "networkidle"}
		for k, v := range extra {
			body[k] = v
		}
		return h.json("POST", "/api/v1/har", body, 200)
	}
	if got := harStatus(t, request(nil), "/api"); got != 200 {
		t.Fatalf("without a preset the picture is requested and answered: status %d", got)
	}
	if got := harStatus(t, request(map[string]any{"blockPresets": []string{"fast-text"}}), "/api"); got != 0 {
		t.Fatalf("fast-text should stop the picture: status %d", got)
	}
	if got := harStatus(t, request(map[string]any{"blockPresets": []string{"no-trackers"}}), "/api"); got != 200 {
		t.Fatalf("no-trackers has no business with the picture: status %d", got)
	}

	// The text of the page is there with the preset, and the names are accepted however they are written.
	out := h.json("POST", "/api/v1/text", map[string]any{"html": page, "baseUrl": h.site, "selector": "#h", "blockPresets": []string{"Fast_Text", "no trackers"}}, 200)
	if !strings.Contains(mustJSON(out), "Hi") {
		t.Errorf("text with presets: %v", out)
	}

	// Like every field of a request, the presets are accepted in the query of the GET form.
	if resp, data := h.do("GET", "/api/v1/screenshot?url="+h.site+"&blockPresets=fast-text,no-trackers&format=jpeg&quality=50", nil); resp.StatusCode != 200 || len(data) < 100 {
		t.Errorf("GET screenshot with presets: %d, %d bytes", resp.StatusCode, len(data))
	}

	// A name that is not a preset is refused, with the names that are.
	resp, data := h.do("POST", "/api/v1/content", map[string]any{"url": h.site, "blockPresets": []string{"no-ads"}})
	if resp.StatusCode != 404 || !strings.Contains(string(data), `\"no-ads\"`) && !strings.Contains(string(data), `"no-ads"`) || !strings.Contains(string(data), "fast-text, no-trackers") {
		t.Errorf("unknown preset: %d %s", resp.StatusCode, data)
	}

	// A session can have them for all its pages, and the page tells which it has.
	created := h.json("POST", "/api/v1/sessions", map[string]any{"name": "presets", "url": h.site, "emulation": map[string]any{"blockPresets": []string{"fast-text"}}}, 201)
	id := created["session"].(map[string]any)["id"].(string)
	P := "/api/v1/sessions/" + id + "/pages/" + created["page"].(map[string]any)["id"].(string)
	presetsOf := func(state map[string]any) string {
		emu, _ := state["emulation"].(map[string]any)
		got, _ := json.Marshal(emu["blockPresets"])
		return string(got)
	}
	if got := presetsOf(h.json("GET", P+"/emulation", nil, 200)); got != `["fast-text"]` {
		t.Errorf("emulation of the page: %s", got)
	}
	// A second preset adds to the first; and it works on the page, whose picture is stopped from then on.
	if got := presetsOf(h.json("POST", P+"/emulation", map[string]any{"blockPresets": []string{"no-trackers"}}, 200)); got != `["fast-text","no-trackers"]` {
		t.Errorf("emulation of the page after a second preset: %s", got)
	}
	if got := presetsOf(h.json("DELETE", P+"/emulation", nil, 200)); got != "null" {
		t.Errorf("emulation of the page after a reset: %s", got)
	}
	h.json("DELETE", "/api/v1/sessions/"+id, nil, 200)

	// The catalogue of the presets is part of the reference.
	ref := h.srv.Reference()
	names := make([]string, 0, len(ref.BlockPresets))
	for _, p := range ref.BlockPresets {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "fast-text,no-trackers" {
		t.Errorf("reference lists the presets %v", names)
	}
}
