// Package devices holds device descriptors used for emulation.
package devices

import (
	"sort"
	"strings"
)

// Device describes an emulated device.
type Device struct {
	Name              string  `json:"name" doc:"Preset name used in requests." example:"iPhone 14 Pro"`
	Slug              string  `json:"slug" doc:"URL safe identifier." example:"iphone-14-pro"`
	Category          string  `json:"category" doc:"Device category." enum:"phone,tablet,desktop,laptop,tv,watch,foldable"`
	Vendor            string  `json:"vendor,omitempty" doc:"Manufacturer."`
	UserAgent         string  `json:"userAgent" doc:"User agent string."`
	Width             int     `json:"width" doc:"Viewport width in CSS pixels."`
	Height            int     `json:"height" doc:"Viewport height in CSS pixels."`
	DeviceScaleFactor float64 `json:"deviceScaleFactor" doc:"Device pixel ratio."`
	Mobile            bool    `json:"mobile" doc:"Mobile viewport behaviour."`
	HasTouch          bool    `json:"hasTouch" doc:"Touch input support."`
	Landscape         bool    `json:"landscape" doc:"Landscape orientation."`
	Platform          string  `json:"platform,omitempty" doc:"navigator.platform value."`
}

// Landscaped returns a landscape variant of the device.
func (d Device) Landscaped() Device {
	out := d
	out.Width, out.Height = d.Height, d.Width
	out.Landscape = true
	out.Name = d.Name + " landscape"
	out.Slug = d.Slug + "-landscape"
	return out
}

const (
	uaIPhone16   = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	uaIPhone15   = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
	uaIPhone13   = "Mozilla/5.0 (iPhone; CPU iPhone OS 15_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/15.0 Mobile/15E148 Safari/604.1"
	uaIPhoneSE   = "Mozilla/5.0 (iPhone; CPU iPhone OS 16_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.0 Mobile/15E148 Safari/604.1"
	uaIPad       = "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
	uaIPadPro    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
	uaPixel8     = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Mobile Safari/537.36"
	uaPixel7     = "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"
	uaPixel5     = "Mozilla/5.0 (Linux; Android 11; Pixel 5) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"
	uaGalaxyS24  = "Mozilla/5.0 (Linux; Android 14; SM-S921B) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Mobile Safari/537.36"
	uaGalaxyS20  = "Mozilla/5.0 (Linux; Android 10; SM-G981B) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"
	uaGalaxyFold = "Mozilla/5.0 (Linux; Android 14; SM-F956B) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Mobile Safari/537.36"
	uaGalaxyTab  = "Mozilla/5.0 (Linux; Android 13; SM-X910) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	uaAndroidTab = "Mozilla/5.0 (Linux; Android 12; Nexus 10) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	uaMacChrome  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	uaMacSafari  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15"
	uaWinChrome  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	uaWinEdge    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36 Edg/124.0.0.0"
	uaWinFirefox = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:125.0) Gecko/20100101 Firefox/125.0"
	uaLinux      = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	uaChromebook = "Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	uaKindle     = "Mozilla/5.0 (Linux; U; en-us; KFAPWI Build/JDQ39) AppleWebKit/535.19 (KHTML, like Gecko) Silk/3.13 Safari/535.19 Silk-Accelerated=true"
	uaTV         = "Mozilla/5.0 (Linux; Android 11; SMART-TV) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/110.0.0.0 TV Safari/537.36"
	uaWatch      = "Mozilla/5.0 (Linux; Android 13; Galaxy Watch) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"
	uaBot        = "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Googlebot/2.1; +http://www.google.com/bot.html) Chrome/124.0.0.0 Safari/537.36"
	uaBotMobile  = "Mozilla/5.0 (Linux; Android 6.0.1; Nexus 5X Build/MMB29P) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Mobile Safari/537.36 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
)

func phone(name, vendor, ua string, w, h int, dsf float64) Device {
	return Device{Name: name, Slug: slug(name), Category: "phone", Vendor: vendor, UserAgent: ua, Width: w, Height: h, DeviceScaleFactor: dsf, Mobile: true, HasTouch: true, Platform: platformFor(ua)}
}

