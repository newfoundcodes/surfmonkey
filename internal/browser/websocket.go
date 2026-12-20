package browser

import (
	"encoding/base64"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto/network"
)

// WebSocketFrame is one message on a WebSocket connection.
type WebSocketFrame struct {
	Seq       int64     `json:"seq" doc:"Monotonic sequence number shared with the page event stream."`
	Direction string    `json:"direction" doc:"sent or received." enum:"sent,received"`
	Opcode    int       `json:"opcode" doc:"WebSocket opcode (1 text, 2 binary, 8 close, 9 ping, 10 pong)."`
	Type      string    `json:"type" doc:"Frame kind derived from the opcode." enum:"text,binary,close,ping,pong,continuation"`
	Payload   string    `json:"payload" doc:"Frame payload: text as is, binary frames base64 encoded."`
	Base64    bool      `json:"base64,omitempty" doc:"Payload is base64 encoded binary data."`
	Size      int       `json:"size" doc:"Payload size in bytes before truncation."`
	Truncated bool      `json:"truncated,omitempty" doc:"Payload was cut to the configured limit."`
	Timestamp time.Time `json:"timestamp" doc:"When the frame was observed."`
}

// WebSocketEntry describes a WebSocket connection opened by the page.
type WebSocketEntry struct {
	Seq             int64             `json:"seq" doc:"Monotonic sequence number."`
	RequestID       string            `json:"requestId" doc:"Browser request id (also used by GET …/network/{requestId})."`
	URL             string            `json:"url" doc:"Socket URL."`
	Initiator       string            `json:"initiator,omitempty" doc:"Initiator type."`
	InitiatorURL    string            `json:"initiatorUrl,omitempty" doc:"Script that opened the socket."`
	Status          int               `json:"status,omitempty" doc:"Handshake response status (101 when upgraded)."`
	StatusText      string            `json:"statusText,omitempty" doc:"Handshake status text."`
	RequestHeaders  map[string]string `json:"requestHeaders,omitempty" doc:"Handshake request headers."`
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty" doc:"Handshake response headers."`
	Protocol        string            `json:"protocol,omitempty" doc:"Negotiated subprotocol (Sec-WebSocket-Protocol)."`
	Extensions      string            `json:"extensions,omitempty" doc:"Negotiated extensions."`
	State           string            `json:"state" doc:"connecting, open, closed or error." enum:"connecting,open,closed,error"`
	Error           string            `json:"error,omitempty" doc:"Last error message."`
	FramesSent      int               `json:"framesSent" doc:"Frames sent by the page."`
	FramesReceived  int               `json:"framesReceived" doc:"Frames received by the page."`
	BytesSent       int64             `json:"bytesSent" doc:"Payload bytes sent."`
	BytesReceived   int64             `json:"bytesReceived" doc:"Payload bytes received."`
	Dropped         int               `json:"droppedFrames,omitempty" doc:"Frames evicted from the buffer because the per-connection limit was reached."`
	OpenedAt        time.Time         `json:"openedAt" doc:"When the socket was created."`
	ConnectedAt     *time.Time        `json:"connectedAt,omitempty" doc:"When the handshake completed."`
	ClosedAt        *time.Time        `json:"closedAt,omitempty" doc:"When the socket closed."`
	Frames          []WebSocketFrame  `json:"frames,omitempty" doc:"Buffered frames (when requested)."`
}

// WebSocketFilter selects buffered WebSocket connections and frames.
type WebSocketFilter struct {
	URLPattern    string `json:"url,omitempty" doc:"Glob matched against the socket URL." example:"wss://*.example.com/*"`
	State         string `json:"state,omitempty" doc:"Only sockets in this state." enum:"connecting,open,closed,error"`
	IncludeFrames bool   `json:"includeFrames,omitempty" doc:"Include buffered frames in each entry."`
	Direction     string `json:"direction,omitempty" doc:"Only frames in this direction." enum:"sent,received"`
	Contains      string `json:"contains,omitempty" doc:"Only frames whose payload contains this text."`
	AfterSeq      int64  `json:"afterSeq,omitempty" doc:"Only frames with a sequence number above this value."`
	Limit         int    `json:"limit,omitempty" doc:"Maximum sockets (or frames when listing frames); the newest are kept."`
}

