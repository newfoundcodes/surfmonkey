package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// emulationSteps are the step types for the viewport, the device, the headers and the permissions.
func emulationSteps() []*stepDef {
	return []*stepDef{
		{Name: "emulate", Description: "Apply emulation options.", Params: browser.EmulationOptions{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.EmulationOptions](raw)
			if err != nil {
				return nil, err
			}
			if err := s.prepareEmulation(&o); err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.ApplyEmulation(ctx, o)
		}},
		{Name: "viewport", Description: "Set the viewport.", Params: browser.Viewport{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.Viewport](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetViewport(ctx, o)
		}},
		{Name: "headers", Description: "Set extra request headers.", Params: headersParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[headersParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetExtraHeaders(ctx, o.Headers)
		}},
		{Name: "userAgent", Description: "Override the user agent.", Params: userAgentParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[userAgentParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetUserAgent(ctx, o.UserAgent, o.AcceptLanguage, o.Platform)
		}},
		{Name: "credentials", Description: "Set HTTP authentication credentials.", Params: browser.Credentials{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.Credentials](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.ApplyEmulation(ctx, browser.EmulationOptions{Credentials: &o})
		}},
		{Name: "permissions", Description: "Grant permissions.", Params: permissionsParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[permissionsParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.GrantPermissions(ctx, o.Permissions)
		}},
		{Name: "network", Description: "Throttle the network.", Params: browser.NetworkConditions{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.NetworkConditions](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetNetworkConditions(ctx, o)
		}},
		{Name: "blockUrls", Description: "Block URL patterns.", Params: patternsParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[patternsParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetBlockedURLs(ctx, o.Patterns)
		}},
	}
}
