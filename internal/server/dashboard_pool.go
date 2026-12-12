package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const dashboardPoolPath = "/api/credentials/pool"

func (s *Server) registerPoolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+dashboardPoolPath, s.handleDashboardPool)
	mux.HandleFunc("POST "+dashboardPoolPath, s.handleDashboardPool)
	mux.HandleFunc("DELETE "+dashboardPoolPath+"/{provider}/{index}", s.handleDashboardPool)
}

func dashboardPoolRows(pool *pyval.Map, name string) ([]*pyval.Map, error) {
	list, ok := pool.M[name].([]any)
	if !ok && pool.M[name] != nil {
		return nil, errors.New("invalid pool")
	}
	rows := make([]*pyval.Map, 0, len(list))
	for _, raw := range list {
		row, ok := raw.(*pyval.Map)
		if !ok {
			return nil, errors.New("invalid pool row")
		}
		rows = append(rows, row)
	}
	rank := func(row *pyval.Map) int {
		if name != "anthropic" {
			return 0
		}
		src := endpointString(row, "source")
		if src == "manual" || strings.HasPrefix(src, "manual:") {
			return -1
		}
		for i, key := range []string{"env:ANTHROPIC_TOKEN", "env:CLAUDE_CODE_OAUTH_TOKEN", "hermes_pkce", "claude_code", "env:ANTHROPIC_API_KEY"} {
			if src == key {
				return i
			}
		}
		return 5
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rank(rows[i]) != rank(rows[j]) {
			return rank(rows[i]) < rank(rows[j])
		}
		a, _ := rows[i].M["priority"].(int64)
		b, _ := rows[j].M["priority"].(int64)
		return a < b
	})
	return rows, nil
}

func dashboardPoolSummary(row *pyval.Map, index int, env map[string]string) map[string]any {
	src := endpointString(row, "source")
	token := endpointString(row, "access_token")
	if key, ok := strings.CutPrefix(src, "env:"); ok {
		token = env[key]
	}
	safe := func(value string) string {
		for _, secret := range []string{token, endpointString(row, "refresh_token"), endpointString(row, "api_key")} {
			if secret != "" {
				value = strings.ReplaceAll(value, secret, "<redacted>")
			}
		}
		return value
	}
	priority, _ := row.M["priority"].(int64)
	count, _ := row.M["request_count"].(int64)
	var last any
	if s := endpointString(row, "last_status"); s != "" {
		last = safe(s)
	}
	return map[string]any{"index": index, "id": safe(endpointString(row, "id")), "label": safe(endpointString(row, "label")),
		"auth_type": safe(endpointString(row, "auth_type")), "source": safe(src), "priority": priority,
		"last_status": last, "request_count": count, "token_preview": config.MaskSecret(token),
		"has_refresh": endpointString(row, "refresh_token") != ""}
}

func dashboardPoolList(w http.ResponseWriter, store *oauth.Store, root string) {
	pool, err := store.ReadCredentialPool()
	if err != nil {
		configWriteFailure(w)
		return
	}
	env := dotenv.ParseFile(filepath.Join(root, ".env"))
	names := slices.Clone(pool.Keys)
	slices.Sort(names)
	providers := []map[string]any{}
	for _, name := range names {
		rows, err := dashboardPoolRows(pool, name)
		if err != nil || len(rows) == 0 {
			continue
		}
		entries := []map[string]any{}
		for i, row := range rows {
			entries = append(entries, dashboardPoolSummary(row, i+1, env))
		}
		providers = append(providers, map[string]any{"provider": name, "entries": entries})
	}
	writeJSON(w, 200, map[string]any{"providers": providers})
}

func dashboardPoolBase(root, name string) string {
	if cfg, err := config.LoadUser(filepath.Join(root, "config.yaml")); err == nil {
		id := strings.TrimPrefix(name, "custom:")
		if _, row, _ := lookupDashboardEndpoint(cfg, id); row != nil {
			return endpointString(row, "base_url", "api")
		}
	}
	if spec, ok := provider.Lookup(name); ok {
		return spec.BaseURL
	}
	return ""
}