// Defaults for WebSocket buffering.
const (
	defaultMaxWebSocketFrames  = 1000
	defaultMaxWebSocketPayload = 64 * 1024
)

func (p *Page) maxWSFrames() int {
	if n := p.engine.sessions.MaxWebSocketFrames; n > 0 {
		return n
	}
	return defaultMaxWebSocketFrames
}

func (p *Page) maxWSPayload() int {
	if n := p.engine.sessions.MaxWebSocketPayloadBytes; n > 0 {
		return n
	}
	return defaultMaxWebSocketPayload
}

func frameType(opcode int) string {
	switch opcode {
	case 0:
		return "continuation"
	case 1:
		return "text"
	case 2:
		return "binary"
	case 8:
		return "close"
	case 9:
		return "ping"
	case 10:
		return "pong"
	default:
		return "unknown"
	}
}

// onWebSocketCreated starts tracking a socket. Callers hold evMu.
func (p *Page) onWebSocketCreated(e *network.EventWebSocketCreated, now time.Time) {
	if !p.recordNetwork {
		return
	}
	entry := &WebSocketEntry{Seq: p.nextSeq(), RequestID: string(e.RequestID), URL: e.URL, State: "connecting", OpenedAt: now}
	if e.Initiator != nil {
		entry.Initiator = string(e.Initiator.Type)
		entry.InitiatorURL = e.Initiator.URL
		if entry.InitiatorURL == "" && e.Initiator.Stack != nil && len(e.Initiator.Stack.CallFrames) > 0 {
			entry.InitiatorURL = e.Initiator.Stack.CallFrames[0].URL
		}
	}
	if p.wsIndex == nil {
		p.wsIndex = map[network.RequestID]*WebSocketEntry{}
	}
	p.wsIndex[e.RequestID] = entry
	p.websockets = append(p.websockets, entry)
	max := p.engine.sessions.MaxNetworkEntries
	if max <= 0 {
		max = 1000
	}
	if len(p.websockets) > max {
		drop := p.websockets[:len(p.websockets)-max]
		for _, d := range drop {
			if cur, ok := p.wsIndex[network.RequestID(d.RequestID)]; ok && cur == d {
				delete(p.wsIndex, network.RequestID(d.RequestID))
			}
		}
		p.websockets = p.websockets[len(p.websockets)-max:]
	}
	// Mirror the handshake as a network entry so the request list and HAR
	// show the connection next to ordinary requests.
	net := &NetworkEntry{Seq: entry.Seq, RequestID: entry.RequestID, URL: e.URL, Method: "GET", ResourceType: "WebSocket", Initiator: entry.Initiator, InitiatorURL: entry.InitiatorURL, StartedAt: now}
	p.netIndex[e.RequestID] = net
	p.network = append(p.network, net)
	p.publish(entry.Seq, "websocket", map[string]any{"event": "created", "requestId": entry.RequestID, "url": entry.URL})
}

// onWebSocketHandshakeRequest records request headers. Callers hold evMu.
func (p *Page) onWebSocketHandshakeRequest(e *network.EventWebSocketWillSendHandshakeRequest) {
	entry, ok := p.wsIndex[e.RequestID]
	if !ok || e.Request == nil {
		return
	}
	entry.RequestHeaders = headersToMap(e.Request.Headers)
	if net, ok := p.netIndex[e.RequestID]; ok {
		net.RequestHeaders = entry.RequestHeaders
	}
}

