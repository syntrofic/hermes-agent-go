package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

// HandshakeProtocolVersion is the MCP protocolVersion seeded on HTTP connects
// (official LATEST_HANDSHAKE_VERSION / tools/mcp/client.py).
const HandshakeProtocolVersion = "2025-03-26"

// ConnectHTTP opens a remote MCP server over Streamable HTTP, falling back to
// legacy SSE when the initial Streamable attempt is rejected the way official
// tools/mcp/transport.py _run_http does. URLs are validated first; every request
// goes through internal/httpx (body cap, redirect credential boundary). OAuth
// credentials are bound to the original server URL and profile.
func ConnectHTTP(ctx context.Context, s Server, getenv func(string) string) (*Session, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	rendered := Interpolate(s, getenv)
	rawURL, err := ValidateRemoteURL(rendered.Name, rendered.URL)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{}
	for k, v := range rendered.Headers {
		headers[k] = v
	}
	if !hasHeaderFold(headers, "mcp-protocol-version") {
		headers["mcp-protocol-version"] = HandshakeProtocolVersion
	}
	if err := addOAuthToken(rendered, headers); err != nil {
		return nil, err
	}
	strict := rendered.Strict || rendered.Auth == "oauth"
	c, err := newHTTPConn(ctx, rendered.Name, rawURL, headers, strict)
	if err != nil {
		return nil, err
	}
	if err := c.handshake(ctx); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("%s", SanitizeError(err.Error()))
	}
	tools, err := c.listTools(ctx)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("%s", SanitizeError(err.Error()))
	}
	sess := &Session{
		Name:        rendered.Name,
		ProfileHome: rendered.ProfileHome,
		Tools:       tools,
		list:        c.listTools,
		call:        c.callTool,
		callRaw:     c.callToolRaw,
		close:       c.Close,
	}
	sess.inventory = c.inventory
	return sess, nil
}

type httpConn struct {
	inventory inventory
	name      string
	base      string
	headers   map[string]string
	strict    bool
	client    *httpx.Client
	sessionID string
	postURL   string // where JSON-RPC POSTs go (base for streamable; endpoint event for SSE)
	mode      string // "streamable" | "sse"
	sseBody   io.ReadCloser
	sseReader *httpx.SSEReader
	// A Streamable HTTP peer may rotate its session id on any POST.
	postMu  sync.Mutex
	mu      sync.Mutex
	id      atomic.Int64
	pending map[int64]chan rpcResult
	readErr error
	closed  bool
}

type rpcResult struct {
	raw json.RawMessage
	err error
}

func newHTTPConn(ctx context.Context, name, rawURL string, headers map[string]string, strict bool) (*httpConn, error) {
	cl, err := httpx.New(httpx.Options{
		Timeout:               -1, // streams + long tool calls
		ConnectTimeout:        10 * time.Second,
		Headers:               headers,
		MaxBodyBytes:          httpx.DefaultMaxBodyBytes,
		CapLabel:              "MCP",
		StrictRedirectHeaders: strict,
		NoProxyEnv:            false,
	})
	if err != nil {
		return nil, err
	}
	return &httpConn{
		name: name, base: rawURL, headers: headers, strict: strict, client: cl,
		postURL: rawURL, pending: map[int64]chan rpcResult{},
	}, nil
}

func (c *httpConn) handshake(ctx context.Context) error {
	err := c.connectStreamable(ctx)
	if err == nil {
		return nil
	}
	if !isStreamableHTTPRejection(err) {
		return err
	}
	streamableErr := err
	if err := c.connectSSE(ctx); err != nil {
		return fmt.Errorf("MCP server '%s': both Streamable HTTP and SSE transports failed (Streamable HTTP: %v; SSE: %v)",
			c.name, streamableErr, err)
	}
	return nil
}

func (c *httpConn) connectStreamable(ctx context.Context) error {
	c.mode = "streamable"
	c.postURL = c.base
	if err := c.inventory.initialize(ctx, c.rpc, map[string]any{
		"protocolVersion": HandshakeProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "hermes-agent-go", "version": "0.23.6"},
	}); err != nil {
		return err
	}
	return c.notify(ctx, "notifications/initialized", map[string]any{})
}

