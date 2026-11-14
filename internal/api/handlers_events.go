package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// handleEvents streams page events as Server-Sent Events.
func (s *Server) handleEvents(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	flusher, ok := c.W.(http.Flusher)
	if !ok {
		return Errorf(http.StatusNotImplemented, "unsupported", "streaming is not supported by the connection")
	}
	var types map[string]bool
	if t := c.Query("types"); t != "" {
		types = map[string]bool{}
		for _, part := range strings.Split(t, ",") {
			if part = strings.TrimSpace(part); part != "" {
				types[part] = true
			}
		}
	}
	after, _ := c.QueryInt64("after", 0)
	if last := c.R.Header.Get("Last-Event-ID"); last != "" {
		if n, err := strconv.ParseInt(last, 10, 64); err == nil {
			after = n
		}
	}

	ch, unsubscribe, err := pg.Subscribe()
	if err != nil {
		return err
	}
	defer unsubscribe()

	h := c.W.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.W.WriteHeader(http.StatusOK)

	write := func(ev browser.Event) bool {
		if types != nil && !types[ev.Type] {
			return true
		}
		if _, err := fmt.Fprintf(c.W, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, ev.Data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Hello event with the page summary.
	summary, _ := json.Marshal(pg.Summary())
	fmt.Fprintf(c.W, "event: hello\ndata: %s\n\n", summary)
	flusher.Flush()

	// Replay buffered history when requested.
	if after >= 0 && (c.Query("after") != "" || c.R.Header.Get("Last-Event-ID") != "") {
		for _, e := range pg.Console(after, 0) {
			data, _ := json.Marshal(e)
			if !write(browser.Event{Seq: e.Seq, Type: "console", Timestamp: e.Timestamp, Data: data}) {
				return nil
			}
		}
		for _, e := range pg.Network(browser.NetworkFilter{AfterSeq: after}) {
			data, _ := json.Marshal(e)
			if !write(browser.Event{Seq: e.Seq, Type: "request", Timestamp: e.StartedAt, Data: data}) {
				return nil
			}
		}
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-c.R.Context().Done():
			return nil
		case <-heartbeat.C:
			if _, err := fmt.Fprint(c.W, ": keep-alive\n\n"); err != nil {
				return nil
			}
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				_, _ = fmt.Fprint(c.W, "event: closed\ndata: {\"reason\":\"page closed\"}\n\n")
				flusher.Flush()
				return nil
			}
			if !write(ev) {
				return nil
			}
		}
	}
}
