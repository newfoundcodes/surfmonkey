package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// WSCommand is a client frame on the session WebSocket.
type WSCommand struct {
	ID     string          `json:"id,omitempty" doc:"Client chosen correlation id echoed in the result."`
	Op     string          `json:"op" doc:"Operation: any REST operationId (click, navigate, screenshot, getConsole, ...) or one of the channel operations ping, subscribe, unsubscribe, screencast.start, screencast.stop." example:"click"`
	PageID string          `json:"pageId,omitempty" doc:"Page the operation targets (fills {pageId} in the route)."`
	Params json.RawMessage `json:"params,omitempty" doc:"Request body of the operation (query parameters for GET routes; path parameters such as requestId are taken from here too)."`
	Types  []string        `json:"types,omitempty" doc:"Event types for subscribe (all when empty)."`
}

// WSResult answers a command.
type WSResult struct {
	Kind       string          `json:"kind" doc:"Always result." example:"result"`
	ID         string          `json:"id,omitempty" doc:"Correlation id of the command."`
	Op         string          `json:"op" doc:"Operation that ran."`
	Status     int             `json:"status" doc:"HTTP status the REST call would have returned."`
	OK         bool            `json:"ok" doc:"Operation succeeded."`
	Result     json.RawMessage `json:"result,omitempty" doc:"Operation result (binary results use the JSON envelope)."`
	Error      *Problem        `json:"error,omitempty" doc:"Failure details."`
	DurationMs int64           `json:"durationMs" doc:"Processing time."`
}

// WSEvent carries a pushed page event or screencast frame.
type WSEvent struct {
	Kind   string                   `json:"kind" doc:"event, frame, hello or pong." enum:"event,frame,hello,pong"`
	PageID string                   `json:"pageId,omitempty" doc:"Page the event belongs to."`
	Event  *browser.Event           `json:"event,omitempty" doc:"Page event (kind=event)."`
	Frame  *browser.ScreencastFrame `json:"frame,omitempty" doc:"Screencast frame (kind=frame), image data base64 encoded."`
	Hello  *WSHello                 `json:"hello,omitempty" doc:"Connection details (kind=hello)."`
}

// WSHello is sent once after the connection opens.
type WSHello struct {
	Session    browser.SessionInfo `json:"session" doc:"The session this socket is bound to."`
	Operations []string            `json:"operations" doc:"Operation ids accepted by op."`
	Protocol   int                 `json:"protocol" doc:"Protocol revision."`
}

// wsMaxConcurrent bounds commands running at the same time per socket.
const wsMaxConcurrent = 8

// wsConn is one client connection.
type wsConn struct {
	s       *Server
	c       *websocket.Conn
	sess    *browser.Session
	req     *http.Request
	writeMu sync.Mutex
	mu      sync.Mutex
	subs    map[string]func() // pageId -> unsubscribe
	casts   map[string]func() // pageId -> stop screencast
}

func (w *wsConn) send(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return w.c.Write(wctx, websocket.MessageText, b)
}

// isWebSocketUpgrade reports whether the request asks to switch to the WebSocket protocol.
func isWebSocketUpgrade(r *http.Request) bool {
	return headerHasToken(r.Header, "Connection", "upgrade") && headerHasToken(r.Header, "Upgrade", "websocket")
}

// headerHasToken reports whether one of the values of the header, a comma separated list, is the token.
func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

