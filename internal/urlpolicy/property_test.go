package urlpolicy

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// These tests state what the policy has to hold for every spelling of a host and every answer of a resolver,
// and check it on a few thousand generated cases (the generator is seeded, so a failure replays). The statement
// they share: the policy decides on the host that the browser connects to, not on the text of the URL. A browser
// reads the host the way the URL standard says: 2130706433, 0x7f.1 and 127.000.000.001 are all 127.0.0.1, a
// fullwidth １２７．０．０．１ is too, and a name in Unicode is the name in Punycode.

// answers is a resolver that is told what to say and remembers what it was asked.
type answers struct {
	mu    sync.Mutex
	reply func(host string) ([]net.IPAddr, error)
	asked []string
}

func (a *answers) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	a.mu.Lock()
	a.asked = append(a.asked, host)
	a.mu.Unlock()
	return a.reply(host)
}

func ipAddrs(ips ...string) []net.IPAddr {
	out := make([]net.IPAddr, 0, len(ips))
	for _, s := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	return out
}

// A resolver that knows every name: a wildcard record, or a search domain that has one. What the policy does with
// a host that only the browser reads as an address has to hold even then.
func wildcardDNS() *answers {
	return &answers{reply: func(string) ([]net.IPAddr, error) { return ipAddrs("93.184.216.34"), nil }}
}

func silentDNS() *answers {
	return &answers{reply: func(string) ([]net.IPAddr, error) { return nil, errors.New("no such host") }}
}

// variants are the settings that a deployment mixes: the default, a policy that lets loopback through, and one
// that has no private-network block but a deny list of CIDR ranges.
func variants() map[string]func(*config.URLPolicyConfig) {
	return map[string]func(*config.URLPolicyConfig){
		"default":         func(*config.URLPolicyConfig) {},
		"allow localhost": func(c *config.URLPolicyConfig) { c.AllowLocalhost = true },
		"deny list of ranges": func(c *config.URLPolicyConfig) {
			c.BlockPrivateNetworks = false
			c.DeniedHosts = []string{"10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16"}
		},
	}
}

func allowed(p *Policy, raw string) bool { return p.Check(context.Background(), raw) == nil }

// --- IP literal forms ---

type ipv4 [4]byte

func (a ipv4) String() string { return fmt.Sprintf("%d.%d.%d.%d", a[0], a[1], a[2], a[3]) }

func (a ipv4) number() uint32 {
	return uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
}

// A choice of addresses that is full of the ones that matter: the edges of each blocked range, inside and outside.
func randomIPv4(rng *rand.Rand) ipv4 {
	edges := []ipv4{
		{127, 0, 0, 1}, {127, 255, 255, 254}, {10, 0, 0, 0}, {10, 255, 255, 255}, {172, 16, 0, 1}, {172, 31, 255, 255}, {172, 15, 255, 255}, {172, 32, 0, 0},
		{192, 168, 0, 1}, {169, 254, 169, 254}, {100, 64, 0, 1}, {100, 127, 255, 255}, {100, 63, 255, 255}, {100, 128, 0, 0}, {0, 0, 0, 0}, {0, 1, 2, 3},
		{192, 0, 0, 8}, {198, 18, 0, 1}, {198, 19, 255, 255}, {198, 20, 0, 0}, {224, 0, 0, 1}, {239, 255, 255, 250}, {240, 0, 0, 1}, {255, 255, 255, 255},
		{8, 8, 8, 8}, {93, 184, 216, 34}, {1, 1, 1, 1}, {8, 0, 0, 1}, {11, 0, 0, 1},
	}
	if rng.Intn(3) == 0 {
		return edges[rng.Intn(len(edges))]
	}
	return ipv4{byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256))}
}

// number writes v the way a URL may: in decimal, in hex after 0x, in octal after a 0, with leading zeros where the
// radix allows them.
func number(rng *rand.Rand, v uint32) string {
	switch rng.Intn(3) {
	case 0:
		return strconv.FormatUint(uint64(v), 10)
	case 1:
		s := strconv.FormatUint(uint64(v), 16)
		if rng.Intn(2) == 0 {
			s = strings.ToUpper(s)
		}
		for rng.Intn(4) == 0 {
			s = "0" + s
		}
		if rng.Intn(2) == 0 {
			return "0x" + s
		}
		return "0X" + s
	default:
		s := "0" + strconv.FormatUint(uint64(v), 8)
		for rng.Intn(4) == 0 {
			s = "0" + s
		}
		return s
	}
}

