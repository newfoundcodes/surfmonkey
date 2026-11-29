package urlpolicy

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// Every range of addresses that the policy keeps a browser away from has two edges, and a range that is one address
// too wide or too narrow at either of them is a hole or a false alarm. The address on each side of every edge is
// here, with the label that the denial carries.
func TestEveryBlockedRangeIsBlockedUpToItsEdges(t *testing.T) {
	cases := []struct{ ip, want string }{
		// 0.0.0.0/8: the address itself is the unspecified one
		{"0.0.0.0", "unspecified"}, {"0.0.0.1", "this-network"}, {"0.255.255.255", "this-network"}, {"1.0.0.0", ""},
		// 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16
		{"9.255.255.255", ""}, {"10.0.0.0", "private"}, {"10.255.255.255", "private"}, {"11.0.0.0", ""},
		{"172.15.255.255", ""}, {"172.16.0.0", "private"}, {"172.31.255.255", "private"}, {"172.32.0.0", ""},
		{"192.167.255.255", ""}, {"192.168.0.0", "private"}, {"192.168.255.255", "private"}, {"192.169.0.0", ""},
		// 100.64.0.0/10, the shared address space of carriers
		{"100.63.255.255", ""}, {"100.64.0.0", "shared-address-space"}, {"100.127.255.255", "shared-address-space"}, {"100.128.0.0", ""},
		// 127.0.0.0/8
		{"126.255.255.255", ""}, {"127.0.0.0", "loopback"}, {"127.255.255.255", "loopback"}, {"128.0.0.0", ""},
		// 169.254.0.0/16
		{"169.253.255.255", ""}, {"169.254.0.0", "link-local"}, {"169.254.255.255", "link-local"}, {"169.255.0.0", ""},
		// 192.0.0.0/24
		{"191.255.255.255", ""}, {"192.0.0.0", "ietf-protocol"}, {"192.0.0.255", "ietf-protocol"}, {"192.0.1.0", ""},
		// 198.18.0.0/15
		{"198.17.255.255", ""}, {"198.18.0.0", "benchmarking"}, {"198.19.255.255", "benchmarking"}, {"198.20.0.0", ""},
		// 224.0.0.0/4: the local network control block is link-local, the rest is multicast, 240.0.0.0/4 is reserved
		{"223.255.255.255", ""}, {"224.0.0.0", "link-local"}, {"224.0.0.255", "link-local"}, {"224.0.1.0", "multicast"},
		{"239.255.255.255", "multicast"}, {"240.0.0.0", "reserved"}, {"255.255.255.254", "reserved"}, {"255.255.255.255", "reserved"},
		// IPv6
		{"::", "unspecified"}, {"::1", "loopback"}, {"::2", ""},
		{"fe7f:ffff:ffff:ffff:ffff:ffff:ffff:ffff", ""}, {"fe80::", "link-local"}, {"febf:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "link-local"}, {"fec0::", ""},
		{"fbff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", ""}, {"fc00::", "private"}, {"fdff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "private"}, {"fe00::", ""},
		{"ff01::1", "multicast"}, {"ff02::1", "link-local"}, {"ff05::1", "multicast"}, {"ff0e::1", "multicast"},
		{"2001:db7:ffff:ffff:ffff:ffff:ffff:ffff", ""}, {"2001:db8::", "documentation"}, {"2001:db8:ffff:ffff:ffff:ffff:ffff:ffff", "documentation"}, {"2001:db9::", ""},
		{"2101:db8::", ""}, {"2000:db8::", ""}, {"2001:eb8::", ""}, {"2001:d08::", ""},
		{"2606:4700::1111", ""}, {"2a00:1450:4001::", ""},
		// an IPv4 address in an IPv6 one is the IPv4 address
		{"::ffff:0.0.0.0", "unspecified"}, {"::ffff:10.0.0.1", "private"}, {"::ffff:127.0.0.1", "loopback"}, {"::ffff:93.184.216.34", ""},
		// the translation prefix 64:ff9b::/96 carries an IPv4 address, and is as private as that address is
		{"64:ff9b::a00:1", "nat64-private"}, {"64:ff9b::7f00:1", "nat64-loopback"}, {"64:ff9b::a9fe:a9fe", "nat64-link-local"},
		{"64:ff9b::6440:1", "nat64-shared-address-space"}, {"64:ff9b::ffff:ffff", "nat64-reserved"}, {"64:ff9b::808:808", ""},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("%q is not an address", tc.ip)
		}
		if got := privateReason(ip); got != tc.want {
			t.Errorf("privateReason(%s) = %q, want %q", tc.ip, got, tc.want)
		}
		// An IPv4 address is as often held in four bytes as in sixteen, and is the same address.
		if v4 := ip.To4(); v4 != nil && !strings.Contains(tc.ip, ":") {
			if got := privateReason(v4); got != tc.want {
				t.Errorf("privateReason(%s as four bytes) = %q, want %q", tc.ip, got, tc.want)
			}
		}
	}
}

// Only the first 96 bits are the translation prefix: a bit set anywhere in the 64 before the IPv4 address, or in the
// four bytes of the prefix, makes it another address.
func TestOnlyTheTranslationPrefixCarriesAnIPv4Address(t *testing.T) {
	carries := net.ParseIP("64:ff9b::a00:1")
	if v4 := nat64Embedded(carries); v4 == nil || !v4.Equal(net.IPv4(10, 0, 0, 1)) {
		t.Fatalf("nat64Embedded(64:ff9b::a00:1) = %v", v4)
	}
	for i := 0; i < 12; i++ {
		ip := net.ParseIP("64:ff9b::a00:1")
		ip[i] ^= 0x01
		if v4 := nat64Embedded(ip); v4 != nil {
			t.Errorf("byte %d of the prefix changed and the address still carries %v", i, v4)
		}
		if got := privateReason(ip); got != "" {
			t.Errorf("byte %d of the prefix changed and the address is %q", i, got)
		}
	}
	for i := 12; i < 16; i++ {
		ip := net.ParseIP("64:ff9b::a00:1")
		ip[i] = 0xff
		if nat64Embedded(ip) == nil {
			t.Errorf("byte %d is part of the IPv4 address and the prefix is not", i)
		}
	}
	if nat64Embedded(net.IP{10, 0, 0, 1}) != nil || nat64Embedded(net.ParseIP("10.0.0.1")) != nil || nat64Embedded(nil) != nil {
		t.Error("an IPv4 address carries no address")
	}
	if nat64Embedded(net.ParseIP("::ffff:10.0.0.1")) != nil {
		t.Error("an IPv4 address in an IPv6 one carries no other")
	}
}

func TestAnIPv4NumberIsReadInTheRadixItIsWrittenIn(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want uint64
		ok   bool
	}{
		{"0", 0, true}, {"00", 0, true}, {"9", 9, true}, {"255", 255, true}, {"4294967295", 4294967295, true},
		{"07", 7, true}, {"010", 8, true}, {"0377", 255, true}, {"0400", 256, true},
		{"0x", 0, true}, {"0X", 0, true}, {"0x0", 0, true}, {"0x1f", 31, true}, {"0X1F", 31, true}, {"0xff", 255, true},
		{"", 0, false}, {"08", 0, false}, {"09", 0, false}, {"0x1g", 0, false}, {"0xg", 0, false}, {"1a", 0, false}, {"-1", 0, false},
		{"+1", 0, false}, {"1_000", 0, false}, {"x1", 0, false}, {"18446744073709551616", 0, false},
	} {
		got, err := parseIPv4Number(tc.in)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("parseIPv4Number(%q) = %d, %v; want %d, ok = %v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

func TestAnUnknownSchemeIsDeniedAndAnAllowedOneIsNot(t *testing.T) {
	ctx := context.Background()
	p := newPolicy(t, nil)
	for _, raw := range []string{"gopher://example.com/", "mailto:a@example.com", "tel:+15555550100", "ssh://example.com/", "irc://example.com/", "sftp://example.com/", "x-unknown://example.com/"} {
		err := p.Check(ctx, raw)
		if kindOf(err) != "scheme" {
			t.Errorf("%s: err = %v, want a denial of kind scheme", raw, err)
			continue
		}
		scheme := strings.ToLower(raw[:strings.IndexAny(raw, ":")])
		if want := "scheme " + scheme + " is not allowed"; !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q does not say %q", raw, err, want)
		}
	}
	for _, raw := range []string{"HTTP://example.com/", "Https://example.com/"} {
		if err := p.Check(ctx, raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	// What the list names is allowed, the dangerous ones too, and what it leaves out is not, the usual ones too.
	only := newPolicy(t, func(c *config.URLPolicyConfig) { c.AllowedSchemes = []string{"HTTPS", "ftp"} })
	for raw, ok := range map[string]bool{
		"https://example.com/": true, "ftp://example.com/": true, "FTP://example.com/": true,
		"http://example.com/": false, "ws://example.com/": false, "gopher://example.com/": false,
	} {
		if err := only.Check(ctx, raw); (err == nil) != ok {
			t.Errorf("%s: err = %v, want allowed = %v", raw, err, ok)
		}
	}
	// A URL with no host, whatever its scheme, is told apart from one with a host that is not allowed.
	if err := p.Check(ctx, "http:///path"); kindOf(err) != "no_host" {
		t.Errorf("http:///path: %v", err)
	}
}

func TestAListOfHostsIsMatchedAgainstTheHostTheBrowserReads(t *testing.T) {
	for _, tc := range []struct {
		patterns []string
		host     string
		want     bool
	}{
		{nil, "anything", true},
		{[]string{}, "anything", true},
		{[]string{"example.com"}, "example.com", true},
		{[]string{"example.com"}, "EXAMPLE.com", true},
		{[]string{"example.com"}, "  example.com  ", true},
		{[]string{"example.com"}, "example.com.", true},
		{[]string{"example.com"}, "example.org", false},
		{[]string{"example.com"}, "bücher.example", false},
		{[]string{"bücher.example"}, "xn--bcher-kva.example", true},
		{[]string{"xn--bcher-kva.example"}, "BÜCHER.example", true},
		{[]string{"127.0.0.1"}, "2130706433", true},
		{[]string{"127.0.0.1"}, "0x7f.1", true},
		{[]string{"127.0.0.1"}, "127.0.0.2", false},
		{[]string{"10.0.0.0/8"}, "10.9.9.9", true},
		{[]string{"10.0.0.0/8"}, "0xa.1", true},
		{[]string{"10.0.0.0/8"}, "11.9.9.9", false},
		{[]string{"other.org", "*.example.com"}, "a.example.com", true},
		{[]string{"other.org", "*.example.com"}, "example.com", true},
		{[]string{"other.org", "*.example.com"}, "example.org", false},
		{[]string{"a.example", "b.example", "c.example"}, "d.example", false},
		{[]string{"*"}, "whatever.example", true},
	} {
		if got := HostAllowed(tc.patterns, tc.host); got != tc.want {
			t.Errorf("HostAllowed(%q, %q) = %v, want %v", tc.patterns, tc.host, got, tc.want)
		}
	}
	// A host that cannot be read is matched as it is written, in lower case, and not as the address it looks like.
	if !HostAllowed([]string{"1.2.3.256"}, "1.2.3.256") || !HostAllowed([]string{"a_b.example"}, "A_B.example") {
		t.Error("a host that cannot be read is matched as written")
	}
}

func TestCheckHostsHoldsAURLToTheListOfAKey(t *testing.T) {
	list := []string{"example.com", "*.partner.example"}
	count := func(kind string) int64 { return New(config.Default().Security.URLPolicy).Denials()[kind] }

	for _, raw := range []string{
		"https://example.com/", "https://EXAMPLE.com:8443/x?y=1", "https://example.com./", "https://api.partner.example/x",
		"https://partner.example/", " https://example.com/ ",
		"about:blank", "data:text/html,<p>hi</p>", // no host, no host to restrict
	} {
		if err := CheckHosts(raw, list); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}

	before := count("key_allow_list")
	for _, raw := range []string{"https://other.org/", "https://example.com.evil.example/", "https://partner.example.evil/", "http://127.0.0.1/", "http://2130706433/"} {
		err := CheckHosts(raw, list)
		if kindOf(err) != "key_allow_list" {
			t.Errorf("%s: err = %v, want a denial of kind key_allow_list", raw, err)
		}
	}
	if got := count("key_allow_list") - before; got != 5 {
		t.Errorf("five denials were counted as %d", got)
	}

	before = count("malformed")
	for _, raw := range []string{"http://[::1", "http://1.2.3.256/", "http://%zz/", "http://a\x80b/"} {
		err := CheckHosts(raw, list)
		if kindOf(err) != "malformed" {
			t.Errorf("%q: err = %v, want a denial of kind malformed", raw, err)
		}
	}
	if got := count("malformed") - before; got != 4 {
		t.Errorf("four malformed URLs were counted as %d", got)
	}

	// Without a list there is nothing to hold a URL to, whatever the URL is.
	for _, list := range [][]string{nil, {}} {
		for _, raw := range []string{"https://other.org/", "http://[::1", "not a url", ""} {
			if err := CheckHosts(raw, list); err != nil {
				t.Errorf("%q with the list %#v: %v", raw, list, err)
			}
		}
	}
}

func TestAHostPatternIsReadTheWayItIsWritten(t *testing.T) {
	for _, tc := range []struct {
		pattern, host string
		want          bool
	}{
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "a.b.example.com", true},
		{"*.example.com", "example.com", true},
		{"*.example.com", "aexample.com", false},
		{"*.example.com", "example.com.evil", false},
		{"*.Example.COM.", "a.example.com", true},
		{"ex?mple.com", "example.com", true},
		{"ex?mple.com", "exmple.com", false},
		{"", "x", false},
		{"   ", "x", false},
		{".", "x", false},
		{"*", "", true},
		{"10.0.0.0/8", "10.0.0.1", true},
		{"10.0.0.0/8", "10.255.255.255", true},
		{"10.0.0.0/8", "11.0.0.0", false},
		{"10.0.0.0/8", "example.com", false},
		{"0.0.0.0/0", "8.8.8.8", true},
		{"2001:db8::/32", "2001:db8::1", true},
		{"2001:db8::/32", "2001:db9::1", false},
		// an address of the translation prefix is the address that it carries, whichever range names it
		{"10.0.0.0/8", "64:ff9b::a00:1", true},
		{"10.0.0.0/8", "64:ff9b::808:808", false},
		{"64:ff9b::/96", "64:ff9b::808:808", true},
		{"example.com", "example.com", true},
		{"example.com", "example.org", false},
	} {
		if got := hostMatch(tc.pattern, tc.host); got != tc.want {
			t.Errorf("hostMatch(%q, %q) = %v, want %v", tc.pattern, tc.host, got, tc.want)
		}
	}
}

func TestThePolicyThatAllowsEverythingSaysSo(t *testing.T) {
	open := func(c *config.URLPolicyConfig) {
		c.BlockPrivateNetworks = false
		c.AllowedHosts, c.DeniedHosts = nil, nil
		c.AllowFileURLs, c.AllowDataURLs = true, true
	}
	if !newPolicy(t, open).Permissive() {
		t.Fatal("a policy with nothing to hold a URL to is permissive")
	}
	if newPolicy(t, nil).Permissive() {
		t.Error("the default policy is not permissive")
	}
	for name, undo := range map[string]func(*config.URLPolicyConfig){
		"blocks private networks": func(c *config.URLPolicyConfig) { c.BlockPrivateNetworks = true },
		"has a list of hosts":     func(c *config.URLPolicyConfig) { c.AllowedHosts = []string{"example.com"} },
		"has a list of denials":   func(c *config.URLPolicyConfig) { c.DeniedHosts = []string{"example.com"} },
		"blocks file urls":        func(c *config.URLPolicyConfig) { c.AllowFileURLs = false },
		"blocks data urls":        func(c *config.URLPolicyConfig) { c.AllowDataURLs = false },
	} {
		p := newPolicy(t, func(c *config.URLPolicyConfig) { open(c); undo(c) })
		if p.Permissive() {
			t.Errorf("a policy that %s is permissive", name)
		}
	}
}
