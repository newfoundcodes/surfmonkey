package api

import (
	"slices"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// CacheStatus describes the render cache.
type CacheStatus struct {
	Enabled       bool                   `json:"enabled" doc:"Whether answers are kept (cache.enabled)."`
	TTLSeconds    int64                  `json:"ttlSeconds" doc:"How long a kept answer is given out (cache.ttl)." example:"300"`
	Entries       int                    `json:"entries" doc:"Answers held now."`
	Bytes         int64                  `json:"bytes" doc:"Memory they take: bodies, headers and what each entry costs."`
	MaxEntries    int                    `json:"maxEntries" doc:"Most answers held (cache.maxEntries)."`
	MaxBytes      int64                  `json:"maxBytes" doc:"Most memory they may take (cache.maxBytes)."`
	MaxEntryBytes int64                  `json:"maxEntryBytes" doc:"Largest answer that is kept (cache.maxEntryBytes)."`
	Hits          int64                  `json:"hits" doc:"Requests answered from a kept answer since start."`
	Misses        int64                  `json:"misses" doc:"Requests that were rendered and kept since start."`
	Refreshes     int64                  `json:"refreshes" doc:"Requests that asked for a fresh answer (Cache-Control: no-cache or max-age=0) since start."`
	Bypasses      int64                  `json:"bypasses" doc:"Requests to a cacheable operation that were not eligible, or asked not to be cached (Cache-Control: no-store), since start."`
	Expired       int64                  `json:"expired" doc:"Answers removed because they reached the TTL, since start."`
	Evicted       int64                  `json:"evicted" doc:"Answers removed to stay inside cache.maxEntries and cache.maxBytes, since start."`
	Purged        int64                  `json:"purged" doc:"Answers removed on purpose: an administrator's purge, a reload that changed the URL policy or the limits, or the cache being switched off, since start."`
	Operations    []CacheOperationStatus `json:"operations" doc:"What is held, for each operation that has an answer in the cache."`
}

// CacheOperationStatus is what the render cache holds for one operation.
type CacheOperationStatus struct {
	Operation        string `json:"operation" doc:"Operation, named as cache.operations names it." example:"screenshot"`
	Entries          int    `json:"entries" doc:"Answers held."`
	Bytes            int64  `json:"bytes" doc:"Memory they take."`
	OldestAgeSeconds int64  `json:"oldestAgeSeconds" doc:"Age of the answer that was kept the longest ago."`
}

func (s *Server) cacheStatus() CacheStatus {
	rc := s.rcache
	st := rc.store.Stats()
	l := rc.store.Limits()
	status := CacheStatus{
		Enabled: rc.state.Load().enabled, TTLSeconds: int64(l.TTL / time.Second),
		Entries: st.Entries, Bytes: st.Bytes, MaxEntries: l.MaxEntries, MaxBytes: l.MaxBytes, MaxEntryBytes: l.MaxEntryBytes,
		Hits: rc.results[resultIndex(cacheHit)].Load(), Misses: rc.results[resultIndex(cacheMiss)].Load(),
		Refreshes: rc.results[resultIndex(cacheRefresh)].Load(), Bypasses: rc.results[resultIndex(cacheBypass)].Load(),
		Expired: st.Expired, Evicted: st.Evicted, Purged: st.Purged,
		Operations: []CacheOperationStatus{},
	}
	for _, o := range rc.store.ByOperation() {
		status.Operations = append(status.Operations, CacheOperationStatus{Operation: o.Operation, Entries: o.Entries, Bytes: o.Bytes, OldestAgeSeconds: int64(o.Oldest / time.Second)})
	}
	return status
}

func (s *Server) handleAdminCache(c *Ctx) error { return c.OK(s.cacheStatus()) }

func (s *Server) handleAdminPurgeCache(c *Ctx) error {
	operation := strings.TrimSpace(c.Query("operation"))
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(c.Query("host")), "."))
	if operation != "" && !slices.Contains(config.CacheableOperations, operation) {
		return BadRequest("operation %q is not one whose answers are kept; use one of %s", operation, strings.Join(config.CacheableOperations, ", "))
	}
	n := s.rcache.purge(operation, host)
	s.audit(c, "cache.purge", map[string]any{"operation": operation, "host": host, "count": n})
	return c.OK(CountResult{Count: n})
}

func (s *Server) registerCacheRoutes(r *Router) {
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/cache", s.handleAdminCache, openapi.Op{ID: "adminCache", Summary: "Show the render cache", Description: "Whether the server keeps the answers to one-shot requests (cache.enabled), how much it holds and what became of it: requests answered from it, answers that expired, were evicted or purged. It never lists the pages that were asked for, only figures per operation.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "The cache.", Body: CacheStatus{}}}})
	r.Handle("DELETE", "/api/v1/admin/cache", s.handleAdminPurgeCache, openapi.Op{ID: "adminPurgeCache", Summary: "Purge the render cache", Description: "Removes the kept answers, all of them or only those of one operation or of one host (the host of the page that was asked for; an answer to HTML sent in the request has none). Requests that are being rendered right now are not affected: what they make is kept when they finish. A reload that changes the URL policy or the limits purges everything by itself.", Tags: tag, Admin: true,
		Params:    []openapi.Param{{Name: "operation", In: "query", Description: "Only the answers of this operation, named as cache.operations names it.", Enum: config.CacheableOperations}, {Name: "host", In: "query", Description: "Only the answers to pages of this host (without the port)."}},
		Responses: []openapi.Resp{{Status: 200, Description: "Answers removed.", Body: CountResult{}}}})
}
