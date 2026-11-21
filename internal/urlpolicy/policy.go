// Package urlpolicy decides which URLs the browser may open. It protects
// against server side request forgery by validating schemes, host patterns and
// the resolved IP addresses of hosts.
package urlpolicy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// ErrDenied is wrapped by every policy failure.
var ErrDenied = errors.New("url denied by policy")

// DeniedError describes why a URL was refused. Kind is a bounded category
// for metrics (too_long, malformed, scheme, data_url, file_url, about_url,
// no_host, credentials, denied_host, not_allowed, localhost, unresolvable,
// private_network, key_allow_list, callback); Reason is the message.
type DeniedError struct {
	URL    string
	Reason string
	Kind   string
}

// Error implements the error interface.
func (e *DeniedError) Error() string { return fmt.Sprintf("%s: %s", e.Reason, e.URL) }

// Unwrap returns ErrDenied.
func (e *DeniedError) Unwrap() error { return ErrDenied }

// Resolver looks up host addresses. net.DefaultResolver satisfies it.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// Policy implements browser.URLPolicy.
type Policy struct {
	cfg      atomic.Pointer[config.URLPolicyConfig]
	resolver Resolver
	mu       sync.Mutex
	cache    map[string]cacheEntry
	now      func() time.Time
	denials  sync.Map // kind -> *atomic.Int64
}

// deny builds a DeniedError and counts it by kind.
func (p *Policy) deny(raw, kind, reason string) error {
	v, _ := p.denials.LoadOrStore(kind, new(atomic.Int64))
	v.(*atomic.Int64).Add(1)
	return &DeniedError{URL: truncate(raw), Reason: reason, Kind: kind}
}

// Denials returns how many URLs were refused since start, by kind,
// including the per-key and per-tenant host checks.
func (p *Policy) Denials() map[string]int64 {
	out := map[string]int64{}
	p.denials.Range(func(k, v any) bool {
		out[k.(string)] = v.(*atomic.Int64).Load()
		return true
	})
	hostDenials.Range(func(k, v any) bool {
		out[k.(string)] += v.(*atomic.Int64).Load()
		return true
	})
	return out
}

// denialCounters counts refusals of the host checks that run without a
// policy instance (CheckHosts).
type denialCounters struct{ sync.Map }

func (d *denialCounters) Add(kind string) {
	v, _ := d.LoadOrStore(kind, new(atomic.Int64))
	v.(*atomic.Int64).Add(1)
}

var hostDenials denialCounters

type cacheEntry struct {
	ips     []net.IP
	expires time.Time
}

// New creates a policy from configuration.
func New(cfg config.URLPolicyConfig) *Policy {
	p := &Policy{resolver: net.DefaultResolver, cache: map[string]cacheEntry{}, now: time.Now}
	p.cfg.Store(&cfg)
	return p
}

// Update replaces the configuration for every check that starts after it
// returns. Checks already running finish under the old one; nothing is
// cached that depends on the settings (resolved addresses are kept).
func (p *Policy) Update(cfg config.URLPolicyConfig) { p.cfg.Store(&cfg) }

// WithResolver replaces the DNS resolver (used by tests).
func (p *Policy) WithResolver(r Resolver) *Policy {
	p.resolver = r
	return p
}

// Config returns the configuration.
func (p *Policy) Config() config.URLPolicyConfig { return *p.cfg.Load() }

// Permissive reports whether the policy allows everything.
func (p *Policy) Permissive() bool {
	c := p.cfg.Load()
	return !c.BlockPrivateNetworks && len(c.AllowedHosts) == 0 && len(c.DeniedHosts) == 0 && c.AllowFileURLs && c.AllowDataURLs
}

