package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/security"
	"github.com/chromedp/chromedp"

	"github.com/newfoundcodes/surfmonkey/internal/blockpresets"
	"github.com/newfoundcodes/surfmonkey/internal/devices"
)

// Emulation returns the effective emulation state of the page.
func (p *Page) Emulation() EmulationOptions {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.emulation
}

// Viewport returns the current viewport.
func (p *Page) Viewport() Viewport {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.viewport
}

// validateViewport checks a viewport against the configured limits.
func (p *Page) validateViewport(v Viewport) error {
	l := p.engine.lim()
	if v.Width <= 0 || v.Height <= 0 {
		return NewError(CodeInvalidArgument, "viewport width and height must be positive")
	}
	if v.Width > l.MaxViewportWidth || v.Height > l.MaxViewportHeight {
		return NewError(CodeInvalidArgument, "viewport exceeds the maximum of %dx%d", l.MaxViewportWidth, l.MaxViewportHeight)
	}
	if v.DeviceScaleFactor < 0 || (l.MaxDeviceScaleFactor > 0 && v.DeviceScaleFactor > l.MaxDeviceScaleFactor) {
		return NewError(CodeInvalidArgument, "deviceScaleFactor must be between 0 and %g", l.MaxDeviceScaleFactor)
	}
	return nil
}

// setViewport applies a viewport. Callers hold the page lock.
func (p *Page) setViewport(ctx context.Context, v Viewport) error {
	if err := p.validateViewport(v); err != nil {
		return err
	}
	if v.DeviceScaleFactor == 0 {
		v.DeviceScaleFactor = 1
	}
	orientation := &emulation.ScreenOrientation{Type: emulation.ScreenOrientationTypePortraitPrimary, Angle: 0}
	if v.Landscape {
		orientation = &emulation.ScreenOrientation{Type: emulation.ScreenOrientationTypeLandscapePrimary, Angle: 90}
	}
	params := emulation.SetDeviceMetricsOverrideParams{
		Width:             int64(v.Width),
		Height:            int64(v.Height),
		DeviceScaleFactor: v.DeviceScaleFactor,
		Mobile:            v.Mobile,
		ScreenWidth:       int64(v.Width),
		ScreenHeight:      int64(v.Height),
		ScreenOrientation: orientation,
	}
	if _, err := call(ctx, p, emulation.SetDeviceMetricsOverride, params); err != nil {
		return WrapError(CodeProtocol, err, "set viewport")
	}
	if _, err := call(ctx, p, emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{Enabled: v.HasTouch, MaxTouchPoints: touchPoints(v.HasTouch)}); err != nil {
		return WrapError(CodeProtocol, err, "set touch emulation")
	}
	p.stateMu.Lock()
	p.viewport = v
	p.stateMu.Unlock()
	return nil
}

func touchPoints(enabled bool) int64 {
	if enabled {
		return 5
	}
	return 1
}

// SetViewport applies a viewport with exclusive access.
func (p *Page) SetViewport(ctx context.Context, v Viewport) error {
	return p.Do(ctx, 0, func(ctx context.Context) error { return p.setViewport(ctx, v) })
}

// ApplyEmulation applies emulation options with exclusive access.
func (p *Page) ApplyEmulation(ctx context.Context, o EmulationOptions) error {
	return p.Do(ctx, 0, func(ctx context.Context) error { return p.applyEmulation(ctx, o) })
}

// checkEnums refuses a value that is not one of the values its field documents (the enum tag of the field). The
// browser takes any text for a media feature and ignores what it does not know, and the page then reports what it
// was given: a value the API does not document would come back in a response that cannot hold it.
func checkEnums(o EmulationOptions) error {
	v := reflect.ValueOf(o)
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		list := t.Field(i).Tag.Get("enum")
		if list == "" || v.Field(i).Kind() != reflect.String || v.Field(i).String() == "" {
			continue
		}
		if value := v.Field(i).String(); !slices.Contains(strings.Split(list, ","), value) {
			name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			return NewError(CodeInvalidArgument, "%s must be one of %s, not %q", name, strings.ReplaceAll(list, ",", ", "), value)
		}
	}
	return nil
}

