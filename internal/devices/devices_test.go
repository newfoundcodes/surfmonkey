package devices

import (
	"strings"
	"testing"
)

func TestLookup(t *testing.T) {
	for _, name := range []string{"iPhone 14 Pro", "iphone 14 pro", "iphone-14-pro", "IPHONE-14-PRO"} {
		d, ok := Lookup(name)
		if !ok || d.Width != 393 || !d.Mobile || !d.HasTouch {
			t.Errorf("lookup %q failed: %+v %v", name, d, ok)
		}
	}
	l, ok := Lookup("iPhone 14 Pro landscape")
	if !ok || l.Width != 852 || !l.Landscape {
		t.Fatalf("landscape variant: %+v", l)
	}
	if _, ok := Lookup("Nokia 3310"); ok {
		t.Fatal("unknown device should not resolve")
	}
}

func TestCatalogueConsistency(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range All() {
		if d.Name == "" || d.Slug == "" || d.UserAgent == "" || d.Width <= 0 || d.Height <= 0 || d.DeviceScaleFactor <= 0 {
			t.Errorf("incomplete device %+v", d)
		}
		if seen[d.Slug] {
			t.Errorf("duplicate slug %s", d.Slug)
		}
		seen[d.Slug] = true
		if d.Category == "" {
			t.Errorf("device %s has no category", d.Name)
		}
	}
	if len(All()) < 100 {
		t.Fatalf("expected a rich catalogue, got %d", len(All()))
	}
	if len(Categories()) < 5 {
		t.Fatalf("categories %v", Categories())
	}
}

func TestSearch(t *testing.T) {
	phones := Search("", "phone")
	for _, d := range phones {
		if d.Category != "phone" {
			t.Fatalf("category filter leaked %s", d.Category)
		}
	}
	if len(Search("pixel", "")) == 0 {
		t.Fatal("search by name failed")
	}
	if len(Search("samsung", "")) == 0 {
		t.Fatal("search by vendor failed")
	}
}

func TestNetworkPresets(t *testing.T) {
	p, ok := LookupNetworkPreset("Slow 3G")
	if !ok || p.LatencyMs != 2000 {
		t.Fatalf("slow-3g lookup: %+v %v", p, ok)
	}
	if _, ok := LookupNetworkPreset("warp"); ok {
		t.Fatal("unknown preset")
	}
	off, _ := LookupNetworkPreset("offline")
	if !off.Offline {
		t.Fatal("offline preset should be offline")
	}
	if len(NetworkPresets()) < 10 {
		t.Fatal("expected several presets")
	}
}

// The list is a JSON array in the API, so a search that finds nothing is an empty list and not nil.
func TestSearchWithoutAMatchIsAnEmptyList(t *testing.T) {
	got := Search("no such device anywhere", "")
	if got == nil || len(got) != 0 {
		t.Fatalf("want an empty list that is not nil, got %#v", got)
	}
	if got := Search("", "no-such-category"); got == nil || len(got) != 0 {
		t.Fatalf("want an empty list that is not nil, got %#v", got)
	}
}

// The catalogue is looked up by name and by slug, so neither may belong to two devices, and a slug is a
// slug: lower case letters, digits and single dashes.
func TestTheCatalogueHasOneDevicePerNameAndSlug(t *testing.T) {
	names, slugs := map[string]string{}, map[string]string{}
	for _, d := range All() {
		if prev, dup := names[strings.ToLower(d.Name)]; dup {
			t.Errorf("the name %q belongs to %s and %s", d.Name, prev, d.Slug)
		}
		names[strings.ToLower(d.Name)] = d.Slug
		if prev, dup := slugs[d.Slug]; dup {
			t.Errorf("the slug %q belongs to %s and %s", d.Slug, prev, d.Name)
		}
		slugs[d.Slug] = d.Name
		if d.Slug != slug(d.Slug) {
			t.Errorf("slug %q is not in slug form (%q)", d.Slug, slug(d.Slug))
		}
	}
}

func TestLandscapeSwapsTheViewportAndOnlyThat(t *testing.T) {
	for _, d := range All() {
		l := d.Landscaped()
		if l.Width != d.Height || l.Height != d.Width || !l.Landscape {
			t.Errorf("%s: landscape variant is %dx%d landscape=%v", d.Name, l.Width, l.Height, l.Landscape)
		}
		if l.UserAgent != d.UserAgent || l.DeviceScaleFactor != d.DeviceScaleFactor || l.Mobile != d.Mobile || l.HasTouch != d.HasTouch {
			t.Errorf("%s: landscape changes more than the viewport", d.Name)
		}
		if again := l.Landscaped(); again.Width != d.Width || again.Height != d.Height {
			t.Errorf("%s: turning twice is not turning back", d.Name)
		}
	}
}
