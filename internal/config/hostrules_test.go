package config

import "testing"

func TestHostRuleSyntax(t *testing.T) {
	valid := []string{
		"MAP app.local 127.0.0.1",
		"map app.local 127.0.0.1:8080",
		"MAP *.test 127.0.0.1",
		"EXCLUDE localhost",
		"exclude *.internal",
		"  MAP a b  ",
		"MAP\ta\tb",
	}
	for _, rule := range valid {
		if !ValidHostRule(rule) {
			t.Errorf("%q should be a host rule", rule)
		}
	}
	invalid := []string{
		"",
		"MAP",
		"MAP a",
		"MAP a b c",
		"EXCLUDE",
		"EXCLUDE a b",
		"OTHER a b",
		// A comma ends a rule for Chromium: what follows it would be a rule that nobody validated.
		"MAP a b,MAP",
		"MAP a,b c",
		"EXCLUDE a,b",
		// So would a line break.
		"MAP a\nb c",
		"MAP a b\nMAP c d",
		// And a control character: the flag is an argument of a program, and one cannot hold a NUL.
		"MAP a \x00",
		"MAP a\x00 b",
		"EXCLUDE a\x01",
		"MAP a b\x7f",
		"MAP a\x1bb c",
	}
	for _, rule := range invalid {
		if ValidHostRule(rule) {
			t.Errorf("%q should not be a host rule", rule)
		}
	}
}

func TestHostRulesFlagTrimsAndSeparatesWithCommas(t *testing.T) {
	if got := HostRulesFlag([]string{" MAP a b ", "EXCLUDE c\t"}); got != "MAP a b, EXCLUDE c" {
		t.Fatalf("flag %q", got)
	}
	if got := HostRulesFlag(nil); got != "" {
		t.Fatalf("no rules, no flag: %q", got)
	}
}
