package devices

import (
	"strings"
	"testing"
)

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Whatever name arrives in a request, Lookup answers with a device that can be used or says there is none, and
// a device that was found is found again by its own name and by its slug.
func FuzzLookup(f *testing.F) {
	for _, d := range All() {
		f.Add(d.Name)
		f.Add(d.Slug)
	}
	for _, s := range []string{"", " ", "iPhone 14 PRO", "  pixel 7 ", "iphone--14---pro", "../etc/passwd", "iPhone\x0014", "ÅÄÖ", "-", "landscape"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		d, ok := Lookup(name)
		if !ok {
			if d != (Device{}) {
				t.Fatalf("no device found for %q but a value came back: %+v", name, d)
			}
			return
		}
		if d.Name == "" || d.Slug == "" || d.UserAgent == "" {
			t.Fatalf("incomplete device for %q: %+v", name, d)
		}
		if d.Width <= 0 || d.Height <= 0 || d.DeviceScaleFactor <= 0 {
			t.Fatalf("a viewport that cannot be set for %q: %dx%d @%v", name, d.Width, d.Height, d.DeviceScaleFactor)
		}
		for _, again := range []string{d.Name, d.Slug, strings.ToLower(d.Name)} {
			back, ok := Lookup(again)
			if !ok || back.Slug != d.Slug {
				t.Fatalf("%q found %s, but looking it up by %q gives %v %v", name, d.Slug, again, back.Slug, ok)
			}
		}
		if isASCII(name) {
			if upper, ok := Lookup(strings.ToUpper(name)); !ok || upper.Slug != d.Slug {
				t.Fatalf("lookup is case sensitive for %q", name)
			}
		}
	})
}

// Search only returns devices of the catalogue, each once, every one of which matches what was asked.
func FuzzSearch(f *testing.F) {
	for _, s := range [][2]string{{"", ""}, {"iphone", ""}, {"", "phone"}, {"PIXEL", "Phone"}, {"samsung", "tablet"}, {"%", ""}, {"\x00", "x"}, {"é", ""}} {
		f.Add(s[0], s[1])
	}
	known := map[string]bool{}
	for _, d := range All() {
		known[d.Slug] = true
	}
	f.Fuzz(func(t *testing.T, q, category string) {
		got := Search(q, category)
		if got == nil {
			t.Fatalf("Search returns an empty list, not null")
		}
		seen := map[string]bool{}
		needle := strings.ToLower(strings.TrimSpace(q))
		for _, d := range got {
			if !known[d.Slug] {
				t.Fatalf("%s is not in the catalogue", d.Slug)
			}
			if seen[d.Slug] {
				t.Fatalf("%s twice", d.Slug)
			}
			seen[d.Slug] = true
			if category != "" && !strings.EqualFold(d.Category, category) {
				t.Fatalf("%s is a %s, not a %s", d.Slug, d.Category, category)
			}
			if needle != "" && !strings.Contains(strings.ToLower(d.Name), needle) && !strings.Contains(strings.ToLower(d.Vendor), needle) {
				t.Fatalf("%s matches neither by name nor vendor: %q", d.Slug, q)
			}
		}
		if needle == "" && category == "" && len(got) != len(All()) {
			t.Fatalf("asking for nothing in particular returns every device: %d of %d", len(got), len(All()))
		}
	})
}