// applyEmulation applies every option set in o. Callers hold the page lock.
func (p *Page) applyEmulation(ctx context.Context, o EmulationOptions) error {
	if err := checkEnums(o); err != nil {
		return err
	}
	if len(o.BlockPresets) > 0 {
		names, err := blockpresets.Normalize(o.BlockPresets)
		if err != nil {
			return NewError(CodeNotFound, "%v", err)
		}
		o.BlockPresets = names
	}
	limits := p.engine.lim()
	if o.Device != "" {
		d, ok := devices.Lookup(o.Device)
		if !ok {
			return NewError(CodeNotFound, "unknown device preset %q", o.Device)
		}
		vp := Viewport{Width: d.Width, Height: d.Height, DeviceScaleFactor: d.DeviceScaleFactor, Mobile: d.Mobile, HasTouch: d.HasTouch, Landscape: d.Landscape}
		if err := p.setViewport(ctx, vp); err != nil {
			return err
		}
		if o.UserAgent == "" {
			o.UserAgent = d.UserAgent
		}
		if o.Platform == "" {
			o.Platform = d.Platform
		}
	}
	if o.Viewport != nil {
		v := *o.Viewport
		if v.DeviceScaleFactor == 0 {
			v.DeviceScaleFactor = 1
		}
		if err := p.setViewport(ctx, v); err != nil {
			return err
		}
	}
	if o.UserAgent != "" || o.AcceptLanguage != "" || o.Platform != "" || o.UserAgentClientHint != nil {
		cur := p.Emulation()
		ua := o.UserAgent
		if ua == "" {
			ua = cur.UserAgent
		}
		if ua == "" {
			ua = p.inst.version.UserAgent
		}
		params := emulation.SetUserAgentOverrideParams{UserAgent: strings.ReplaceAll(ua, "HeadlessChrome", "Chrome")}
		if o.AcceptLanguage != "" {
			params.AcceptLanguage = o.AcceptLanguage
		} else if cur.AcceptLanguage != "" {
			params.AcceptLanguage = cur.AcceptLanguage
		}
		if o.Platform != "" {
			params.Platform = o.Platform
		} else if cur.Platform != "" {
			params.Platform = cur.Platform
		}
		if o.UserAgentClientHint != nil {
			md := &emulation.UserAgentMetadata{Platform: o.UserAgentClientHint.Platform, PlatformVersion: o.UserAgentClientHint.PlatformVersion, Architecture: o.UserAgentClientHint.Architecture, Model: o.UserAgentClientHint.Model, Mobile: o.UserAgentClientHint.Mobile}
			for _, b := range o.UserAgentClientHint.Brands {
				md.Brands = append(md.Brands, &emulation.UserAgentBrandVersion{Brand: b.Brand, Version: b.Version})
			}
			params.UserAgentMetadata = md
		}
		if _, err := call(ctx, p, emulation.SetUserAgentOverride, params); err != nil {
			return WrapError(CodeProtocol, err, "set user agent")
		}
	}
	if o.Locale != "" {
		if _, err := call(ctx, p, emulation.SetLocaleOverride, emulation.SetLocaleOverrideParams{Locale: o.Locale}); err != nil {
			return WrapError(CodeInvalidArgument, err, "set locale %q", o.Locale)
		}
	}
	if o.Timezone != "" {
		if _, err := call(ctx, p, emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: o.Timezone}); err != nil {
			return WrapError(CodeInvalidArgument, err, "set timezone %q", o.Timezone)
		}
	}
	if o.Geolocation != nil {
		if err := o.Geolocation.Validate(); err != nil {
			return err
		}
		acc := o.Geolocation.Accuracy
		if acc <= 0 {
			acc = 1
		}
		if _, err := call(ctx, p, emulation.SetGeolocationOverride, emulation.SetGeolocationOverrideParams{Latitude: ptr(o.Geolocation.Latitude), Longitude: ptr(o.Geolocation.Longitude), Accuracy: ptr(acc)}); err != nil {
			return WrapError(CodeProtocol, err, "set geolocation")
		}
		if err := p.grantPermissions(ctx, []string{"geolocation"}); err != nil {
			return err
		}
	}
	if o.ColorScheme != "" || o.ReducedMotion != "" || o.ForcedColors != "" || o.Contrast != "" || o.Media != "" || o.ReducedTransparency != "" {
		cur := p.Emulation()
		pick := func(nv, old string) string {
			if nv != "" {
				return nv
			}
			return old
		}
		merged := EmulationOptions{
			Media:               pick(o.Media, cur.Media),
			ColorScheme:         pick(o.ColorScheme, cur.ColorScheme),
			ReducedMotion:       pick(o.ReducedMotion, cur.ReducedMotion),
			ForcedColors:        pick(o.ForcedColors, cur.ForcedColors),
			Contrast:            pick(o.Contrast, cur.Contrast),
			ReducedTransparency: pick(o.ReducedTransparency, cur.ReducedTransparency),
		}
		if err := p.setEmulatedMedia(ctx, merged); err != nil {
			return err
		}
	}
	if o.JavaScriptEnabled != nil {
		if _, err := call(ctx, p, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: !*o.JavaScriptEnabled}); err != nil {
			return WrapError(CodeProtocol, err, "toggle javascript")
		}
	}
	if o.NetworkPreset != "" {
		preset, ok := devices.LookupNetworkPreset(o.NetworkPreset)
		if !ok {
			return NewError(CodeNotFound, "unknown network preset %q", o.NetworkPreset)
		}
		o.Network = &NetworkConditions{Offline: preset.Offline, LatencyMs: preset.LatencyMs, DownloadThroughput: preset.DownloadThroughput, UploadThroughput: preset.UploadThroughput, ConnectionType: preset.ConnectionType}
	}
	if o.Network != nil {
		if err := p.setNetworkConditions(ctx, *o.Network); err != nil {
			return err
		}
	}
	if o.CPUThrottlingRate > 0 {
		if o.CPUThrottlingRate > 20 {
			return NewError(CodeInvalidArgument, "cpuThrottlingRate must not exceed 20")
		}
		if _, err := call(ctx, p, emulation.SetCPUThrottlingRate, emulation.SetCPUThrottlingRateParams{Rate: o.CPUThrottlingRate}); err != nil {
			return WrapError(CodeProtocol, err, "set cpu throttling")
		}
	}
	if o.HideScrollbars {
		if _, err := call(ctx, p, emulation.SetScrollbarsHidden, emulation.SetScrollbarsHiddenParams{Hidden: true}); err != nil {
			return WrapError(CodeProtocol, err, "hide scrollbars")
		}
	}
	if o.VisionDeficiency != "" {
		if _, err := call(ctx, p, emulation.SetEmulatedVisionDeficiency, emulation.SetEmulatedVisionDeficiencyParams{Type: emulation.SetEmulatedVisionDeficiencyType(o.VisionDeficiency)}); err != nil {
			return WrapError(CodeInvalidArgument, err, "set vision deficiency %q", o.VisionDeficiency)
		}
	}
	if o.AutoDarkMode != nil {
		if _, err := call(ctx, p, emulation.SetAutoDarkModeOverride, emulation.SetAutoDarkModeOverrideParams{Enabled: o.AutoDarkMode}); err != nil {
			return WrapError(CodeProtocol, err, "set auto dark mode")
		}
	}
	if len(o.Permissions) > 0 {
		if err := p.grantPermissions(ctx, o.Permissions); err != nil {
			return err
		}
	}
	if o.IgnoreHTTPSErrors {
		if _, err := call(ctx, p, security.SetIgnoreCertificateErrors, security.SetIgnoreCertificateErrorsParams{Ignore: true}); err != nil {
			return WrapError(CodeProtocol, err, "ignore certificate errors")
		}
	}
	if o.BypassCSP {
		if _, err := call(ctx, p, page.SetBypassCSP, page.SetBypassCSPParams{Enabled: true}); err != nil {
			return WrapError(CodeProtocol, err, "bypass csp")
		}
	}
	if o.HardwareConcurrency > 0 {
		if _, err := call(ctx, p, emulation.SetHardwareConcurrencyOverride, emulation.SetHardwareConcurrencyOverrideParams{HardwareConcurrency: int64(o.HardwareConcurrency)}); err != nil {
			return WrapError(CodeProtocol, err, "set hardware concurrency")
		}
	}
	if o.BackgroundColor != nil {
		c := o.BackgroundColor
		if _, err := call(ctx, p, emulation.SetDefaultBackgroundColorOverride, emulation.SetDefaultBackgroundColorOverrideParams{Color: &cdp.RGBA{R: int64(c.R), G: int64(c.G), B: int64(c.B), A: c.A}}); err != nil {
			return WrapError(CodeProtocol, err, "set background colour")
		}
	}
	if o.DisableCache {
		if _, err := call(ctx, p, network.SetCacheDisabled, network.SetCacheDisabledParams{CacheDisabled: true}); err != nil {
			return WrapError(CodeProtocol, err, "disable cache")
		}
	}
	if o.BypassServiceWorker != nil {
		if _, err := call(ctx, p, network.SetBypassServiceWorker, network.SetBypassServiceWorkerParams{Bypass: *o.BypassServiceWorker}); err != nil {
			return WrapError(CodeProtocol, err, "set service worker bypass")
		}
	}
	switch o.ServiceWorkers {
	case "":
	case "allow":
		if err := p.setServiceWorkersBlocked(ctx, false); err != nil {
			return err
		}
	case "block":
		if err := p.setServiceWorkersBlocked(ctx, true); err != nil {
			return err
		}
	default:
		return NewError(CodeInvalidArgument, "serviceWorkers must be allow or block")
	}
	if len(o.ExtraHeaders) > 0 {
		if limits.MaxHeaders > 0 && len(o.ExtraHeaders) > limits.MaxHeaders {
			return NewError(CodeInvalidArgument, "at most %d extra headers are allowed", limits.MaxHeaders)
		}
		if err := p.setExtraHeaders(ctx, o.ExtraHeaders); err != nil {
			return err
		}
	}
	if len(o.BlockURLs) > 0 || len(o.BlockPresets) > 0 {
		if err := p.applyBlocking(ctx, o); err != nil {
			return err
		}
	}
	if len(o.BlockResourceTypes) > 0 {
		types := make([]string, 0, len(o.BlockResourceTypes))
		for _, t := range o.BlockResourceTypes {
			types = append(types, canonicalResourceType(t))
		}
		if _, err := p.AddInterceptRules(ctx, []InterceptRule{{ID: "block-resource-types", Action: "block", ResourceTypes: types}}); err != nil {
			return err
		}
	}
	if o.Credentials != nil {
		if err := p.SetCredentials(ctx, o.Credentials); err != nil {
			return err
		}
	}
	for i, src := range o.InjectScripts {
		if limits.MaxScriptLength > 0 && len(src) > limits.MaxScriptLength {
			return NewError(CodeInvalidArgument, "injectScripts[%d] exceeds %d bytes", i, limits.MaxScriptLength)
		}
		if _, err := p.AddInitScript(ctx, "", src); err != nil {
			return err
		}
	}
	for i, css := range o.InjectStyles {
		if limits.MaxScriptLength > 0 && len(css) > limits.MaxScriptLength {
			return NewError(CodeInvalidArgument, "injectStyles[%d] exceeds %d bytes", i, limits.MaxScriptLength)
		}
		if _, err := p.AddInitScript(ctx, "", jsNewDocumentStyleSource(css)); err != nil {
			return err
		}
	}
	if len(o.Fonts) > 0 {
		css, err := fontFaceCSS(o.Fonts, limits.MaxUploadBytes, p.engine.policy)
		if err != nil {
			return err
		}
		if _, err := p.AddInitScript(ctx, "", jsNewDocumentStyleSource(css)); err != nil {
			return err
		}
		// Make the fonts available to the current document too.
		_, _ = p.callJS(ctx, jsInjectStyle, map[string]any{"css": css, "id": ""})
	}
	if len(o.Cookies) > 0 {
		if err := p.setCookies(ctx, o.Cookies); err != nil {
			return err
		}
	}
	if len(o.InterceptRules) > 0 {
		if _, err := p.AddInterceptRules(ctx, o.InterceptRules); err != nil {
			return err
		}
	}
	if o.TouchEmulation != nil {
		if _, err := call(ctx, p, emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{Enabled: *o.TouchEmulation, MaxTouchPoints: touchPoints(*o.TouchEmulation)}); err != nil {
			return WrapError(CodeProtocol, err, "set touch emulation")
		}
	}
	if o.FocusEmulation != nil {
		if _, err := call(ctx, p, emulation.SetFocusEmulationEnabled, emulation.SetFocusEmulationEnabledParams{Enabled: *o.FocusEmulation}); err != nil {
			return WrapError(CodeProtocol, err, "set focus emulation")
		}
	}
	if o.DocumentCookieOff {
		if _, err := call(ctx, p, emulation.SetDocumentCookieDisabled, emulation.SetDocumentCookieDisabledParams{Disabled: true}); err != nil {
			return WrapError(CodeProtocol, err, "disable document.cookie")
		}
	}
	p.mergeEmulation(o)
	return nil
}

