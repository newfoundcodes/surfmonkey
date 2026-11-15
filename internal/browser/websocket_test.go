package browser

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// wsEcho is a tiny RFC 6455 server: it upgrades, echoes every text frame
// back with an "echo:" prefix, sends one binary frame, then waits for close.
func wsEcho(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Sec-WebSocket-Key")
	h := sha1.New()
	h.Write([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := base64.StdEncoding.EncodeToString(h.Sum(nil))
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no hijack", 500)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\nSec-WebSocket-Protocol: chat\r\n\r\n", accept)
	rw.Flush()
	writeFrame := func(opcode byte, payload []byte) {
		head := []byte{0x80 | opcode}
		switch {
		case len(payload) < 126:
			head = append(head, byte(len(payload)))
		case len(payload) < 65536:
			head = append(head, 126, byte(len(payload)>>8), byte(len(payload)))
		default:
			head = append(head, 127)
			var b [8]byte
			binary.BigEndian.PutUint64(b[:], uint64(len(payload)))
			head = append(head, b[:]...)
		}
		rw.Write(head)
		rw.Write(payload)
		rw.Flush()
	}
	writeFrame(2, []byte{0, 1, 2, 3, 255})
	for {
		opcode, payload, err := readFrame(rw.Reader)
		if err != nil {
			return
		}
		switch opcode {
		case 1:
			writeFrame(1, []byte("echo:"+string(payload)))
		case 8:
			writeFrame(8, payload)
			return
		case 9:
			writeFrame(10, payload)
		}
	}
}

func readFrame(r *bufio.Reader) (byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	opcode := head[0] & 0x0f
	masked := head[1]&0x80 != 0
	n := uint64(head[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return opcode, payload, nil
}

func TestIntegrationWebSocketCapture(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", wsEcho)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><p id="log"></p><script>
const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/ws', 'chat');
window.__ws = ws;
ws.binaryType = 'arraybuffer';
ws.onopen = () => { ws.send('hello'); ws.send(JSON.stringify({type: 'ready', n: 1})); };
ws.onmessage = (e) => { document.getElementById('log').textContent += (typeof e.data === 'string' ? e.data : '[bin ' + e.data.byteLength + ']') + '|'; };
</script></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	// Wait for the handshake, then for the echoed JSON frame.
	if _, err := pg.WaitFor(ctx, WaitOptions{WebSocketURL: "ws://*/ws", Timeout: 10000}); err != nil {
		t.Fatalf("socket open: %v", err)
	}
	res, err := pg.WaitFor(ctx, WaitOptions{WebSocketMessage: `*"type":"ready"*`, WebSocketDirection: "received", Timeout: 10000})
	if err != nil {
		t.Fatalf("echo frame: %v", err)
	}
	if res.Condition != "webSocketMessage" {
		t.Fatalf("condition %q", res.Condition)
	}
	list := pg.WebSockets(WebSocketFilter{IncludeFrames: true})
	if len(list) != 1 {
		t.Fatalf("websockets: %d", len(list))
	}
	ws := list[0]
	if ws.State != "open" || ws.Status != 101 || ws.Protocol != "chat" || !strings.HasSuffix(ws.URL, "/ws") {
		t.Fatalf("handshake: %+v", ws)
	}
	if ws.FramesSent != 2 || ws.FramesReceived < 3 {
		t.Fatalf("counters: sent %d received %d", ws.FramesSent, ws.FramesReceived)
	}
	var sawBinary, sawEcho bool
	for _, f := range ws.Frames {
		if f.Type == "binary" && f.Base64 && f.Payload == base64.StdEncoding.EncodeToString([]byte{0, 1, 2, 3, 255}) && f.Direction == "received" {
			sawBinary = true
		}
		if f.Type == "text" && f.Direction == "received" && f.Payload == "echo:hello" {
			sawEcho = true
		}
	}
	if !sawBinary || !sawEcho {
		t.Fatalf("frames: %+v", ws.Frames)
	}
	// Filters on frames.
	one, ok := pg.WebSocket(ws.RequestID, WebSocketFilter{Direction: "sent", Contains: "ready"})
	if !ok || len(one.Frames) != 1 || one.Frames[0].Payload != `{"type":"ready","n":1}` {
		t.Fatalf("filtered frames: %+v %v", one.Frames, ok)
	}
	// The handshake shows up as a network entry and in the HAR.
	entry, ok := pg.NetworkEntry(ws.RequestID)
	if !ok || entry.ResourceType != "WebSocket" || entry.Status != 101 {
		t.Fatalf("network mirror: %+v %v", entry, ok)
	}
	har, err := pg.ExportHAR(ctx, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	var harWS *HAREntry
	for i := range har.Log.Entries {
		if har.Log.Entries[i].ResourceType == "websocket" {
			harWS = &har.Log.Entries[i]
		}
	}
	if harWS == nil || len(harWS.WebSocketMessages) < 4 || harWS.WebSocketMessages[0].Type == "" {
		t.Fatalf("har websocket entry: %+v", harWS)
	}
	// Closing the socket from the page is recorded.
	if _, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "window.__ws.close(1000, 'bye')"}); err != nil {
		t.Fatal(err)
	}
	if err := pg.pollUntil(ctx, "socket closed", func() bool {
		l := pg.WebSockets(WebSocketFilter{State: "closed"})
		return len(l) == 1 && l[0].ClosedAt != nil
	}); err != nil {
		t.Fatalf("close not recorded: %v", err)
	}
	// Waiting for a frame that never comes times out, and afterSeq scopes.
	if _, err := pg.WaitFor(ctx, WaitOptions{WebSocketMessage: "nope", Timeout: 300}); err == nil || AsError(err).Code != CodeTimeout {
		t.Fatalf("expected timeout, got %v", err)
	}
	last := ws.Frames[len(ws.Frames)-1].Seq
	if _, err := pg.WaitFor(ctx, WaitOptions{WebSocketMessage: "echo:hello", AfterSeq: last, Timeout: 300}); err == nil {
		t.Fatal("afterSeq should exclude earlier frames")
	}
}
