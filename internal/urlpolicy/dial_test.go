package urlpolicy

import (
	"context"
	"errors"
	"math/rand"
	"net"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// A fetch that the server makes itself is not seen by the interception of the browser, so the connection is what
// the policy has to hold: the address that it opens is one that the rule of Check allows, whatever the name said when
// it was checked and whatever it says now.

// dialer records the addresses that a policy opened and answers with a connection that goes nowhere.
type dialer struct {
	opened []string
	fail   map[string]bool
}

func (d *dialer) dial(_ context.Context, _, addr string) (net.Conn, error) {
	d.opened = append(d.opened, addr)
	if d.fail[addr] {
		return nil, errors.New("connection refused")
	}
	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

func policyWith(res Resolver, d *dialer, edit func(*config.URLPolicyConfig)) *Policy {
	cfg := config.Default().Security.URLPolicy
	if edit != nil {
		edit(&cfg)
	}
	p := New(cfg).WithResolver(res)
	p.dial = d.dial
	return p
}

func TestADialGoesToTheAddressThatWasJudgedAndNotToTheName(t *testing.T) {
	d := &dialer{}
	res := wildcardDNS()
	p := policyWith(res, d, nil)
	conn, err := p.DialContext(context.Background(), "tcp", "files.example.org:443")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if len(d.opened) != 1 || d.opened[0] != "93.184.216.34:443" {
		t.Fatalf("opened %v, want the address of the answer and the port", d.opened)
	}
}

func TestADialIsRefusedWhenTheNameMovedToAPrivateAddressAfterTheCheck(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	current := []string{"93.184.216.34"}
	res := &answers{reply: func(string) ([]net.IPAddr, error) { return ipAddrs(current...), nil }}
	d := &dialer{}
	p := policyWith(res, d, nil)
	p.now = func() time.Time { return clock }
	if err := p.Check(context.Background(), "https://rebind.example.org/header.html"); err != nil {
		t.Fatalf("the first answer is public and the URL is allowed: %v", err)
	}

	// Within the thirty seconds that the answer is kept, the connection goes to the address that Check judged.
	current = []string{"169.254.169.254"}
	clock = clock.Add(10 * time.Second)
	conn, err := p.DialContext(context.Background(), "tcp", "rebind.example.org:443")
	if err != nil {
		t.Fatalf("within the time of the answer: %v", err)
	}
	_ = conn.Close()
	if len(d.opened) != 1 || d.opened[0] != "93.184.216.34:443" {
		t.Fatalf("opened %v, want the address that was judged", d.opened)
	}

	// Later the name is asked again, and the connection is judged by what it says now.
	clock = clock.Add(31 * time.Second)
	_, err = p.DialContext(context.Background(), "tcp", "rebind.example.org:443")
	var denied *DeniedError
	if !errors.As(err, &denied) || denied.Kind != "private_network" {
		t.Fatalf("a name that moved to the metadata address was not refused: %v", err)
	}
	if len(d.opened) != 1 {
		t.Fatalf("a connection was opened to a refused address: %v", d.opened)
	}
}

func TestADialToAnAddressThatTheRuleRefusesIsNeverOpened(t *testing.T) {
	for _, host := range []string{
		"127.0.0.1", "[::1]", "10.0.0.5", "192.168.1.10", "172.16.0.1", "169.254.169.254", "[fd00::1]", "[::ffff:a9fe:a9fe]",
		"2130706433", "0x7f.1", "127.000.000.001", "100.64.0.1", "0.0.0.0", "[64:ff9b::7f00:1]",
	} {
		d := &dialer{}
		p := policyWith(silentDNS(), d, nil)
		_, err := p.DialContext(context.Background(), "tcp", host+":80")
		var denied *DeniedError
		if !errors.As(err, &denied) {
			t.Errorf("%s: dialled (%v) or failed in another way: %v", host, d.opened, err)
		}
		if len(d.opened) != 0 {
			t.Errorf("%s: opened %v", host, d.opened)
		}
	}
}

func TestADialToAPublicAddressIsOpenedAtTheAddressTheHostSpells(t *testing.T) {
	for host, want := range map[string]string{
		"93.184.216.34":       "93.184.216.34:80",
		"1572395042":          "93.184.216.34:80",
		"0x5d.0xb8.0xd8.0x22": "93.184.216.34:80",
		"[2606:4700::1]":      "[2606:4700::1]:80",
	} {
		d := &dialer{}
		p := policyWith(silentDNS(), d, nil)
		conn, err := p.DialContext(context.Background(), "tcp", host+":80")
		if err != nil {
			t.Errorf("%s: %v", host, err)
			continue
		}
		_ = conn.Close()
		if len(d.opened) != 1 || d.opened[0] != want {
			t.Errorf("%s: opened %v, want %s", host, d.opened, want)
		}
	}
}

func TestADialIsAskedTheSameQuestionsAsACheck(t *testing.T) {
	loopback := &answers{reply: func(string) ([]net.IPAddr, error) { return ipAddrs("127.0.0.1"), nil }}

	d := &dialer{}
	if _, err := policyWith(loopback, d, nil).DialContext(context.Background(), "tcp", "local.example.org:80"); err == nil || len(d.opened) != 0 {
		t.Fatalf("a name for loopback was dialled: %v %v", err, d.opened)
	}

	d = &dialer{}
	p := policyWith(loopback, d, func(c *config.URLPolicyConfig) { c.AllowLocalhost = true })
	conn, err := p.DialContext(context.Background(), "tcp", "local.example.org:80")
	if err != nil {
		t.Fatalf("allowLocalhost lets loopback through: %v", err)
	}
	_ = conn.Close()

	private := &answers{reply: func(string) ([]net.IPAddr, error) { return ipAddrs("10.1.2.3"), nil }}
	d = &dialer{}
	if _, err := policyWith(private, d, func(c *config.URLPolicyConfig) { c.AllowLocalhost = true }).DialContext(context.Background(), "tcp", "intranet.example.org:80"); err == nil || len(d.opened) != 0 {
		t.Fatalf("allowLocalhost is not an allowance for the private ranges: %v %v", err, d.opened)
	}

	// A policy that does not block private networks has nothing to judge: the name is dialled as it is, and what
	// goes wrong with it (a name that has no address, say) is the failure of a connection and not a refusal.
	d = &dialer{}
	res := &answers{reply: func(string) ([]net.IPAddr, error) { return ipAddrs("10.1.2.3"), nil }}
	p = policyWith(res, d, func(c *config.URLPolicyConfig) { c.BlockPrivateNetworks = false })
	conn, err = p.DialContext(context.Background(), "tcp", "intranet.example.org:80")
	if err != nil {
		t.Fatalf("a policy that does not block private networks dials them: %v", err)
	}
	_ = conn.Close()
	if len(d.opened) != 1 || d.opened[0] != "intranet.example.org:80" || len(res.asked) != 0 {
		t.Fatalf("opened %v after asking the resolver about %v, want the name as it was given and no question", d.opened, res.asked)
	}

	// An answer with no address, or no answer, is not a place to connect to.
	for name, res := range map[string]Resolver{
		"empty":  &answers{reply: func(string) ([]net.IPAddr, error) { return nil, nil }},
		"failed": silentDNS(),
	} {
		d = &dialer{}
		_, err := policyWith(res, d, nil).DialContext(context.Background(), "tcp", "nothing.example.org:80")
		var denied *DeniedError
		if !errors.As(err, &denied) || denied.Kind != "unresolvable" || len(d.opened) != 0 {
			t.Errorf("%s answer: %v, opened %v", name, err, d.opened)
		}
	}

	// Not a host and a port at all, and a host that no browser opens.
	d = &dialer{}
	p = policyWith(silentDNS(), d, nil)
	if _, err := p.DialContext(context.Background(), "tcp", "no-port"); err == nil {
		t.Error("an address without a port was dialled")
	}
	if _, err := p.DialContext(context.Background(), "tcp", "bad host:80"); err == nil || len(d.opened) != 0 {
		t.Errorf("a host with a space was dialled: %v %v", err, d.opened)
	}
}

func TestADialTriesTheNextAddressOfAnAnswerWhenOneFails(t *testing.T) {
	res := &answers{reply: func(string) ([]net.IPAddr, error) { return ipAddrs("2606:4700::1", "93.184.216.34"), nil }}
	d := &dialer{fail: map[string]bool{"[2606:4700::1]:443": true}}
	conn, err := policyWith(res, d, nil).DialContext(context.Background(), "tcp", "dual.example.org:443")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if len(d.opened) != 2 || d.opened[1] != "93.184.216.34:443" {
		t.Fatalf("opened %v", d.opened)
	}

	d = &dialer{fail: map[string]bool{"[2606:4700::1]:443": true, "93.184.216.34:443": true}}
	if _, err := policyWith(res, d, nil).DialContext(context.Background(), "tcp", "dual.example.org:443"); err == nil {
		t.Fatal("every address failed and the dial did not")
	}

	// One address of the answer that the rule refuses refuses the host, as it does in Check: the browser may pick any.
	mixed := &answers{reply: func(string) ([]net.IPAddr, error) { return ipAddrs("93.184.216.34", "192.168.1.1"), nil }}
	d = &dialer{}
	if _, err := policyWith(mixed, d, nil).DialContext(context.Background(), "tcp", "mixed.example.org:443"); err == nil || len(d.opened) != 0 {
		t.Fatalf("a host with a private address among its answers was dialled: %v %v", err, d.opened)
	}
}

// For every answer that a name can have, a dial opens a connection exactly when Check lets the URL of that name
// through, and the address that it opens is one of the answer.
func TestADialAndACheckAgreeOnEveryAnswer(t *testing.T) {
	pool := [][]string{{"93.184.216.34"}, {"2606:4700::1"}, {"10.0.0.5"}, {"127.0.0.1"}, {"93.184.216.34", "192.168.1.1"}, {"fd00::1"}, {"169.254.169.254"}, {"::ffff:7f00:1"}, {"64:ff9b::a9fe:a9fe"}, {"64:ff9b::5db8:d822"}, {}, nil}
	for name, edit := range variants() {
		for seed := int64(1); seed <= 100; seed++ {
			rng := rand.New(rand.NewSource(seed))
			answer := pool[rng.Intn(len(pool))]
			res := &answers{reply: func(string) ([]net.IPAddr, error) {
				if answer == nil {
					return nil, errors.New("no such host")
				}
				return ipAddrs(answer...), nil
			}}
			d := &dialer{}
			p := policyWith(res, d, edit)
			spelling := spellingsOfHosts[0][rng.Intn(len(spellingsOfHosts[0]))]
			checked := p.Check(context.Background(), "https://"+spelling+"/x") == nil
			conn, err := p.DialContext(context.Background(), "tcp", net.JoinHostPort(spelling, "443"))
			if err == nil {
				_ = conn.Close()
			}
			if name == "deny list of ranges" {
				// The ranges of a deny list are for hosts that Check reads; the address rule is the private-network block.
				continue
			}
			if (err == nil) != checked {
				t.Fatalf("%s, seed %d: https://%s/ with the answer %v: Check says %v, the dial says %v", name, seed, spelling, answer, checked, err)
			}
			for _, opened := range d.opened {
				host, _, _ := net.SplitHostPort(opened)
				if privateReason(net.ParseIP(host)) != "" && (name != "allow localhost" || !net.ParseIP(host).IsLoopback()) {
					t.Fatalf("%s, seed %d: opened %s, which the rule refuses", name, seed, opened)
				}
			}
		}
	}
}