// fontFaceCSS turns uploaded fonts into @font-face rules.
func fontFaceCSS(fonts []FontFace, maxBytes int64, policy URLPolicy) (string, error) {
	var b strings.Builder
	for i, f := range fonts {
		if strings.TrimSpace(f.Family) == "" {
			return "", NewError(CodeInvalidArgument, "fonts[%d].family is required", i)
		}
		if strings.ContainsAny(f.Family, "\"';{}\n") {
			return "", NewError(CodeInvalidArgument, "fonts[%d].family contains invalid characters", i)
		}
		if (f.ContentBase64 == "") == (f.URL == "") {
			return "", NewError(CodeInvalidArgument, "fonts[%d] needs exactly one of contentBase64 or url", i)
		}
		format := strings.ToLower(f.Format)
		var src string
		if f.ContentBase64 != "" {
			raw, err := base64.StdEncoding.DecodeString(f.ContentBase64)
			if err != nil {
				return "", NewError(CodeInvalidArgument, "fonts[%d].contentBase64 is not valid base64", i)
			}
			if maxBytes > 0 && int64(len(raw)) > maxBytes {
				return "", NewError(CodeLimitExceeded, "fonts[%d] exceeds %d bytes", i, maxBytes)
			}
			if format == "" {
				format = sniffFontFormat(raw)
			}
			mime := map[string]string{"woff2": "font/woff2", "woff": "font/woff", "truetype": "font/ttf", "opentype": "font/otf"}[format]
			if mime == "" {
				return "", NewError(CodeInvalidArgument, "fonts[%d]: unrecognised font data; set format", i)
			}
			src = "url(data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw) + ")"
		} else {
			if policy != nil {
				if err := policy.Check(context.Background(), f.URL); err != nil {
					return "", err
				}
			}
			if strings.ContainsAny(f.URL, "\"' )\n") {
				return "", NewError(CodeInvalidArgument, "fonts[%d].url contains invalid characters", i)
			}
			if format == "" {
				switch strings.ToLower(path.Ext(strings.SplitN(f.URL, "?", 2)[0])) {
				case ".woff2":
					format = "woff2"
				case ".woff":
					format = "woff"
				case ".ttf":
					format = "truetype"
				case ".otf":
					format = "opentype"
				}
			}
			src = "url(" + f.URL + ")"
		}
		if format != "" {
			src += " format(\"" + format + "\")"
		}
		fmt.Fprintf(&b, "@font-face { font-family: \"%s\"; src: %s;", f.Family, src)
		if f.Weight != "" {
			if !regexp.MustCompile(`^(normal|bold|[1-9]00)( [1-9]00)?$`).MatchString(f.Weight) {
				return "", NewError(CodeInvalidArgument, "fonts[%d].weight must be normal, bold or a value such as 400 or 100 900", i)
			}
			b.WriteString(" font-weight: " + f.Weight + ";")
		}
		switch f.Style {
		case "":
		case "normal", "italic", "oblique":
			b.WriteString(" font-style: " + f.Style + ";")
		default:
			return "", NewError(CodeInvalidArgument, "fonts[%d].style must be normal, italic or oblique", i)
		}
		switch f.Display {
		case "":
		case "auto", "block", "swap", "fallback", "optional":
			b.WriteString(" font-display: " + f.Display + ";")
		default:
			return "", NewError(CodeInvalidArgument, "fonts[%d].display is invalid", i)
		}
		if f.UnicodeRange != "" {
			if !regexp.MustCompile(`^[Uu]\+[0-9A-Fa-f?]+(-[0-9A-Fa-f]+)?(\s*,\s*[Uu]\+[0-9A-Fa-f?]+(-[0-9A-Fa-f]+)?)*$`).MatchString(f.UnicodeRange) {
				return "", NewError(CodeInvalidArgument, "fonts[%d].unicodeRange is invalid", i)
			}
			b.WriteString(" unicode-range: " + f.UnicodeRange + ";")
		}
		b.WriteString(" }\n")
	}
	return b.String(), nil
}

