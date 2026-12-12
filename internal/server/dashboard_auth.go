package server

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DashboardSession contains verified claims supplied by the login middleware.
// It has no bearer token, refresh token or other credential fields.
type DashboardSession struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	OrgID       string `json:"org_id"`
	Provider    string `json:"provider"`
	ExpiresAt   int64  `json:"expires_at"`
}

type dashboardSessionKey struct{}

// WithDashboardSession is for trusted middleware after session verification.
// No query parameter, cookie or request header populates the claims directly.
func WithDashboardSession(r *http.Request, claims DashboardSession) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), dashboardSessionKey{}, claims))
}

func (s *Server) verifiedSession(r *http.Request) (DashboardSession, bool) {
	claims, ok := r.Context().Value(dashboardSessionKey{}).(DashboardSession)
	return claims, s.authRequired && ok && claims.UserID != "" && claims.Provider != "" && (claims.ExpiresAt == 0 || claims.ExpiresAt > time.Now().Unix())
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if session, ok := s.verifiedSession(r); ok {
		writeJSON(w, 200, session)
		return
	}
	if s.authRequired || !s.hasValidSessionToken(r) {
		writeJSON(w, 401, map[string]string{"detail": "Unauthorized"})
		return
	}
	writeJSON(w, 200, DashboardSession{UserID: "local", DisplayName: "Local", Provider: "loopback"})
}

func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	providers := authProviders()
	if len(providers) == 0 {
		writeJSON(w, 503, map[string]string{"detail": "no auth providers registered"})
		return
	}
	rows := []map[string]any{}
	for _, name := range providers {
		if name == "session-token" || name == "session_token" {
			continue
		}
		display := name
		switch name {
		case "password":
			display = "Password"
		case "nous":
			display = "Nous"
		}
		rows = append(rows, map[string]any{"name": name, "display_name": display, "supports_password": strings.EqualFold(name, "password")})
	}
	writeJSON(w, 200, map[string]any{"providers": rows})
}

const dashboardTicketLifetime = 30 * time.Second

type dashboardTickets struct {
	mu     sync.Mutex
	expiry map[[32]byte]time.Time
}

func (t *dashboardTickets) mint(now time.Time, session DashboardSession) string {
	value := mintSessionToken()
	if value == "" {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.expiry == nil {
		t.expiry = make(map[[32]byte]time.Time)
	}
	for key, deadline := range t.expiry {
		if !now.Before(deadline) {
			delete(t.expiry, key)
		}
	}
	deadline := now.Add(dashboardTicketLifetime)
	if session.ExpiresAt > 0 && session.ExpiresAt < deadline.Unix() {
		deadline = time.Unix(session.ExpiresAt, 0)
	}
	t.expiry[sha256.Sum256([]byte(value))] = deadline
	return value
}

func (t *dashboardTickets) consume(value string, now time.Time) bool {
	if value == "" {
		return false
	}
	key := sha256.Sum256([]byte(value))
	t.mu.Lock()
	defer t.mu.Unlock()
	deadline, ok := t.expiry[key]
	delete(t.expiry, key)
	return ok && now.Before(deadline)
}

func (s *Server) handleAuthTicket(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	session, ok := s.verifiedSession(r)
	if !ok {
		writeJSON(w, 401, map[string]string{"detail": "Unauthorized"})
		return
	}
	ticket := s.wsTickets.mint(time.Now(), session)
	if ticket == "" {
		configWriteFailure(w)
		return
	}
	writeJSON(w, 200, map[string]any{"ticket": ticket, "ttl_seconds": int(dashboardTicketLifetime / time.Second)})
}
