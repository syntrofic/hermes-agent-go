package server

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const providerOAuthPath = "/api/providers/oauth"

// Metadata captured from an empty profile by scripts/dump_dashboard_oauth.py.
//
//go:embed dashboard_oauth_catalog.json
var dashboardOAuthJSON []byte
var dashboardOAuthCards []map[string]any

func init() {
	if err := json.Unmarshal(dashboardOAuthJSON, &dashboardOAuthCards); err != nil {
		panic(err)
	}
}

func (s *Server) registerOAuthProviders(mux *http.ServeMux) {
	for _, route := range []string{
		"GET " + providerOAuthPath,
		"DELETE " + providerOAuthPath + "/{provider_id}",
		"POST " + providerOAuthPath + "/{provider_id}/start",
		"POST " + providerOAuthPath + "/{provider_id}/submit",
		"GET " + providerOAuthPath + "/{provider_id}/poll/{session_id}",
		"DELETE " + providerOAuthPath + "/sessions/{session_id}",
		"GET " + providerOAuthPath + "/nous/handoff",
	} {
		mux.HandleFunc(route, s.handleOAuthProvider)
	}
}

func providerAuthFilesSafe(root string) bool {
	path := filepath.Join(root, "auth.json")
	return dashboardFileAllowed(path) && dashboardFileAllowed(oauth.LockPath(path)) && dashboardFileAllowed(filepath.Join(root, ".anthropic_oauth.json"))
}

func (s *Server) handleOAuthProvider(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	scope, ok := dashboardRequestScope(w, r, nil)
	if !ok {
		return
	}
	if !providerAuthFilesSafe(scope.Home) {
		configWriteFailure(w)
		return
	}
	id := r.PathValue("provider_id")
	sid := r.PathValue("session_id")
	if sid != "" {
		s.dashboardSignInStatus(w, r, scope, id, sid)
		return
	}
	if r.URL.Path == providerOAuthPath+"/nous/handoff" {
		handleDashboardHandoff(w, r, scope)
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/submit") {
		// No built-in dashboard card accepts a manually pasted code.
		body, ok := dashboardRequest(w, r)
		if !ok {
			return
		}
		for _, key := range []string{"session_id", "code"} {
			if _, ok := dashboardString(w, body, key); !ok {
				return
			}
		}
		writeJSON(w, 400, map[string]string{"detail": "submit not supported for " + id})
		return
	}
	if r.Method == http.MethodPost {
		for _, p := range dashboardOAuthCards {
			if p["id"] != id {
				continue
			}
			if p["flow"] == "external" {
				writeJSON(w, 400, map[string]string{"detail": fmt.Sprintf("%s uses an external CLI; run `%s` manually", id, p["cli_command"])})
				return
			}
			s.startDashboardSignIn(w, r, scope, id)
			return
		}
		writeJSON(w, 400, map[string]string{"detail": "Unknown provider " + id})
		return
	}
	store := oauth.StoreAt(scope.Home, dashboardProfilesRoot())
	if store.GlobalPath != "" && !dashboardFileAllowed(store.GlobalPath) {
		configWriteFailure(w)
		return
	}
	doc, err := store.Load()
	if err != nil {
		configWriteFailure(w)
		return
	}
	cards := []map[string]any{}
	ids := []string{}
	for _, base := range dashboardOAuthCards {
		name, _ := base["id"].(string)
		ids = append(ids, name)
		if id != "" && id != name {
			continue
		}
		card := dashboardOAuthCard(base, scope.Home, store, doc)
		if r.Method == http.MethodDelete {
			if hint, ok := card["disconnect_hint"].(string); ok && hint != "" {
				writeJSON(w, 400, map[string]string{"detail": fmt.Sprintf("%s cannot be disconnected automatically. %s", card["name"], hint)})
				return
			}
			s.signins.cancelOwner(scope.Home, id)
			cleared, err := clearDashboardLogin(scope.Home, id)
			if err != nil {
				writeJSON(w, 500, map[string]string{"detail": fmt.Sprintf("Failed to remove stored credentials for %s.", card["name"])})
				return
			}
			if !cleared {
				writeJSON(w, 409, map[string]string{"detail": fmt.Sprintf("No stored credentials were removed for %s.", card["name"])})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "provider": id})
			return
		}
		cards = append(cards, card)
	}
	if id != "" {
		slices.Sort(ids)
		writeJSON(w, 400, map[string]string{"detail": "Unknown provider: " + id + ". Available: " + strings.Join(ids, ", ")})
		return
	}
	writeJSON(w, 200, map[string]any{"providers": cards})
}