// sniffFontFormat recognises font containers by their magic bytes.
func sniffFontFormat(raw []byte) string {
	if len(raw) < 4 {
		return ""
	}
	switch string(raw[:4]) {
	case "wOF2":
		return "woff2"
	case "wOFF":
		return "woff"
	case "OTTO":
		return "opentype"
	case "true", "ttcf":
		return "truetype"
	}
	if raw[0] == 0 && raw[1] == 1 && raw[2] == 0 && raw[3] == 0 {
		return "truetype"
	}
	return ""
}

// setEmulatedMedia applies the media type and media features found in o
// (empty values mean "no override"). It does not touch the recorded
// emulation state, so callers can use it for temporary overrides.
func (p *Page) setEmulatedMedia(ctx context.Context, o EmulationOptions) error {
	features := []*emulation.MediaFeature{}
	add := func(name, v string) {
		if v != "" {
			features = append(features, &emulation.MediaFeature{Name: name, Value: v})
		}
	}
	add("prefers-color-scheme", o.ColorScheme)
	add("prefers-reduced-motion", o.ReducedMotion)
	add("forced-colors", o.ForcedColors)
	add("prefers-contrast", o.Contrast)
	add("prefers-reduced-transparency", o.ReducedTransparency)
	if _, err := call(ctx, p, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Media: o.Media, Features: features}); err != nil {
		return WrapError(CodeInvalidArgument, err, "set emulated media")
	}
	return nil
}

