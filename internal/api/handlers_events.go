package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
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
		s.armWrite(c.W)
		if _, err := fmt.Fprintf(c.W, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, ev.Data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Hello event with the page summary.
	summary, _ := json.Marshal(pg.Summary())
	s.armWrite(c.W)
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
			s.armWrite(c.W)
			if _, err := fmt.Fprint(c.W, ": keep-alive\n\n"); err != nil {
				return nil
			}
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				s.armWrite(c.W)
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

// handleScreencast streams live frames of a page, either as Server-Sent
// Events (JSON frames with base64 data) or, with mode=mjpeg or an Accept
// header asking for multipart/x-mixed-replace, as a motion JPEG stream that
// an <img> element can display.
func (s *Server) handleScreencast(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	flusher, ok := c.W.(http.Flusher)
	if !ok {
		return Errorf(http.StatusNotImplemented, "unsupported", "streaming is not supported by the connection")
	}
	quality, err := c.QueryInt("quality", 0)
	if err != nil {
		return err
	}
	maxWidth, err := c.QueryInt("maxWidth", 0)
	if err != nil {
		return err
	}
	maxHeight, err := c.QueryInt("maxHeight", 0)
	if err != nil {
		return err
	}
	nth, err := c.QueryInt("everyNthFrame", 0)
	if err != nil {
		return err
	}
	maxFrames, err := c.QueryInt("maxFrames", 0)
	if err != nil {
		return err
	}
	durationMs, err := c.QueryInt("durationMs", 0)
	if err != nil {
		return err
	}
	mode := strings.ToLower(c.Query("mode"))
	if mode == "" && strings.Contains(c.R.Header.Get("Accept"), "multipart/x-mixed-replace") {
		mode = "mjpeg"
	}
	opts := browser.ScreencastOptions{Format: c.Query("format"), Quality: quality, MaxWidth: maxWidth, MaxHeight: maxHeight, EveryNthFrame: nth}
	if mode == "mjpeg" {
		opts.Format = "jpeg"
	}
	frames, stop, err := pg.StartScreencast(c.R.Context(), opts)
	if err != nil {
		return err
	}
	defer stop()

	h := c.W.Header()
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	const boundary = "surfmonkeyframe"
	if mode == "mjpeg" {
		h.Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	} else {
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
		h.Set("Connection", "keep-alive")
	}
	c.W.WriteHeader(http.StatusOK)
	flusher.Flush()

	var deadline <-chan time.Time
	if durationMs > 0 {
		timer := time.NewTimer(time.Duration(durationMs) * time.Millisecond)
		defer timer.Stop()
		deadline = timer.C
	}
	sent := 0
	for {
		select {
		case <-c.R.Context().Done():
			return nil
		case <-deadline:
			if mode != "mjpeg" {
				fmt.Fprintf(c.W, "event: end\ndata: {\"reason\":\"duration\",\"frames\":%d}\n\n", sent)
				flusher.Flush()
			}
			return nil
		case frame, ok := <-frames:
			if !ok {
				if mode != "mjpeg" {
					fmt.Fprintf(c.W, "event: end\ndata: {\"reason\":\"closed\",\"frames\":%d}\n\n", sent)
					flusher.Flush()
				}
				return nil
			}
			if mode == "mjpeg" {
				s.armWrite(c.W)
				if _, err := fmt.Fprintf(c.W, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\nX-Frame-Seq: %d\r\n\r\n", boundary, len(frame.Data), frame.Seq); err != nil {
					return nil
				}
				if _, err := c.W.Write(frame.Data); err != nil {
					return nil
				}
				if _, err := io.WriteString(c.W, "\r\n"); err != nil {
					return nil
				}
			} else {
				frame.DataBase64 = base64.StdEncoding.EncodeToString(frame.Data)
				data, _ := json.Marshal(frame)
				s.armWrite(c.W)
				if _, err := fmt.Fprintf(c.W, "id: %d\nevent: frame\ndata: %s\n\n", frame.Seq, data); err != nil {
					return nil
				}
			}
			flusher.Flush()
			sent++
			if maxFrames > 0 && sent >= maxFrames {
				if mode != "mjpeg" {
					fmt.Fprintf(c.W, "event: end\ndata: {\"reason\":\"maxFrames\",\"frames\":%d}\n\n", sent)
					flusher.Flush()
				}
				return nil
			}
		}
	}
}

// registerPageEventRoutes registers the routes of a page for the event stream and the live frames.
func (s *Server) registerPageEventRoutes(r *Router) {
	P := pagePath

	r.Handle("GET", P+"/events", s.handleEvents, openapi.Op{ID: "pageEvents", Summary: "Stream page events", Description: "Server-Sent Events stream of console messages, exceptions, requests, responses, failures, dialogs, navigations, lifecycle events, frames and downloads. Use the types query parameter to filter and Last-Event-ID or after to resume. The stream ends when the page closes.", Tags: []string{"Events"}, SSE: true, Params: []openapi.Param{{Name: "types", Description: "Comma separated event types to include."}, {Name: "after", Type: "integer", Description: "Replay buffered console and network entries with a larger sequence number first."}}, Responses: []openapi.Resp{{Status: 200, Description: "Event stream."}}})

	r.Handle("GET", P+"/screencast", s.handleScreencast, openapi.Op{ID: "pageScreencast", Summary: "Stream live frames of the page", Description: "Streams viewport frames as they render. By default a Server-Sent Events stream of `frame` events (JSON with base64 image data, size, scroll offset and timestamp); with mode=mjpeg (or Accept: multipart/x-mixed-replace) a motion JPEG stream that an <img src> can show live. Frames are acknowledged automatically; slow consumers skip frames instead of stalling the browser. The stream ends when the client disconnects, after maxFrames or durationMs, or when the page closes.", Tags: []string{"Events"}, SSE: true, Params: []openapi.Param{{Name: "mode", Enum: []string{"sse", "mjpeg"}, Description: "sse (default) or mjpeg."}, {Name: "format", Enum: []string{"jpeg", "png"}, Description: "Frame format for SSE streams."}, {Name: "quality", Type: "integer", Description: "JPEG quality 0-100 (default 70)."}, {Name: "maxWidth", Type: "integer", Description: "Scale frames down to this width."}, {Name: "maxHeight", Type: "integer", Description: "Scale frames down to this height."}, {Name: "everyNthFrame", Type: "integer", Description: "Send every n-th frame only."}, {Name: "maxFrames", Type: "integer", Description: "Stop after this many frames."}, {Name: "durationMs", Type: "integer", Description: "Stop after this many milliseconds."}}, Responses: []openapi.Resp{{Status: 200, Description: "Frame stream."}, {Status: 409, Description: "A screencast is already running for the page.", Body: Problem{}}}})
}
