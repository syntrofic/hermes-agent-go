// Package tuigateway implements the official v0.23.6 tui_gateway JSON-RPC
// protocol over standard input/output and authenticated WebSockets.
package tuigateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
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
// is attached.
type ReadyPayload struct {
	Skin             SkinPayload `json:"skin"`
	ChangeEvents     bool        `json:"change_events"`
	ReplayEpoch      string      `json:"replay_epoch"`
	Heartbeat        *bool       `json:"heartbeat,omitempty"`
	SessionAuthority *bool       `json:"session_authority,omitempty"`
}

// Conn is one JSON-RPC peer (stdio or WebSocket).
type Conn struct {
	Authority *Authority
	// Only stdio and native same-user tickets grant host-local operations.
	// Browser sessions cannot request host package installs or microphone use.
	LocalOperator bool
	// OwnerCapabilities may narrow the authenticated interactive ticket.
	// It is supplied by the transport and never read from RPC parameters.
	OwnerCapabilities map[string]bool
	peer              *ownerPeer
	transport         *transport
	Epoch             string
	Heartbeat         bool // official WS ready payload only
	ClientActivity    bool // official WSTransport has ClientPresence; stdio does not
	GatewayPing       bool // official /api/ws reader answers gateway.ping inline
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
	Data    any    `json:"data,omitempty"`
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

// NewReplayEpoch is official event_replay.replay_epoch: uuid4().hex.
func NewReplayEpoch() string {
	u := uuid.New()
	return fmt.Sprintf("%x", u[:])
}

// Serve writes official stdio gateway.ready, then dispatches RPCs until stdin EOF.
// It does not listen on a port. A broken write is reported to the caller.
func Serve(r io.Reader, w io.Writer) error {
	return ServeWithEpoch(r, w, NewReplayEpoch())
}

// ServeWithEpoch is Serve with a fixed replay_epoch (tests).
func ServeWithEpoch(r io.Reader, w io.Writer, epoch string) error {
	return (Conn{Epoch: epoch}).Serve(r, w)
}

// Serve writes official gateway.ready for this connection, then dispatches RPCs until EOF.
func (c Conn) Serve(r io.Reader, w io.Writer) error {
	c.LocalOperator = true
	if err := writeJSON(w, c.ReadyNotification()); err != nil {
		return err
	}
	defer c.bindTransport(context.Background(), func(v any) error { return writeJSON(w, v) })()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if err := c.respond(line); err != nil {
			return err
		}
	}
	return sc.Err()
}

// One write lock per connection ensures the RPC receipt is flushed before
// streaming events from its turn. Only legacy turns are tied to a transport.
type transport struct {
	mcpPool        mcpadmin.Pool
	mcpFlows       mcpadmin.Flows
	ctx            context.Context
	write          func(any) error
	peer           *ownerPeer
	order          sync.Mutex
	workers        sync.WaitGroup
	viewerMu       sync.Mutex
	viewers        map[string]struct{}
	serverRequests bool
}

func (c *Conn) bindTransport(parent context.Context, write func(any) error) func() {
	ctx, cancel := context.WithCancel(parent)
	t := &transport{ctx: ctx, write: write, viewers: map[string]struct{}{}}
	c.transport = t
	c.peer = &ownerPeer{send: func(v any) error {
		t.order.Lock()
		defer t.order.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := write(v)
		if err != nil {
			cancel()
		}
		return err
	}}
	t.peer = c.peer
	unwatchChanges := watchGatewayChanges(*c)
	return func() {
		forgetServerTransport(t)
		liveMu.Lock()
		for _, session := range liveByRuntime {
			delete(session.transports, t)
			if session.desktopTransport == t {
				session.desktopTransport = nil
			}
		}
		liveMu.Unlock()
		cancel()
		unwatchChanges()
		t.mcpFlows.Close()
		t.mcpPool.Close()
		if c.Authority != nil {
			c.Authority.dropPeer(c.peer)
		}
		t.workers.Wait()
	}
}

func (c Conn) respond(line string) error {
	t := c.transport
	t.order.Lock()
	defer t.order.Unlock()
	if resp := c.HandleLine(line); resp != nil {
		return t.write(resp)
	}
	return nil
}