func (c *httpConn) connectSSE(ctx context.Context) error {
	// Reset session state from the failed Streamable attempt without closing the httpx client.
	c.mu.Lock()
	if c.sseBody != nil {
		_ = c.sseBody.Close()
		c.sseBody = nil
	}
	c.sessionID = ""
	c.closed = false
	c.readErr = nil
	c.pending = map[int64]chan rpcResult{}
	c.mu.Unlock()

	req, err := c.client.NewRequest(ctx, http.MethodGet, c.base, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return &httpStatusError{code: resp.StatusCode, body: string(body), url: c.base}
	}
	c.sseBody = resp.Body
	c.sseReader = httpx.NewSSEReader(resp.Body)
	c.mode = "sse"

	endpoint, err := c.readSSEEndpoint(ctx)
	if err != nil {
		return err
	}
	c.postURL = endpoint
	// Keep the GET open for servers that deliver JSON-RPC on the SSE stream; a
	// one-shot endpoint advertisement (common in tests) will EOF the pump, which
	// is fine — rpcViaSSE still accepts JSON bodies on the POST response.
	go c.ssePump()

	if err := c.inventory.initialize(ctx, c.rpc, map[string]any{
		"protocolVersion": HandshakeProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "hermes-agent-go", "version": "0.23.6"},
	}); err != nil {
		return err
	}
	return c.notify(ctx, "notifications/initialized", map[string]any{})
}

func (c *httpConn) readSSEEndpoint(ctx context.Context) (string, error) {
	deadline := time.Now().Add(30 * time.Second)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	for time.Now().Before(deadline) {
		ev, err := c.sseReader.Next()
		if err != nil {
			return "", err
		}
		if strings.EqualFold(ev.Event, "endpoint") || (ev.Event == "" && strings.Contains(ev.Data, "/")) {
			raw := strings.TrimSpace(ev.Data)
			if raw == "" {
				continue
			}
			u, err := url.Parse(raw)
			if err != nil {
				return "", err
			}
			if !u.IsAbs() {
				base, err := url.Parse(c.base)
				if err != nil {
					return "", err
				}
				u = base.ResolveReference(u)
			}
			if u.Scheme != "http" && u.Scheme != "https" {
				return "", fmt.Errorf("SSE endpoint must be http(s), got %s", u.Scheme)
			}
			base, err := url.Parse(c.base)
			if err != nil || u.User != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
				return "", fmt.Errorf("SSE endpoint must have the same origin as the MCP server")
			}
			return u.String(), nil
		}
	}
	return "", fmt.Errorf("SSE endpoint event timed out")
}

func (c *httpConn) ssePump() {
	for {
		ev, err := c.sseReader.Next()
		if err != nil {
			// Clean EOF after the endpoint advertisement is normal for SSE-only
			// servers that answer JSON-RPC on the POST; don't fail in-flight RPCs.
			if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
				return
			}
			c.failPending(err)
			return
		}
		if strings.TrimSpace(ev.Data) == "" {
			continue
		}
		c.dispatchJSON([]byte(ev.Data))
	}
}

func (c *httpConn) failPending(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readErr = err
	for id, ch := range c.pending {
		ch <- rpcResult{err: err}
		delete(c.pending, id)
	}
}

func (c *httpConn) dispatchJSON(raw []byte) {
	var envelope struct {
		ID *json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.ID == nil {
		return
	}
	var idNum int64
	if err := json.Unmarshal(*envelope.ID, &idNum); err != nil {
		var idStr string
		if json.Unmarshal(*envelope.ID, &idStr) == nil {
			idNum, _ = strconv.ParseInt(idStr, 10, 64)
		}
	}
	c.mu.Lock()
	ch := c.pending[idNum]
	delete(c.pending, idNum)
	c.mu.Unlock()
	if ch != nil {
		ch <- rpcResult{raw: append(json.RawMessage(nil), raw...)}
	}
}

func (c *httpConn) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.postMu.Lock()
	defer c.postMu.Unlock()
	id := c.id.Add(1)
	reqBody := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		reqBody["params"] = params
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	if c.mode == "sse" {
		return c.rpcViaSSE(ctx, id, payload)
	}
	return c.rpcStreamable(ctx, id, payload)
}

