package urlpolicy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// The tests of the edges: the length at which a limit starts, the number at which an address stops being one, the
// size at which a cache starts again. A limit that is off by one is the kind of mistake that every test of the
// middle of the range passes, and `make mutation-test` is what showed which of these the others missed.

func kindOf(err error) string {
	var denied *DeniedError
	if errors.As(err, &denied) {
		return denied.Kind
	}
	return ""
}

func TestTheLimitOnTheLengthOfAUrlAllowsExactlyThatLength(t *testing.T) {
	const url = "https://example.com/a-path"
	p := newPolicy(t, func(c *config.URLPolicyConfig) { c.MaxURLLength = len(url) })
	if err := p.Check(context.Background(), url); err != nil {
		t.Fatalf("a URL of exactly the limit: %v", err)
	}
	if err := p.Check(context.Background(), url+"x"); kindOf(err) != "too_long" {
		t.Fatalf("a URL one longer than the limit: %v", err)
	}
	if err := p.Check(context.Background(), url[:len(url)-1]); err != nil {
		t.Fatalf("a URL one shorter than the limit: %v", err)
	}
}

func TestNoLimitOnTheLengthOfAUrlMeansNone(t *testing.T) {
	p := newPolicy(t, func(c *config.URLPolicyConfig) { c.MaxURLLength = 0 })
	long := "https://example.com/?" + strings.Repeat("q", 100000)
	if err := p.Check(context.Background(), long); err != nil {
		t.Fatalf("a limit of 0 is no limit: %v", err)
	}
}

func TestAByteThatIsNotTextIsNotInAHost(t *testing.T) {
	for _, host := range []string{"a\x80b.com", "\x80", "example.com\x80", "a\xffb.com", "a\xc0\xafb.com"} {
		if got, err := domainToASCII(host); err == nil {
			t.Errorf("domainToASCII(%q) = %q, want an error", host, got)
		}
		p := newPolicy(t, nil).WithResolver(wildcardDNS())
		if err := p.Check(context.Background(), "http://"+host+"/"); err == nil {
			t.Errorf("a URL with the host %q was allowed", host)
		}
	}
	// Text that is not ASCII is still a name, once it is Punycode.
	if got, err := domainToASCII("bücher.example"); err != nil || got != "xn--bcher-kva.example" {
		t.Errorf("domainToASCII(bücher.example) = %q, %v", got, err)
	}
	if got, err := domainToASCII("EXAMPLE.com"); err != nil || got != "example.com" {
		t.Errorf("domainToASCII(EXAMPLE.com) = %q, %v", got, err)
	}
}

func TestAnAddressStopsBeingOneAtTheNumberThatDoesNotFit(t *testing.T) {
	for _, tc := range []struct {
		host string
		ok   bool
	}{
		// four numbers: the last has one byte
		{"1.2.3.255", true}, {"1.2.3.256", false},
		// three: the last has two
		{"1.2.65535", true}, {"1.2.65536", false},
		// two: the last has three
		{"1.16777215", true}, {"1.16777216", false},
		// one: all four
		{"4294967295", true}, {"4294967296", false},
		// the numbers before the last have one byte each, whatever the last one is
		{"255.1.1.1", true}, {"256.1.1.1", false}, {"1.255.1.1", true}, {"1.256.1.1", false},
		{"255.255.65535", true}, {"256.1.2", false},
		// the spellings that the standard allows: hex and octal
		{"0xff.0xff.0xffff", true}, {"0x100.0.0.1", false}, {"0377.0377.0377.0377", true}, {"0400.0.0.1", false},
		// five numbers are not an address
		{"1.2.3.4.5", false}, {"0.0.0.0.0", false},
	} {
		ip, err := parseIPv4(tc.host)
		if (err == nil) != tc.ok {
			t.Errorf("parseIPv4(%q) = %v, %v; ok = %v, want %v", tc.host, ip, err, err == nil, tc.ok)
		}
	}
	if ip, _ := parseIPv4("1.2.3.255"); !ip.Equal(net.IPv4(1, 2, 3, 255)) {
		t.Errorf("1.2.3.255 is %v", ip)
	}
	if ip, _ := parseIPv4("1.16777215"); !ip.Equal(net.IPv4(1, 255, 255, 255)) {
		t.Errorf("1.16777215 is %v", ip)
	}
}