// onWebSocketHandshakeResponse marks the socket open. Callers hold evMu.
func (p *Page) onWebSocketHandshakeResponse(e *network.EventWebSocketHandshakeResponseReceived, now time.Time) {
	entry, ok := p.wsIndex[e.RequestID]
	if !ok || e.Response == nil {
		return
	}
	entry.Status = int(e.Response.Status)
	entry.StatusText = e.Response.StatusText
	entry.ResponseHeaders = headersToMap(e.Response.Headers)
	if len(entry.RequestHeaders) == 0 && e.Response.RequestHeaders != nil {
		entry.RequestHeaders = headersToMap(e.Response.RequestHeaders)
	}
	entry.Protocol = headerValue(entry.ResponseHeaders, "Sec-WebSocket-Protocol")
	entry.Extensions = headerValue(entry.ResponseHeaders, "Sec-WebSocket-Extensions")
	t := now
	entry.ConnectedAt = &t
	entry.State = "open"
	if net, ok := p.netIndex[e.RequestID]; ok {
		net.Status = entry.Status
		net.StatusText = entry.StatusText
		net.ResponseHeaders = entry.ResponseHeaders
		net.Protocol = "websocket"
		if len(net.RequestHeaders) == 0 {
			net.RequestHeaders = entry.RequestHeaders
		}
	}
	p.publish(p.nextSeq(), "websocket", map[string]any{"event": "open", "requestId": entry.RequestID, "url": entry.URL, "status": entry.Status, "protocol": entry.Protocol})
}

// onWebSocketFrame buffers a sent or received frame. Callers hold evMu.
func (p *Page) onWebSocketFrame(requestID network.RequestID, f *network.WebSocketFrame, direction string, now time.Time) {
	entry, ok := p.wsIndex[requestID]
	if !ok || f == nil {
		return
	}
	frame := WebSocketFrame{Seq: p.nextSeq(), Direction: direction, Opcode: int(f.Opcode), Type: frameType(int(f.Opcode)), Timestamp: now, Size: len(f.PayloadData)}
	raw := f.PayloadData
	if frame.Opcode == 1 || (frame.Opcode != 2 && utf8.Valid(raw)) {
		// Text frames (and control frames carrying text) are kept as is,
		// cut on a rune boundary when they exceed the limit.
		if len(raw) > p.maxWSPayload() {
			cut := p.maxWSPayload()
			for cut > 0 && !utf8.RuneStart(raw[cut]) {
				cut--
			}
			raw = raw[:cut]
			frame.Truncated = true
		}
		frame.Payload = string(raw)
	} else {
		if len(raw) > p.maxWSPayload() {
			raw = raw[:p.maxWSPayload()]
			frame.Truncated = true
		}
		frame.Payload = base64.StdEncoding.EncodeToString(raw)
		frame.Base64 = true
	}
	if direction == "sent" {
		entry.FramesSent++
		entry.BytesSent += int64(frame.Size)
	} else {
		entry.FramesReceived++
		entry.BytesReceived += int64(frame.Size)
	}
	entry.Frames = append(entry.Frames, frame)
	if max := p.maxWSFrames(); len(entry.Frames) > max {
		entry.Dropped += len(entry.Frames) - max
		entry.Frames = entry.Frames[len(entry.Frames)-max:]
	}
	p.publish(frame.Seq, "websocketFrame", map[string]any{"requestId": entry.RequestID, "url": entry.URL, "frame": frame})
}

// onWebSocketClosed finishes the socket. Callers hold evMu.
func (p *Page) onWebSocketClosed(requestID network.RequestID, now time.Time) {
	entry, ok := p.wsIndex[requestID]
	if !ok {
		return
	}
	t := now
	entry.ClosedAt = &t
	if entry.State != "error" {
		entry.State = "closed"
	}
	if net, ok := p.netIndex[requestID]; ok {
		net.Finished = true
		net.FinishedAt = &t
		net.DurationMs = float64(now.Sub(net.StartedAt).Microseconds()) / 1000
	}
	p.publish(p.nextSeq(), "websocket", map[string]any{"event": "closed", "requestId": entry.RequestID, "url": entry.URL, "framesSent": entry.FramesSent, "framesReceived": entry.FramesReceived})
}

// onWebSocketError records a failure. Callers hold evMu.
func (p *Page) onWebSocketError(e *network.EventWebSocketFrameError) {
	entry, ok := p.wsIndex[e.RequestID]
	if !ok {
		return
	}
	entry.State = "error"
	entry.Error = e.ErrorMessage
	if net, ok := p.netIndex[e.RequestID]; ok {
		net.Failed = true
		net.ErrorText = e.ErrorMessage
	}
	p.publish(p.nextSeq(), "websocket", map[string]any{"event": "error", "requestId": entry.RequestID, "url": entry.URL, "error": e.ErrorMessage})
}

