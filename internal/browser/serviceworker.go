package browser

import (
	"context"
	"encoding/json"

	"github.com/chromedp/cdproto/cachestorage"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
)

// ServiceWorkers describes registrations visible to the page's origin.
func (p *Page) ServiceWorkers(ctx context.Context) (json.RawMessage, error) {
	return p.jsResult(ctx, jsServiceWorkers, map[string]any{"op": "list"})
}

// UnregisterServiceWorkers removes registrations of the page's origin (all
// of them, or the one with the given scope) and stops running workers.
func (p *Page) UnregisterServiceWorkers(ctx context.Context, scope string) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		raw, err := p.callJS(ctx, jsServiceWorkers, map[string]any{"op": "unregister", "scope": scope})
		if err != nil {
			return err
		}
		out = raw
		if scope == "" {
			if origin := originOf(p.CurrentURL()); origin != "" {
				// Also drop the registrations' storage so a reload does not
				// resurrect a worker from the cache.
				_, _ = call(ctx, p, storage.ClearDataForOrigin, storage.ClearDataForOriginParams{Origin: origin, StorageTypes: "service_workers"})
			}
		}
		return nil
	})
	return out, err
}

// UpdateServiceWorkers triggers an update check for the registrations.
func (p *Page) UpdateServiceWorkers(ctx context.Context, scope string) (json.RawMessage, error) {
	return p.jsResult(ctx, jsServiceWorkers, map[string]any{"op": "update", "scope": scope})
}

// CacheInfo describes one CacheStorage cache.
type CacheInfo struct {
	ID         string `json:"id" doc:"Cache id (origin + name)."`
	Name       string `json:"name" doc:"Cache name as used by caches.open()."`
	Origin     string `json:"origin" doc:"Security origin."`
	StorageKey string `json:"storageKey,omitempty" doc:"Storage key."`
	Entries    int    `json:"entries,omitempty" doc:"Number of entries (when listed with entries)."`
}

// CacheEntry is one request/response pair of a CacheStorage cache.
type CacheEntry struct {
	RequestURL    string            `json:"requestUrl" doc:"Request URL."`
	RequestMethod string            `json:"requestMethod" doc:"Request method."`
	ResponseType  string            `json:"responseType" doc:"Response type (basic, cors, opaque, ...)."`
	Status        int               `json:"status" doc:"Response status."`
	StatusText    string            `json:"statusText,omitempty" doc:"Response status text."`
	ResponseTime  float64           `json:"responseTime" doc:"Response time as a Unix timestamp in seconds."`
	Headers       map[string]string `json:"headers,omitempty" doc:"Response headers."`
}

// CacheStorageList lists the CacheStorage caches of the page's origin.
func (p *Page) CacheStorageList(ctx context.Context, origin string) ([]CacheInfo, error) {
	var out []CacheInfo
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		if origin == "" {
			origin = originOf(p.CurrentURL())
		}
		if origin == "" {
			return NewError(CodeInvalidArgument, "origin is required when the page has no URL")
		}
		res, err := call(ctx, p, cachestorage.RequestCacheNames, cachestorage.RequestCacheNamesParams{SecurityOrigin: origin})
		if err != nil {
			return WrapError(CodeProtocol, err, "list caches")
		}
		out = make([]CacheInfo, 0, len(res.Caches))
		for _, c := range res.Caches {
			if c == nil {
				continue
			}
			out = append(out, CacheInfo{ID: string(c.CacheID), Name: c.CacheName, Origin: c.SecurityOrigin, StorageKey: c.StorageKey})
		}
		return nil
	})
	return out, err
}

