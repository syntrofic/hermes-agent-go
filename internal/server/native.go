package server

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// NativeReadAPI reuses the existing HTTP routes for the authenticated
// loopback gateway. Each request redeems a separate purpose-bound grant.
// Only supported read requests enter the dashboard mux, never its WS route.
func NativeReadAPI(addr, profile string, redeem func(ticket string) bool) http.Handler {
	s := &Server{host: "127.0.0.1", role: "gateway", token: mintSessionToken()}
	routes := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr || s.wsClientReason(r) != "" || len(r.Header.Values("Origin")) != 0 || r.Header.Get("Upgrade") != "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch p := r.URL.Path; p {
		case "/api/health", "/api/status", "/api/host/identity", "/api/health/idle", "/api/config",
			"/api/config/defaults", "/api/config/schema", "/api/sessions":
		default:
			if !strings.HasPrefix(p, "/api/sessions/") {
				http.NotFound(w, r)
				return
			}
		}
		values := r.Header.Values("X-Hermes-Gateway-Ticket")
		if len(values) != 1 || values[0] == "" || !redeem(values[0]) {
			writeJSON(w, 401, map[string]string{"detail": "Unauthorized"})
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			http.Error(w, "invalid query", 400)
			return
		}
		for _, name := range q["profile"] {
			scope, code, _ := resolveDashboardProfile(name, false)
			if code != 0 {
				http.Error(w, "profile_scope_mismatch", 403)
				return
			}
			actual, err := filepath.EvalSymlinks(scope.Home)
			if err != nil || actual != profile {
				http.Error(w, "profile_scope_mismatch", 403)
				return
			}
		}
		// Pin the request to the credential's own profile after validating
		// all duplicate selectors. Do not forward a caller-supplied header.
		req := r.Clone(r.Context())
		q.Del("profile")
		req.URL.RawQuery = q.Encode()
		req.Header.Del("X-Hermes-Gateway-Ticket")
		req.Header.Del("Authorization")
		req.Header.Set(SessionHeaderName, s.token)
		w.Header().Set("Cache-Control", "no-store")
		routes.ServeHTTP(w, req)
	})
}