// spellIPv4 writes an address as 1, 2, 3 or 4 numbers, as the standard allows: the last number stands for all the
// bytes that are left.
func spellIPv4(rng *rand.Rand, a ipv4) string {
	n := a.number()
	var parts []uint32
	switch rng.Intn(4) {
	case 0:
		parts = []uint32{n}
	case 1:
		parts = []uint32{uint32(a[0]), n & 0xFFFFFF}
	case 2:
		parts = []uint32{uint32(a[0]), uint32(a[1]), n & 0xFFFF}
	default:
		parts = []uint32{uint32(a[0]), uint32(a[1]), uint32(a[2]), uint32(a[3])}
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = number(rng, p)
	}
	s := strings.Join(out, ".")
	if rng.Intn(4) == 0 {
		s += "."
	}
	return s
}

// lookalike rewrites a spelling with the characters that a browser folds back to ASCII: fullwidth digits and
// letters, the dots of other scripts, circled and superscript digits, and characters that are dropped.
func lookalike(rng *rand.Rand, s string) string {
	var b strings.Builder
	for _, r := range s {
		if rng.Intn(5) == 0 {
			b.WriteRune('\u00ad') // a soft hyphen is not part of the name
		}
		switch {
		case r >= '0' && r <= '9' && rng.Intn(2) == 0:
			b.WriteRune('０' + (r - '0'))
		case r >= '0' && r <= '9' && rng.Intn(6) == 0 && r != '0':
			b.WriteRune('①' + (r - '1')) // circled 1 to 9
		case r == '.':
			b.WriteRune([]rune{'.', '。', '．', '｡'}[rng.Intn(4)])
		case r >= 'a' && r <= 'z' && rng.Intn(2) == 0:
			b.WriteRune('ａ' + (r - 'a'))
		case r >= 'A' && r <= 'Z' && rng.Intn(2) == 0:
			b.WriteRune('Ａ' + (r - 'A'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestAnAddressIsJudgedByTheAddressItNames(t *testing.T) {
	for name, mutate := range variants() {
		for dns, resolver := range map[string]func() *answers{"a resolver that knows every name": wildcardDNS, "a resolver that knows none": silentDNS} {
			t.Run(name+"/"+dns, func(t *testing.T) {
				cfg := config.Default().Security.URLPolicy
				mutate(&cfg)
				p := New(cfg).WithResolver(resolver())
				rng := rand.New(rand.NewSource(1))
				for i := 0; i < 4000; i++ {
					a := randomIPv4(rng)
					spelling := spellIPv4(rng, a)
					if rng.Intn(3) == 0 {
						spelling = lookalike(rng, spelling)
					}
					want := allowed(p, "http://"+a.String()+"/")
					for _, shape := range []string{"http://%s/", "https://%s:8443/a?b=c#d", "http://%s"} {
						raw := fmt.Sprintf(shape, spelling)
						if got := allowed(p, raw); got != want {
							t.Fatalf("%q is %s, and it is %s: %s is %s", raw, verdict(got), a, a, verdict(want))
						}
					}
				}
			})
		}
	}
}

func verdict(ok bool) string {
	if ok {
		return "allowed"
	}
	return "denied"
}

// An address that is private in IPv4 is private in the IPv6 notations that carry it.
func TestAnIPv4AddressInIPv6IsJudgedByTheIPv4Address(t *testing.T) {
	for name, mutate := range variants() {
		t.Run(name, func(t *testing.T) {
			cfg := config.Default().Security.URLPolicy
			mutate(&cfg)
			p := New(cfg).WithResolver(wildcardDNS())
			rng := rand.New(rand.NewSource(2))
			for i := 0; i < 2000; i++ {
				a := randomIPv4(rng)
				hi, lo := uint16(a[0])<<8|uint16(a[1]), uint16(a[2])<<8|uint16(a[3])
				spellings := []string{
					fmt.Sprintf("[::ffff:%s]", a),
					fmt.Sprintf("[::FFFF:%x:%x]", hi, lo),
					fmt.Sprintf("[0:0:0:0:0:ffff:%x:%x]", hi, lo),
					fmt.Sprintf("[0000:0000:0000:0000:0000:ffff:%04x:%04x]", hi, lo),
					fmt.Sprintf("[64:ff9b::%s]", a),
					fmt.Sprintf("[64:ff9b::%x:%x]", hi, lo),
				}
				want := allowed(p, "http://"+a.String()+"/")
				for _, s := range spellings {
					got := allowed(p, "http://"+s+"/")
					switch {
					case strings.HasPrefix(s, "[64:ff9b"):
						// An address of the NAT64 prefix is not the address that it carries (a policy that lets
						// loopback through does not let the gateway of a network through), but it is never
						// let through when the address that it carries is not.
						if got && !want {
							t.Fatalf("http://%s/ is allowed, and %s is denied", s, a)
						}
					case got != want:
						t.Fatalf("http://%s/ is %s, and %s is %s", s, verdict(got), a, verdict(want))
					}
				}
			}
		})
	}
}

// --- names in Unicode ---

// Each line is one host in the spellings that a browser reads as that host.
var spellingsOfHosts = [][]string{
	{"example.org", "EXAMPLE.ORG", "Example.Org", "example.org.", "ｅｘａｍｐｌｅ.org", "example。org", "example．org", "example｡org", "exa\u00admple.org", "ⓔⓧⓐⓜⓟⓛⓔ.org", "ｅxample.ｏrg"},
	{"münchen.de", "MÜNCHEN.DE", "mu\u0308nchen.de", "xn--mnchen-3ya.de", "XN--MNCHEN-3YA.DE", "münchen。de", "ｍünchen.de", "xn--mnchen-3ya.de."},
	{"日本語.jp", "xn--wgv71a119e.jp", "日本語。jp", "日本語.jp.", "日本語．ｊｐ", "XN--WGV71A119E.JP"},
	{"faß.de", "xn--fa-hia.de", "faß。de", "FAß.DE", "FAẞ.DE", "faẞ.de"},
	{"localhost", "LOCALHOST", "localhost.", "ｌｏｃａｌｈｏｓｔ", "localhost。", "ⓛⓞⓒⓐⓛⓗⓞⓢⓣ", "local\u00adhost"},
}

func TestEverySpellingOfAHostIsMatchedByAListOfItsSpellings(t *testing.T) {
	for _, spellings := range spellingsOfHosts[:4] {
		for _, listed := range spellings {
			for _, asked := range spellings {
				deny := New(func() config.URLPolicyConfig {
					c := config.Default().Security.URLPolicy
					c.BlockPrivateNetworks = false
					c.DeniedHosts = []string{listed}
					return c
				}())
				if allowed(deny, "http://"+asked+"/") {
					t.Errorf("denied hosts [%q] let http://%s/ through, and that is the same host", listed, asked)
				}
				allow := New(func() config.URLPolicyConfig {
					c := config.Default().Security.URLPolicy
					c.BlockPrivateNetworks = false
					c.AllowedHosts = []string{listed}
					return c
				}())
				if !allowed(allow, "http://"+asked+"/") {
					t.Errorf("allowed hosts [%q] refused http://%s/, and that is the same host", listed, asked)
				}
				// A pattern with a wildcard, in the spelling of the listed host.
				wild := New(func() config.URLPolicyConfig {
					c := config.Default().Security.URLPolicy
					c.BlockPrivateNetworks = false
					c.DeniedHosts = []string{"*." + strings.TrimSuffix(listed, ".")}
					return c
				}())
				if allowed(wild, "http://www."+strings.TrimSuffix(asked, ".")+"/") {
					t.Errorf("denied hosts [*.%s] let http://www.%s/ through", strings.TrimSuffix(listed, "."), strings.TrimSuffix(asked, "."))
				}
			}
		}
	}
}

// Hosts that are not the same host stay apart: a list that names one does not name the other.
func TestDifferentHostsAreNotMatchedByEachOther(t *testing.T) {
	cfg := config.Default().Security.URLPolicy
	cfg.BlockPrivateNetworks = false
	for i, a := range spellingsOfHosts[:4] {
		for j, b := range spellingsOfHosts[:4] {
			if i == j {
				continue
			}
			cfg.DeniedHosts = []string{a[0]}
			p := New(cfg)
			for _, s := range b {
				if !allowed(p, "http://"+s+"/") {
					t.Errorf("denied hosts [%q] stopped http://%s/, which is another host", a[0], s)
				}
			}
		}
	}
	// ß is not ss for the browsers of today: the two are different hosts.
	cfg.DeniedHosts = []string{"fass.de"}
	if p := New(cfg); !allowed(p, "http://faß.de/") {
		t.Error("faß.de was taken for fass.de")
	}
}

func TestEverySpellingOfLocalhostIsLocalhost(t *testing.T) {
	for _, mutate := range []func(*config.URLPolicyConfig){func(*config.URLPolicyConfig) {}} {
		cfg := config.Default().Security.URLPolicy
		mutate(&cfg)
		p := New(cfg).WithResolver(wildcardDNS())
		for _, s := range spellingsOfHosts[4] {
			if allowed(p, "http://"+s+":3000/") {
				t.Errorf("http://%s:3000/ is localhost and was let through", s)
			}
			if allowed(p, "http://"+s+".localhost/") && strings.TrimSuffix(s, ".") == "localhost" {
				t.Errorf("http://%s.localhost/ was let through", s)
			}
		}
	}
	cfg := config.Default().Security.URLPolicy
	cfg.AllowLocalhost = true
	p := New(cfg).WithResolver(wildcardDNS())
	for _, s := range spellingsOfHosts[4] {
		if !allowed(p, "http://"+s+":3000/") {
			t.Errorf("localhost is allowed, and http://%s:3000/ is localhost", s)
		}
	}
}

// What the policy asks a resolver about is a name in the form that a resolver reads: ASCII, in lower case, and not
// an address that the browser would not look up.
func TestTheResolverIsOnlyAskedAboutNames(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	r := wildcardDNS()
	p := New(config.Default().Security.URLPolicy).WithResolver(r)
	var hosts []string
	for _, spellings := range spellingsOfHosts {
		hosts = append(hosts, spellings...)
	}
	for i := 0; i < 500; i++ {
		hosts = append(hosts, spellIPv4(rng, randomIPv4(rng)), lookalike(rng, spellIPv4(rng, randomIPv4(rng))))
	}
	for _, h := range hosts {
		_ = allowed(p, "http://"+h+"/")
	}
	for _, asked := range r.asked {
		if !isCanonicalName(asked) {
			t.Errorf("the resolver was asked about %q, which is not a name in its canonical form", asked)
		}
	}
}

// isCanonicalName reports whether s is a name that needs no reading: lower case ASCII, no trailing dot and not
// something that a browser reads as an address.
func isCanonicalName(s string) bool {
	if s == "" || s != strings.ToLower(s) || strings.HasSuffix(s, ".") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] <= ' ' {
			return false
		}
	}
	return !endsInNumber(s)
}

// --- rebinding ---

// An answer is trusted for thirty seconds and no longer, whatever the name was spelled like when it was asked.
// A name that answers with a public address and later with a private one (DNS rebinding) is let through for
// the time that the first answer is kept, and refused from then on; and an answer that has no address in it is
// not one to let through.
func TestAnAnswerIsTrustedForThirtySecondsAtMost(t *testing.T) {
	pool := [][]string{{"93.184.216.34"}, {"2606:4700::1"}, {"10.0.0.5"}, {"127.0.0.1"}, {"93.184.216.34", "192.168.1.1"}, {"fd00::1"}, {"169.254.169.254"}, {}, nil}
	isPublic := func(ips []string) bool {
		if len(ips) == 0 {
			return false
		}
		for _, s := range ips {
			if privateReason(net.ParseIP(s)) != "" {
				return false
			}
		}
		return true
	}
	spellings := spellingsOfHosts[0]
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		clock := time.Unix(1_700_000_000, 0)
		var current []string // what the name resolves to right now; nil is a failure to resolve
		res := &answers{reply: func(host string) ([]net.IPAddr, error) {
			if current == nil {
				return nil, errors.New("no such host")
			}
			return ipAddrs(current...), nil
		}}
		p := New(config.Default().Security.URLPolicy).WithResolver(res)
		p.now = func() time.Time { return clock }
		var trusted []string
		var fetched time.Time
		kept := false // an answer is held
		current = pool[rng.Intn(len(pool))]
		for step := 0; step < 60; step++ {
			if rng.Intn(3) == 0 {
				current = pool[rng.Intn(len(pool))]
			}
			clock = clock.Add(time.Duration(rng.Intn(18000)) * time.Millisecond)
			if !kept || !clock.Before(fetched.Add(30*time.Second)) {
				kept = false
				if len(current) > 0 {
					trusted, fetched, kept = current, clock, true
				} else {
					trusted = current // nothing to trust: an error, or an answer without an address
				}
			}
			spelling := spellings[rng.Intn(len(spellings))]
			want := isPublic(trusted)
			if got := allowed(p, "https://"+spelling+"/x"); got != want {
				t.Fatalf("seed %d step %d: https://%s/x is %s at +%s, the answer in force is %v (fetched %s ago) and the name resolves to %v now",
					seed, step, spelling, verdict(got), clock.Sub(time.Unix(1_700_000_000, 0)), trusted, clock.Sub(fetched), current)
			}
		}
	}
}

// A chain of redirects is judged hop by hop: a hop that goes to an address that is not public is refused, however
// public the hops before it were and however the Location spells it.
func TestEveryHopOfARedirectChainIsJudgedOnItsOwn(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	p := New(config.Default().Security.URLPolicy).WithResolver(&answers{reply: func(host string) ([]net.IPAddr, error) {
		switch host {
		case "example.org", "cdn.example.org":
			return ipAddrs("93.184.216.34"), nil
		case "rebound.example.org":
			return ipAddrs("169.254.169.254"), nil
		}
		return nil, errors.New("no such host")
	}})
	hops := []struct {
		host string
		ok   bool
	}{{"example.org", true}, {"cdn.example.org", true}, {"rebound.example.org", false}, {"169.254.169.254", false}, {"[::ffff:a9fe:a9fe]", false}, {"2852039166", false}, {"0xa9.0xfe.0xa9.0xfe", false}}
	for i := 0; i < 300; i++ {
		chain := make([]int, 1+rng.Intn(6))
		for j := range chain {
			chain[j] = rng.Intn(len(hops))
		}
		for _, k := range chain {
			host := hops[k].host
			if rng.Intn(2) == 0 {
				host = lookalike(rng, host)
			}
			if got := allowed(p, "http://"+host+"/next"); got != hops[k].ok {
				t.Fatalf("hop %q of chain %v is %s", host, chain, verdict(got))
			}
		}
	}
}

// --- fuzzing of the same statements ---

func FuzzHostIsRead(f *testing.F) {
	for _, spellings := range spellingsOfHosts {
		for _, s := range spellings {
			f.Add(s)
		}
	}
	for _, s := range []string{"2130706433", "0x7f.1", "127.000.000.001", "１２７．０．０．１", "::1", "::ffff:127.0.0.1", "fe80::1%eth0", "1.2.3.4.5", "foo.1", "example.0x", "0x", "", ".", "..", "a..b", "-", "xn--", "xn--a", "\u200d", "a\u0300", "xn--zca", "\xff", "\ufffd", "a\xffb", "a..", "xn--zn7c"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		name, ip, err := parseHost(raw)
		if err != nil {
			return
		}
		if name == "" {
			t.Fatalf("%q was read as an empty host", raw)
		}
		// Reading a host that was read gives the same host: nothing is left to be read twice.
		again, ip2, err := parseHost(name)
		if err != nil || again != name || !ip.Equal(ip2) {
			t.Fatalf("%q was read as %q, which reads as %q (%v)", raw, name, again, err)
		}
		if ip == nil {
			if !isCanonicalName(name) || !utf8.ValidString(name) {
				t.Fatalf("%q was read as the name %q, which is not in canonical form", raw, name)
			}
			return
		}
		if ip.To4() == nil && len(ip) != net.IPv6len {
			t.Fatalf("%q was read as the address %v, which is neither IPv4 nor IPv6", raw, []byte(ip))
		}
	})
}

// Whatever the URL, the resolver of a policy is never asked about something that is not a name, and an address
// that the policy lets through is a public one.
func FuzzCheckJudgesTheAddress(f *testing.F) {
	for _, s := range []string{"http://2130706433/", "http://0x7f.1/", "http://127.000.000.001/", "http://１２７。０。０。１/", "http://[::ffff:7f00:1]/", "http://example.org/", "http://xn--mnchen-3ya.de/", "http://[64:ff9b::a00:1]/", "http://0300.0250.0.1/", "http://3232235777/", "http://\xdd0", "http://\ufffd/"} {
		f.Add(s)
	}
	r := wildcardDNS()
	p := New(config.Default().Security.URLPolicy).WithResolver(r)
	f.Fuzz(func(t *testing.T, raw string) {
		err := p.Check(context.Background(), raw)
		r.mu.Lock()
		asked := r.asked
		r.asked = nil
		r.mu.Unlock()
		for _, h := range asked {
			if !isCanonicalName(h) {
				t.Fatalf("%q: the resolver was asked about %q", raw, h)
			}
		}
		if err != nil {
			return
		}
		u, perr := url.Parse(strings.TrimSpace(raw))
		if perr != nil || u.Host == "" {
			return
		}
		_, ip, herr := parseHost(u.Hostname())
		if herr != nil {
			t.Fatalf("%q was let through, and its host cannot be read: %v", raw, herr)
		}
		if ip != nil {
			if reason := privateReason(ip); reason != "" {
				t.Fatalf("%q was let through, and its host is the %s address %s", raw, reason, ip)
			}
		}
	})
}
