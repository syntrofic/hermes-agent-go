// Package browser provides the CDP transport shared by the browser tools and
// the gateway's profile-scoped browser connection.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

const DefaultCDPURL = "http://127.0.0.1:9222"

var (
	ErrNoEndpoint = errors.New("no CDP endpoint is configured")
	ErrNoTarget   = errors.New("CDP endpoint returned no page target")
)

// CDPError is a protocol error returned by the browser. Its message is suitable
// for a tool result after URL redaction.
type CDPError struct {
	Code    int
	Message string
	Data    any
}

func (e *CDPError) Error() string {
	if e == nil {
		return "CDP error"
	}
	if e.Message == "" {
		return fmt.Sprintf("CDP error %d", e.Code)
	}
	return e.Message
}

type cdpResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
	} `json:"error"`
}

// Options controls one CDP connection.
type Options struct {
	Timeout     time.Duration
	CallTimeout time.Duration
	HTTPClient  *http.Client
	// OnEvent receives browser events in socket order on a worker loop. A
	// handler may issue another CDP command without deadlocking the reader.
	OnEvent func(method string, params map[string]any, sessionID string)
}

// Conn is a live flattened CDP session. Calls are serialized on the wire and
// responses are routed by id while events go to the configured handler.
type Conn struct {
	ws       *websocket.Conn
	opts     Options
	writeMu  sync.Mutex
	nextID   atomic.Uint64
	mu       sync.Mutex
	pending  map[string]chan cdpResponse
	closed   chan struct{}
	closeOne sync.Once
	err      error
	events   chan cdpEvent
}

type cdpEvent struct {
	method    string
	params    map[string]any
	sessionID string
}

// Dial opens a concrete browser WebSocket endpoint.
func Dial(ctx context.Context, endpoint string, opts Options) (*Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Host == "" || (u.Scheme != "ws" && u.Scheme != "wss") {
		return nil, fmt.Errorf("CDP endpoint is not a WebSocket URL: %s", RedactURL(endpoint))
	}
	client := opts.HTTPClient
	if client == nil {
		transport := http.DefaultTransport
		if base, ok := transport.(*http.Transport); ok {
			clone := base.Clone()
			clone.Proxy = nil // CDP endpoints are direct, including authenticated gateways.
			transport = clone
		}
		client = &http.Client{Transport: transport}
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ws, _, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		return nil, fmt.Errorf("WebSocket error talking to CDP at %s: %s", RedactURL(endpoint), RedactURL(err.Error()))
	}
	ws.SetReadLimit(64 << 20)
	c := &Conn{ws: ws, opts: opts, pending: map[string]chan cdpResponse{}, closed: make(chan struct{}), events: make(chan cdpEvent, 64)}
	go c.readLoop()
	go c.eventLoop()
	return c, nil
}

func (c *Conn) eventLoop() {
	for {
		select {
		case <-c.closed:
			return
		case event := <-c.events:
			c.opts.OnEvent(event.method, event.params, event.sessionID)
		}
	}
}