func (s *Server) handleDashboardPool(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodDelete && strings.TrimSpace(r.URL.Query().Get("profile")) == "" {
		scopes, _, _ := dashboardTargets("all")
		if len(scopes) > 1 {
			writeJSON(w, 400, map[string]string{"detail": "DELETE /api/credentials/pool/{provider}/{index} requires an explicit profile: this backend serves several profiles, so an unnamed target would act on the wrong profile's data."})
			return
		}
	}
	scope, ok := dashboardRequestScope(w, r, nil)
	if !ok {
		return
	}
	root := scope.Home
	store := oauth.StoreAt(root, "")
	for _, path := range []string{store.Path, oauth.LockPath(store.Path), filepath.Join(root, "config.yaml"), filepath.Join(root, ".env")} {
		if !dashboardFileAllowed(path) {
			configWriteFailure(w)
			return
		}
	}
	if r.Method == http.MethodGet {
		dashboardPoolList(w, store, root)
		return
	}
	add := r.Method == http.MethodPost
	var name, label, secret string
	var index int
	if add {
		body, ok := dashboardRequest(w, r)
		if !ok {
			return
		}
		for _, k := range []string{"provider", "api_key"} {
			if _, ok := dashboardString(w, body, k); !ok {
				return
			}
		}
		name = strings.ToLower(endpointString(body, "provider"))
		label = endpointString(body, "label")
		secret = endpointString(body, "api_key")
		if name == "" || secret == "" {
			writeJSON(w, 400, map[string]string{"detail": "provider and api_key are required"})
			return
		}
		if modelpicker.IsPreview(secret) {
			writeJSON(w, 400, map[string]string{"detail": modelpicker.RejectedPreview})
			return
		}
	} else {
		name = strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
		var err error
		index, err = strconv.Atoi(r.PathValue("index"))
		if err != nil {
			writeJSON(w, 422, map[string]string{"detail": "Invalid credential index"})
			return
		}
	}
	dashboardConfigLock.Lock()
	defer dashboardConfigLock.Unlock()
	count := 0
	found := false
	source := ""
	var refusal string
	err := store.Update(func(doc *pyval.Map) (bool, error) {
		pool := oauth.Section(doc, "credential_pool")
		rows, err := dashboardPoolRows(pool, name)
		if err != nil {
			return false, err
		}
		if add {
			if label == "" {
				label = fmt.Sprintf("key #%d", len(rows)+1)
			}
			var id [3]byte
			if _, err := rand.Read(id[:]); err != nil {
				return false, err
			}
			row := pyval.NewMap()
			row.Set("id", hex.EncodeToString(id[:]))
			row.Set("source", "manual")
			row.Set("label", label)
			row.Set("auth_type", "api_key")
			row.Set("access_token", secret)
			row.Set("request_count", int64(0))
			if base := dashboardPoolBase(root, name); base != "" {
				row.Set("base_url", base)
			}
			rows = append(rows, row)
			if !strings.HasPrefix(name, "custom:") {
				if sup, ok := doc.M["suppressed_sources"].(*pyval.Map); ok {
					sup.Delete(name)
					if len(sup.Keys) == 0 {
						doc.Delete("suppressed_sources")
					}
				}
			}
		} else {
			if index < 1 || index > len(rows) {
				return false, nil
			}
			source = endpointString(rows[index-1], "source")
			if k, env := strings.CutPrefix(source, "env:"); env {
				if !slices.Contains(modelpicker.EnvCatalog.Providers[k], name) {
					refusal = "Invalid credential source."
					return false, nil
				}
				if err := modelpicker.CheckEnv(root, k, "remove"); err != nil {
					refusal = err.Error()
					return false, nil
				}
			} else if source != "" && source != "manual" && !strings.HasPrefix(source, "manual:") {
				refusal = "Remove this login through its provider to clear the backing credential."
				return false, nil
			}
			rows = slices.Delete(rows, index-1, index)
		}
		count, found = len(rows), true
		updated := make([]any, len(rows))
		for i, row := range rows {
			row.Set("priority", int64(i))
			updated[i] = row
		}
		if len(rows) == 0 {
			pool.Delete(name)
		} else {
			pool.Set(name, updated)
		}
		return true, nil
	})
	if err != nil {
		configWriteFailure(w)
		return
	}
	if refusal != "" {
		writeJSON(w, 400, map[string]string{"detail": refusal})
		return
	}
	if !found {
		writeJSON(w, 404, map[string]string{"detail": "No pool entry at that index"})
		return
	}
	result := map[string]any{"ok": true, "provider": name, "count": count}
	if !add {
		cleaned, hints := []string{}, []string{}
		if key, ok := strings.CutPrefix(source, "env:"); ok {
			if err := store.SuppressCredentialSource(name, source); err != nil {
				configWriteFailure(w)
				return
			}
			if removed, err := modelpicker.ReplaceEnv(filepath.Join(root, ".env"), key, "", true); err != nil {
				configWriteFailure(w)
				return
			} else if removed {
				cleaned = append(cleaned, "Cleared "+key+" from .env")
			}
			hints = append(hints, "Suppressed "+source+" — it will not be re-seeded even if the variable is re-exported later.")
		}
		result["cleaned"], result["hints"] = cleaned, hints
	}
	writeJSON(w, 200, result)
}
