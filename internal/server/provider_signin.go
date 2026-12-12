package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Sign-ins belong to one listener and one profile. The public session ID
// grants no access to the provider's private polling or exchange material.
type dashboardSignIns struct {
	mu       sync.Mutex
	sessions map[string]*dashboardSignIn
	client   *http.Client
}

type dashboardSignIn struct {
	root, provider, status string
	expires, retire        time.Time
	message                any
	handoff                map[string]any
	email                  any
	cancel                 context.CancelFunc
	done                   chan struct{}
}

func (d *dashboardSignIns) cancelOwner(root, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for sid, item := range d.sessions {
		if item.root == root && item.provider == id {
			item.cancel()
			delete(d.sessions, sid)
		}
	}
}

func (d *dashboardSignIns) begin(parent context.Context, root, id string) (context.Context, string, *dashboardSignIn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sessions == nil {
		d.sessions = make(map[string]*dashboardSignIn)
	}
	now := time.Now()
	for sid, item := range d.sessions {
		if !item.retire.After(now) {
			item.cancel()
			delete(d.sessions, sid)
		}
	}
	if len(d.sessions) >= 128 {
		return nil, "", nil
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	sid := mintSessionToken()
	if sid == "" {
		cancel()
		return nil, "", nil
	}
	item := &dashboardSignIn{root: root, provider: id, status: "pending", cancel: cancel, done: make(chan struct{}), retire: now.Add(15 * time.Minute)}
	d.sessions[sid] = item
	return ctx, sid, item
}

func (s *Server) startDashboardSignIn(w http.ResponseWriter, r *http.Request, scope dashboardScope, id string) {
	if err := os.MkdirAll(scope.Home, 0700); err != nil {
		configWriteFailure(w)
		return
	}
	owner, err := os.Stat(scope.Home)
	if err != nil || !owner.IsDir() {
		configWriteFailure(w)
		return
	}
	parent := s.serveCtx
	if parent == nil {
		parent = context.Background()
	}
	d := &s.signins
	ctx, sid, item := d.begin(parent, scope.Home, id)
	if item == nil {
		writeJSON(w, 429, map[string]string{"detail": "Too many OAuth sessions"})
		return
	}
	store := oauth.StoreAt(scope.Home, "")
	prompt := make(chan map[string]any, 1)
	var replacement *pyval.Map
	observer := oauth.DeviceObserver{
		Prompt: func(link, code string, ttl, interval int) {
			u, err := url.Parse(link)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || code == "" || ttl <= 0 {
				item.cancel()
				return
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			if ctx.Err() != nil || d.sessions[sid] != item {
				return
			}
			ttl = min(ttl, 900)
			item.expires = time.Now().Add(time.Duration(ttl) * time.Second)
			prompt <- map[string]any{"session_id": sid, "flow": "device_code", "user_code": code, "verification_url": link, "expires_in": ttl, "poll_interval": max(1, interval)}
		},
		Save: func(provider string, state *pyval.Map) error {
			// Serialize cancellation with persistence. A late grant must
			// never follow a successful cancel or profile replacement.
			d.mu.Lock()
			defer d.mu.Unlock()
			if provider != id || ctx.Err() != nil || d.sessions[sid] != item || !time.Now().Before(item.expires) {
				return oauth.ErrDeviceFlowCancelled
			}
			current, err := os.Stat(scope.Home)
			if err != nil || !os.SameFile(owner, current) || !providerAuthFilesSafe(scope.Home) {
				return errors.New("OAuth profile changed during login")
			}
			err = store.Update(func(doc *pyval.Map) (bool, error) {
				if ctx.Err() != nil {
					return false, ctx.Err()
				}
				if id == "nous" {
					previous, _ := store.ProviderStateWithSource(doc, id)
					if endpointString(previous, "auth_method") == "anonymous" {
						if err := oauth.NoteGuestReplacement(scope.Home, previous); err != nil {
							return false, err
						}
						replacement = state
					}
					if err := stageDashboardNous(doc, state); err != nil {
						return false, err
					}
				}
				oauth.StoreProviderState(doc, id, state, false)
				return true, nil
			})
			if err == nil && replacement == nil {
				item.status = "approved"
			}
			if err == nil && id == "nous" {
				if email, ok := oauth.DecodeJWTClaims(endpointString(state, "access_token"))["email"].(string); ok {
					item.email = email
				}
			}
			return err
		},
	}
	go func() {
		defer close(item.done)
		defer item.cancel()
		err := d.login(ctx, id, store, observer)
		if err == nil && replacement != nil {
			var transport http.RoundTripper
			if d.client != nil {
				transport = d.client.Transport
			}
			_, _ = oauth.DrainGuestHandoffs(ctx, scope.Home, oauth.DefaultNousPortalURL, transport, replacement)
			view := dashboardHandoff(scope.Home)
			d.mu.Lock()
			item.handoff = view
			item.status = "approved"
			d.mu.Unlock()
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if item.status == "pending" {
			var authErr *oauth.AuthError
			item.status = "error"
			item.message = "Device authorization failed"
			if errors.As(err, &authErr) && authErr.Code == "device_code_timeout" || !item.expires.IsZero() && !time.Now().Before(item.expires) {
				item.status = "expired"
				item.message = "Device code expired before approval"
			}
		}
		close(prompt)
	}()
	select {
	case payload, ok := <-prompt:
		if ok {
			writeJSON(w, 200, payload)
			return
		}
		writeJSON(w, 500, map[string]string{"detail": "device-auth failed"})
	case <-r.Context().Done():
	case <-parent.Done():
	}
	d.mu.Lock()
	item.cancel()
	delete(d.sessions, sid)
	d.mu.Unlock()
}

func (d *dashboardSignIns) login(ctx context.Context, id string, store *oauth.Store, observer oauth.DeviceObserver) error {
	client := d.client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	cancelled := func() bool { return ctx.Err() != nil }
	var err error
	switch id {
	case "nous":
		_, err = oauth.LoginNous(ctx, oauth.LoginNousOpts{Store: store, HTTP: client, Observer: observer, Cancelled: cancelled, Scope: "inference:invoke"})
	case "openai-codex":
		_, err = oauth.LoginCodex(ctx, oauth.LoginCodexOpts{Store: store, HTTP: client, Observer: observer, Cancelled: cancelled})
	case "minimax-oauth":
		_, err = oauth.LoginMinimax(ctx, oauth.LoginMinimaxOpts{Store: store, HTTP: client, Observer: observer, Cancelled: cancelled})
	case "xai-oauth":
		_, err = oauth.LoginXAI(ctx, oauth.LoginXAIOpts{Store: store, HTTP: client, Observer: observer, Cancelled: cancelled})
	default:
		return errors.New("unsupported provider")
	}
	return err
}

func dashboardOAuthWait(r *http.Request) time.Duration {
	v, err := strconv.ParseFloat(r.URL.Query().Get("wait"), 64)
	if err != nil || math.IsNaN(v) || v <= 0 {
		return 0
	}
	return time.Duration(min(v, 25) * float64(time.Second))
}

func (s *Server) dashboardSignInStatus(w http.ResponseWriter, r *http.Request, scope dashboardScope, id, sid string) {
	d := &s.signins
	cancel := r.Method == http.MethodDelete
	d.mu.Lock()
	item := d.sessions[sid]
	if item != nil && time.Now().After(item.retire) {
		item.cancel()
		delete(d.sessions, sid)
		item = nil
	}
	if item == nil {
		d.mu.Unlock()
		if cancel {
			writeJSON(w, 200, map[string]any{"ok": false, "message": "session not found"})
		} else {
			writeJSON(w, 404, map[string]string{"detail": "Session not found or expired"})
		}
		return
	}
	if !cancel && id != item.provider {
		d.mu.Unlock()
		writeJSON(w, 400, map[string]string{"detail": "Provider mismatch for session"})
		return
	}
	if scope.Home != item.root {
		d.mu.Unlock()
		writeJSON(w, 400, map[string]string{"detail": "OAuth session profile mismatch"})
		return
	}
	if cancel {
		item.cancel()
		delete(d.sessions, sid)
		d.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "session_id": sid})
		return
	}
	if wait := dashboardOAuthWait(r); wait > 0 && item.status == "pending" {
		d.mu.Unlock()
		select {
		case <-r.Context().Done():
			return
		case <-item.done:
		case <-time.After(wait):
		}
		d.mu.Lock()
		if d.sessions[sid] != item {
			d.mu.Unlock()
			writeJSON(w, 404, map[string]string{"detail": "Session not found or expired"})
			return
		}
	}
	result := map[string]any{
		"session_id": sid, "status": item.status, "error_message": item.message, "expires_at": item.expires.Unix(),
		"reason": nil, "account_email": nil, "model": nil, "handoff": nil, "handoff_status": nil, "retryable": nil, "retry_after": nil,
	}
	result["account_email"] = item.email
	if item.handoff != nil {
		result["handoff_status"] = item.handoff
		result["handoff"] = item.handoff["lines"]
	}
	d.mu.Unlock()
	writeJSON(w, 200, result)
}

// Replace the single Nous device grant. Manual siblings keep their order,
// and linking an account does not change the selected inference provider.
func stageDashboardNous(doc, state *pyval.Map) error {
	pool := oauth.Section(doc, "credential_pool")
	rows, err := dashboardPoolRows(pool, "nous")
	if err != nil {
		return err
	}
	kept := make([]any, 0, len(rows)+1)
	for _, row := range rows {
		if row.M["auth_method"] == "anonymous" || row.M["source"] == "device_code" {
			continue
		}
		row.Set("priority", int64(len(kept)))
		kept = append(kept, row)
	}
	row := pyval.NewMap()
	row.Set("auth_type", "oauth")
	row.Set("id", mintSessionToken())
	row.Set("label", "nous-oauth-1")
	row.Set("base_url", state.M["inference_base_url"])
	row.Set("priority", int64(len(kept)))
	row.Set("source", "device_code")
	for _, key := range []string{"access_token", "refresh_token", "expires_at"} {
		if state.M[key] != nil {
			row.Set(key, state.M[key])
		}
	}
	pool.Set("nous", append(kept, row))
	if sup, ok := doc.M["suppressed_sources"].(*pyval.Map); ok {
		sup.Delete("nous")
	}
	return nil
}
