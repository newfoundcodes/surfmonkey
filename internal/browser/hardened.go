package browser

import (
	"sort"
	"strings"

	"github.com/chromedp/chromedp"
)

// The hardening profile (browser.hardened) is the command line a server
// should run Chromium with when it renders pages it does not control: no
// traffic the browser starts on its own (component and variations updates,
// field trials, optimisation hints, media routing, domain reliability and
// crash reports, network-time and safe-browsing lookups), no local
// integrations (default apps, extensions, keychains, speech, printing,
// background mode) and no prompts. Rendering is unaffected: pages still
// load their fonts, scripts, media and WebGL.

// hardenedSwitches are the boolean switches the profile adds. chromedp's
// defaults already carry --disable-background-networking,
// --disable-component-update, --disable-breakpad, --disable-sync,
// --disable-default-apps, --disable-extensions, --metrics-recording-only
// and --no-first-run; these complete the set.
var hardenedSwitches = []string{
	"disable-field-trial-config",
	"disable-variations-seed-fetch",
	"disable-crash-reporter",
	"disable-background-mode",
	"disable-speech-api",
	"disable-print-preview",
	"disable-session-crashed-bubble",
	"disable-infobars",
	"deny-permission-prompts",
	"no-service-autorun",
	"noerrdialogs",
	"disable-cloud-import",
	"disable-gaia-services",
	"disable-logging-redirect",
	"disable-oopr-debug-crash-dump",
	"disable-renderer-backgrounding",
}

// hardenedFeatures are turned off with --disable-features, on top of the
// defaults (Translate, BlinkGenPropertyTrees). Unknown names are ignored by
// Chromium, so the list can name features of several versions.
var hardenedFeatures = []string{
	"OptimizationHints",
	"OptimizationHintsFetching",
	"OptimizationTargetPrediction",
	"OptimizationGuideModelDownloading",
	"MediaRouter",
	"DialMediaRouteProvider",
	"CastMediaRouteProvider",
	"GlobalMediaControls",
	"AutofillServerCommunication",
	"CertificateTransparencyComponentUpdater",
	"InterestFeedContentSuggestions",
	"PrivacySandboxSettings4",
	"Prerender2",
	"PreconnectToSearch",
	"NetworkTimeServiceQuerying",
	"SafeBrowsingEnhancedProtection",
	"SegmentationPlatformFeature",
	"CrashReporting",
	"HeavyAdIntervention",
	"IsolatedWebApps",
	"WebOTP",
	"WebAuthentication",
	"WebBluetooth",
	"WebUSB",
	"WebSerial",
	"WebHID",
	"WebNFC",
	"FedCm",
	"DigitalCredentials",
	"Fledge",
	"Topics",
	"AttributionReporting",
	"SharedStorageAPI",
	"ComputePressure",
	"IdleDetection",
}

// HardenedSwitches lists the profile's command line, for documentation,
// doctor and tests.
func HardenedSwitches() []string {
	out := make([]string, 0, len(hardenedSwitches)+1)
	for _, s := range hardenedSwitches {
		out = append(out, "--"+s)
	}
	feats := append([]string{}, hardenedFeatures...)
	sort.Strings(feats)
	out = append(out, "--disable-features="+strings.Join(feats, ","))
	return out
}

// hardenedOptions returns the allocator options of the profile. The
// disable-features switch replaces chromedp's, so the defaults are merged
// into it; later --disable-features entries in browser.args are merged by
// the caller the same way.
func hardenedOptions(baseFeatures []string) []chromedp.ExecAllocatorOption {
	opts := make([]chromedp.ExecAllocatorOption, 0, len(hardenedSwitches)+1)
	for _, s := range hardenedSwitches {
		opts = append(opts, chromedp.Flag(s, true))
	}
	opts = append(opts, chromedp.Flag("disable-features", strings.Join(mergeFeatures(baseFeatures, hardenedFeatures), ",")))
	return opts
}

// mergeFeatures joins feature lists without duplicates, keeping order.
func mergeFeatures(lists ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range lists {
		for _, f := range l {
			for _, part := range strings.Split(f, ",") {
				part = strings.TrimSpace(part)
				if part == "" || seen[part] {
					continue
				}
				seen[part] = true
				out = append(out, part)
			}
		}
	}
	return out
}

// defaultDisabledFeatures are the features chromedp's default options turn
// off; kept in step with chromedp.DefaultExecAllocatorOptions.
var defaultDisabledFeatures = []string{"Translate", "BlinkGenPropertyTrees"}
