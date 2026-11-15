package browser

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
)

// StorageArea identifies localStorage or sessionStorage.
func normaliseStorageArea(area string) (string, error) {
	switch area {
	case "", "local", "localStorage":
		return "local", nil
	case "session", "sessionStorage":
		return "session", nil
	}
	return "", NewError(CodeInvalidArgument, "storage area must be local or session")
}

// StorageList returns every key of the storage area.
func (p *Page) StorageList(ctx context.Context, area string) (map[string]string, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSInto(ctx, jsStorage, map[string]any{"area": a, "op": "list"}, &out)
	})
	return out, err
}

// StorageGet returns one key.
func (p *Page) StorageGet(ctx context.Context, area, key string) (*string, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return nil, err
	}
	var out *string
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		raw, err := p.callJS(ctx, jsStorage, map[string]any{"area": a, "op": "get", "key": key})
		if err != nil {
			return err
		}
		if string(raw) == "null" {
			return nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return WrapError(CodeInternal, err, "decode storage value")
		}
		out = &s
		return nil
	})
	return out, err
}

// StorageSet stores keys.
func (p *Page) StorageSet(ctx context.Context, area string, items map[string]string) (int, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, NewError(CodeInvalidArgument, "items are required")
	}
	var n int
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSInto(ctx, jsStorage, map[string]any{"area": a, "op": "setMany", "items": items}, &n)
	})
	return n, err
}

// StorageRemove deletes one key.
func (p *Page) StorageRemove(ctx context.Context, area, key string) error {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return err
	}
	return p.Do(ctx, 0, func(ctx context.Context) error {
		_, err := p.callJS(ctx, jsStorage, map[string]any{"area": a, "op": "remove", "key": key})
		return err
	})
}

// StorageClear deletes every key.
func (p *Page) StorageClear(ctx context.Context, area string) (int, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return 0, err
	}
	var n int
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSInto(ctx, jsStorage, map[string]any{"area": a, "op": "clear"}, &n)
	})
	return n, err
}

// StorageStateCookie is a cookie in a storage state document. The shape is
// compatible with Playwright's storageState files.
type StorageStateCookie struct {
	Name     string  `json:"name" doc:"Cookie name."`
	Value    string  `json:"value" doc:"Cookie value."`
	Domain   string  `json:"domain" doc:"Cookie domain." example:".example.com"`
	Path     string  `json:"path" doc:"Cookie path."`
	Expires  float64 `json:"expires" doc:"Expiry as seconds since the Unix epoch, -1 for session cookies."`
	HTTPOnly bool    `json:"httpOnly" doc:"Not readable from JavaScript."`
	Secure   bool    `json:"secure" doc:"HTTPS only."`
	SameSite string  `json:"sameSite" doc:"Strict, Lax or None." enum:"Strict,Lax,None"`
}

// StorageItem is a key/value pair of a web storage area.
type StorageItem struct {
	Name  string `json:"name" doc:"Key."`
	Value string `json:"value" doc:"Value."`
}

// StorageStateOrigin holds the web storage of one origin.
type StorageStateOrigin struct {
	Origin         string        `json:"origin" doc:"Origin (scheme://host[:port])." example:"https://app.example.com"`
	LocalStorage   []StorageItem `json:"localStorage" doc:"localStorage items."`
	SessionStorage []StorageItem `json:"sessionStorage,omitempty" doc:"sessionStorage items (only exported from open pages, imported into the page used for the import)."`
}

// StorageState is an exportable snapshot of a session's cookies and web
// storage, in the format Playwright uses for storageState files so the two
// can exchange logged-in states.
type StorageState struct {
	Cookies []StorageStateCookie `json:"cookies" doc:"Cookies of the browser context."`
	Origins []StorageStateOrigin `json:"origins" doc:"Web storage per origin."`
}

// StorageStateOptions configure an export.
type StorageStateOptions struct {
	Origins               []string `json:"origins,omitempty" doc:"Origins whose localStorage to export in addition to the ones the session's pages visited."`
	IncludeSessionStorage bool     `json:"includeSessionStorage,omitempty" doc:"Also export sessionStorage of the open pages."`
}

// webOriginOf reduces a URL to an http(s) origin, or returns "" for
// anything else (about:, data:, file:, blob: and opaque origins).
func webOriginOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	default:
		return ""
	}
	return scheme + "://" + strings.ToLower(u.Host)
}

// knownOrigins lists the origins the session's pages have visited.
func (s *Session) knownOrigins() []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range s.Pages() {
		urls := append([]string{p.CurrentURL()}, p.History()...)
		for _, u := range urls {
			if o := webOriginOf(u); o != "" && !seen[o] {
				seen[o] = true
				out = append(out, o)
			}
		}
	}
	return out
}

