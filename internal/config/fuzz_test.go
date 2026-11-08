package config

import "testing"

func FuzzUnmarshalYAML(f *testing.F) {
	seeds := []string{
		"server:\n  port: 8080\n",
		"server:\n  host: 0.0.0.0\n  requestTimeout: 90s\nsecurity:\n  apiKeys: [abcdefghij]\n",
		"browser:\n  args: [--lang=en]\n  defaultViewport: {width: 800, height: 600}\n",
		"{\"server\":{\"port\":1}}",
		"",
		"---\n",
		"server: [1,2]\n",
		"logging:\n  level: debug\n  format: json\n",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		cfg := Default()
		if err := Unmarshal(cfg, []byte(doc), ".yaml"); err != nil {
			return
		}
		// A successfully parsed document must survive validation or report an error without panicking.
		_ = cfg.Validate()
		_ = cfg.Redacted()
		if _, err := cfg.MarshalYAMLDocument(); err != nil {
			t.Fatalf("marshal after unmarshal: %v", err)
		}
	})
}

func FuzzUnmarshalJSON(f *testing.F) {
	for _, s := range []string{`{"server":{"port":8080}}`, `{}`, `[]`, `{"browser":{"headless":false}}`, `{"sessions":{"defaultTtl":"5m"}}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		cfg := Default()
		if err := Unmarshal(cfg, []byte(doc), ".json"); err != nil {
			return
		}
		_ = cfg.Validate()
	})
}

func FuzzDuration(f *testing.F) {
	for _, s := range []string{"30s", "1m", "1500", "-1s", "abc", "", "1h30m", "0", "1.5s", "999999999999999999999"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var d Duration
		if err := d.UnmarshalText([]byte(s)); err != nil {
			return
		}
		if d < 0 {
			t.Fatalf("negative duration accepted: %q", s)
		}
		out, err := d.MarshalText()
		if err != nil {
			t.Fatal(err)
		}
		var back Duration
		if err := back.UnmarshalText(out); err != nil {
			t.Fatalf("round trip of %q (%s): %v", s, out, err)
		}
		if back != d {
			t.Fatalf("round trip mismatch %v != %v", back, d)
		}
	})
}

func FuzzSetFromString(f *testing.F) {
	for _, s := range []string{"8080", "true", "a,b,c", "1.5", "", "30s", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		cfg := Default()
		for _, field := range Fields(cfg) {
			_ = setFromString(field.value, raw)
		}
		_ = cfg.Validate()
	})
}
