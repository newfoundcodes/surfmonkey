// Package mcp implements a Model Context Protocol server that offers the
// capture and extraction operations of the Surfmonkey API (screenshot, page
// text, extract, automate) as tools, so that an agent can drive a browser
// through Surfmonkey.
//
// The server speaks JSON-RPC over standard input and output, one message per
// line, which is how MCP clients start local servers. It speaks both families
// of protocol revisions that exist:
//
//   - 2026-07-28, in which there is no handshake: every request names the
//     protocol version it uses (and the client's capabilities) in its _meta
//     member, and servers describe themselves with server/discover;
//   - 2025-11-25 and the revisions before it, which begin with an initialize
//     request.
//
// A request that carries the per-request metadata is served the first way and
// an initialize request switches the process to the second, so one binary
// works with clients of either age.
//
// The tools never touch a browser themselves. Every call is turned into a
// request of the Surfmonkey API and sent through a Caller: to a server that is
// running somewhere (HTTPCaller) or to the handler of a server inside this
// process (HandlerCaller). The tools therefore have exactly the rules of the
// API: the URL policy, the limits, the keys and the quotas.
package mcp

import (
	"bytes"
	"encoding/json"
)

// Protocol revisions.
const (
	// ProtocolStateless is the revision without the initialize handshake.
	ProtocolStateless = "2026-07-28"

	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServerInfo   = "io.modelcontextprotocol/serverInfo"
)

// handshakeVersions are the revisions that begin with initialize, newest
// first. For tools the four of them are the same, so one server serves all.
var handshakeVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// SupportedVersions lists every protocol revision the server speaks, newest
// first.
func SupportedVersions() []string {
	return append([]string{ProtocolStateless}, handshakeVersions...)
}

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	// codeUnsupportedVersion is UnsupportedProtocolVersionError of the
	// 2026-07-28 revision.
	codeUnsupportedVersion = -32022
)

// message is any JSON-RPC message: a request, a notification or (from a
// client that answers a request, which this server never sends) a response.
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

type messageKind int

const (
	kindRequest messageKind = iota
	kindNotification
	kindResponse
)

func (m *message) kind() messageKind {
	switch {
	case m.Method != "" && len(m.ID) > 0:
		return kindRequest
	case m.Method != "":
		return kindNotification
	}
	return kindResponse
}

// rpcError is the error member of a response.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return e.Message }

func invalidParams(msg string) *rpcError { return &rpcError{Code: codeInvalidParams, Message: msg} }

// parseMessage decodes one message. When it cannot, the second result is the
// error response to send.
func parseMessage(raw []byte) (*message, []byte) {
	var m message
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, errorResponse(nil, &rpcError{Code: codeParseError, Message: "Parse error: " + err.Error()})
	}
	switch {
	case m.JSONRPC != "2.0":
		return nil, errorResponse(m.ID, &rpcError{Code: codeInvalidRequest, Message: `Invalid request: "jsonrpc" must be "2.0"`})
	case m.Method == "" && len(m.Result) == 0 && len(m.Error) == 0:
		return nil, errorResponse(m.ID, &rpcError{Code: codeInvalidRequest, Message: `Invalid request: "method" is required`})
	case len(m.ID) > 0 && !validID(m.ID):
		return nil, errorResponse(nil, &rpcError{Code: codeInvalidRequest, Message: `Invalid request: "id" must be a string or a number`})
	}
	return &m, nil
}

// validID reports whether raw is a JSON string or number, the only types
// MCP allows for an id (JSON-RPC's null is not allowed).
func validID(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return false
	}
	return t[0] == '"' || t[0] == '-' || (t[0] >= '0' && t[0] <= '9')
}

// idKey is how an id is remembered while its request runs: the JSON text, so
// that the string "1" and the number 1 stay two different ids.
func idKey(raw json.RawMessage) string { return string(bytes.TrimSpace(raw)) }

type resultMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
}

type errorMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *rpcError       `json:"error"`
}

// marshal encodes v without escaping <, > and &, which would only make page
// text longer and harder to read.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// resultResponse is the response to a request that succeeded.
func resultResponse(id json.RawMessage, result any) []byte {
	body, err := marshal(result)
	if err != nil {
		return errorResponse(id, &rpcError{Code: codeInternalError, Message: "Internal error: " + err.Error()})
	}
	out, err := marshal(resultMessage{JSONRPC: "2.0", ID: nullIfEmpty(id), Result: body})
	if err != nil {
		return errorResponse(id, &rpcError{Code: codeInternalError, Message: "Internal error: " + err.Error()})
	}
	return out
}

// errorResponse is the response to a request that failed. An id that could
// not be read is sent as null.
func errorResponse(id json.RawMessage, e *rpcError) []byte {
	out, err := marshal(errorMessage{JSONRPC: "2.0", ID: nullIfEmpty(id), Error: e})
	if err != nil {
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"Internal error"}}`)
	}
	return out
}

func nullIfEmpty(id json.RawMessage) json.RawMessage {
	if validID(id) {
		return id
	}
	return json.RawMessage("null")
}