// mergeEmulation records the applied options.
func (p *Page) mergeEmulation(o EmulationOptions) {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	cur := &p.emulation
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&cur.Device, o.Device)
	set(&cur.UserAgent, o.UserAgent)
	set(&cur.AcceptLanguage, o.AcceptLanguage)
	set(&cur.Platform, o.Platform)
	set(&cur.Locale, o.Locale)
	set(&cur.Timezone, o.Timezone)
	set(&cur.ColorScheme, o.ColorScheme)
	set(&cur.ReducedMotion, o.ReducedMotion)
	set(&cur.ForcedColors, o.ForcedColors)
	set(&cur.Contrast, o.Contrast)
	set(&cur.ReducedTransparency, o.ReducedTransparency)
	set(&cur.Media, o.Media)
	set(&cur.ServiceWorkers, o.ServiceWorkers)
	set(&cur.NetworkPreset, o.NetworkPreset)
	set(&cur.VisionDeficiency, o.VisionDeficiency)
	if o.Geolocation != nil {
		cur.Geolocation = o.Geolocation
	}
	if o.JavaScriptEnabled != nil {
		cur.JavaScriptEnabled = o.JavaScriptEnabled
	}
	if o.Network != nil {
		cur.Network = o.Network
	}
	if o.CPUThrottlingRate > 0 {
		cur.CPUThrottlingRate = o.CPUThrottlingRate
	}
	cur.HideScrollbars = cur.HideScrollbars || o.HideScrollbars
	if o.AutoDarkMode != nil {
		cur.AutoDarkMode = o.AutoDarkMode
	}
	if len(o.Permissions) > 0 {
		cur.Permissions = append(cur.Permissions, o.Permissions...)
	}
	cur.IgnoreHTTPSErrors = cur.IgnoreHTTPSErrors || o.IgnoreHTTPSErrors
	cur.BypassCSP = cur.BypassCSP || o.BypassCSP
	if o.HardwareConcurrency > 0 {
		cur.HardwareConcurrency = o.HardwareConcurrency
	}
	if o.BackgroundColor != nil {
		cur.BackgroundColor = o.BackgroundColor
	}
	cur.DisableCache = cur.DisableCache || o.DisableCache
	if len(o.ExtraHeaders) > 0 {
		if cur.ExtraHeaders == nil {
			cur.ExtraHeaders = map[string]string{}
		}
		for k, v := range o.ExtraHeaders {
			cur.ExtraHeaders[k] = v
		}
	}
	if len(o.BlockURLs) > 0 {
		cur.BlockURLs = o.BlockURLs
	}
	if len(o.BlockResourceTypes) > 0 {
		cur.BlockResourceTypes = append(cur.BlockResourceTypes, o.BlockResourceTypes...)
	}
	if len(o.BlockPresets) > 0 {
		cur.BlockPresets = unionNames(cur.BlockPresets, o.BlockPresets)
	}
	if o.Credentials != nil {
		cur.Credentials = &Credentials{Username: o.Credentials.Username, Password: "***"}
	}
	if o.TouchEmulation != nil {
		cur.TouchEmulation = o.TouchEmulation
	}
	if o.FocusEmulation != nil {
		cur.FocusEmulation = o.FocusEmulation
	}
	cur.DocumentCookieOff = cur.DocumentCookieOff || o.DocumentCookieOff
	if o.UserAgentClientHint != nil {
		cur.UserAgentClientHint = o.UserAgentClientHint
	}
}

