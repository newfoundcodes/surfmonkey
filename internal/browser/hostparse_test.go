package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// hostCorpus is a set of hosts written the ways that the URL standard allows and the ways that it does not:
// addresses in every notation, names in Unicode, in Punycode and in forms that fold to ASCII, and mistakes.
func hostCorpus() []string {
	hosts := make([]string, 0, 1024)
	for _, a := range [][4]uint32{{127, 0, 0, 1}, {10, 1, 2, 3}, {169, 254, 169, 254}, {192, 168, 0, 1}, {8, 8, 8, 8}, {100, 64, 0, 1}, {0, 0, 0, 0}, {255, 255, 255, 255}, {172, 16, 5, 9}, {93, 184, 216, 34}} {
		n := a[0]<<24 | a[1]<<16 | a[2]<<8 | a[3]
		radix := func(v uint32) []string {
			return []string{strconv.FormatUint(uint64(v), 10), "0x" + strconv.FormatUint(uint64(v), 16), "0X" + strings.ToUpper(strconv.FormatUint(uint64(v), 16)), "0" + strconv.FormatUint(uint64(v), 8), "00" + strconv.FormatUint(uint64(v), 8)}
		}
		for i := range radix(0) {
			one := radix(n)[i]
			two := radix(a[0])[i] + "." + radix(n & 0xFFFFFF)[i]
			three := radix(a[0])[i] + "." + radix(a[1])[i] + "." + radix(n & 0xFFFF)[i]
			four := radix(a[0])[i] + "." + radix(a[1])[i] + "." + radix(a[2])[i] + "." + radix(a[3])[i]
			hosts = append(hosts, one, two, three, four, four+".")
		}
		dotted := fmt.Sprintf("%d.%d.%d.%d", a[0], a[1], a[2], a[3])
		hosts = append(hosts, dotted, dotted+".", strings.NewReplacer("0", "０", "1", "１", "2", "２", "5", "５", ".", "。").Replace(dotted), strings.NewReplacer("1", "①", "2", "②", ".", "．").Replace(dotted), "1\u00ad2\u00ad7.0.0.1")
	}
	hosts = append(hosts,
		// IPv6, alone and with an IPv4 address inside.
		"[::1]", "[::ffff:127.0.0.1]", "[::ffff:7f00:1]", "[::FFFF:7F00:1]", "[0:0:0:0:0:ffff:7f00:1]", "[64:ff9b::a00:1]", "[64:ff9b::10.0.0.1]", "[2606:4700::1111]", "[fe80::1]", "[fd00::1]", "[::]", "[1::]",
		"[fe80::1%25eth0]", "[::ffff:127.0.0.1.5]", "[:::1]", "[1:2:3:4:5:6:7:8:9]", "[::1",
		// Names, in the spellings of one host.
		"example.org", "EXAMPLE.ORG", "Example.Org.", "ｅｘａｍｐｌｅ.org", "example。org", "example．org", "example｡org", "exa\u00admple.org", "ⓔⓧⓐⓜⓟⓛⓔ.org", "ｅxample.ｏrg",
		"münchen.de", "MÜNCHEN.DE", "mu\u0308nchen.de", "xn--mnchen-3ya.de", "XN--MNCHEN-3YA.DE", "münchen。de", "ｍünchen.de",
		"日本語.jp", "xn--wgv71a119e.jp", "日本語。jp", "日本語.jp.", "faß.de", "FAß.DE", "FAẞ.DE", "fass.de", "βόλος.com", "ΒΌΛΟΣ.com", "ς.com", "a_b.example.org", "a-.example.org", "-a.example.org", "xn--a-.example.org",
		"localhost", "LOCALHOST", "localhost.", "ｌｏｃａｌｈｏｓｔ", "localhost。", "ⓛⓞⓒⓐⓛⓗⓞⓢⓣ", "local\u00adhost", "a.localhost",
		// Mistakes: the browser does not open these, and the policy must not read them as something else.
		"", ".", "..", "a..b", "example.org..", "1.2.3.4.5", "foo.1", "foo.0x", "example.0x", "0x", "08.0.0.1", "0x.0x.0x.0x", "256.0.0.1", "1.2.3.256", "4294967296", "0x100000000", "1.2.3.4.", "1.2.3.4..", "0xg", "1e3",
		"a b", "a<b", "a>b", "a^b", "a|b", "a\\b", "a%41", "a@b", "a#b", "a?b", "a/b", "a\tb", "xn--", "xn--a", "xn--zca", "\ufffd", "a\u200db", "a\u0300", "\u0300a", "xn--0.com",
	)
	return hosts
}

// The policy decides on the host that the browser connects to, so the two have to read a host alike. This asks the
// browser what it makes of each host of a corpus (the URL class of a page does what the address bar does) and holds
// the policy to it: a host that the policy reads has to be the host that the browser reads. A host that the policy
// refuses and the browser opens is allowed (the policy is the stricter of the two), and the test says how many.
// The test is also how a new browser is held to what the policy assumes: it runs on the update of the bundled one.
func TestIntegrationThePolicyReadsHostsLikeTheBrowser(t *testing.T) {
	eng := testEngine(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	hosts := hostCorpus()
	arg, err := json.Marshal(hosts)
	if err != nil {
		t.Fatal(err)
	}
	res, err := pg.Evaluate(ctx, EvaluateOptions{
		Expression: `(hosts) => hosts.map((h) => { try { return new URL("http://" + h + "/").hostname } catch (e) { return null } })`,
		Args:       []json.RawMessage{arg},
	})
	if err != nil {
		t.Fatal(err)
	}
	var seen []*string
	if err := json.Unmarshal(res.Result, &seen); err != nil || len(seen) != len(hosts) {
		t.Fatalf("the browser answered %s (%v)", res.Result, err)
	}

	agreed, stricter := 0, 0
	for i, h := range hosts {
		u, perr := url.Parse("http://" + h + "/")
		var name string
		var rerr error
		if perr == nil {
			name, rerr = urlpolicy.CanonicalHost(u.Hostname())
		}
		if perr != nil || rerr != nil || u.Hostname() == "" {
			// The policy refuses it.
			if seen[i] != nil {
				stricter++
			}
			continue
		}
		if seen[i] == nil {
			t.Errorf("host %q: the policy reads it as %q, and the browser does not open it", h, name)
			continue
		}
		if !sameHost(name, *seen[i]) {
			t.Errorf("host %q: the policy reads %q, the browser opens %q", h, name, *seen[i])
			continue
		}
		agreed++
	}
	t.Logf("%d hosts of %d are read alike; the policy refuses %d that the browser opens", agreed, len(hosts), stricter)
	if agreed < len(hosts)/2 {
		t.Fatalf("only %d of %d hosts were read by both: the corpus does not test what it should", agreed, len(hosts))
	}
}

// sameHost compares what the policy made of a host with what the browser says its hostname is. Names are the same
// up to the dot at the end, which the browser keeps; addresses are the same address.
func sameHost(policy, browser string) bool {
	if policy == browser || policy == strings.TrimSuffix(browser, ".") {
		return true
	}
	a, aerr := netip.ParseAddr(policy)
	b, berr := netip.ParseAddr(strings.Trim(browser, "[]"))
	return aerr == nil && berr == nil && a == b
}
