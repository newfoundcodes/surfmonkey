package urlpolicy

import (
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// errHost says that a host is not one that a browser could open.
var errHost = errors.New("host is not valid")

// hostProfile maps and checks a name the way the URL standard asks a browser to (UTS 46 without the STD3 rules and
// without limits on the length of a label, the bidi and joiner checks on, and ß kept apart from ss). A policy that
// reads a name any other way decides on a host that the browser does not open.
var hostProfile = idna.New(
	idna.MapForLookup(),
	idna.Transitional(false),
	idna.StrictDomainName(false),
	idna.CheckHyphens(false),
	idna.CheckJoiners(true),
	idna.BidiRule(),
	idna.VerifyDNSLength(false),
)

// CanonicalHost reads the host of a URL, as url.URL.Hostname gives it (without brackets and port), the way a browser
// does, and returns what the browser would connect to: a name in lower case ASCII (in Punycode where it was not
// ASCII) without a trailing dot, or an address. Every spelling of an IPv4 address that the URL standard knows is
// that address (2130706433, 0x7f.1 and 127.000.000.001 are 127.0.0.1), and the characters that are folded to ASCII
// are (１２７。０。０。１ is 127.0.0.1). A host that a browser would refuse is an error.
func CanonicalHost(hostname string) (string, error) {
	name, _, err := parseHost(hostname)
	return name, err
}

// parseHost is CanonicalHost, and the address too when the host is one.
func parseHost(hostname string) (string, net.IP, error) {
	if hostname == "" {
		return "", nil, errHost
	}
	if strings.Contains(hostname, ":") {
		// An IPv6 address: url.URL.Hostname has taken the brackets off. A zone names an interface of this
		// machine, and no URL of the web has one.
		addr, err := netip.ParseAddr(hostname)
		if err != nil || addr.Zone() != "" {
			return "", nil, errHost
		}
		return addr.String(), net.IP(addr.AsSlice()), nil
	}
	name, err := domainToASCII(hostname)
	if err != nil {
		return "", nil, err
	}
	for i := 0; i < len(name); i++ {
		if forbiddenInHost(name[i]) {
			return "", nil, errHost
		}
	}
	if endsInNumber(name) {
		ip, err := parseIPv4(name)
		if err != nil {
			return "", nil, err
		}
		return ip.String(), ip, nil
	}
	name = strings.TrimSuffix(name, ".")
	if name == "" || strings.HasSuffix(name, ".") {
		// Nothing but dots, or more than one at the end: no name that a resolver has an answer for.
		return "", nil, errHost
	}
	return name, nil, nil
}

// domainToASCII is the domain to ASCII step of the URL standard. Names that are plain ASCII and have no label in
// Punycode only need their case folded, which is the common case and the one that costs nothing.
func domainToASCII(host string) (string, error) {
	plain := true
	for i := 0; i < len(host); i++ {
		if host[i] >= 0x80 {
			plain = false
			break
		}
	}
	lower := strings.ToLower(host)
	if plain && !strings.Contains(lower, "xn--") {
		return lower, nil
	}
	if !utf8.ValidString(host) {
		return "", errHost
	}
	// The tables of x/net are those of Unicode 15.0, in which UTS 46 maps the capital sharp s to "ss". Since Unicode
	// 15.1 it maps it to ß, as the browsers do, and "FAẞ.DE" is "xn--fa-hia.de" and not "fass.de": a name that the
	// policy reads as another one is a name that a list of hosts does not stop.
	ascii, err := hostProfile.ToASCII(strings.ReplaceAll(host, "\u1e9e", "\u00df"))
	if err != nil {
		return "", errHost
	}
	ascii = strings.ToLower(ascii)
	// What a name maps to is a name that maps to itself. A character that the mapping lets through and that no
	// name may hold (the replacement character, say) comes out as a label that does not read back.
	if again, err := hostProfile.ToASCII(ascii); err != nil || strings.ToLower(again) != ascii {
		return "", errHost
	}
	return ascii, nil
}

// forbiddenInHost reports the code points that cannot be in the host of a URL: the controls and what separates
// the parts of a URL.
func forbiddenInHost(c byte) bool {
	switch c {
	case ' ', '#', '%', '/', ':', '<', '>', '?', '@', '[', '\\', ']', '^', '|', 0x7f:
		return true
	}
	return c < ' '
}

// endsInNumber is the check of the URL standard that decides that a host is an IPv4 address (or a mistake) and
// not a name: its last label is a number, in decimal, hex or octal.
func endsInNumber(host string) bool {
	parts := strings.Split(host, ".")
	if parts[len(parts)-1] == "" {
		if len(parts) == 1 {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	if last == "" {
		return false
	}
	allDigits := true
	for i := 0; i < len(last); i++ {
		if last[i] < '0' || last[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return true
	}
	_, err := parseIPv4Number(last)
	return err == nil
}

// parseIPv4 is the IPv4 parser of the URL standard: up to four numbers, each in decimal, hex (0x) or octal (a
// leading 0), the last of them standing for all the bytes that are left.
func parseIPv4(host string) (net.IP, error) {
	parts := strings.Split(host, ".")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 || len(parts) > 4 {
		return nil, errHost
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, err := parseIPv4Number(p)
		if err != nil {
			return nil, err
		}
		nums[i] = n
	}
	last := len(nums) - 1
	for _, n := range nums[:last] {
		if n > 255 {
			return nil, errHost
		}
	}
	if nums[last] >= uint64(1)<<(8*(5-len(nums))) {
		return nil, errHost
	}
	v := nums[last]
	for i, n := range nums[:last] {
		v += n << (8 * (3 - i))
	}
	return net.IPv4(byte(v>>24&0xff), byte(v>>16&0xff), byte(v>>8&0xff), byte(v&0xff)).To4(), nil
}

func parseIPv4Number(s string) (uint64, error) {
	if s == "" {
		return 0, errHost
	}
	radix := 10
	switch {
	case len(s) >= 2 && (s[:2] == "0x" || s[:2] == "0X"):
		s, radix = s[2:], 16
	case len(s) >= 2 && s[0] == '0':
		s, radix = s[1:], 8
	}
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s, radix, 64)
	if err != nil {
		return 0, errHost
	}
	return n, nil
}

// canonicalPattern puts a host pattern in the form that hosts are in, so that a list written in Unicode names the
// hosts that the same names in Punycode, in capitals or in fullwidth letters are. Ranges of addresses and what
// cannot be read as a name are left as they are.
func canonicalPattern(pattern string) string {
	p := strings.ToLower(strings.TrimSpace(pattern))
	if len(p) > 1 && strings.HasSuffix(p, ".") {
		p = p[:len(p)-1] // a host has no trailing dot either
	}
	if p == "" || p == "*" {
		return p
	}
	ascii := true
	for i := 0; i < len(p); i++ {
		if p[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii && !strings.Contains(p, "xn--") {
		return p
	}
	if out, err := hostProfile.ToASCII(p); err == nil {
		return strings.ToLower(out)
	}
	return p
}