// handleSessionWS upgrades the connection and serves commands until the
// client goes away or the session closes.
func (s *Server) handleSessionWS(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	if !isWebSocketUpgrade(c.R) {
		// Left to Accept, a plain GET gets its own answer (426, as plain text): the document says 400 and a problem.
		return BadRequest("this is not a WebSocket handshake: send a GET with Connection: Upgrade and Upgrade: websocket")
	}
	conn, err := websocket.Accept(c.W, c.R, &websocket.AcceptOptions{OriginPatterns: s.wsOrigins(), CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		// Accept already wrote the failure response.
		return nil
	}
	conn.SetReadLimit(s.cfg.Server.MaxBodyBytes)
	w := &wsConn{s: s, c: conn, sess: sess, req: c.R, subs: map[string]func(){}, casts: map[string]func(){}}
	ctx, cancel := context.WithCancel(c.R.Context())
	defer cancel()
	defer w.cleanup()
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "bye") }()

	ops := s.wsOperations()
	_ = w.send(ctx, WSEvent{Kind: "hello", Hello: &WSHello{Session: sess.Info(), Operations: ops, Protocol: 1}})

	// Close the socket when the session goes away.
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if sess.Closed() {
					_ = conn.Close(websocket.StatusGoingAway, "session closed")
					cancel()
					return
				}
			}
		}
	}()

	sem := make(chan struct{}, wsMaxConcurrent)
	var wg sync.WaitGroup
readLoop:
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		var cmd WSCommand
		if err := json.Unmarshal(data, &cmd); err != nil {
			_ = w.send(ctx, WSResult{Kind: "result", Op: "", Status: 400, Error: toProblem(BadRequest("invalid command frame: %v", err), c.R.URL.Path, c.RequestID)})
			continue
		}
		sess.Touch()
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break readLoop
		}
		wg.Add(1)
		go func(cmd WSCommand) {
			defer wg.Done()
			defer func() { <-sem }()
			w.dispatch(ctx, cmd)
		}(cmd)
	}
	cancel()
	wg.Wait()
	return nil
}

// cleanup releases subscriptions and screencasts.
func (w *wsConn) cleanup() {
	w.mu.Lock()
	subs, casts := w.subs, w.casts
	w.subs, w.casts = map[string]func(){}, map[string]func(){}
	w.mu.Unlock()
	for _, stop := range subs {
		stop()
	}
	for _, stop := range casts {
		stop()
	}
}

// wsOrigins allows the configured CORS origins (any when CORS is off or *).
func (s *Server) wsOrigins() []string {
	if !s.cfg.Server.CORS.Enabled {
		return []string{"*"}
	}
	var out []string
	for _, o := range s.cfg.Server.CORS.AllowedOrigins {
		if o == "*" {
			return []string{"*"}
		}
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			out = append(out, u.Host)
		} else {
			out = append(out, o)
		}
	}
	return out
}

// wsOperations lists the operation ids the socket can dispatch.
func (s *Server) wsOperations() []string {
	ids := []string{"ping", "subscribe", "unsubscribe", "screencast.start", "screencast.stop"}
	for _, r := range s.router.Routes() {
		if r.ID == "" || r.ID == "sessionWebSocket" || strings.HasPrefix(r.ID, "openapi") {
			continue
		}
		if strings.Contains(r.Path, "/events") || strings.Contains(r.Path, "/screencast") {
			continue
		}
		ids = append(ids, r.ID)
	}
	sort.Strings(ids)
	return ids
}