func tablet(name, vendor, ua string, w, h int, dsf float64) Device {
	return Device{Name: name, Slug: slug(name), Category: "tablet", Vendor: vendor, UserAgent: ua, Width: w, Height: h, DeviceScaleFactor: dsf, Mobile: true, HasTouch: true, Platform: platformFor(ua)}
}

func desktop(name, category, ua string, w, h int, dsf float64) Device {
	return Device{Name: name, Slug: slug(name), Category: category, UserAgent: ua, Width: w, Height: h, DeviceScaleFactor: dsf, Platform: platformFor(ua)}
}

func platformFor(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"):
		return "iPhone"
	case strings.Contains(ua, "iPad"):
		return "iPad"
	case strings.Contains(ua, "Android"):
		return "Linux armv8l"
	case strings.Contains(ua, "Macintosh"):
		return "MacIntel"
	case strings.Contains(ua, "Windows"):
		return "Win32"
	case strings.Contains(ua, "CrOS"), strings.Contains(ua, "Linux"):
		return "Linux x86_64"
	}
	return ""
}

func slug(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

var portrait = []Device{
	// Apple phones
	phone("iPhone SE", "Apple", uaIPhoneSE, 375, 667, 2),
	phone("iPhone 8", "Apple", uaIPhone13, 375, 667, 2),
	phone("iPhone 8 Plus", "Apple", uaIPhone13, 414, 736, 3),
	phone("iPhone X", "Apple", uaIPhone13, 375, 812, 3),
	phone("iPhone XR", "Apple", uaIPhone13, 414, 896, 2),
	phone("iPhone 11", "Apple", uaIPhone13, 414, 896, 2),
	phone("iPhone 11 Pro", "Apple", uaIPhone13, 375, 812, 3),
	phone("iPhone 11 Pro Max", "Apple", uaIPhone13, 414, 896, 3),
	phone("iPhone 12", "Apple", uaIPhone13, 390, 844, 3),
	phone("iPhone 12 Mini", "Apple", uaIPhone13, 375, 812, 3),
	phone("iPhone 12 Pro Max", "Apple", uaIPhone13, 428, 926, 3),
	phone("iPhone 13", "Apple", uaIPhone13, 390, 844, 3),
	phone("iPhone 13 Mini", "Apple", uaIPhone13, 375, 812, 3),
	phone("iPhone 13 Pro Max", "Apple", uaIPhone13, 428, 926, 3),
	phone("iPhone 14", "Apple", uaIPhone15, 390, 844, 3),
	phone("iPhone 14 Plus", "Apple", uaIPhone15, 428, 926, 3),
	phone("iPhone 14 Pro", "Apple", uaIPhone15, 393, 852, 3),
	phone("iPhone 14 Pro Max", "Apple", uaIPhone15, 430, 932, 3),
	phone("iPhone 15", "Apple", uaIPhone15, 393, 852, 3),
	phone("iPhone 15 Plus", "Apple", uaIPhone15, 430, 932, 3),
	phone("iPhone 15 Pro", "Apple", uaIPhone15, 393, 852, 3),
	phone("iPhone 15 Pro Max", "Apple", uaIPhone15, 430, 932, 3),
	phone("iPhone 16", "Apple", uaIPhone16, 393, 852, 3),
	phone("iPhone 16 Plus", "Apple", uaIPhone16, 430, 932, 3),
	phone("iPhone 16 Pro", "Apple", uaIPhone16, 402, 874, 3),
	phone("iPhone 16 Pro Max", "Apple", uaIPhone16, 440, 956, 3),
	// Android phones
	phone("Pixel 5", "Google", uaPixel5, 393, 851, 2.75),
	phone("Pixel 7", "Google", uaPixel7, 412, 915, 2.625),
	phone("Pixel 7 Pro", "Google", uaPixel7, 412, 892, 3.5),
	phone("Pixel 8", "Google", uaPixel8, 412, 915, 2.625),
	phone("Pixel 8 Pro", "Google", uaPixel8, 448, 998, 3),
	phone("Pixel 9", "Google", uaPixel8, 412, 923, 2.625),
	phone("Galaxy S20", "Samsung", uaGalaxyS20, 360, 800, 3),
	phone("Galaxy S20 Ultra", "Samsung", uaGalaxyS20, 412, 915, 3.5),
	phone("Galaxy S21", "Samsung", uaGalaxyS20, 360, 800, 3),
	phone("Galaxy S23", "Samsung", uaGalaxyS24, 360, 780, 3),
	phone("Galaxy S24", "Samsung", uaGalaxyS24, 360, 780, 3),
	phone("Galaxy S24 Ultra", "Samsung", uaGalaxyS24, 384, 824, 3.75),
	phone("Galaxy A51", "Samsung", uaGalaxyS20, 412, 914, 2.625),
	phone("Galaxy Note 20", "Samsung", uaGalaxyS20, 412, 915, 2.625),
	phone("Moto G Power", "Motorola", uaPixel5, 412, 823, 1.75),
	phone("OnePlus 12", "OnePlus", uaPixel8, 412, 919, 3.5),
	phone("Xiaomi 14", "Xiaomi", uaPixel8, 393, 873, 3),
	phone("Nexus 5X", "Google", uaBotMobile, 412, 732, 2.625),
	// Foldables
	{Name: "Galaxy Z Fold 6 (folded)", Slug: "galaxy-z-fold-6-folded", Category: "foldable", Vendor: "Samsung", UserAgent: uaGalaxyFold, Width: 344, Height: 882, DeviceScaleFactor: 2.625, Mobile: true, HasTouch: true, Platform: "Linux armv8l"},
	{Name: "Galaxy Z Fold 6 (unfolded)", Slug: "galaxy-z-fold-6-unfolded", Category: "foldable", Vendor: "Samsung", UserAgent: uaGalaxyFold, Width: 832, Height: 904, DeviceScaleFactor: 2.625, Mobile: true, HasTouch: true, Platform: "Linux armv8l"},
	{Name: "Pixel Fold (folded)", Slug: "pixel-fold-folded", Category: "foldable", Vendor: "Google", UserAgent: uaPixel8, Width: 372, Height: 900, DeviceScaleFactor: 3, Mobile: true, HasTouch: true, Platform: "Linux armv8l"},
	{Name: "Pixel Fold (unfolded)", Slug: "pixel-fold-unfolded", Category: "foldable", Vendor: "Google", UserAgent: uaPixel8, Width: 841, Height: 701, DeviceScaleFactor: 2.5, Mobile: true, HasTouch: true, Platform: "Linux armv8l"},
	// Tablets
	tablet("iPad Mini", "Apple", uaIPad, 768, 1024, 2),
	tablet("iPad", "Apple", uaIPad, 810, 1080, 2),
	tablet("iPad Air", "Apple", uaIPad, 820, 1180, 2),
	tablet("iPad Pro 11", "Apple", uaIPadPro, 834, 1194, 2),
	tablet("iPad Pro 12.9", "Apple", uaIPadPro, 1024, 1366, 2),
	tablet("Galaxy Tab S9", "Samsung", uaGalaxyTab, 800, 1280, 2),
	tablet("Galaxy Tab S9 Ultra", "Samsung", uaGalaxyTab, 1848, 2960, 2),
	tablet("Nexus 10", "Google", uaAndroidTab, 800, 1280, 2),
	tablet("Surface Pro 7", "Microsoft", uaWinEdge, 912, 1368, 2),
	tablet("Surface Duo", "Microsoft", uaPixel5, 540, 720, 2.5),
	tablet("Kindle Fire HDX", "Amazon", uaKindle, 800, 1280, 2),
	// Desktops and laptops
	desktop("Desktop 1920x1080", "desktop", uaWinChrome, 1920, 1080, 1),
	desktop("Desktop 1920x1080 HiDPI", "desktop", uaMacChrome, 1920, 1080, 2),
	desktop("Desktop 2560x1440", "desktop", uaWinChrome, 2560, 1440, 1),
	desktop("Desktop 3840x2160", "desktop", uaWinChrome, 3840, 2160, 1),
	desktop("Desktop 1366x768", "desktop", uaWinChrome, 1366, 768, 1),
	desktop("Desktop 1536x864", "desktop", uaWinChrome, 1536, 864, 1.25),
	desktop("Desktop 1280x720", "desktop", uaLinux, 1280, 720, 1),
	desktop("Desktop 1024x768", "desktop", uaWinChrome, 1024, 768, 1),
	desktop("Desktop 800x600", "desktop", uaWinChrome, 800, 600, 1),
	desktop("MacBook Air 13", "laptop", uaMacChrome, 1440, 900, 2),
	desktop("MacBook Pro 14", "laptop", uaMacChrome, 1512, 982, 2),
	desktop("MacBook Pro 16", "laptop", uaMacChrome, 1728, 1117, 2),
	desktop("MacBook Pro 16 Safari", "laptop", uaMacSafari, 1728, 1117, 2),
	desktop("Windows Laptop 1080p", "laptop", uaWinChrome, 1920, 1080, 1.25),
	desktop("Windows Edge 1080p", "laptop", uaWinEdge, 1920, 1080, 1),
	desktop("Windows Firefox 1080p", "laptop", uaWinFirefox, 1920, 1080, 1),
	desktop("Linux Desktop", "desktop", uaLinux, 1920, 1080, 1),
	desktop("Chromebook", "laptop", uaChromebook, 1366, 768, 1),
	desktop("Surface Laptop", "laptop", uaWinEdge, 1504, 1000, 1.5),
	desktop("4K TV", "tv", uaTV, 3840, 2160, 1),
	desktop("1080p TV", "tv", uaTV, 1920, 1080, 1),
	{Name: "Galaxy Watch", Slug: "galaxy-watch", Category: "watch", Vendor: "Samsung", UserAgent: uaWatch, Width: 396, Height: 396, DeviceScaleFactor: 1.5, Mobile: true, HasTouch: true, Platform: "Linux armv8l"},
	// Crawlers
	desktop("Googlebot Desktop", "desktop", uaBot, 1024, 1024, 1),
	phone("Googlebot Smartphone", "Google", uaBotMobile, 412, 732, 2.625),
}

var (
	all   []Device
	index map[string]Device
)

func init() {
	index = map[string]Device{}
	for _, d := range portrait {
		all = append(all, d)
		index[strings.ToLower(d.Name)] = d
		index[d.Slug] = d
		if d.Category == "phone" || d.Category == "tablet" || d.Category == "foldable" {
			l := d.Landscaped()
			all = append(all, l)
			index[strings.ToLower(l.Name)] = l
			index[l.Slug] = l
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Category != all[j].Category {
			return all[i].Category < all[j].Category
		}
		return all[i].Name < all[j].Name
	})
}

// All returns every device including landscape variants.
func All() []Device { return append([]Device{}, all...) }

// Categories returns the distinct categories.
func Categories() []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range all {
		if !seen[d.Category] {
			seen[d.Category] = true
			out = append(out, d.Category)
		}
	}
	sort.Strings(out)
	return out
}

// Lookup finds a device by name or slug (case insensitive).
func Lookup(name string) (Device, bool) {
	n := strings.TrimSpace(strings.ToLower(name))
	if d, ok := index[n]; ok {
		return d, true
	}
	if d, ok := index[slug(name)]; ok {
		return d, true
	}
	return Device{}, false
}

// Search returns devices whose name, vendor or category contains q.
func Search(q, category string) []Device {
	q = strings.ToLower(strings.TrimSpace(q))
	out := []Device{}
	for _, d := range all {
		if category != "" && !strings.EqualFold(d.Category, category) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(d.Name), q) && !strings.Contains(strings.ToLower(d.Vendor), q) {
			continue
		}
		out = append(out, d)
	}
	return out
}