func dashboardOAuthCard(base map[string]any, root string, store *oauth.Store, doc *pyval.Map) map[string]any {
	card := maps.Clone(base)
	id := card["id"].(string)
	status := maps.Clone(card["status"].(map[string]any))
	card["status"] = status
	if id == "qwen-oauth" {
		status["source_label"] = filepath.Join(os.Getenv("HOME"), ".qwen", "oauth_creds.json")
	}
	if id == "xai-oauth" {
		status["source_label"] = store.Path
	}
	state, origin := store.ProviderStateWithSource(doc, id)
	if id == "anthropic" && state == nil {
		if raw := dashboardReadRecord(filepath.Join(root, ".anthropic_oauth.json")); raw != nil {
			state = pyval.NewMap()
			state.Set("access_token", raw["accessToken"])
			state.Set("refresh_token", raw["refreshToken"])
			state.Set("expires_at", raw["expiresAt"])
			origin = store.Path
		}
	}
	if state == nil {
		return card
	}
	tokens, _ := state.M["tokens"].(*pyval.Map)
	if tokens == nil {
		tokens = state
	}
	token := endpointString(tokens, "access_token", "api_key")
	if token == "" {
		return card
	}
	status["logged_in"] = true
	status["has_refresh_token"] = endpointString(tokens, "refresh_token") != ""
	if v, ok := state.M["last_refresh"].(string); ok {
		status["last_refresh"] = v
	}
	if expires := state.M["expires_at"]; expires != nil {
		switch expires.(type) {
		case int64, float64, string:
			status["expires_at"] = expires
		}
	}
	if id == "anthropic" {
		status["source"] = "hermes_pkce"
	}
	if id == "nous" {
		status["free_tier"] = state.M["free_tier"] == true
		if tier, ok := state.M["account_tier"].(string); ok {
			status["account_tier"] = tier
		}
	}
	if strings.Count(token, ".") >= 2 {
		token = token[strings.LastIndexByte(token, '.')+1:]
	}
	if tail := []rune(token); len(tail) > 6 {
		status["token_preview"] = "…" + string(tail[len(tail)-6:])
	} else {
		status["token_preview"] = "***"
	}
	switch id {
	case "nous":
		if portal := endpointString(state, "portal_base_url"); portal != "" {
			status["source_label"] = portal
		}
	case "openai-codex":
		status["has_refresh_token"] = false
		if mode := endpointString(state, "auth_mode"); mode != "" {
			status["source_label"] = mode
		}
	case "minimax-oauth":
		status["token_preview"] = nil
		if region := endpointString(state, "region"); region != "" {
			status["source_label"] = "MiniMax (" + region + ")"
		}
	}
	inherited := origin != "" && origin != store.Path
	status["inherited"] = inherited
	if inherited {
		card["disconnectable"] = false
		card["disconnect_hint"] = "Signed in through the default profile; disconnect it there. `hermes -p <profile> auth add " + id + "` gives this profile a login of its own."
	}
	return card
}

func clearDashboardLogin(root, id string) (bool, error) {
	dashboardConfigLock.Lock()
	defer dashboardConfigLock.Unlock()
	store := oauth.StoreAt(root, "")
	if id != "anthropic" {
		return store.ClearProviderAuth(id)
	}
	// Only Hermes-owned Anthropic rows belong to this login. Never remove
	// another CLI's credentials, manual API keys or environment-backed rows.
	cleared := false
	path := filepath.Join(root, ".anthropic_oauth.json")
	if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() {
		if err := os.Remove(path); err != nil {
			return false, err
		}
		cleared = true
	}
	err := store.Update(func(doc *pyval.Map) (bool, error) {
		changed := false
		if providers, ok := doc.M["providers"].(*pyval.Map); ok && providers.M[id] != nil {
			providers.Delete(id)
			changed = true
		}
		if pool, ok := doc.M["credential_pool"].(*pyval.Map); ok {
			list, _ := pool.M[id].([]any)
			kept := slices.DeleteFunc(list, func(raw any) bool {
				row, _ := raw.(*pyval.Map)
				source := endpointString(row, "source")
				return source == "hermes_pkce" || source == "manual:hermes_pkce"
			})
			if len(kept) < len(list) {
				if len(kept) == 0 {
					pool.Delete(id)
				} else {
					pool.Set(id, kept)
				}
				changed = true
			}
		}
		if changed && doc.M["active_provider"] == id {
			doc.Set("active_provider", nil)
		}
		cleared = cleared || changed
		return changed, nil
	})
	return cleared, err
}
