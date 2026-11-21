package config

import (
	"strings"
	"testing"
)

func TestLoggingFormatNative(t *testing.T) {
	for _, tc := range []struct {
		name   string
		format string
		file   string
		want   string // a part of the error, or "" for a valid configuration
	}{
		{"text", "text", "", ""},
		{"json", "json", "", ""},
		{"json in a file", "json", "/var/log/surfmonkey.log", ""},
		{"native", "native", "", ""},
		{"native in capitals", "NATIVE", "", ""},
		{"native with a log file", "native", "/var/log/surfmonkey.log", "logging.file cannot be combined with logging.format native"},
		{"an unknown format", "syslog", "", "logging.format must be text, json or native"},
		{"an empty format", "", "", "logging.format must be text, json or native"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			cfg.Logging.Format = tc.format
			cfg.Logging.File = tc.file
			err := cfg.Validate()
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("valid, but %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLoggingFormatNativeIsDocumented(t *testing.T) {
	var found bool
	for _, f := range Fields(Default()) {
		if f.Path != "logging.format" {
			continue
		}
		found = true
		if strings.Join(f.Choices, ",") != "text,json,native" {
			t.Errorf("choices %v", f.Choices)
		}
		for _, want := range []string{"journald", "Event Log", "unified log"} {
			if !strings.Contains(f.Doc, want) {
				t.Errorf("the documentation of logging.format does not name %q: %s", want, f.Doc)
			}
		}
	}
	if !found {
		t.Fatal("no logging.format field")
	}
}