func (c *httpConn) rpcStreamable(ctx context.Context, id int64, payload []byte) (json.RawMessage, error) {
	req, err := c.client.NewRequest(ctx, http.MethodPost, c.postURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, &httpStatusError{code: resp.StatusCode, body: string(body), url: c.postURL}
	}
	ct := resp.Header.Get("Content-Type")
	if strings.Contains(ct, "text/event-stream") {
		r := httpx.NewSSEReader(resp.Body)
		for {
			ev, err := r.Next()
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(ev.Data) == "" {
				continue
			}
			return parseRPCResult([]byte(ev.Data), id)
		}
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseRPCResult(body, id)
}

func (c *httpConn) rpcViaSSE(ctx context.Context, id int64, payload []byte) (json.RawMessage, error) {
	ch := make(chan rpcResult, 1)
	c.mu.Lock()
	if c.readErr != nil {
		err := c.readErr
		c.mu.Unlock()
		return nil, err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	req, err := c.client.NewRequest(ctx, http.MethodPost, c.postURL, bytes.NewReader(payload))
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, httpx.DefaultMaxBodyBytes))
	resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}
	// Some SSE servers answer the POST with the JSON-RPC result directly.
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && len(bytes.TrimSpace(body)) > 0 && bytes.Contains(body, []byte("\"jsonrpc\"")) {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return parseRPCResult(body, id)
	}
	if resp.StatusCode == 202 || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		select {
		case <-ctx.Done():
			c.mu.Lock()
			delete(c.pending, id)
			c.mu.Unlock()
			return nil, ctx.Err()
		case r := <-ch:
			if r.err != nil {
				return nil, r.err
			}
			return parseRPCResult(r.raw, id)
		}
	}
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
	return nil, &httpStatusError{code: resp.StatusCode, body: string(body), url: c.postURL}
}

func (c *httpConn) notify(ctx context.Context, method string, params any) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	req, err := c.client.NewRequest(ctx, http.MethodPost, c.postURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return &httpStatusError{code: resp.StatusCode, url: c.postURL}
	}
	return nil
}

func (c *httpConn) listTools(ctx context.Context) ([]Tool, error) {
	return toolsFromRPC(ctx, c.rpc)
}

func (c *httpConn) callTool(ctx context.Context, name string, args map[string]any) (string, error) {
	result, err := c.callToolRaw(ctx, name, args)
	if err != nil {
		return "", err
	}
	return renderRawCallResult(result)
}

func (c *httpConn) callToolRaw(ctx context.Context, name string, args map[string]any) (CallToolRawResult, error) {
	var zero CallToolRawResult
	if args == nil {
		args = map[string]any{}
	}
	raw, err := c.rpc(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return zero, err
	}
	var result CallToolRawResult
	if err := json.Unmarshal(raw, &result); err != nil {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			result.Content = []ContentPart{{Type: "text", Text: text}}
			return result, nil
		}
		return zero, err
	}
	return result, nil
}

func (c *httpConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	defer c.client.HTTP.CloseIdleConnections()
	if c.sseBody != nil {
		_ = c.sseBody.Close()
		c.sseBody = nil
	}
	for id, ch := range c.pending {
		ch <- rpcResult{err: fmt.Errorf("MCP session closed")}
		delete(c.pending, id)
	}
	return nil
}

func parseRPCResult(raw []byte, wantID int64) (json.RawMessage, error) {
	var resp struct {
		ID    json.RawMessage `json:"id"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("%s", resp.Error.Message)
	}
	return resp.Result, nil
}

type httpStatusError struct {
	code int
	body string
	url  string
}

func (e *httpStatusError) Error() string {
	msg := fmt.Sprintf("HTTP %d", e.code)
	if e.body != "" {
		msg += ": " + strings.TrimSpace(e.body)
	}
	if e.url != "" {
		msg += " (from " + httpx.MaskURLPassword(e.url) + ")"
	}
	return msg
}

// isStreamableHTTPRejection mirrors official _is_streamable_http_rejection: a 4xx
// (except auth-shaped 401/403 we still surface) or an opaque protocol error that
// means "this endpoint is not Streamable HTTP".
func isStreamableHTTPRejection(err error) bool {
	if err == nil {
		return false
	}
	var he *httpStatusError
	if asHTTPStatus(err, &he) {
		if he.code == 401 || he.code == 403 {
			return false
		}
		return he.code >= 400 && he.code < 500
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"not accept", "text/event-stream", "unsupported", "method not allowed",
		"bad request", "invalid request", "sse",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func asHTTPStatus(err error, out **httpStatusError) bool {
	if he, ok := err.(*httpStatusError); ok {
		*out = he
		return true
	}
	return false
}

func hasHeaderFold(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}
