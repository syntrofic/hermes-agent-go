package webapp

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/server"
)

const (
	gatewayProtocol     = "hermes-gateway-v1"
	gatewayTicketPrefix = "hermes-gateway-ticket."
)

func sendJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func refuse(w http.ResponseWriter, code int, reason string) {
	sendJSON(w, code, map[string]string{"detail": reason})
}

func single(h http.Header, k string) string {
	if v := h.Values(k); len(v) == 1 {
		return v[0]
	}
	return ""
}

func (l *Listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || r.Host != l.addr || r.URL.IsAbs() || r.URL.Host != "" {
		refuse(w, 403, "forbidden")
		return
	}
	path := r.URL.Path
	if len(r.Header.Values("Origin")) > 0 || r.Method != http.MethodGet && r.Method != http.MethodHead || path == "/api/ws" {
		if single(r.Header, "Origin") != l.origin {
			reason := "forbidden"
			if path == "/webapp/window-session" {
				reason = "Webapp window handoff requires a same-origin request"
			}
			refuse(w, 403, reason)
			return
		}
	}
	isConnection := path == server.WebappConnectionsPath || strings.HasPrefix(path, server.WebappConnectionsPath+"/")
	isCallback := path == server.WebappConnectionCallback && r.Method == http.MethodGet
	if !(isConnection && r.Method == http.MethodPost) && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) {
		refuse(w, 400, "Request bodies are not accepted here")
		return
	}
	if !strings.HasPrefix(path, "/api/") && path != "/webapp/window-session" && !isCallback {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			refuse(w, 405, "Method Not Allowed")
			return
		}
		l.static(w, r)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["profile"]) > 1 || len(q["socket"]) > 1 {
		refuse(w, 400, "Invalid query")
		return
	}
	if profile := q.Get("profile"); profile != "" && profile != l.profile {
		refuse(w, 403, "profile_scope_mismatch")
		return
	}
	if l.connections != nil && (isConnection || isCallback) {
		l.connections.ServeHTTP(w, r)
		return
	}
	switch path {
	case "/api/display/ws":
		l.display.ServeHTTP(w, r)
	case "/webapp/window-session":
		if r.Method != "POST" {
			refuse(w, 405, "Method Not Allowed")
			return
		}
		l.mu.Lock()
		valid := l.redeem(single(r.Header, "X-Hermes-Window-Ticket"), "window")
		token := l.token
		l.mu.Unlock()
		if !valid {
			refuse(w, 403, "Webapp window link expired or was already used; open a new window")
			return
		}
		sendJSON(w, 200, map[string]string{"token": token})
	case "/api/webapp/window-ticket", "/api/webapp/socket-ticket":
		if r.Method != "POST" {
			refuse(w, 405, "Method Not Allowed")
			return
		}
		kind := "window"
		if path == "/api/webapp/socket-ticket" {
			kind = q.Get("socket")
			switch kind {
			case "gateway":
			case "speak-stream", "transcribe-stream", "relay", "host-terminal":
				refuse(w, 404, "Webapp "+kind+" tickets are unavailable on this surface")
				return
			default:
				refuse(w, 400, "Unknown socket")
				return
			}
		}
		l.mu.Lock()
		if !l.authorized(single(r.Header, server.SessionHeaderName)) {
			l.mu.Unlock()
			refuse(w, 401, "Unauthorized")
			return
		}
		ticket, err := l.mint(kind, socketTTL)
		l.mu.Unlock()
		if err != nil {
			refuse(w, 429, err.Error())
			return
		}
		result := map[string]any{"ticket": ticket}
		if kind != "window" {
			result["ttl_seconds"] = socketTTL
		}
		sendJSON(w, 200, result)
	case "/api/ws":
		l.upgrade(w, r, q)
	default:
		// Forward only to the read-only, profile-pinned browser surface. It checks
		// the current browser credential again after cloning. Discard caller
		// supplied native tickets, cookies, proxy and identity headers.
		if r.Method != http.MethodGet || r.Header.Get("Upgrade") != "" {
			refuse(w, 405, "Method Not Allowed")
			return
		}
		req := r.Clone(r.Context())
		req.Header = make(http.Header)
		req.Header.Set(server.SessionHeaderName, single(r.Header, server.SessionHeaderName))
		l.api.ServeHTTP(w, req)
	}
}

func gatewayTicket(h http.Header) string {
	var ticket string
	var protocols, tickets int
	for _, header := range h.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(header, ",") {
			p = strings.TrimSpace(p)
			if p == gatewayProtocol {
				protocols++
			}
			if raw, ok := strings.CutPrefix(p, gatewayTicketPrefix); ok {
				tickets++
				ticket = raw
			}
		}
	}
	if protocols != 1 || tickets != 1 {
		return ""
	}
	return ticket
}

func (l *Listener) upgrade(w http.ResponseWriter, r *http.Request, q url.Values) {
	if r.Method != "GET" || q.Has("ticket") || q.Has("token") || len(q["native_dial"]) > 1 || q.Has("native_dial") && q.Get("native_dial") != "browser" {
		refuse(w, 403, "forbidden")
		return
	}
	l.mu.Lock()
	epoch := l.epoch
	valid := l.redeem(gatewayTicket(r.Header), "gateway")
	l.mu.Unlock()
	if !valid {
		refuse(w, 401, "Unauthorized")
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{gatewayProtocol}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	// A sign-out concurrent with the handshake must invalidate this grant too.
	l.mu.Lock()
	if l.closed || epoch != l.epoch {
		l.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(l.display.Admit(r.Context()))
	l.sockets[ws] = cancel
	l.mu.Unlock()
	defer func() {
		cancel()
		l.mu.Lock()
		delete(l.sockets, ws)
		l.mu.Unlock()
	}()
	l.dial(ctx, ws)
}
