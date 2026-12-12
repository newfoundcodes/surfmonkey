package api

import (
	"context"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// StorageItemsRequest sets storage keys.
type StorageItemsRequest struct {
	Items map[string]string `json:"items" doc:"Key/value pairs." example:"{\"theme\":\"dark\"}"`
}

// StorageValueResponse carries one value.
type StorageValueResponse struct {
	Key    string  `json:"key" doc:"Key."`
	Value  *string `json:"value" doc:"Value, null when missing."`
	Exists bool    `json:"exists" doc:"Key exists."`
}

// ClearOriginRequest clears storage of an origin.
type ClearOriginRequest struct {
	Origin string `json:"origin,omitempty" doc:"Origin to clear (defaults to the page origin)."`
	Types  string `json:"types,omitempty" doc:"Comma separated storage types or all (cookies, local_storage, indexeddb, cache_storage, service_workers, ...)." example:"local_storage,indexeddb"`
}

// registerPageStorageRoutes registers the routes of a page for cookies and web storage.
func (s *Server) registerPageStorageRoutes(r *Router) {
	cs := []string{"Cookies & Storage"}
	P := pagePath

	r.Handle("GET", P+"/cookies", s.handlePageCookies, openapi.Op{ID: "getCookies", Summary: "Get cookies", Tags: cs, Params: []openapi.Param{{Name: "url", Description: "Only cookies applicable to this URL (repeatable)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Cookies.", Body: CookieList{}}}})
	r.Handle("PUT", P+"/cookies", s.handleSetPageCookies, openapi.Op{ID: "setCookies", Summary: "Set cookies", Description: "Stores cookies in the native shape, as a Netscape cookies.txt export, as a browser extension / Playwright JSON array, or as a Cookie header value for a URL.", Tags: cs, Request: SessionCookiesRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Cookies after the update.", Body: CookieList{}}}})
	r.Handle("DELETE", P+"/cookies", s.handleDeletePageCookies, openapi.Op{ID: "deleteCookies", Summary: "Delete cookies", Description: "Deletes the cookie named by the name query parameter (with optional domain/path/url), or every cookie when no name is given.", Tags: cs, Heavy: true, Params: []openapi.Param{{Name: "name", Description: "Cookie name."}, {Name: "domain", Description: "Cookie domain."}, {Name: "path", Description: "Cookie path."}, {Name: "url", Description: "URL to match."}}, Responses: []openapi.Resp{{Status: 200, Description: "Deleted.", Body: OKResult{}}}})
	r.Handle("GET", P+"/storage/{area}", s.handleStorageList, openapi.Op{ID: "listStorage", Summary: "List storage items", Description: "area is local or session.", Tags: cs, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Items.", Body: map[string]string{}}}})
	r.Handle("PUT", P+"/storage/{area}", s.handleStorageSet, openapi.Op{ID: "setStorage", Summary: "Set storage items", Tags: cs, Request: StorageItemsRequest{}, Heavy: true, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}}, Responses: []openapi.Resp{{Status: 200, Description: "Items written.", Body: CountResult{}}}})
	r.Handle("DELETE", P+"/storage/{area}", s.handleStorageClear, openapi.Op{ID: "clearStorage", Summary: "Clear a storage area", Tags: cs, Heavy: true, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Items removed.", Body: CountResult{}}}})
	r.Handle("GET", P+"/storage/{area}/{key}", s.handleStorageGet, openapi.Op{ID: "getStorageItem", Summary: "Get a storage item", Tags: cs, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}, {Name: "key", In: "path", Description: "Item key."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Item.", Body: StorageValueResponse{}}}})
	r.Handle("DELETE", P+"/storage/{area}/{key}", s.handleStorageRemove, openapi.Op{ID: "deleteStorageItem", Summary: "Delete a storage item", Tags: cs, Heavy: true, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}, {Name: "key", In: "path", Description: "Item key."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Deleted.", Body: OKResult{}}}})
	r.Handle("POST", P+"/storage/clear-origin", s.handleClearOrigin, openapi.Op{ID: "clearOriginStorage", Summary: "Clear all storage of an origin", Description: "Cookies, local storage, IndexedDB, cache storage, service workers and more for one origin.", Tags: cs, Request: ClearOriginRequest{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: OKResult{}}}})
}

func (s *Server) handlePageCookies(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		cookies, err := pg.Cookies(ctx, c.R.URL.Query()["url"])
		if err != nil {
			return nil, err
		}
		return CookieList{Cookies: cookies, Count: len(cookies)}, nil
	})
}

func (s *Server) handleSetPageCookies(c *Ctx) error {
	var o SessionCookiesRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	cookies, err := o.cookies()
	if err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.SetCookies(ctx, cookies); err != nil {
			return nil, err
		}
		cookies, err := pg.Cookies(ctx, nil)
		if err != nil {
			return nil, err
		}
		return CookieList{Cookies: cookies, Count: len(cookies)}, nil
	})
}

func (s *Server) handleDeletePageCookies(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if name := c.Query("name"); name != "" {
			return OKResult{OK: true}, pg.DeleteCookies(ctx, name, c.Query("domain"), c.Query("path"), c.Query("url"))
		}
		return OKResult{OK: true}, pg.ClearCookies(ctx)
	})
}

func (s *Server) handleStorageList(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.StorageList(ctx, c.Param("area")) })
}

func (s *Server) handleStorageSet(c *Ctx) error {
	var o StorageItemsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.StorageSet(ctx, c.Param("area"), o.Items)
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleStorageClear(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.StorageClear(ctx, c.Param("area"))
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleStorageGet(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		v, err := pg.StorageGet(ctx, c.Param("area"), c.Param("key"))
		if err != nil {
			return nil, err
		}
		return StorageValueResponse{Key: c.Param("key"), Value: v, Exists: v != nil}, nil
	})
}

func (s *Server) handleStorageRemove(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StorageRemove(ctx, c.Param("area"), c.Param("key"))
	})
}

func (s *Server) handleClearOrigin(c *Ctx) error {
	var o ClearOriginRequest
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ClearStorageForOrigin(ctx, o.Origin, o.Types)
	})
}