// A host whose last label is a number is an address or a mistake, never a name that a resolver may be asked about,
// however long the number is: one that does not fit in 64 bits is the case that a reader of the check misses.
func TestAHostThatEndsInANumberOfAnyLengthIsNotAName(t *testing.T) {
	for _, host := range []string{
		"a.0", "a.9", "a.1234567890", "a.99999999999999999999999", "a.100000000000000000000", "a.000000000000000000000009",
		"1.2.3.99999999999999999999999", "a.0x1f", "a.0X1F", "a.017", "a.0x", // "0x" is a number: 0
	} {
		if !endsInNumber(host) {
			t.Errorf("endsInNumber(%q) = false", host)
		}
		p := newPolicy(t, nil).WithResolver(wildcardDNS())
		if err := p.Check(context.Background(), "http://"+host+"/"); err == nil {
			t.Errorf("http://%s/ was allowed: a resolver that knows every name must not decide on it", host)
		}
	}
	for _, host := range []string{"a.b", "a.0xg", "a.9z", "a.z9", "example.com", "a.1e3", "a.-1"} {
		if endsInNumber(host) {
			t.Errorf("endsInNumber(%q) = true", host)
		}
	}
	// The final dot is not a label, and a host that is nothing but one is not a number.
	if !endsInNumber("a.9.") || endsInNumber(".") || endsInNumber("") {
		t.Errorf("a trailing dot: %v %v %v", endsInNumber("a.9."), endsInNumber("."), endsInNumber(""))
	}
}

// "." is no host: a pattern of one is kept as it is, so that it is told from the empty pattern, and a list that holds
// nothing else stops nothing and allows nothing.
func TestAPatternOfADotIsNotAPatternOfNothing(t *testing.T) {
	for in, want := range map[string]string{
		".":             ".",
		"..":            ".",
		"":              "",
		"*":             "*",
		"  *  ":         "*",
		"Example.COM.":  "example.com",
		"example.com":   "example.com",
		"*.Example.com": "*.example.com",
		"10.0.0.0/8":    "10.0.0.0/8",
	} {
		if got := canonicalPattern(in); got != want {
			t.Errorf("canonicalPattern(%q) = %q, want %q", in, got, want)
		}
	}
	p := newPolicy(t, func(c *config.URLPolicyConfig) { c.AllowedHosts = []string{"."} })
	if err := p.Check(context.Background(), "https://example.com/"); err == nil {
		t.Fatal(`a list of allowed hosts that holds only "." let a host through`)
	}
	p = newPolicy(t, func(c *config.URLPolicyConfig) { c.DeniedHosts = []string{"."} })
	if err := p.Check(context.Background(), "https://example.com/"); err != nil {
		t.Fatalf(`a list of denied hosts that holds only "." denied a host: %v`, err)
	}
}