func (c *Conn) readLoop() {
	for {
		_, data, err := c.ws.Read(context.Background())
		if err != nil {
			c.closeWith(err)
			return
		}
		var frame struct {
			ID        json.RawMessage `json:"id"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
			SessionID string          `json:"sessionId"`
			Result    json.RawMessage `json:"result"`
			Error     *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Data    any    `json:"data"`
			} `json:"error"`
		}
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		if frame.Method != "" {
			if c.opts.OnEvent != nil {
				var params map[string]any
				_ = json.Unmarshal(frame.Params, &params)
				select {
				case c.events <- cdpEvent{method: frame.Method, params: params, sessionID: frame.SessionID}:
				case <-c.closed:
					return
				}
			}
			continue
		}
		if len(frame.ID) == 0 {
			continue
		}
		key := strings.Trim(string(frame.ID), `"`)
		c.mu.Lock()
		ch := c.pending[key]
		c.mu.Unlock()
		if ch != nil {
			ch <- cdpResponse{ID: frame.ID, Result: frame.Result, Error: frame.Error}
		}
	}
}

func (c *Conn) closeWith(err error) {
	c.closeOne.Do(func() {
		c.mu.Lock()
		if err != nil {
			c.err = err
		}
		c.mu.Unlock()
		close(c.closed)
		_ = c.ws.CloseNow()
	})
}

// Close releases the WebSocket. It is safe to call more than once.
func (c *Conn) Close() error {
	if c == nil {
		return nil
	}
	c.closeWith(nil)
	return nil
}

// Done closes when the socket reader exits or Close is called.
func (c *Conn) Done() <-chan struct{} {
	if c == nil {
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	return c.closed
}

// Call sends one browser-level command and waits for its response.
func (c *Conn) Call(ctx context.Context, method string, params any) (map[string]any, error) {
	return c.callSession(ctx, method, params, "")
}

func (c *Conn) callSession(ctx context.Context, method string, params any, sessionID string) (map[string]any, error) {
	if c == nil {
		return nil, errors.New("CDP connection is closed")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := c.opts.CallTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := c.nextID.Add(1)
	key := fmt.Sprint(id)
	payload := map[string]any{"id": id, "method": method, "params": params}
	if sessionID != "" {
		payload["sessionId"] = sessionID
	}
	reply := make(chan cdpResponse, 1)
	c.mu.Lock()
	select {
	case <-c.closed:
		c.mu.Unlock()
		return nil, c.connectionError()
	default:
	}
	c.pending[key] = reply
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}()
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("CDP %s parameters are not JSON serializable: %w", method, err)
	}
	c.writeMu.Lock()
	err = c.ws.Write(ctx, websocket.MessageText, data)
	c.writeMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("CDP %s write failed: %s", method, RedactURL(err.Error()))
	}
	select {
	case response := <-reply:
		if response.Error != nil {
			return nil, &CDPError{Code: response.Error.Code, Message: RedactURL(response.Error.Message), Data: response.Error.Data}
		}
		var result map[string]any
		if len(response.Result) != 0 && string(response.Result) != "null" {
			if err := json.Unmarshal(response.Result, &result); err != nil {
				return nil, fmt.Errorf("invalid CDP %s response: %w", method, err)
			}
		}
		if result == nil {
			result = map[string]any{}
		}
		return result, nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("CDP call timed out waiting for response to %s", method)
		}
		return nil, ctx.Err()
	case <-c.closed:
		return nil, c.connectionError()
	}
}

func (c *Conn) connectionError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return fmt.Errorf("CDP connection closed: %s", RedactURL(c.err.Error()))
	}
	return errors.New("CDP connection closed")
}

// Attach attaches to a target and returns its flattened session id.
func (c *Conn) Attach(ctx context.Context, targetID string) (string, error) {
	result, err := c.Call(ctx, "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true})
	if err != nil {
		return "", err
	}
	sid, _ := result["sessionId"].(string)
	if sid == "" {
		return "", errors.New("Target.attachToTarget did not return a sessionId")
	}
	return sid, nil
}

// Detach releases a flattened session.
func (c *Conn) Detach(ctx context.Context, sessionID string) error {
	_, err := c.Call(ctx, "Target.detachFromTarget", map[string]any{"sessionId": sessionID})
	return err
}

// CallSession sends a command on an attached target session.
func (c *Conn) CallSession(ctx context.Context, sessionID, method string, params any) (map[string]any, error) {
	return c.callSession(ctx, method, params, sessionID)
}

// CallSessionTimeout sends a target command with an explicit per-call deadline.
func (c *Conn) CallSessionTimeout(ctx context.Context, sessionID, method string, params any, timeout time.Duration) (map[string]any, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.callSession(ctx, method, params, sessionID)
}

// CallTimeout sends a browser-level command with an explicit per-call deadline.
func (c *Conn) CallTimeout(ctx context.Context, method string, params any, timeout time.Duration) (map[string]any, error) {
	return c.CallSessionTimeout(ctx, "", method, params, timeout)
}

// Targets lists the browser's targets.
func (c *Conn) Targets(ctx context.Context) ([]map[string]any, error) {
	result, err := c.Call(ctx, "Target.getTargets", map[string]any{})
	if err != nil {
		return nil, err
	}
	rows, _ := result["targetInfos"].([]any)
	out := make([]map[string]any, 0, len(rows))
	for _, raw := range rows {
		if row, ok := raw.(map[string]any); ok {
			out = append(out, row)
		}
	}
	return out, nil
}

// PageTarget returns the first page target.
func (c *Conn) PageTarget(ctx context.Context) (map[string]any, error) {
	rows, err := c.Targets(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row["type"] == "page" {
			return row, nil
		}
	}
	return nil, ErrNoTarget
}

// Resolve converts an HTTP discovery root or a bare ws root into a concrete
// browser WebSocket URL. Concrete /devtools/browser URLs pass through.
func Resolve(ctx context.Context, endpoint string) (string, error) {
	raw := strings.TrimSpace(endpoint)
	if raw == "" {
		return "", ErrNoEndpoint
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid CDP endpoint: %s", RedactURL(raw))
	}
	switch strings.ToLower(u.Scheme) {
	case "ws", "wss":
		if strings.Contains(strings.ToLower(raw), "/devtools/browser/") {
			return raw, nil
		}
		if u.Path != "" && u.Path != "/" {
			return raw, nil
		}
		u.Scheme = map[string]string{"ws": "http", "wss": "https"}[strings.ToLower(u.Scheme)]
	case "http", "https":
		if strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/json/version") {
			// Already a discovery URL.
		} else if strings.Contains(strings.ToLower(raw), "/devtools/browser/") {
			return "", fmt.Errorf("CDP endpoint is not a WebSocket URL: %s", RedactURL(raw))
		} else {
			u.Path = strings.TrimRight(u.Path, "/") + "/json/version"
			u.RawQuery, u.Fragment = "", ""
		}
	default:
		return "", fmt.Errorf("unsupported CDP scheme %q", u.Scheme)
	}
	client, err := httpx.New(httpx.Options{Timeout: 10 * time.Second, ConnectTimeout: 3 * time.Second, NoProxyEnv: true, RedactURL: RedactURL})
	if err != nil {
		return "", err
	}
	req, err := client.NewRequest(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach browser CDP at %s: %s", RedactURL(raw), RedactURL(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("could not reach browser CDP at %s: HTTP %d", RedactURL(raw), resp.StatusCode)
	}
	var version struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&version); err != nil {
		return "", fmt.Errorf("invalid CDP discovery response from %s: %s", RedactURL(raw), RedactURL(err.Error()))
	}
	if strings.TrimSpace(version.WebSocketDebuggerURL) == "" {
		return "", fmt.Errorf("CDP discovery at %s did not return webSocketDebuggerUrl", RedactURL(raw))
	}
	return version.WebSocketDebuggerURL, nil
}

