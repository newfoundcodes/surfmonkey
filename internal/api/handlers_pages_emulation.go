package api

import (
	"context"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// UserAgentRequest overrides the user agent.
type UserAgentRequest struct {
	UserAgent      string `json:"userAgent" doc:"User-Agent string."`
	AcceptLanguage string `json:"acceptLanguage,omitempty" doc:"Accept-Language value."`
	Platform       string `json:"platform,omitempty" doc:"navigator.platform value."`
}

// HeadersRequest sets extra headers.
type HeadersRequest struct {
	Headers map[string]string `json:"headers" doc:"Headers sent with every request. Send an empty object to clear."`
}

// TimezoneRequest sets the timezone.
type TimezoneRequest struct {
	Timezone string `json:"timezone" doc:"IANA timezone." example:"America/New_York"`
}

// LocaleRequest sets the locale.
type LocaleRequest struct {
	Locale string `json:"locale" doc:"BCP 47 locale." example:"de-DE"`
}

// MediaRequest sets media features.
type MediaRequest struct {
	ColorScheme   string `json:"colorScheme,omitempty" doc:"prefers-color-scheme." enum:"light,dark,no-preference"`
	ReducedMotion string `json:"reducedMotion,omitempty" doc:"prefers-reduced-motion." enum:"reduce,no-preference"`
	ForcedColors  string `json:"forcedColors,omitempty" doc:"forced-colors." enum:"active,none"`
	Contrast      string `json:"contrast,omitempty" doc:"prefers-contrast." enum:"more,less,no-preference"`
	Media         string `json:"media,omitempty" doc:"Media type." enum:"screen,print"`
}

// CPURequest throttles the CPU.
type CPURequest struct {
	Rate float64 `json:"rate" doc:"Slowdown factor (1 = none)." example:"4"`
}

// JavaScriptRequest toggles script execution.
type JavaScriptRequest struct {
	Enabled bool `json:"enabled" doc:"Enable JavaScript."`
}

// DeviceRequest applies a device preset.
type DeviceRequest struct {
	Device string `json:"device" doc:"Device preset name." example:"Pixel 7"`
}

// PermissionsRequest grants permissions.
type PermissionsRequest struct {
	Permissions []string `json:"permissions" doc:"Permissions to grant." example:"[\"geolocation\",\"notifications\"]"`
}

// PatternsRequest sets URL patterns.
type PatternsRequest struct {
	Patterns []string `json:"patterns" doc:"URL patterns (Chromium wildcard syntax). Empty clears." example:"[\"*.ads.example.com*\"]"`
}

// NetworkConditionsRequest throttles the network.
type NetworkConditionsRequest struct {
	browser.NetworkConditions
	Preset string `json:"preset,omitempty" doc:"Preset name instead of explicit values." example:"fast-3g"`
}

// EmulationStateResponse reports the effective emulation.
type EmulationStateResponse struct {
	Emulation browser.EmulationOptions `json:"emulation" doc:"Options applied so far."`
	Viewport  browser.Viewport         `json:"viewport" doc:"Current viewport."`
	Dialogs   browser.DialogPolicy     `json:"dialogPolicy" doc:"Dialog policy."`
	Scripts   []string                 `json:"initScripts" doc:"Registered init scripts."`
	Rules     []browser.InterceptRule  `json:"interceptRules" doc:"Interception rules."`
}

// registerPageEmulationRoutes registers the routes of a page for viewport, device, locale, media, network and permissions.
func (s *Server) registerPageEmulationRoutes(r *Router) {
	emu := []string{"Emulation"}
	P := pagePath

	r.Handle("GET", P+"/emulation", s.handleGetEmulation, openapi.Op{ID: "getEmulation", Summary: "Get the emulation state", Tags: emu, Responses: []openapi.Resp{{Status: 200, Description: "State.", Body: EmulationStateResponse{}}}})
	r.Handle("POST", P+"/emulation", s.handleApplyEmulation, openapi.Op{ID: "applyEmulation", Summary: "Apply emulation options", Description: "Applies any combination of device, viewport, user agent, locale, timezone, geolocation, media features, network, CPU, permissions, headers, cookies, init scripts and interception rules.", Tags: emu, Request: browser.EmulationOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "State after the change.", Body: EmulationStateResponse{}}}})
	r.Handle("DELETE", P+"/emulation", s.handleResetEmulation, openapi.Op{ID: "resetEmulation", Summary: "Reset emulation", Description: "Restores the default viewport, user agent, media, timezone, locale, headers, network conditions and removes interception rules.", Tags: emu, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "State after the reset.", Body: EmulationStateResponse{}}}})
	r.Handle("GET", P+"/viewport", s.handleGetViewport, openapi.Op{ID: "getViewport", Summary: "Get the viewport", Tags: emu, Responses: []openapi.Resp{{Status: 200, Description: "Viewport.", Body: browser.Viewport{}}}})
	r.Handle("PUT", P+"/viewport", s.handleSetViewport, openapi.Op{ID: "setViewport", Summary: "Set the viewport", Tags: emu, Request: browser.Viewport{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Viewport.", Body: browser.Viewport{}}}})
	r.Handle("PUT", P+"/device", s.handleSetDevice, openapi.Op{ID: "setDevice", Summary: "Emulate a device preset", Tags: emu, Request: DeviceRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "State.", Body: EmulationStateResponse{}}}})
	r.Handle("PUT", P+"/user-agent", s.handleSetUserAgent, openapi.Op{ID: "setUserAgent", Summary: "Set the user agent", Tags: emu, Request: UserAgentRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/headers", s.handleSetHeaders, openapi.Op{ID: "setHeaders", Summary: "Set extra request headers", Tags: emu, Request: HeadersRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/geolocation", s.handleSetGeolocation, openapi.Op{ID: "setGeolocation", Summary: "Set geolocation", Tags: emu, Request: browser.Geolocation{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/timezone", s.handleSetTimezone, openapi.Op{ID: "setTimezone", Summary: "Set the timezone", Tags: emu, Request: TimezoneRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/locale", s.handleSetLocale, openapi.Op{ID: "setLocale", Summary: "Set the locale", Tags: emu, Request: LocaleRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/media", s.handleSetMedia, openapi.Op{ID: "setMedia", Summary: "Set media features", Description: "Color scheme, reduced motion, forced colors, contrast and media type.", Tags: emu, Request: MediaRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/network-conditions", s.handleSetNetwork, openapi.Op{ID: "setNetworkConditions", Summary: "Throttle the network", Tags: emu, Request: NetworkConditionsRequest{}, Heavy: true, RequestExample: map[string]any{"preset": "slow-3g"}, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/cpu-throttling", s.handleSetCPU, openapi.Op{ID: "setCpuThrottling", Summary: "Throttle the CPU", Tags: emu, Request: CPURequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/javascript", s.handleSetJavaScript, openapi.Op{ID: "setJavaScript", Summary: "Enable or disable JavaScript", Tags: emu, Request: JavaScriptRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/credentials", s.handleSetCredentials, openapi.Op{ID: "setCredentials", Summary: "Set HTTP authentication credentials", Tags: emu, Request: browser.Credentials{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/permissions", s.handleSetPermissions, openapi.Op{ID: "grantPermissions", Summary: "Grant permissions", Tags: emu, Request: PermissionsRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Granted.", Body: OKResult{}}}})
	r.Handle("DELETE", P+"/permissions", s.handleResetPermissions, openapi.Op{ID: "resetPermissions", Summary: "Reset permissions", Tags: emu, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Reset.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/blocked-urls", s.handleSetBlockedURLs, openapi.Op{ID: "setBlockedUrls", Summary: "Block URL patterns", Tags: emu, Request: PatternsRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
}

func (s *Server) emulationState(pg *browser.Page) EmulationStateResponse {
	return EmulationStateResponse{Emulation: pg.Emulation(), Viewport: pg.Viewport(), Dialogs: pg.DialogPolicy(), Scripts: pg.InitScripts(), Rules: pg.InterceptRules()}
}

func (s *Server) handleGetEmulation(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(s.emulationState(pg))
}

func (s *Server) handleApplyEmulation(c *Ctx) error {
	var o browser.EmulationOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if err := s.prepareEmulation(&o); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.ApplyEmulation(ctx, o); err != nil {
			return nil, err
		}
		return s.emulationState(pg), nil
	})
}

func (s *Server) handleResetEmulation(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.ResetEmulation(ctx); err != nil {
			return nil, err
		}
		return s.emulationState(pg), nil
	})
}

func (s *Server) handleGetViewport(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(pg.Viewport())
}

func (s *Server) handleSetViewport(c *Ctx) error {
	var v browser.Viewport
	if err := c.Bind(&v, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.SetViewport(ctx, v); err != nil {
			return nil, err
		}
		return pg.Viewport(), nil
	})
}

func (s *Server) handleSetDevice(c *Ctx) error {
	var o DeviceRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.ApplyEmulation(ctx, browser.EmulationOptions{Device: o.Device}); err != nil {
			return nil, err
		}
		return s.emulationState(pg), nil
	})
}

func (s *Server) okEmulation(c *Ctx, o browser.EmulationOptions) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ApplyEmulation(ctx, o)
	})
}

