package api

import (
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// Page holds cursor pagination fields shared by list responses.
type Page struct {
	NextCursor string `json:"nextCursor,omitempty" doc:"Pass as cursor to fetch the next page; absent on the last page."`
	HasMore    bool   `json:"hasMore" doc:"More items exist after this page."`
}

const (
	defaultPageLimit = 100
	maxPageLimit     = 1000
)

// pageLimit reads limit with defaults and an upper bound.
func pageLimit(c *Ctx, def int) (int, error) {
	limit, err := c.QueryInt("limit", def)
	if err != nil {
		return 0, err
	}
	if limit <= 0 {
		limit = def
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	return limit, nil
}

// encodeCursor hides a sort key in an opaque token.
func encodeCursor(key string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(key))
}

// decodeCursor reverses encodeCursor; an empty cursor yields "".
func decodeCursor(c *Ctx) (string, error) {
	raw := c.Query("cursor")
	if raw == "" {
		return "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", BadRequest("cursor is not valid")
	}
	return string(b), nil
}

// seqCursor decodes a cursor that carries a sequence number.
func seqCursor(c *Ctx) (int64, bool, error) {
	key, err := decodeCursor(c)
	if err != nil || key == "" {
		return 0, false, err
	}
	n, err := strconv.ParseInt(key, 10, 64)
	if err != nil {
		return 0, false, BadRequest("cursor is not valid")
	}
	return n, true, nil
}

// timeCursor splits a "unixnano|id" cursor used for time ordered lists.
func timeCursor(c *Ctx) (time.Time, string, bool, error) {
	key, err := decodeCursor(c)
	if err != nil || key == "" {
		return time.Time{}, "", false, err
	}
	ts, id, _ := strings.Cut(key, "|")
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return time.Time{}, "", false, BadRequest("cursor is not valid")
	}
	return time.Unix(0, n), id, true, nil
}

func makeTimeCursor(t time.Time, id string) string {
	return encodeCursor(strconv.FormatInt(t.UnixNano(), 10) + "|" + id)
}

// queryTime parses an optional RFC 3339 (or Unix seconds/milliseconds)
// query parameter.
func queryTime(c *Ctx, name string) (time.Time, bool, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return time.Time{}, false, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true, nil
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if n > 1e11 {
			return time.UnixMilli(n), true, nil
		}
		return time.Unix(n, 0), true, nil
	}
	return time.Time{}, false, BadRequest("%s must be an RFC 3339 timestamp or a Unix time", name)
}

// containsFold reports whether needle occurs in any of the haystacks,
// ignoring case.
func containsFold(needle string, haystacks ...string) bool {
	n := strings.ToLower(needle)
	for _, h := range haystacks {
		if strings.Contains(strings.ToLower(h), n) {
			return true
		}
	}
	return false
}

// inList reports whether v is in a comma separated list (case insensitive);
// an empty list matches everything.
func inList(list, v string) bool {
	if list == "" {
		return true
	}
	for _, item := range strings.Split(list, ",") {
		if strings.EqualFold(strings.TrimSpace(item), v) {
			return true
		}
	}
	return false
}