// StorageState exports cookies and web storage of the session.
func (s *Session) StorageState(ctx context.Context, opts StorageStateOptions) (*StorageState, error) {
	pg, done, err := s.helperPage(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	state := &StorageState{Cookies: []StorageStateCookie{}, Origins: []StorageStateOrigin{}}
	cookies, err := pg.Cookies(ctx, nil)
	if err != nil {
		return nil, err
	}
	for _, c := range cookies {
		sc := StorageStateCookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Expires: c.Expires, HTTPOnly: c.HTTPOnly, Secure: c.Secure, SameSite: firstNonEmpty(c.SameSite, "Lax")}
		if c.Session || c.Expires <= 0 {
			sc.Expires = -1
		}
		state.Cookies = append(state.Cookies, sc)
	}
	seen := map[string]bool{}
	var origins []string
	for _, o := range append(s.knownOrigins(), opts.Origins...) {
		o = webOriginOf(o)
		if o == "" || seen[o] {
			continue
		}
		seen[o] = true
		origins = append(origins, o)
	}
	sort.Strings(origins)
	byOrigin := map[string]*StorageStateOrigin{}
	for _, o := range origins {
		var items map[string]string
		err := s.withOriginPage(ctx, o, func(p *Page) error {
			var err error
			items, err = p.StorageList(ctx, "local")
			return err
		})
		if err != nil {
			s.engine.log.Debug("localStorage export skipped", "origin", o, "error", err)
			continue
		}
		if len(items) == 0 {
			continue
		}
		byOrigin[o] = &StorageStateOrigin{Origin: o, LocalStorage: sortedItems(items)}
	}
	if opts.IncludeSessionStorage {
		for _, p := range s.Pages() {
			o := webOriginOf(p.CurrentURL())
			if o == "" {
				continue
			}
			items, err := p.StorageList(ctx, "session")
			if err != nil || len(items) == 0 {
				continue
			}
			entry, ok := byOrigin[o]
			if !ok {
				entry = &StorageStateOrigin{Origin: o, LocalStorage: []StorageItem{}}
				byOrigin[o] = entry
				origins = append(origins, o)
			}
			if entry.SessionStorage == nil {
				entry.SessionStorage = sortedItems(items)
			}
		}
	}
	added := map[string]bool{}
	for _, o := range origins {
		if e, ok := byOrigin[o]; ok && !added[o] {
			added[o] = true
			state.Origins = append(state.Origins, *e)
		}
	}
	return state, nil
}

// SetStorageState imports cookies and web storage. When replace is set the
// existing cookies are cleared first and each imported origin's localStorage
// is emptied before the items are written.
func (s *Session) SetStorageState(ctx context.Context, state StorageState, replace bool) (int, int, error) {
	pg, done, err := s.helperPage(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer done()
	if replace {
		if err := pg.ClearCookies(ctx); err != nil {
			return 0, 0, err
		}
	}
	cookies := make([]Cookie, 0, len(state.Cookies))
	for _, c := range state.Cookies {
		ck := Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: firstNonEmpty(c.Path, "/"), HTTPOnly: c.HTTPOnly, Secure: c.Secure, SameSite: c.SameSite}
		if c.Expires > 0 {
			ck.Expires = c.Expires
		}
		if ck.Domain == "" {
			return 0, 0, NewError(CodeInvalidArgument, "cookie %q needs a domain", c.Name)
		}
		cookies = append(cookies, ck)
	}
	if len(cookies) > 0 {
		if err := pg.SetCookies(ctx, cookies); err != nil {
			return 0, 0, err
		}
	}
	items := 0
	for _, o := range state.Origins {
		origin := webOriginOf(o.Origin)
		if origin == "" {
			return 0, 0, NewError(CodeInvalidArgument, "origin %q is not an http(s) origin", o.Origin)
		}
		local := make(map[string]string, len(o.LocalStorage))
		for _, it := range o.LocalStorage {
			local[it.Name] = it.Value
		}
		session := make(map[string]string, len(o.SessionStorage))
		for _, it := range o.SessionStorage {
			session[it.Name] = it.Value
		}
		err := s.withOriginPage(ctx, origin, func(p *Page) error {
			if replace {
				if _, err := p.StorageClear(ctx, "local"); err != nil {
					return err
				}
			}
			if len(local) > 0 {
				if _, err := p.StorageSet(ctx, "local", local); err != nil {
					return err
				}
				items += len(local)
			}
			// sessionStorage is per tab, so it only lands in a page that is
			// already open on the origin.
			if len(session) > 0 && !p.temporary {
				if _, err := p.StorageSet(ctx, "session", session); err != nil {
					return err
				}
				items += len(session)
			}
			return nil
		})
		if err != nil {
			return 0, 0, err
		}
	}
	return len(cookies), items, nil
}

// withOriginPage runs fn with a page whose document belongs to origin: an
// open page already on that origin when there is one, otherwise a temporary
// page navigated to a blank document served by an interception rule, so no
// request reaches the network and the origin does not even have to exist.
func (s *Session) withOriginPage(ctx context.Context, origin string, fn func(p *Page) error) error {
	for _, p := range s.Pages() {
		if webOriginOf(p.CurrentURL()) == origin && !p.dead.Load() {
			return fn(p)
		}
	}
	pg, err := s.NewPage(ctx, PageOptions{RecordNetwork: ptr(false), RecordConsole: ptr(false)})
	if err != nil {
		return err
	}
	pg.temporary = true
	defer func() { _ = s.ClosePage(pg.ID) }()
	if _, err := pg.AddInterceptRules(ctx, []InterceptRule{{URLPattern: origin + "/*", Action: "fulfill", Status: 200, ContentType: "text/html; charset=utf-8", Body: "<!doctype html><title>surfmonkey storage</title>"}}); err != nil {
		return err
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: origin + "/", WaitUntil: "domcontentloaded", Timeout: 15000}); err != nil {
		return WrapError(AsError(err).Code, err, "open %s for storage access", origin)
	}
	return fn(pg)
}

// helperPage returns a page to run browser-context level commands through,
// opening a temporary one when the session has none.
func (s *Session) helperPage(ctx context.Context) (*Page, func(), error) {
	if pg, err := s.FirstPage(); err == nil {
		return pg, func() {}, nil
	}
	pg, err := s.NewPage(ctx, PageOptions{RecordNetwork: ptr(false), RecordConsole: ptr(false)})
	if err != nil {
		return nil, nil, err
	}
	return pg, func() { _ = s.ClosePage(pg.ID) }, nil
}

func sortedItems(m map[string]string) []StorageItem {
	out := make([]StorageItem, 0, len(m))
	for k, v := range m {
		out = append(out, StorageItem{Name: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