// ReadyNotification is official gateway.ready for this connection's transport.
func (c Conn) ReadyNotification() readyFrame {
	payload := ReadyPayload{
		Skin:         DefaultSkin(),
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

// vaultPreviewNeedsWorker reports whether one admitted request must run off
// the socket reader. These handlers can wait on renderer scripts or manager
// CLIs, and the same socket may need to carry their request.answer frames.
func vaultPreviewNeedsWorker(raw any) bool {
	request, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	method, _ := request["method"].(string)
	if method != "vault.preview.fill" && method != "vault.list" {
		return false
	}
	params, _ := request["params"].(map[string]any)
	if method == "vault.preview.fill" {
		return strOrEmpty(params["handle"]) != "" && strOrEmpty(params["target"]) != ""
	}
	if strOrEmpty(params["profile"]) == "" && strOrEmpty(params["session_id"]) == "" {
		return false
	}
	profile, err := gatewayVaultProfile(Conn{}, params)
	return err == nil && len(vault.EnabledLoginBackends(profile)) > 0
}

func (c Conn) previewAsync(raw any) any {
	t := c.transport
	t.workers.Add(1)
	go func() {
		defer t.workers.Done()
		// The worker owns admission and must not schedule another worker for
		// the same renderer request.
		response := c.handleRequestInternal(raw, nil, false)
		if response == nil {
			return
		}
		t.order.Lock()
		err := t.write(response)
		t.order.Unlock()
		if err != nil && t.ctx.Err() == nil {
			return
		}
	}()
	return nil
}

// SessionAuthority reports whether this connection advertises a session authority.
func (c Conn) SessionAuthority() bool { return c.Authority != nil }

// HandleLine dispatches one NDJSON request (or returns a parse/invalid-request error).
func HandleLine(line string) any { return (Conn{}).HandleLine(line) }

func (c Conn) HandleLine(line string) any {
	// UseNumber keeps int vs float (Python json.loads) so handlers can mirror
	// Python type behavior, and ids echo with their original spelling.
	var raw any
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil || dec.More() {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      nil,
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		}
	}
	var ord *ordered
	if obj, ok := raw.(map[string]any); ok {
		var env struct {
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(line), &env) == nil && len(env.Params) > 0 {
			ord, _ = parseOrdered(env.Params)
		}
		_ = obj
	}
	return c.handleRequest(raw, ord)
}

// HandleRequest is official _handle_admitted_request / dispatch: validate the
// envelope, then route to the handler registered for the method (registry.go).
func HandleRequest(raw any) any { return (Conn{}).HandleRequest(raw) }

func (c Conn) HandleRequest(raw any) any { return c.handleRequest(raw, nil) }

// handleRequest dispatches raw; ord is the wire-ordered params (nil: derive
// from raw with sorted keys).
func (c Conn) handleRequest(raw any, ord *ordered) any {
	return c.handleRequestInternal(raw, ord, true)
}

// handleRequestInternal can suppress asynchronous handoff for a request that
// is already running on the transport worker.
func (c Conn) handleRequestInternal(raw any, ord *ordered, allowAsync bool) any {
	obj, ok := raw.(map[string]any)
	if !ok {
		return errResp(nil, -32600, "invalid request: expected an object")
	}
	if isResponseFrame(obj) {
		if id, ok := obj["id"].(string); ok {
			var rpcErr *rpcError
			if rawErr, ok := obj["error"].(map[string]any); ok {
				code := 0
				switch value := rawErr["code"].(type) {
				case json.Number:
					if parsed, err := value.Int64(); err == nil {
						code = int(parsed)
					}
				case float64:
					code = int(value)
				}
				rpcErr = &rpcError{Code: code, Message: strOrEmpty(rawErr["message"]), Data: rawErr["data"]}
			}
			result, _ := obj["result"].(map[string]any)
			ResolveResponseFrame(id, result, rpcErr, c.transport)
		}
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
	if c.Authority != nil {
		if resp, ok := c.ownerRequest(method, rid, params); ok {
			return resp
		}
	}
	if allowAsync && c.transport != nil && vaultPreviewNeedsWorker(raw) {
		return c.previewAsync(raw)
	}
	h, ok := Lookup(method)
	if !ok {
		return errResp(rid, -32601, unknownMethodMessage(method))
	}
	if HasContract(method) {
		if ord == nil {
			ord = orderedFromAny(params)
		}
		if problem := contractProblem(method, ord); problem != "" {
			return errResp(rid, 4000, problem)
		}
	}
	return h(c, rid, params)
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
