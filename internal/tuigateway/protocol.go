// Package tuigateway implements the official v0.23.6 tui_gateway JSON-RPC
// handshake and capability probes (stdio and the /api/ws wire). This slice
// does not dial a model or serve prompt/session/OAuth methods.
package tuigateway

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
)

// ServerRequests is official contracts.SERVER_REQUESTS, sorted the way
// methods_voice.client.capabilities returns them.
var ServerRequests = []string{
	"approval",
	"clarify",
	"display.install.sudo",
	"preview.act",
	"preview.read",
	"secret",
	"setup_beat",
	"sudo",
	"terminal.read",
	"theme.apply",
	"theme.pick",
	"tour",
	"vault.code",
	"vault.save_login",
	"vault.unlock_prompt",
	"window.read",
}

// PerSessionExclusiveSubmit is official hermes_cli.active_sessions.PER_SESSION_EXCLUSIVE_SUBMIT.
const PerSessionExclusiveSubmit = true

func unknownMethodMessage(method string) string {
	return "unknown method: " + method + " — not available on this Hermes backend"
}

func invalidParamsMessage(method, loc, msg string) string {
	return fmt.Sprintf("invalid params for %s: %s: %s — the client and the Hermes backend are out of sync (different versions); run `hermes update` and restart both", method, loc, msg)
}

// ReadyPayload is official GatewayReadyPayload. heartbeat is set only on the
// WebSocket transport; session_authority is set only when a session authority
// is attached (this serve slice has none, so it stays unset).
type ReadyPayload struct {
	Skin             map[string]any `json:"skin"`
	ChangeEvents     bool           `json:"change_events"`
	ReplayEpoch      string         `json:"replay_epoch"`
	Heartbeat        *bool          `json:"heartbeat,omitempty"`
	SessionAuthority *bool          `json:"session_authority,omitempty"`
}

// Conn is one JSON-RPC peer (stdio or WebSocket).
type Conn struct {
	Epoch          string
	Heartbeat      bool // official WS ready payload only
	ClientActivity bool // official WSTransport has ClientPresence; stdio does not
	GatewayPing    bool // official /api/ws reader answers gateway.ping inline
}

type eventParams struct {
	Type    string       `json:"type"`
	Payload ReadyPayload `json:"payload"`
}