// unionNames returns the names of a followed by the names of b that are not in a, each once.
func unionNames(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, n := range list {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// blockedPatterns is what the browser is told to refuse by URL: the patterns of browser.blockedUrls, which no
// request can lift, the patterns the page asked for, and the patterns of the presets it uses. The browser takes the
// whole set with every call, so every call has to bring all of it, or a request that names a preset would lift the
// blocklist of the server and one that names patterns would lift the preset.
func (p *Page) blockedPatterns(own, presets []string) ([]string, error) {
	resolved, err := blockpresets.Resolve(presets)
	if err != nil {
		return nil, NewError(CodeNotFound, "%v", err)
	}
	out := make([]string, 0, len(p.engine.cfg.BlockedURLs)+len(own))
	seen := map[string]struct{}{}
	add := func(list []string) {
		for _, pat := range list {
			if _, dup := seen[pat]; !dup {
				seen[pat] = struct{}{}
				out = append(out, pat)
			}
		}
	}
	add(p.engine.cfg.BlockedURLs)
	add(own)
	for _, pr := range resolved {
		add(pr.Patterns())
	}
	return out, nil
}

// applyBlocking applies blockUrls and blockPresets. The hosts of a preset are URL patterns like the others; the
// resource types of a preset are an interception rule of their own, named after it, which lists how many requests
// it stopped. Callers hold the page lock.
func (p *Page) applyBlocking(ctx context.Context, o EmulationOptions) error {
	cur := p.Emulation()
	own := o.BlockURLs
	if len(own) == 0 {
		own = cur.BlockURLs
	}
	patterns, err := p.blockedPatterns(own, unionNames(cur.BlockPresets, o.BlockPresets))
	if err != nil {
		return err
	}
	if len(patterns) > 0 {
		if err := p.setBlockedURLs(ctx, patterns); err != nil {
			return err
		}
	}
	for _, name := range o.BlockPresets {
		if slices.Contains(cur.BlockPresets, name) {
			continue
		}
		pr, _ := blockpresets.Lookup(name)
		if len(pr.ResourceTypes) == 0 {
			continue
		}
		if _, err := p.AddInterceptRules(ctx, []InterceptRule{{ID: "preset-" + pr.Name, Action: "block", ResourceTypes: pr.ResourceTypes}}); err != nil {
			return err
		}
	}
	return nil
}

// setNetworkConditions throttles the network.
func (p *Page) setNetworkConditions(ctx context.Context, c NetworkConditions) error {
	if err := c.Validate(); err != nil {
		return err
	}
	down, up := c.DownloadThroughput, c.UploadThroughput
	if down == 0 && !c.Offline {
		down = -1
	}
	if up == 0 && !c.Offline {
		up = -1
	}
	// The modern command does not touch navigator.onLine, so set both.
	state := network.OverrideNetworkStateParams{Offline: c.Offline, Latency: c.LatencyMs, DownloadThroughput: down, UploadThroughput: up}
	if c.ConnectionType != "" {
		state.ConnectionType = network.ConnectionType(c.ConnectionType)
	}
	if _, err := call(ctx, p, network.OverrideNetworkState, state); err != nil {
		// Fall back to the deprecated command on older browsers.
		var res json.RawMessage
		legacy := map[string]any{"offline": c.Offline, "latency": c.LatencyMs, "downloadThroughput": down, "uploadThroughput": up}
		if c.ConnectionType != "" {
			legacy["connectionType"] = c.ConnectionType
		}
		if err2 := p.target().Call(ctx, "Network.emulateNetworkConditions", legacy, &res); err2 != nil {
			return WrapError(CodeProtocol, err, "set network conditions")
		}
		return nil
	}
	cond := &network.Conditions{URLPattern: "", Latency: c.LatencyMs, DownloadThroughput: down, UploadThroughput: up, Offline: c.Offline}
	if c.ConnectionType != "" {
		cond.ConnectionType = network.ConnectionType(c.ConnectionType)
	}
	if _, err := call(ctx, p, network.EmulateNetworkConditionsByRule, network.EmulateNetworkConditionsByRuleParams{MatchedNetworkConditions: []*network.Conditions{cond}}); err != nil {
		p.engine.log.Debug("per-rule network conditions unavailable", "error", err)
	}
	return nil
}

// SetNetworkConditions throttles the network with exclusive access.
func (p *Page) SetNetworkConditions(ctx context.Context, c NetworkConditions) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if err := p.setNetworkConditions(ctx, c); err != nil {
			return err
		}
		p.mergeEmulation(EmulationOptions{Network: &c})
		return nil
	})
}

// grantPermissions grants permissions to the current origin (or all origins
// when the page has no URL yet).
func (p *Page) grantPermissions(ctx context.Context, perms []string) error {
	origin := originOf(p.CurrentURL())
	for _, name := range perms {
		desc := &browser.PermissionDescriptor{Name: name}
		switch name {
		case "clipboard-read":
			desc.AllowWithoutSanitization = true
		case "clipboard-write":
			// Writes need both the sanitized and the raw variant granted.
			sanitized := browser.SetPermissionParams{Permission: &browser.PermissionDescriptor{Name: name}, Setting: browser.PermissionSettingGranted, BrowserContextID: p.session.bctxID}
			if origin != "" {
				sanitized.Origin = origin
			}
			if _, err := chromedp.CallBrowser(ctxWithParent(ctx, p.inst.ctx), browser.SetPermission, sanitized); err != nil {
				return WrapError(CodeInvalidArgument, err, "grant permission %q", name)
			}
			desc.AllowWithoutSanitization = true
		case "push":
			desc.UserVisibleOnly = true
		case "midi-sysex":
			desc.Name = "midi"
			desc.Sysex = true
		}
		params := browser.SetPermissionParams{Permission: desc, Setting: browser.PermissionSettingGranted, BrowserContextID: p.session.bctxID}
		if origin != "" {
			params.Origin = origin
		}
		if _, err := chromedp.CallBrowser(ctxWithParent(ctx, p.inst.ctx), browser.SetPermission, params); err != nil {
			return WrapError(CodeInvalidArgument, err, "grant permission %q", name)
		}
	}
	return nil
}

