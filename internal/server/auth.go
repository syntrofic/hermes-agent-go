package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// SessionHeaderName is official X-Hermes-Session-Token.
const SessionHeaderName = "X-Hermes-Session-Token"

// EnvSessionToken is official HERMES_DASHBOARD_SESSION_TOKEN.
const EnvSessionToken = "HERMES_DASHBOARD_SESSION_TOKEN"

// ResolveSessionToken is official resolve_session_token: the env value, a
// file: path, or a freshly minted per-process token. The token is never
// logged.
func ResolveSessionToken() (string, error) {
	env := os.Getenv(EnvSessionToken)
	if env == "" {
		return mintSessionToken(), nil
	}
	if strings.HasPrefix(env, "file:") {
		path := env[len("file:"):]
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("HERMES_DASHBOARD_SESSION_TOKEN names an unreadable token file (%s): %w", path, err)
		}
		token := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
		if token == "" {
			return "", fmt.Errorf("HERMES_DASHBOARD_SESSION_TOKEN names an empty token file (%s)", path)
		}
		return token, nil
	}
	return env, nil
}

func mintSessionToken() string {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// Extremely unlikely; fall back to a non-secret refusal rather than
		// a predictable token.
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(buf[:])
}

func tokenEqual(got, want string) bool {
	if want == "" || len(got) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (s *Server) hasValidSessionToken(r *http.Request) bool {
	if s == nil {
		return false
	}
	if s.authRequired {
		_, ok := s.verifiedSession(r)
		return ok
	}
	if s.token == "" {
		return false
	}
	if tokenEqual(r.Header.Get(SessionHeaderName), s.token) {
		return true
	}
	auth := r.Header.Get("Authorization")
	return tokenEqual(auth, "Bearer "+s.token)
}

func (s *Server) requireToken(w http.ResponseWriter, r *http.Request) bool {
	if s.hasValidSessionToken(r) {
		return true
	}
	writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "Unauthorized"})
	return false
}