func headerValue(h map[string]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// WebSockets lists buffered WebSocket connections, oldest first.
func (p *Page) WebSockets(f WebSocketFilter) []WebSocketEntry {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	out := make([]WebSocketEntry, 0, len(p.websockets))
	for _, e := range p.websockets {
		if f.URLPattern != "" && !globMatch(f.URLPattern, e.URL) {
			continue
		}
		if f.State != "" && !strings.EqualFold(f.State, e.State) {
			continue
		}
		c := *e
		if f.IncludeFrames {
			c.Frames = filterFrames(e.Frames, f)
		} else {
			c.Frames = nil
		}
		out = append(out, c)
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out
}

// WebSocket returns one connection with its frames.
func (p *Page) WebSocket(requestID string, f WebSocketFilter) (WebSocketEntry, bool) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	e, ok := p.wsIndex[network.RequestID(requestID)]
	if !ok {
		return WebSocketEntry{}, false
	}
	c := *e
	c.Frames = filterFrames(e.Frames, f)
	return c, true
}

func filterFrames(frames []WebSocketFrame, f WebSocketFilter) []WebSocketFrame {
	out := make([]WebSocketFrame, 0, len(frames))
	for _, fr := range frames {
		if fr.Seq <= f.AfterSeq {
			continue
		}
		if f.Direction != "" && !strings.EqualFold(f.Direction, fr.Direction) {
			continue
		}
		if f.Contains != "" && !strings.Contains(fr.Payload, f.Contains) {
			continue
		}
		out = append(out, fr)
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out
}

// hasWebSocketFrame reports whether any buffered frame matches. Used by
// waits; callers must not hold evMu.
func (p *Page) hasWebSocketFrame(urlPattern, messagePattern, direction string, afterSeq int64) bool {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	for _, e := range p.websockets {
		if urlPattern != "" && !globMatch(urlPattern, e.URL) {
			continue
		}
		for _, fr := range e.Frames {
			if fr.Seq <= afterSeq {
				continue
			}
			if direction != "" && !strings.EqualFold(direction, fr.Direction) {
				continue
			}
			if messagePattern == "" || strings.Contains(fr.Payload, messagePattern) || globMatch(messagePattern, fr.Payload) {
				return true
			}
		}
	}
	return false
}

// hasWebSocketOpen reports whether a socket matching the pattern completed
// its handshake (or closed after doing so).
func (p *Page) hasWebSocketOpen(urlPattern string) bool {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	for _, e := range p.websockets {
		if urlPattern != "" && !globMatch(urlPattern, e.URL) {
			continue
		}
		if e.ConnectedAt != nil {
			return true
		}
	}
	return false
}

// HARWebSocketMessage is Chrome's HAR extension for WebSocket frames.
type HARWebSocketMessage struct {
	Type   string  `json:"type" doc:"send for a frame that the page sent, receive for one that it got." enum:"send,receive"`
	Time   float64 `json:"time" doc:"When the frame was observed, in seconds since the Unix epoch (with a fraction of a second)."`
	Opcode int     `json:"opcode" doc:"WebSocket opcode (1 text, 2 binary, 8 close, 9 ping, 10 pong)."`
	Data   string  `json:"data" doc:"Frame payload: text as is, binary frames base64 encoded."`
}

// harWebSocketMessages renders a connection's frames in the format Chrome
// DevTools uses (_webSocketMessages).
func harWebSocketMessages(frames []WebSocketFrame) []HARWebSocketMessage {
	out := make([]HARWebSocketMessage, 0, len(frames))
	for _, f := range frames {
		typ := "receive"
		if f.Direction == "sent" {
			typ = "send"
		}
		out = append(out, HARWebSocketMessage{Type: typ, Time: float64(f.Timestamp.UnixNano()) / 1e9, Opcode: f.Opcode, Data: f.Payload})
	}
	return out
}
