package devices

import (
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