type readyFrame struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  eventParams `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type gatewayCapabilitiesResult struct {
	PerSessionExclusiveSubmit bool `json:"per_session_exclusive_submit"`
}

type clientCapabilitiesResult struct {
	ServerRequests        []string `json:"server_requests"`
	DeclinesNotShown      bool     `json:"declines_not_shown"`
	CanonicalClarifyBatch bool     `json:"canonical_clarify_batch"`
	ClientActivity        bool     `json:"client_activity"`
}

type pingResult struct {
	Pong bool `json:"pong"`
}

var handshakeAllowed = map[string]map[string]struct{}{
	"ping":                 {},
	"gateway.capabilities": {},
	"client.capabilities": {
		"server_requests": {},
		"desktop_local":   {},
		"client":          {},
	},
	"client.activity": {
		"sessions":     {},
		"idle_seconds": {},
		"basis":        {},
		"can_alert":    {},
		"away":         {},
	},
}

// NewReplayEpoch is official event_replay.replay_epoch: uuid4().hex.
func NewReplayEpoch() string {
	u := uuid.New()
	return fmt.Sprintf("%x", u[:])
}

// Serve writes official stdio gateway.ready, then answers handshake RPCs until stdin EOF.
// It does not listen on a port. A broken write is reported to the caller.
func Serve(r io.Reader, w io.Writer) error {
	return ServeWithEpoch(r, w, NewReplayEpoch())
}

// ServeWithEpoch is Serve with a fixed replay_epoch (tests).
func ServeWithEpoch(r io.Reader, w io.Writer, epoch string) error {
	return (Conn{Epoch: epoch}).Serve(r, w)
}

// Serve writes official gateway.ready for this connection, then answers handshake RPCs until EOF.
func (c Conn) Serve(r io.Reader, w io.Writer) error {
	if err := writeJSON(w, c.ReadyNotification()); err != nil {
		return err
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if resp := c.HandleLine(line); resp != nil {
			if err := writeJSON(w, resp); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// ReadyNotification is official gateway.ready for this connection's transport.
func (c Conn) ReadyNotification() readyFrame {
	payload := ReadyPayload{
		Skin:         map[string]any{},
		ChangeEvents: true,
		ReplayEpoch:  c.Epoch,
	}
	if c.Heartbeat {
		v := true
		payload.Heartbeat = &v
	}
	if c.SessionAuthority() {
		v := true
		payload.SessionAuthority = &v
	}
	return readyFrame{
		JSONRPC: "2.0",
		Method:  "event",
		Params:  eventParams{Type: "gateway.ready", Payload: payload},
	}
}

// SessionAuthority reports whether this connection advertises a session authority.
// This slice never attaches one (hermes serve has no app.state.session_authority).
func (c Conn) SessionAuthority() bool { return false }

// HandleLine dispatches one NDJSON request (or returns a parse/invalid-request error).
func HandleLine(line string) any { return (Conn{}).HandleLine(line) }

func (c Conn) HandleLine(line string) any {
	var raw any
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      nil,
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		}
	}
	return c.HandleRequest(raw)
}

// HandleRequest is official _handle_admitted_request / dispatch for this handshake slice.
func HandleRequest(raw any) any { return (Conn{}).HandleRequest(raw) }

func (c Conn) HandleRequest(raw any) any {
	obj, ok := raw.(map[string]any)
	if !ok {
		return errResp(nil, -32600, "invalid request: expected an object")
	}
	if isResponseFrame(obj) {
		return nil
	}
	rid := obj["id"]
	methodVal, hasMethod := obj["method"]
	method, methodOK := methodVal.(string)
	if !hasMethod || !methodOK || method == "" {
		return errResp(rid, -32600, "invalid request: method must be a non-empty string")
	}
	params, err := normalizeParams(obj["params"])
	if err != nil {
		return errResp(rid, -32602, "invalid params: expected an object")
	}
	if method == "gateway.ping" {
		if !c.GatewayPing {
			return errResp(rid, -32601, unknownMethodMessage(method))
		}
		for key := range params {
			return errResp(rid, 4000, invalidParamsMessage(method, key, "Extra inputs are not permitted"))
		}
		return c.handleKnown(rid, method, params)
	}
	if allowed, known := handshakeAllowed[method]; known {
		for key := range params {
			if _, ok := allowed[key]; !ok {
				return errResp(rid, 4000, invalidParamsMessage(method, key, "Extra inputs are not permitted"))
			}
		}
		return c.handleKnown(rid, method, params)
	}
	return errResp(rid, -32601, unknownMethodMessage(method))
}

func (c Conn) handleKnown(rid any, method string, params map[string]any) any {
	switch method {
	case "ping":
		return okResp(rid, pingResult{Pong: true})
	case "gateway.capabilities":
		return okResp(rid, gatewayCapabilitiesResult{PerSessionExclusiveSubmit: PerSessionExclusiveSubmit})
	case "client.capabilities":
		// desktop_local / client identity are ignored when the transport has no
		// auth_identity / client_identity (official hasattr guards).
		_ = params
		return okResp(rid, clientCapabilitiesResult{
			ServerRequests:        append([]string(nil), ServerRequests...),
			DeclinesNotShown:      true,
			CanonicalClarifyBatch: true,
			ClientActivity:        c.ClientActivity,
		})
	case "client.activity":
		// Official accepts the report and keeps nothing on a transport with no presence.
		return okResp(rid, map[string]any{})
	case "gateway.ping":
		if c.GatewayPing {
			return okResp(rid, map[string]any{"ok": true})
		}
		return errResp(rid, -32601, unknownMethodMessage(method))
	default:
		return errResp(rid, -32601, unknownMethodMessage(method))
	}
}

func normalizeParams(raw any) (map[string]any, error) {
	if raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid params")
	}
	return m, nil
}

func isResponseFrame(obj map[string]any) bool {
	if _, hasMethod := obj["method"]; hasMethod {
		return false
	}
	if _, hasID := obj["id"]; !hasID {
		return false
	}
	_, hasResult := obj["result"]
	_, hasError := obj["error"]
	return hasResult || hasError
}

func okResp(rid any, result any) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: rid, Result: result}
}

func errResp(rid any, code int, msg string) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: rid, Error: &rpcError{Code: code, Message: msg}}
}

func writeJSON(w io.Writer, obj any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
