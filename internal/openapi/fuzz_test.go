package openapi

import (
	"encoding/json"
	"testing"
)

func FuzzOrderedMapJSON(f *testing.F) {
	f.Add(`{"a":1,"b":2}`)
	f.Add(`{}`)
	f.Add(`{"a":{"b":[1,2]}}`)
	f.Add(`[1]`)
	f.Fuzz(func(t *testing.T, raw string) {
		var m OrderedMap[json.RawMessage]
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return
		}
		out, err := json.Marshal(&m)
		if err != nil {
			t.Fatal(err)
		}
		var back OrderedMap[json.RawMessage]
		if err := json.Unmarshal(out, &back); err != nil {
			t.Fatalf("round trip: %v (%s)", err, out)
		}
		if back.Len() != m.Len() {
			t.Fatalf("length changed %d -> %d", m.Len(), back.Len())
		}
	})
}
