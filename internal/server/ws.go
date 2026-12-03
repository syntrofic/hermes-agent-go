package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"

	"github.com/syntrofic/hermes-agent-go/internal/tuigateway"
)

// Official close codes from hermes_cli.web_server_chat._close_unless_sidecar_allowed.
const (
	WSCloseUnauthorized = 4401 // bad or missing /api/ws credential
	WSCloseForbidden    = 4403 // host/origin/peer not allowed
)

// Loopback query credential for official /api/ws (not a public path).
const wsTokenQuery = "token"

func (s *Server) handleAPIWS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if code := s.wsUpgradeReject(r); code != 0 {
		s.wsReject(w, r, code)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Official origin checks run in wsUpgradeReject; do not invent a second policy.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := r.Context()
	if s != nil && s.serveCtx != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(s.serveCtx)
		defer cancel()
		stop := context.AfterFunc(r.Context(), cancel)
		defer stop()
	}
	s.serveGatewayWS(ctx, conn)
}

func (s *Server) serveGatewayWS(ctx context.Context, conn *websocket.Conn) {
	session := tuigateway.Conn{
		Epoch:          tuigateway.NewReplayEpoch(),
		Heartbeat:      true,
		ClientActivity: true,
		GatewayPing:    true,
	}
	if err := writeWSJSON(ctx, conn, session.ReadyNotification()); err != nil {
		return
	}
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		line := strings.TrimSpace(string(data))
		if line == "" {
			continue
		}
		if resp := session.HandleLine(line); resp != nil {
			if err := writeWSJSON(ctx, conn, resp); err != nil {
				return
			}
		}
	}
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, obj any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, b)
}

func (s *Server) wsUpgradeReject(r *http.Request) int {
	if reason := s.wsClientReason(r); reason != "" {
		return WSCloseForbidden
	}
	if reason := s.wsHostOriginReason(r); reason != "" {
		return WSCloseForbidden
	}
	if !s.wsQueryTokenOK(r) {
		return WSCloseUnauthorized
	}
	return 0
}

func (s *Server) wsQueryTokenOK(r *http.Request) bool {
	// Official loopback /api/ws accepts only ?token= compared to _SESSION_TOKEN.
	// Tickets, subprotocols, OAuth, and header tokens stay unimplemented here.
	token := r.URL.Query().Get(wsTokenQuery)
	return tokenEqual(token, s.token)
}

func (s *Server) wsClientReason(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "missing_or_empty_peer"
	}
	if isLoopbackPeer(host) {
		return ""
	}
	return "peer_not_loopback"
}

func isLoopbackPeer(host string) bool {
	h := strings.TrimPrefix(host, "[")
	h = strings.TrimSuffix(h, "]")
	if _, ok := LoopbackHosts[h]; ok {
		return true
	}
	// Official also admits "testclient"; a real TCP peer is an IP.
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) wsHostOriginReason(r *http.Request) string {
	bound := s.host
	if bound == "" {
		return ""
	}
	hostHeader := r.Host
	if !acceptedHost(hostHeader, bound) {
		return "host_mismatch"
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return ""
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return "origin_mismatch"
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		// Official: non-web origins (file://, null, app://) are trusted.
		return ""
	}
	if parsed.Host == "" || !acceptedHost(parsed.Host, bound) {
		return "origin_mismatch"
	}
	if isLoopbackHostName(hostHeaderHostname(parsed.Host)) &&
		!strings.EqualFold(parsed.Host, strings.TrimSpace(hostHeader)) {
		return "origin_mismatch"
	}
	return ""
}

func acceptedHost(hostHeader, boundHost string) bool {
	hostOnly := hostHeaderHostname(hostHeader)
	if hostOnly == "" {
		return false
	}
	bound := strings.ToLower(strings.TrimSpace(boundHost))
	if isLoopbackHostName(bound) {
		return isLoopbackHostName(hostOnly)
	}
	return hostOnly == bound
}

func hostHeaderHostname(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "[") {
		end := strings.Index(value, "]")
		if end <= 1 {
			return ""
		}
		return strings.ToLower(value[1:end])
	}
	if h, _, err := net.SplitHostPort(value); err == nil {
		return strings.ToLower(h)
	}
	// Official: if ":" in value, rsplit once and require a numeric port.
	if i := strings.LastIndex(value, ":"); i >= 0 {
		host, port := value[:i], value[i+1:]
		if host == "" || !isAllDigits(port) {
			return ""
		}
		return strings.ToLower(host)
	}
	return strings.ToLower(value)
}

func isLoopbackHostName(host string) bool {
	_, ok := LoopbackHosts[host]
	return ok
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (s *Server) wsReject(w http.ResponseWriter, r *http.Request, code int) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	_ = conn.Close(websocket.StatusCode(code), "")
}