// dispatch runs one command and sends its result.
func (w *wsConn) dispatch(ctx context.Context, cmd WSCommand) {
	start := time.Now()
	res := WSResult{Kind: "result", ID: cmd.ID, Op: cmd.Op}
	finish := func() {
		res.DurationMs = time.Since(start).Milliseconds()
		res.OK = res.Status >= 200 && res.Status < 300
		_ = w.send(ctx, res)
	}
	switch cmd.Op {
	case "ping":
		_ = w.send(ctx, WSEvent{Kind: "pong"})
		res.Status = 200
		finish()
		return
	case "subscribe":
		res.Status, res.Error = w.subscribe(ctx, cmd)
		finish()
		return
	case "unsubscribe":
		w.mu.Lock()
		if stop, ok := w.subs[cmd.PageID]; ok {
			stop()
			delete(w.subs, cmd.PageID)
		}
		w.mu.Unlock()
		res.Status = 200
		finish()
		return
	case "screencast.start":
		res.Status, res.Error = w.startScreencast(ctx, cmd)
		finish()
		return
	case "screencast.stop":
		w.mu.Lock()
		if stop, ok := w.casts[cmd.PageID]; ok {
			stop()
			delete(w.casts, cmd.PageID)
		}
		w.mu.Unlock()
		res.Status = 200
		finish()
		return
	}
	route, ok := w.s.routeByID(cmd.Op)
	if !ok {
		res.Status = 404
		res.Error = toProblem(NotFound("unknown operation %q", cmd.Op), w.req.URL.Path, "")
		finish()
		return
	}
	status, body, contentType, err := w.callRoute(ctx, route, cmd)
	if err != nil {
		p := toProblem(err, route.Path, "")
		res.Status, res.Error = p.Status, p
		finish()
		return
	}
	res.Status = status
	if status >= 400 {
		var p Problem
		if json.Unmarshal(body, &p) == nil && p.Status != 0 {
			res.Error = &p
		} else {
			// The answer of an operation that runs steps is the document of the run: it is the detail, and the
			// failure of the step it stopped at is what the code and the details say.
			e := errorOfAnswer(status, body)
			res.Error = &Problem{Type: problemTypeBase + e.Code, Status: status, Title: http.StatusText(status), Detail: string(body), Code: e.Code, Details: e.Details}
		}
	} else if len(body) > 0 {
		if json.Valid(body) && strings.Contains(contentType, "json") {
			res.Result = append(json.RawMessage{}, body...)
		} else {
			enc, _ := json.Marshal(map[string]any{"data": base64.StdEncoding.EncodeToString(body), "contentType": contentType})
			res.Result = enc
		}
	}
	finish()
}

// routeByID finds a registered route by operation id.
func (s *Server) routeByID(id string) (Route, bool) {
	for _, r := range s.router.routes {
		if r.ID == id {
			return r, true
		}
	}
	return Route{}, false
}

// callRoute executes a REST route in-process on behalf of the socket.
func (w *wsConn) callRoute(ctx context.Context, route Route, cmd WSCommand) (int, []byte, string, error) {
	params := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if err := json.Unmarshal(cmd.Params, &params); err != nil {
			return 0, nil, "", BadRequest("params must be a JSON object")
		}
	}
	path := route.Path
	path = strings.ReplaceAll(path, "{sessionId}", w.sess.ID)
	if strings.Contains(path, "{pageId}") {
		if cmd.PageID == "" {
			return 0, nil, "", BadRequest("operation %s needs pageId", cmd.Op)
		}
		path = strings.ReplaceAll(path, "{pageId}", url.PathEscape(cmd.PageID))
	}
	// Remaining path parameters come from params.
	for strings.Contains(path, "{") {
		i := strings.IndexByte(path, '{')
		j := strings.IndexByte(path[i:], '}')
		if j < 0 {
			break
		}
		name := path[i+1 : i+j]
		raw, ok := params[name]
		if !ok {
			return 0, nil, "", BadRequest("operation %s needs params.%s", cmd.Op, name)
		}
		var val string
		if err := json.Unmarshal(raw, &val); err != nil {
			val = string(raw)
		}
		delete(params, name)
		path = path[:i] + url.PathEscape(val) + path[i+j+1:]
	}
	req := w.req.Clone(ctx)
	req.Method = route.Method
	req.RequestURI = ""
	req.URL = &url.URL{Path: path}
	req.Header = w.req.Header.Clone()
	req.Header.Del("Upgrade")
	req.Header.Del("Connection")
	req.Header.Del("Sec-WebSocket-Key")
	req.Header.Del("Sec-WebSocket-Version")
	req.Header.Del("Sec-WebSocket-Extensions")
	req.Header.Del("Accept-Encoding")
	req.Header.Set("Accept", "application/json")
	query := url.Values{}
	if route.Method == http.MethodGet || route.Method == http.MethodDelete {
		for k, v := range params {
			var sv string
			if err := json.Unmarshal(v, &sv); err != nil {
				sv = string(v)
			}
			query.Set(k, sv)
		}
		req.Body = http.NoBody
		req.ContentLength = 0
	} else {
		body, _ := json.Marshal(params)
		req.Body = newBodyReader(body)
		req.ContentLength = int64(len(body))
		req.Header.Set("Content-Type", "application/json")
	}
	query.Set("encoding", "json")
	req.URL.RawQuery = query.Encode()
	rec := newRecorder()
	w.s.router.mux.ServeHTTP(rec, req)
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	return status, rec.body.Bytes(), rec.Header().Get("Content-Type"), nil
}