// CacheStorageEntries lists the entries of one cache.
func (p *Page) CacheStorageEntries(ctx context.Context, origin, name string, limit int, pathFilter string) ([]CacheEntry, int, error) {
	var out []CacheEntry
	var total int
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		id, err := p.cacheID(ctx, origin, name)
		if err != nil {
			return err
		}
		if limit <= 0 || limit > 5000 {
			limit = 1000
		}
		params := cachestorage.RequestEntriesParams{CacheID: id, SkipCount: 0, PageSize: int64(limit)}
		if pathFilter != "" {
			params.PathFilter = pathFilter
		}
		res, err := call(ctx, p, cachestorage.RequestEntries, params)
		if err != nil {
			return WrapError(CodeProtocol, err, "list cache entries")
		}
		total = int(res.ReturnCount)
		out = make([]CacheEntry, 0, len(res.CacheDataEntries))
		for _, e := range res.CacheDataEntries {
			if e == nil {
				continue
			}
			entry := CacheEntry{RequestURL: e.RequestURL, RequestMethod: e.RequestMethod, ResponseType: string(e.ResponseType), Status: int(e.ResponseStatus), StatusText: e.ResponseStatusText, ResponseTime: e.ResponseTime}
			if len(e.ResponseHeaders) > 0 {
				entry.Headers = make(map[string]string, len(e.ResponseHeaders))
				for _, h := range e.ResponseHeaders {
					if h != nil {
						entry.Headers[h.Name] = h.Value
					}
				}
			}
			out = append(out, entry)
		}
		return nil
	})
	return out, total, err
}

// CacheStorageDelete removes one cache, or every cache of the origin when
// name is empty.
func (p *Page) CacheStorageDelete(ctx context.Context, origin, name string) (int, error) {
	n := 0
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		if origin == "" {
			origin = originOf(p.CurrentURL())
		}
		if origin == "" {
			return NewError(CodeInvalidArgument, "origin is required when the page has no URL")
		}
		if name == "" {
			res, err := call(ctx, p, cachestorage.RequestCacheNames, cachestorage.RequestCacheNamesParams{SecurityOrigin: origin})
			if err != nil {
				return WrapError(CodeProtocol, err, "list caches")
			}
			for _, c := range res.Caches {
				if c == nil {
					continue
				}
				if _, err := call(ctx, p, cachestorage.DeleteCache, cachestorage.DeleteCacheParams{CacheID: c.CacheID}); err != nil {
					return WrapError(CodeProtocol, err, "delete cache %q", c.CacheName)
				}
				n++
			}
			return nil
		}
		id, err := p.cacheID(ctx, origin, name)
		if err != nil {
			return err
		}
		if _, err := call(ctx, p, cachestorage.DeleteCache, cachestorage.DeleteCacheParams{CacheID: id}); err != nil {
			return WrapError(CodeProtocol, err, "delete cache %q", name)
		}
		n = 1
		return nil
	})
	return n, err
}

// cacheID resolves a cache name of an origin to its protocol id.
func (p *Page) cacheID(ctx context.Context, origin, name string) (cachestorage.CacheID, error) {
	if origin == "" {
		origin = originOf(p.CurrentURL())
	}
	if origin == "" {
		return "", NewError(CodeInvalidArgument, "origin is required when the page has no URL")
	}
	res, err := call(ctx, p, cachestorage.RequestCacheNames, cachestorage.RequestCacheNamesParams{SecurityOrigin: origin})
	if err != nil {
		return "", WrapError(CodeProtocol, err, "list caches")
	}
	for _, c := range res.Caches {
		if c != nil && (c.CacheName == name || string(c.CacheID) == name) {
			return c.CacheID, nil
		}
	}
	return "", NewError(CodeNotFound, "cache %q not found for %s", name, origin)
}

// SetCacheEnabled toggles the HTTP cache for the page.
func (p *Page) SetCacheEnabled(ctx context.Context, enabled bool) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := call(ctx, p, network.SetCacheDisabled, network.SetCacheDisabledParams{CacheDisabled: !enabled}); err != nil {
			return WrapError(CodeProtocol, err, "toggle cache")
		}
		p.stateMu.Lock()
		p.emulation.DisableCache = !enabled
		p.stateMu.Unlock()
		return nil
	})
}