// GrantPermissions grants permissions with exclusive access.
func (p *Page) GrantPermissions(ctx context.Context, perms []string) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if err := p.grantPermissions(ctx, perms); err != nil {
			return err
		}
		p.mergeEmulation(EmulationOptions{Permissions: perms})
		return nil
	})
}

// ResetPermissions clears permission overrides for the session.
func (p *Page) ResetPermissions(ctx context.Context) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := chromedp.CallBrowser(ctxWithParent(ctx, p.inst.ctx), browser.ResetPermissions, browser.ResetPermissionsParams{BrowserContextID: p.session.bctxID}); err != nil {
			return WrapError(CodeProtocol, err, "reset permissions")
		}
		p.stateMu.Lock()
		p.emulation.Permissions = nil
		p.stateMu.Unlock()
		return nil
	})
}

func originOf(raw string) string {
	if raw == "" || strings.HasPrefix(raw, "about:") || strings.HasPrefix(raw, "data:") {
		return ""
	}
	i := strings.Index(raw, "://")
	if i < 0 {
		return ""
	}
	rest := raw[i+3:]
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	return raw[:i+3] + rest
}

// setExtraHeaders sets headers for every request of the page.
func (p *Page) setExtraHeaders(ctx context.Context, h map[string]string) error {
	headers := network.Headers{}
	for k, v := range h {
		headers[k] = v
	}
	if _, err := call(ctx, p, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{Headers: headers}); err != nil {
		return WrapError(CodeInvalidArgument, err, "set extra headers")
	}
	return nil
}

// SetExtraHeaders replaces the extra headers.
func (p *Page) SetExtraHeaders(ctx context.Context, h map[string]string) error {
	if l := p.engine.lim().MaxHeaders; l > 0 && len(h) > l {
		return NewError(CodeInvalidArgument, "at most %d extra headers are allowed", l)
	}
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if h == nil {
			h = map[string]string{}
		}
		if err := p.setExtraHeaders(ctx, h); err != nil {
			return err
		}
		p.stateMu.Lock()
		p.emulation.ExtraHeaders = h
		p.stateMu.Unlock()
		return nil
	})
}

// SetUserAgent overrides the user agent.
func (p *Page) SetUserAgent(ctx context.Context, ua, acceptLanguage, platform string) error {
	return p.ApplyEmulation(ctx, EmulationOptions{UserAgent: ua, AcceptLanguage: acceptLanguage, Platform: platform})
}

// swBlockScriptID is the init script id used to block service worker
// registration.
const swBlockScriptID = "surfmonkey_block_service_workers"

// setServiceWorkersBlocked installs (or removes) the registration blocker
// and bypasses already installed workers while blocking is on.
func (p *Page) setServiceWorkersBlocked(ctx context.Context, blocked bool) error {
	p.stateMu.Lock()
	_, installed := p.injectedScripts[swBlockScriptID]
	p.stateMu.Unlock()
	if blocked {
		if !installed {
			if _, err := p.AddInitScript(ctx, swBlockScriptID, jsBlockServiceWorkers); err != nil {
				return err
			}
		}
		if _, err := call(ctx, p, network.SetBypassServiceWorker, network.SetBypassServiceWorkerParams{Bypass: true}); err != nil {
			return WrapError(CodeProtocol, err, "set service worker bypass")
		}
		// Apply to the current document as well.
		_, _ = p.evalRaw(ctx, 0, "("+jsBlockServiceWorkers+")")
		return nil
	}
	if installed {
		if err := p.removeInitScript(ctx, swBlockScriptID); err != nil {
			return err
		}
	}
	if _, err := call(ctx, p, network.SetBypassServiceWorker, network.SetBypassServiceWorkerParams{Bypass: false}); err != nil {
		return WrapError(CodeProtocol, err, "set service worker bypass")
	}
	return nil
}

// AddInitScript registers a script evaluated in every new document. Callers
// hold the page lock. Returns the script id.
func (p *Page) AddInitScript(ctx context.Context, id, source string) (string, error) {
	res, err := call(ctx, p, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: source, RunImmediately: ptr(true)})
	if err != nil {
		return "", WrapError(CodeInvalidArgument, err, "add init script")
	}
	if id == "" {
		id = "script_" + randomID(8)
	}
	p.stateMu.Lock()
	p.injectedScripts[id] = res.Identifier
	p.stateMu.Unlock()
	return id, nil
}

// InitScripts lists registered init scripts.
func (p *Page) InitScripts() []string {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	out := make([]string, 0, len(p.injectedScripts))
	for id := range p.injectedScripts {
		out = append(out, id)
	}
	return out
}

// RemoveInitScript unregisters an init script.
func (p *Page) RemoveInitScript(ctx context.Context, id string) error {
	return p.Do(ctx, 0, func(ctx context.Context) error { return p.removeInitScript(ctx, id) })
}

// removeInitScript is RemoveInitScript for callers holding the page lock.
func (p *Page) removeInitScript(ctx context.Context, id string) error {
	p.stateMu.Lock()
	ident, ok := p.injectedScripts[id]
	if ok {
		delete(p.injectedScripts, id)
	}
	p.stateMu.Unlock()
	if !ok {
		return NewError(CodeNotFound, "init script %q not found", id)
	}
	if _, err := call(ctx, p, page.RemoveScriptToEvaluateOnNewDocument, page.RemoveScriptToEvaluateOnNewDocumentParams{Identifier: ident}); err != nil {
		return WrapError(CodeProtocol, err, "remove init script")
	}
	return nil
}