// Check validates a URL.
func (p *Policy) Check(ctx context.Context, raw string) error {
	c := p.cfg.Load()
	if c.MaxURLLength > 0 && len(raw) > c.MaxURLLength {
		return p.deny(raw, "too_long", fmt.Sprintf("url longer than %d characters", c.MaxURLLength))
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return p.deny(raw, "malformed", "malformed url")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "":
		return p.deny(raw, "scheme", "url has no scheme")
	case "about":
		if u.Opaque == "blank" || u.Path == "blank" {
			return nil
		}
		return p.deny(raw, "about_url", "about: urls other than about:blank are not allowed")
	case "data":
		if c.AllowDataURLs {
			return nil
		}
		return p.deny(raw, "data_url", "data: urls are disabled")
	case "file":
		if c.AllowFileURLs {
			return nil
		}
		return p.deny(raw, "file_url", "file: urls are disabled")
	case "javascript", "vbscript", "chrome", "chrome-extension", "devtools", "view-source", "blob", "filesystem", "ws", "wss", "ftp":
		if !p.schemeAllowed(scheme) {
			return p.deny(raw, "scheme", "scheme "+scheme+" is not allowed")
		}
	}
	if !p.schemeAllowed(scheme) {
		return p.deny(raw, "scheme", "scheme "+scheme+" is not allowed")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return p.deny(raw, "no_host", "url has no host")
	}
	host = strings.TrimSuffix(host, ".")
	if u.User != nil && u.User.String() != "" {
		return p.deny(raw, "credentials", "credentials in the url are not allowed; use the credentials option")
	}
	for _, pat := range c.DeniedHosts {
		if hostMatch(pat, host) {
			return p.deny(raw, "denied_host", "host matches denied pattern "+pat)
		}
	}
	if len(c.AllowedHosts) > 0 {
		allowed := false
		for _, pat := range c.AllowedHosts {
			if hostMatch(pat, host) {
				allowed = true
				break
			}
		}
		if !allowed {
			return p.deny(raw, "not_allowed", "host is not in the allowed list")
		}
	}
	if c.BlockPrivateNetworks {
		if isLocalhostName(host) {
			if c.AllowLocalhost {
				return nil
			}
			return p.deny(raw, "localhost", "localhost is not allowed")
		}
		ips, err := p.resolve(ctx, host)
		if err != nil {
			return p.deny(raw, "unresolvable", "host could not be resolved")
		}
		for _, ip := range ips {
			if reason := privateReason(ip); reason != "" {
				if c.AllowLocalhost && ip.IsLoopback() {
					continue
				}
				return p.deny(raw, "private_network", fmt.Sprintf("host resolves to %s address %s", reason, ip))
			}
		}
	}
	return nil
}

func (p *Policy) schemeAllowed(scheme string) bool {
	for _, s := range p.cfg.Load().AllowedSchemes {
		if strings.EqualFold(s, scheme) {
			return true
		}
	}
	return false
}

// resolve returns the addresses of a host with a short cache.
func (p *Policy) resolve(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return []net.IP{ip}, nil
	}
	p.mu.Lock()
	if e, ok := p.cache[host]; ok && p.now().Before(e.expires) {
		p.mu.Unlock()
		return e.ips, nil
	}
	p.mu.Unlock()
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := p.resolver.LookupIPAddr(rctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		ips = append(ips, a.IP)
	}
	p.mu.Lock()
	if len(p.cache) > 4096 {
		p.cache = map[string]cacheEntry{}
	}
	p.cache[host] = cacheEntry{ips: ips, expires: p.now().Add(30 * time.Second)}
	p.mu.Unlock()
	return ips, nil
}

func isLocalhostName(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "ip6-localhost" || host == "ip6-loopback"
}