func (s *Server) handleSetUserAgent(c *Ctx) error {
	var o UserAgentRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.UserAgent == "" {
		return BadRequest("userAgent is required")
	}
	return s.okEmulation(c, browser.EmulationOptions{UserAgent: o.UserAgent, AcceptLanguage: o.AcceptLanguage, Platform: o.Platform})
}

func (s *Server) handleSetHeaders(c *Ctx) error {
	var o HeadersRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetExtraHeaders(ctx, o.Headers)
	})
}

func (s *Server) handleSetGeolocation(c *Ctx) error {
	var g browser.Geolocation
	if err := c.Bind(&g, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{Geolocation: &g})
}

func (s *Server) handleSetTimezone(c *Ctx) error {
	var o TimezoneRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Timezone == "" {
		return BadRequest("timezone is required")
	}
	return s.okEmulation(c, browser.EmulationOptions{Timezone: o.Timezone})
}

func (s *Server) handleSetLocale(c *Ctx) error {
	var o LocaleRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Locale == "" {
		return BadRequest("locale is required")
	}
	return s.okEmulation(c, browser.EmulationOptions{Locale: o.Locale})
}

func (s *Server) handleSetMedia(c *Ctx) error {
	var o MediaRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{ColorScheme: o.ColorScheme, ReducedMotion: o.ReducedMotion, ForcedColors: o.ForcedColors, Contrast: o.Contrast, Media: o.Media})
}