// ResetEmulation clears device metrics, geolocation and media overrides.
func (p *Page) ResetEmulation(ctx context.Context) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		steps := []struct {
			method string
			params any
		}{
			{emulation.ClearGeolocationOverride.Method, cdp.Empty{}},
			{emulation.SetEmulatedMedia.Method, emulation.SetEmulatedMediaParams{}},
			{emulation.SetCPUThrottlingRate.Method, emulation.SetCPUThrottlingRateParams{Rate: 1}},
			{emulation.SetScriptExecutionDisabled.Method, emulation.SetScriptExecutionDisabledParams{Value: false}},
			{emulation.SetEmulatedVisionDeficiency.Method, emulation.SetEmulatedVisionDeficiencyParams{Type: emulation.SetEmulatedVisionDeficiencyTypeNone}},
			{emulation.SetScrollbarsHidden.Method, emulation.SetScrollbarsHiddenParams{Hidden: false}},
			{emulation.SetDefaultBackgroundColorOverride.Method, emulation.SetDefaultBackgroundColorOverrideParams{}},
			{emulation.SetTimezoneOverride.Method, emulation.SetTimezoneOverrideParams{TimezoneID: ""}},
			{emulation.SetLocaleOverride.Method, emulation.SetLocaleOverrideParams{}},
			{network.SetExtraHTTPHeaders.Method, network.SetExtraHTTPHeadersParams{Headers: network.Headers{}}},
			{network.SetBlockedURLs.Method, map[string]any{"urls": append([]string{}, p.engine.cfg.BlockedURLs...)}},
			{network.SetCacheDisabled.Method, network.SetCacheDisabledParams{CacheDisabled: false}},
			{network.OverrideNetworkState.Method, network.OverrideNetworkStateParams{Offline: false, Latency: 0, DownloadThroughput: -1, UploadThroughput: -1}},
		}
		t := p.target()
		for _, st := range steps {
			var res json.RawMessage
			if err := t.Call(ctx, st.method, st.params, &res); err != nil {
				p.engine.log.Debug("reset step failed", "method", st.method, "error", err)
			}
		}
		if _, err := call(ctx, p, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: strings.ReplaceAll(p.inst.version.UserAgent, "HeadlessChrome", "Chrome")}); err != nil {
			return WrapError(CodeProtocol, err, "reset user agent")
		}
		cfg := p.engine.cfg
		if err := p.setViewport(ctx, Viewport{Width: cfg.DefaultViewport.Width, Height: cfg.DefaultViewport.Height, DeviceScaleFactor: cfg.DefaultViewport.DeviceScaleFactor, Mobile: cfg.DefaultViewport.Mobile}); err != nil {
			return err
		}
		if _, err := p.ClearInterceptRules(ctx); err != nil {
			return err
		}
		p.stateMu.Lock()
		p.emulation = EmulationOptions{}
		p.stateMu.Unlock()
		return nil
	})
}

// SetDocumentContent replaces the document HTML.
func (p *Page) SetDocumentContent(ctx context.Context, html string) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		tree, err := call(ctx, p, page.GetFrameTree, cdp.Empty{})
		if err != nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
			return WrapError(CodeProtocol, err, "get frame tree")
		}
		if _, err := call(ctx, p, page.SetDocumentContent, page.SetDocumentContentParams{FrameID: tree.FrameTree.Frame.ID, HTML: html}); err != nil {
			return WrapError(CodeProtocol, err, "set document content")
		}
		return nil
	})
}

// FrameTree returns the frame hierarchy.
func (p *Page) FrameTree(ctx context.Context) (*FrameInfo, error) {
	var out *FrameInfo
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		res, err := call(ctx, p, page.GetFrameTree, cdp.Empty{})
		if err != nil {
			return WrapError(CodeProtocol, err, "get frame tree")
		}
		out = convertFrameTree(res.FrameTree)
		return nil
	})
	return out, err
}

func convertFrameTree(t *page.FrameTree) *FrameInfo {
	if t == nil || t.Frame == nil {
		return nil
	}
	fi := &FrameInfo{ID: string(t.Frame.ID), ParentID: string(t.Frame.ParentID), URL: t.Frame.URL + t.Frame.URLFragment, Name: t.Frame.Name, MimeType: t.Frame.MimeType, Secure: t.Frame.SecurityOrigin}
	for _, c := range t.ChildFrames {
		if ci := convertFrameTree(c); ci != nil {
			fi.Children = append(fi.Children, *ci)
		}
	}
	return fi
}

// documentNodeID returns the root document node id.
func (p *Page) documentNodeID(ctx context.Context) (cdp.NodeID, error) {
	res, err := call(ctx, p, dom.GetDocument, dom.GetDocumentParams{Depth: ptr(int64(0))})
	if err != nil || res.Root == nil {
		return 0, WrapError(CodeProtocol, err, "get document")
	}
	return res.Root.NodeID, nil
}

// String renders the viewport for logs.
func (v Viewport) String() string {
	return fmt.Sprintf("%dx%d@%g", v.Width, v.Height, v.DeviceScaleFactor)
}