// privateReason returns a label when the IP must not be reached.
func privateReason(ip net.IP) string {
	switch {
	case ip.IsLoopback():
		return "loopback"
	case ip.IsUnspecified():
		return "unspecified"
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return "link-local"
	case ip.IsPrivate():
		return "private"
	case ip.IsMulticast():
		return "multicast"
	case ip.IsInterfaceLocalMulticast():
		return "interface-local"
	}
	if ip4 := ip.To4(); ip4 != nil {
		switch {
		case ip4[0] == 100 && ip4[1]&0xC0 == 64: // 100.64.0.0/10 carrier NAT
			return "shared-address-space"
		case ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 0: // 192.0.0.0/24
			return "ietf-protocol"
		case ip4[0] == 198 && ip4[1]&0xFE == 18: // 198.18.0.0/15 benchmarking
			return "benchmarking"
		case ip4[0] == 0:
			return "this-network"
		case ip4[0] >= 240:
			return "reserved"
		}
		return ""
	}
	if len(ip) == net.IPv6len {
		if ip[0]&0xFE == 0xFC { // fc00::/7 unique local
			return "unique-local"
		}
		if ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8 { // 2001:db8::/32 documentation
			return "documentation"
		}
		if ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b { // 64:ff9b::/96 NAT64 - check embedded IPv4
			if v4 := net.IPv4(ip[12], ip[13], ip[14], ip[15]); privateReason(v4) != "" {
				return "nat64-" + privateReason(v4)
			}
		}
	}
	return ""
}

// HostAllowed reports whether host matches one of the glob patterns (see
// hostMatch); an empty pattern list allows every host.
func HostAllowed(patterns []string, host string) bool {
	if len(patterns) == 0 {
		return true
	}
	host = strings.ToLower(strings.TrimSpace(host))
	for _, pat := range patterns {
		if hostMatch(pat, host) {
			return true
		}
	}
	return false
}

// CheckHosts denies raw when its host matches none of the patterns. It is
// the per-tenant host restriction, applied on top of the policy.
func CheckHosts(raw string, patterns []string) error {
	if len(patterns) == 0 {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		hostDenials.Add("malformed")
		return &DeniedError{URL: truncate(raw), Reason: "malformed url", Kind: "malformed"}
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		// Schemes without a host (data:, about:) carry no host to restrict.
		return nil
	}
	if !HostAllowed(patterns, host) {
		hostDenials.Add("key_allow_list")
		return &DeniedError{URL: truncate(raw), Reason: "host is not allowed for this API key", Kind: "key_allow_list"}
	}
	return nil
}

// hostMatch matches a host against a glob such as *.example.com. The
// pattern *.example.com also matches example.com itself.
func hostMatch(pattern, host string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	if pattern == "" {
		return false
	}
	if pattern == "*" {
		return true
	}
	if strings.HasPrefix(pattern, "*.") && host == pattern[2:] {
		return true
	}
	if ok, err := path.Match(pattern, host); err == nil && ok {
		return true
	}
	// Allow CIDR patterns for IP hosts.
	if _, cidr, err := net.ParseCIDR(pattern); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return cidr.Contains(ip)
		}
	}
	return pattern == host
}

func truncate(s string) string {
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

// CheckCallback validates a webhook target against the policy and an optional
// allow list of host globs.
func (p *Policy) CheckCallback(ctx context.Context, raw string, allowed []string) error {
	if len(allowed) > 0 {
		u, err := url.Parse(raw)
		if err != nil {
			return p.deny(raw, "malformed", "malformed url")
		}
		host := strings.ToLower(u.Hostname())
		for _, pat := range allowed {
			if hostMatch(pat, host) {
				return nil
			}
		}
		return p.deny(raw, "callback", "callback host is not allowed")
	}
	return p.Check(ctx, raw)
}

// Glob matches s against a pattern with * (any run) and ? (one character);
// everything else is literal.
func Glob(pattern, s string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	if len(pattern) > 4096 || len(s) > 65536 {
		return false
	}
	px, sx := 0, 0
	starPx, starSx := -1, -1
	for sx < len(s) {
		if px < len(pattern) && (pattern[px] == '?' || pattern[px] == s[sx]) {
			px++
			sx++
			continue
		}
		if px < len(pattern) && pattern[px] == '*' {
			starPx, starSx = px, sx
			px++
			continue
		}
		if starPx >= 0 {
			px = starPx + 1
			starSx++
			sx = starSx
			continue
		}
		return false
	}
	for px < len(pattern) && pattern[px] == '*' {
		px++
	}
	return px == len(pattern)
}
