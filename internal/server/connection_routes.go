package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

const (
	WebappConnectionsPath    = "/api/gateway-connections"
	WebappConnectionCallback = "/webapp/gateway-connections/oauth/callback"
)

// WebappConnections is mounted exclusively by the authenticated Webapp
// listener. The dashboard and gateway's native read API do not expose it.
type WebappConnections struct {
	store      gatewayStore
	addr       string
	authorized func(string) bool
	mux        *http.ServeMux
	client     *http.Client
	mu         sync.Mutex
	epoch      uint64
	flights    map[string]*gatewayLogin
}

func NewWebappConnections(home, addr string, authorized func(string) bool) *WebappConnections {
	root := filepath.Clean(home)
	if strings.EqualFold(filepath.Base(filepath.Dir(root)), "profiles") {
		root = filepath.Dir(filepath.Dir(root))
	}
	if full, err := filepath.EvalSymlinks(root); err == nil {
		root = full
	}
	c := &WebappConnections{store: gatewayStore{root}, addr: addr, authorized: authorized, client: endpointProbeClient(), mux: http.NewServeMux(), flights: map[string]*gatewayLogin{}}
	for action, pattern := range map[string]string{
		"list": "GET /", "save": "POST /", "remove": "DELETE /{connection_id}",
		"launch-mode": "POST /launch-mode", "last-used": "POST /last-used", "primary": "POST /{connection_id}/primary",
		"test": "POST /{connection_id}/test", "oauth": "GET /{connection_id}/oauth",
		"start": "POST /{connection_id}/oauth/start", "complete": "POST /{connection_id}/oauth/complete",
		"sign-out": "DELETE /{connection_id}/oauth",
		"ssh":      "GET /{connection_id}/ssh", "ssh-drop": "DELETE /{connection_id}/ssh",
	} {
		method, suffix, _ := strings.Cut(pattern, " ")
		if suffix == "/" {
			suffix = ""
		}
		c.mux.HandleFunc(method+" "+WebappConnectionsPath+suffix, func(w http.ResponseWriter, r *http.Request) { c.handle(w, r, action) })
	}
	return c
}

func (c *WebappConnections) Revoke() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	clear(c.flights)
}

func (c *WebappConnections) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Host != c.addr || r.URL.Host != "" || r.Header.Get("Upgrade") != "" {
		writeJSON(w, 403, gatewayRecord{"detail": "forbidden"})
		return
	}
	if r.URL.Path == WebappConnectionCallback && r.Method == "GET" {
		c.callback(w, r)
		return
	}
	tokens := r.Header.Values(SessionHeaderName)
	if len(tokens) != 1 || c.authorized == nil || !c.authorized(tokens[0]) {
		writeJSON(w, 401, gatewayRecord{"detail": "Unauthorized"})
		return
	}
	c.mux.ServeHTTP(w, r)
}

func (c *WebappConnections) handle(w http.ResponseWriter, r *http.Request, action string) {
	id := r.PathValue("connection_id")
	body := gatewayRecord{}
	if r.Method == "POST" {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			writeJSON(w, 413, gatewayRecord{"detail": "Request body too large"})
			return
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			switch action {
			case "save", "last-used", "launch-mode", "complete":
				invalidDashboardField(w, "", "missing", "Field required")
				return
			}
		} else if json.Unmarshal(raw, &body) != nil || body == nil {
			invalidDashboardField(w, "", "dict_type", "Input should be a valid dictionary")
			return
		}
	}
	result, err := c.run(r.Context(), action, id, body)
	if err != nil {
		status := 400
		var e *gatewayStoreError
		if errors.As(err, &e) {
			status = e.code
		}
		writeJSON(w, status, gatewayRecord{"detail": err.Error()})
		return
	}
	writeJSON(w, 200, result)
}

func (c *WebappConnections) run(ctx context.Context, action, id string, body gatewayRecord) (gatewayRecord, error) {
	switch action {
	case "list":
		reg, err := c.store.read()
		if err != nil {
			return nil, err
		}
		return gatewayPublicRegistry(reg), nil
	case "test":
		return c.test(ctx, id)
	case "oauth", "start", "complete", "sign-out":
		return c.oauth(ctx, id, action, body)
	case "ssh", "ssh-drop":
		// Metadata-only until the gateway has a managed SSH tunnel owner.
		if action == "ssh-drop" {
			return gatewayRecord{"ok": true, "disconnected": false}, nil
		}
		row, err := c.store.entry(id)
		if err != nil {
			return nil, err
		}
		if row["kind"] != "ssh" {
			return nil, fmt.Errorf(`"%s" is not an SSH connection.`, row["label"])
		}
		return gatewayRecord{"ok": true, "connected": false}, nil
	}
	result, gone, err := c.store.mutate(ctx, action, id, body)
	for _, key := range gone {
		c.cancel(key)
	}
	return result, err
}

func gatewayRequestHeaders(entry gatewayRecord) http.Header {
	headers := make(http.Header)
	extra, _ := entry["headers"].(gatewayRecord)
	for name, secret := range extra {
		value := gatewayHeaderValue(gatewayPlain(secret))
		if value != "" && gatewayHeaderAllowed(name) {
			headers.Set(name, value)
		}
	}
	return headers
}

func (c *WebappConnections) request(ctx context.Context, target string, headers http.Header, payload gatewayRecord) (int, gatewayRecord) {
	var reader io.Reader
	method := "GET"
	if payload != nil {
		method = "POST"
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil
		}
		reader = bytes.NewReader(raw)
		headers.Set("Content-Type", "application/json")
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, nil
	}
	req.Header = headers
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	var result gatewayRecord
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, result
}

func (c *WebappConnections) test(ctx context.Context, id string) (gatewayRecord, error) {
	row, err := c.store.entry(id)
	if err != nil {
		return nil, err
	}
	if row["kind"] == "local" {
		return gatewayRecord{"ok": true, "baseUrl": nil, "version": version.Version}, nil
	}
	if row["kind"] == "ssh" {
		return nil, &gatewayStoreError{502, "This Webapp has no managed SSH tunnel."}
	}
	base, err := gatewayBase(row["url"])
	if err != nil {
		return nil, err
	}
	headers := gatewayRequestHeaders(row)
	if row["authMode"] == "oauth" {
		pair, err := c.store.tokens(row)
		if err != nil {
			return nil, err
		}
		if pair == nil {
			return nil, errors.New("This connection is not signed in. Sign in to it first.")
		}
		headers.Set("Authorization", "Bearer "+gatewayText(pair["accessToken"]))
	} else if token := gatewayPlain(row["token"]); token != "" {
		headers.Set(SessionHeaderName, token)
	} else {
		return nil, errors.New("This connection has no saved session token. Edit the connection and paste one.")
	}
	status, body := c.request(ctx, base+"/api/status", headers, nil)
	switch {
	case status == 0:
		return nil, errors.New("Could not reach the gateway.")
	case status == 401 || status == 403:
		return nil, fmt.Errorf("The gateway refused the saved credential (HTTP %d).", status)
	case status >= 300:
		return nil, fmt.Errorf("The gateway answered HTTP %d.", status)
	}
	var public any
	if value, ok := body["version"].(string); ok && value != "" && len(value) <= 128 {
		public = value
		for _, values := range headers {
			for _, v := range values {
				if strings.Contains(value, strings.TrimPrefix(v, "Bearer ")) {
					public = nil
				}
			}
		}
	}
	return gatewayRecord{"ok": true, "version": public, "baseUrl": base}, nil
}
