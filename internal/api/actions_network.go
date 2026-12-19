package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// networkSteps are the step types for interception, the HAR, cookies and web storage.
func networkSteps() []*stepDef {
	return []*stepDef{
		{Name: "har", Description: "Export the network log as HAR.", Params: HARParams{}, Returns: "HAR", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[HARParams](raw)
			if err != nil {
				return nil, err
			}
			return p.ExportHAR(ctx, o.IncludeBodies, s.versionString())
		}},
		{Name: "cookies", Description: "Return the cookies.", Returns: "array of Cookie", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Cookies(ctx, nil)
		}},
		{Name: "setCookies", Description: "Set cookies.", Params: cookiesParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[cookiesParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetCookies(ctx, o.Cookies)
		}},
		{Name: "deleteCookies", Description: "Delete cookies by name.", Params: deleteCookieParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[deleteCookieParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.DeleteCookies(ctx, o.Name, o.Domain, o.Path, o.URL)
		}},
		{Name: "clearCookies", Description: "Delete every cookie.", Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return OKResult{OK: true}, p.ClearCookies(ctx)
		}},
		{Name: "storage", Description: "Read or write localStorage/sessionStorage.", Params: storageParams{}, Returns: "depends on op", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[storageParams](raw)
			if err != nil {
				return nil, err
			}
			switch o.Op {
			case "list", "":
				return p.StorageList(ctx, o.Area)
			case "get":
				return p.StorageGet(ctx, o.Area, o.Key)
			case "set":
				items := o.Items
				if items == nil {
					items = map[string]string{}
				}
				if o.Key != "" {
					items[o.Key] = o.Value
				}
				return p.StorageSet(ctx, o.Area, items)
			case "remove":
				return OKResult{OK: true}, p.StorageRemove(ctx, o.Area, o.Key)
			case "clear":
				return p.StorageClear(ctx, o.Area)
			}
			return nil, BadRequest("unknown storage op %q", o.Op)
		}},
		{Name: "intercept", Description: "Add interception rules.", Params: InterceptRulesParams{}, Returns: "array of InterceptRule", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[InterceptRulesParams](raw)
			if err != nil {
				return nil, err
			}
			var rules []browser.InterceptRule
			err = p.Do(ctx, 0, func(ctx context.Context) error {
				var e error
				rules, e = p.AddInterceptRules(ctx, o.Rules)
				return e
			})
			return rules, err
		}},
		{Name: "clearIntercept", Description: "Remove every interception rule.", Returns: "CountResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			var n int
			err := p.Do(ctx, 0, func(ctx context.Context) error {
				var e error
				n, e = p.ClearInterceptRules(ctx)
				return e
			})
			return CountResult{Count: n}, err
		}},
	}
}