func (s *Server) handleSetNetwork(c *Ctx) error {
	var o NetworkConditionsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Preset != "" {
		return s.okEmulation(c, browser.EmulationOptions{NetworkPreset: o.Preset})
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetNetworkConditions(ctx, o.NetworkConditions)
	})
}

func (s *Server) handleSetCPU(c *Ctx) error {
	var o CPURequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Rate < 1 {
		return BadRequest("rate must be at least 1")
	}
	return s.okEmulation(c, browser.EmulationOptions{CPUThrottlingRate: o.Rate})
}

func (s *Server) handleSetJavaScript(c *Ctx) error {
	var o JavaScriptRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{JavaScriptEnabled: &o.Enabled})
}

func (s *Server) handleSetCredentials(c *Ctx) error {
	var o browser.Credentials
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{Credentials: &o})
}

func (s *Server) handleSetPermissions(c *Ctx) error {
	var o PermissionsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if len(o.Permissions) == 0 {
		return BadRequest("permissions are required")
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.GrantPermissions(ctx, o.Permissions)
	})
}

func (s *Server) handleResetPermissions(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ResetPermissions(ctx)
	})
}

func (s *Server) handleSetBlockedURLs(c *Ctx) error {
	var o PatternsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetBlockedURLs(ctx, o.Patterns)
	})
}
