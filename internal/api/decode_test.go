package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// What the decoder refuses is the caller's input, whichever way it refuses: a time that does not parse
// comes from the time package and not from encoding/json, and used to be a 500.
func TestWhatTheDecoderRefusesIsABadRequest(t *testing.T) {
	type target struct {
		Deadline *time.Time `json:"deadline"`
		Name     string     `json:"name"`
	}
	cases := []struct {
		name, body, detail string
	}{
		{"a time that is not a time", `{"deadline": "yesterday"}`, "invalid request body"},
		{"an empty time", `{"deadline": ""}`, "invalid request body"},
		{"a time with a minute that does not exist", `{"deadline": "2024-01-01T12:99:00Z"}`, "invalid request body"},
		{"a field that is not known", `{"nope": 1}`, `unknown field "nope"`},
		{"a value of the wrong type", `{"name": 12}`, "expects string"},
		{"json that stops", `{"name": `, "empty or truncated"},
		{"json that is wrong", `{"name": }`, "malformed JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Ctx{R: httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(tc.body))}
			var dst target
			err := c.Bind(&dst, false)
			if err == nil {
				t.Fatal("the body should be refused")
			}
			p := toProblem(err, "/x", "req")
			if p.Status != http.StatusBadRequest {
				t.Fatalf("status %d (%s), want 400", p.Status, p.Detail)
			}
			if !strings.Contains(p.Detail, tc.detail) {
				t.Fatalf("detail %q should contain %q", p.Detail, tc.detail)
			}
		})
	}
}