func TestTheAnswersAreKeptForAWhileAndNotForever(t *testing.T) {
	dns := wildcardDNS()
	p := newPolicy(t, nil).WithResolver(dns)
	ctx := context.Background()
	// The cache starts again when it holds more than 4096 names: the 4097th still fits, the 4098th does not.
	for i := 0; i < 4097; i++ {
		if _, err := p.resolve(ctx, fmt.Sprintf("host-%d.example", i)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(p.cache); n != 4097 {
		t.Fatalf("after 4097 names the cache holds %d", n)
	}
	if _, err := p.resolve(ctx, "one-more.example"); err != nil {
		t.Fatal(err)
	}
	if n := len(p.cache); n != 1 {
		t.Fatalf("after the 4098th name the cache holds %d, want it to have started again", n)
	}
	if n := len(dns.asked); n != 4098 {
		t.Fatalf("the resolver was asked %d times", n)
	}
}

// ctxResolver reports how long the lookup it was given may take.
type ctxResolver struct{ remaining time.Duration }

func (r *ctxResolver) LookupIPAddr(ctx context.Context, _ string) ([]net.IPAddr, error) {
	if d, ok := ctx.Deadline(); ok {
		r.remaining = time.Until(d)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ipAddrs("93.184.216.34"), nil
}

func TestALookupGetsFiveSecondsToAnswer(t *testing.T) {
	r := &ctxResolver{}
	p := newPolicy(t, nil).WithResolver(r)
	if _, err := p.resolve(context.Background(), "slow.example"); err != nil {
		t.Fatal(err)
	}
	if r.remaining <= 4*time.Second || r.remaining > 5*time.Second {
		t.Fatalf("the lookup had %s to answer, want 5 seconds", r.remaining)
	}
}

func TestAnErrorHoldsAtMostTwoHundredCharactersOfTheUrl(t *testing.T) {
	for n, want := range map[int]int{0: 0, 1: 1, 199: 199, 200: 200, 201: 203, 5000: 203} {
		got := truncate(strings.Repeat("a", n))
		if len(got) != want {
			t.Errorf("truncate of %d characters is %d long, want %d", n, len(got), want)
		}
		if n > 200 && !strings.HasSuffix(got, "...") {
			t.Errorf("truncate of %d characters does not say that it is cut: %q", n, got[len(got)-5:])
		}
		if n <= 200 && strings.HasSuffix(got, "...") {
			t.Errorf("truncate of %d characters was cut", n)
		}
	}
}

func TestACallbackIsHeldToItsOwnListWhenThereIsOne(t *testing.T) {
	p := newPolicy(t, nil)
	ctx := context.Background()
	list := []string{"hooks.example.com", "*.partner.example", "127.0.0.1"}
	for _, raw := range []string{
		"https://hooks.example.com/notify",
		"https://HOOKS.example.com:8443/notify?x=1",
		"https://a.partner.example/",
		"https://deep.a.partner.example/",
		"https://partner.example/", // *.partner.example names the domain itself too
		"http://127.0.0.1:9000/",   // the list decides: it may name what the policy would refuse
		"http://2130706433/",       // and a host is read the way a browser reads it
		"https://hooks.example.com./notify",
	} {
		if err := p.CheckCallback(ctx, raw, list); err != nil {
			t.Errorf("%s should be allowed by the list: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"https://example.com/",
		"https://evil.example/",
		"https://hooks.example.com.evil.example/",
		"http://127.0.0.2/",
	} {
		err := p.CheckCallback(ctx, raw, list)
		if kindOf(err) != "callback" {
			t.Errorf("%s: err = %v, want a denial of kind callback", raw, err)
		}
	}
	for _, raw := range []string{"http://[::1", "http://exa mple.com/", "http://%zz/", "://"} {
		if err := p.CheckCallback(ctx, raw, list); err == nil {
			t.Errorf("%q was allowed", raw)
		}
	}
	if err := p.CheckCallback(ctx, "https://hooks.example.com/", []string{"HOOKS.EXAMPLE.COM"}); err != nil {
		t.Errorf("a list in capitals: %v", err)
	}
}

func TestACallbackWithoutAListOfItsOwnIsHeldToThePolicy(t *testing.T) {
	p := newPolicy(t, nil)
	ctx := context.Background()
	for _, list := range [][]string{nil, {}} {
		if err := p.CheckCallback(ctx, "https://example.com/hook", list); err != nil {
			t.Errorf("a public host with the list %#v: %v", list, err)
		}
		if err := p.CheckCallback(ctx, "http://127.0.0.1/hook", list); kindOf(err) != "private_network" {
			t.Errorf("a loopback host with the list %#v: %v", list, err)
		}
		if err := p.CheckCallback(ctx, "http://internal.corp/hook", list); kindOf(err) != "private_network" {
			t.Errorf("a private host with the list %#v: %v", list, err)
		}
	}
}

func TestGlob(t *testing.T) {
	for _, tc := range []struct {
		pattern, s string
		want       bool
	}{
		{"", "anything", true},
		{"", "", true},
		{"*", "anything", true},
		{"*", "", true},
		{"abc", "abc", true},
		{"abc", "abd", false},
		{"abc", "ab", false},
		{"ab", "abc", false},
		{"abc", "ABC", false},
		{"a?c", "abc", true},
		{"a?c", "ac", false},
		{"a?c", "abbc", false},
		{"???", "abc", true},
		{"???", "ab", false},
		{"a*", "a", true},
		{"a*", "abc", true},
		{"a*", "ba", false},
		{"*c", "c", true},
		{"*c", "abc", true},
		{"*c", "cb", false},
		{"a*c", "ac", true},
		{"a*c", "aXXXc", true},
		{"a*c", "aXXXcX", false},
		{"**", "x", true},
		{"a**c", "abc", true},
		{"*a*b*c*", "xxaxxbxxcxx", true},
		{"*a*b*c*", "xxaxxcxxbxx", false},
		{"a*b*c", "aXbYc", true},
		{"a*b*c", "aXbY", false},
		{"*ab", "aab", true},
		{"*ab", "abab", true},
		{"*abc", "ababc", true}, // a star has to try again from the next character
		{"*a?c", "xxabc", true},
		{"a*?", "a", false},
		{"a*?", "ab", true},
		{"abc*", "abc", true},
		{"abc**", "abc", true},
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "example.com", false},
		{"CN=*", "CN=client-1", true},
	} {
		if got := Glob(tc.pattern, tc.s); got != tc.want {
			t.Errorf("Glob(%q, %q) = %v, want %v", tc.pattern, tc.s, got, tc.want)
		}
	}
}

func TestGlobGivesUpOnWhatIsTooLarge(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	if !Glob(long(4096), long(4096)) {
		t.Error("a pattern of 4096 characters is the longest that is read")
	}
	if Glob(long(4097), long(4097)) {
		t.Error("a pattern of 4097 characters matched")
	}
	if !Glob("a*", "a"+strings.Repeat("b", 65535)) {
		t.Error("a string of 65536 characters is the longest that is read")
	}
	if Glob("a*", "a"+strings.Repeat("b", 65536)) {
		t.Error("a string of 65537 characters matched")
	}
	// What is too large never matches, even a pattern that matches everything else, except the two that match all.
	if !Glob("*", long(70000)) || !Glob("", long(70000)) {
		t.Error("the patterns that match everything are decided before the length is")
	}
}

// A pattern made to take exponential time on a backtracking matcher takes linear time here: it has to answer.
func TestGlobDoesNotBacktrackWithoutEnd(t *testing.T) {
	pattern := strings.Repeat("a*", 40) + "b"
	s := strings.Repeat("a", 2000)
	done := make(chan bool, 1)
	go func() { done <- Glob(pattern, s) }()
	select {
	case got := <-done:
		if got {
			t.Fatal("matched")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not answer")
	}
}