var (
	cdpPathToken = regexp.MustCompile(`/[^/\s?#'"<>]{32,}`)
	cdpURLInText = regexp.MustCompile(`wss?://[^\s"'<>]+`)
)

// RedactURL masks CDP path credentials, userinfo and query values in errors.
func RedactURL(value string) string {
	// Mask path credentials before the general text pass. A long path token
	// adjacent to closing JSON punctuation must not leak its prefix into an
	// otherwise redacted endpoint.
	value = maskCDPPathTokens(value)
	value = maskCDPPasswords(value)
	value = maskCDPQueries(value)
	value = cdpURLInText.ReplaceAllStringFunc(value, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return raw
		}
		u.User = nil
		u.RawQuery = ""
		u.Fragment = ""
		return maskCDPPathTokens(u.String())
	})
	return value
}

var cdpStandardPathToken = regexp.MustCompile(`(/devtools/[a-z_]+/(?:[0-9A-Fa-f]{8}(?:-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}|[0-9A-Fa-f]{32}))([/\s?#'"<>]|$)`)

func maskCDPPathTokens(value string) string {
	keep := map[string]string{}
	value = cdpStandardPathToken.ReplaceAllStringFunc(value, func(match string) string {
		placeholder := "\x00" + fmt.Sprint(len(keep)) + "\x00"
		keep[placeholder] = match
		return placeholder
	})
	value = cdpPathToken.ReplaceAllString(value, "/***")
	for placeholder, match := range keep {
		value = strings.ReplaceAll(value, placeholder, match)
	}
	return value
}

func maskCDPPasswords(value string) string {
	authorityAt := 0
	for {
		offset := strings.Index(value[authorityAt:], "://")
		if offset < 0 {
			return value
		}
		start := authorityAt + offset + 3
		end := start
		for end < len(value) && !strings.ContainsRune("/?# \t\r\n", rune(value[end])) {
			end++
		}
		at := strings.LastIndex(value[start:end], "@")
		if at < 0 {
			authorityAt = end
			continue
		}
		colon := strings.Index(value[start:start+at], ":")
		if colon < 0 {
			colon = at
		}
		value = value[:start+colon+1] + "***" + value[start+at:]
		authorityAt = start + colon + 3 + at
	}
}

func maskCDPQueries(value string) string {
	var out strings.Builder
	for {
		start := strings.IndexAny(value, "?#")
		if start < 0 {
			out.WriteString(value)
			return out.String()
		}
		out.WriteString(value[:start])
		marker := value[start : start+1]
		end := start + 1
		for end < len(value) && !strings.ContainsRune(" \t\r\n\"'<>", rune(value[end])) {
			end++
		}
		out.WriteString(marker)
		out.WriteString("***")
		value = value[end:]
	}
}

// CallOnce is the stateless raw-CDP path.
func CallOnce(ctx context.Context, endpoint, method string, params map[string]any, targetID string, opts Options) (map[string]any, error) {
	conn, err := Dial(ctx, endpoint, opts)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	sid := ""
	if targetID != "" {
		sid, err = conn.Attach(ctx, targetID)
		if err != nil {
			return nil, err
		}
		defer conn.Detach(ctx, sid)
	}
	return conn.CallSession(ctx, sid, method, params)
}