// subscribe forwards a page's events to the socket.
func (w *wsConn) subscribe(ctx context.Context, cmd WSCommand) (int, *Problem) {
	if cmd.PageID == "" {
		return 400, toProblem(BadRequest("subscribe needs pageId"), "", "")
	}
	pg, err := w.sess.Page(cmd.PageID)
	if err != nil {
		return 404, toProblem(err, "", "")
	}
	ch, unsub, err := pg.Subscribe()
	if err != nil {
		p := toProblem(err, "", "")
		return p.Status, p
	}
	var types map[string]bool
	if len(cmd.Types) > 0 {
		types = map[string]bool{}
		for _, t := range cmd.Types {
			types[strings.TrimSpace(t)] = true
		}
	}
	w.mu.Lock()
	if old, ok := w.subs[cmd.PageID]; ok {
		old()
	}
	w.subs[cmd.PageID] = unsub
	w.mu.Unlock()
	go func() {
		for ev := range ch {
			if types != nil && !types[ev.Type] {
				continue
			}
			e := ev
			if err := w.send(ctx, WSEvent{Kind: "event", PageID: cmd.PageID, Event: &e}); err != nil {
				return
			}
		}
	}()
	return 200, nil
}

// startScreencast streams frames of a page to the socket.
func (w *wsConn) startScreencast(ctx context.Context, cmd WSCommand) (int, *Problem) {
	if cmd.PageID == "" {
		return 400, toProblem(BadRequest("screencast.start needs pageId"), "", "")
	}
	pg, err := w.sess.Page(cmd.PageID)
	if err != nil {
		return 404, toProblem(err, "", "")
	}
	var opts browser.ScreencastOptions
	if len(cmd.Params) > 0 {
		if err := json.Unmarshal(cmd.Params, &opts); err != nil {
			return 400, toProblem(BadRequest("invalid screencast params: %v", err), "", "")
		}
	}
	frames, stop, err := pg.StartScreencast(ctx, opts)
	if err != nil {
		p := toProblem(err, "", "")
		return p.Status, p
	}
	w.mu.Lock()
	if old, ok := w.casts[cmd.PageID]; ok {
		old()
	}
	w.casts[cmd.PageID] = stop
	w.mu.Unlock()
	go func() {
		for frame := range frames {
			f := frame
			f.DataBase64 = base64.StdEncoding.EncodeToString(f.Data)
			if err := w.send(ctx, WSEvent{Kind: "frame", PageID: cmd.PageID, Frame: &f}); err != nil {
				stop()
				return
			}
		}
	}()
	return 200, nil
}

// registerWebSocketRoute adds the session socket endpoint.
func (s *Server) registerWebSocketRoute(r *Router) {
	r.Handle("GET", sessPath+"/ws", s.handleSessionWS, openapi.Op{ID: "sessionWebSocket", Summary: "Open a WebSocket to a session", Description: "Upgrades to a bidirectional WebSocket bound to the session. Send JSON command frames `{\"id\":\"1\",\"op\":\"click\",\"pageId\":\"pg_…\",\"params\":{\"selector\":\"#go\"}}` where op is any REST operationId; results come back as `{\"kind\":\"result\",\"id\":\"1\",\"status\":200,\"result\":{…}}`. `subscribe` streams a page's events as `{\"kind\":\"event\"}` frames and `screencast.start` streams frames as `{\"kind\":\"frame\"}` frames on the same connection, so an interactive client needs one socket instead of one HTTP round trip per action. Browsers cannot set headers on WebSockets: pass the API key as the api_key query parameter (security.allowQueryKey). The AsyncAPI document at /asyncapi.json describes the frames.", Tags: []string{"Events"}, Responses: []openapi.Resp{{Status: 101, Description: "Switching protocols."}, {Status: 400, Description: "Not a WebSocket handshake.", Body: Problem{}}}})
}
