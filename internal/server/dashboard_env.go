package server

import (
	"maps"
	"net/http"

	"path/filepath"

	"slices"

	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
)

func dashboardPreview(value string) any {
	if value == "" {
		return nil
	}
	return "«redacted:" + config.MaskSecret(value) + "»"
}

type dashboardRevealWindow struct {
	mu     sync.Mutex
	recent []time.Time
}

func (window *dashboardRevealWindow) accept(now time.Time) bool {
	window.mu.Lock()
	defer window.mu.Unlock()
	cutoff := now.Add(-30 * time.Second)
	window.recent = slices.DeleteFunc(window.recent, func(t time.Time) bool { return !t.After(cutoff) })
	if len(window.recent) >= 5 {
		return false
	}
	window.recent = append(window.recent, now)
	return true
}

func dashboardEnvRows(values map[string]string) map[string]map[string]any {
	rows := maps.Clone(modelpicker.EnvCatalog.Rows)
	for k, v := range values {
		row, known := rows[k]
		if !known {
			if slices.Contains(modelpicker.EnvCatalog.Channels, k) {
				continue
			}
			row = map[string]any{
				"description": "", "url": nil, "category": "custom", "is_password": true,
				"tools": []string{}, "advanced": false, "channel_managed": false,
				"provider": "", "provider_label": "", "provider_profiles": []string{},
				"provider_primary": false, "custom": true,
			}
		} else {
			row = maps.Clone(row)
		}
		row["is_set"] = v != ""
		row["redacted_value"] = dashboardPreview(v)
		rows[k] = row
	}
	return rows
}

func (s *Server) handleDashboardEnv(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		scope, ok := dashboardRequestScope(w, r, nil)
		if !ok {
			return
		}
		path := filepath.Join(scope.Home, ".env")
		if !dashboardFileAllowed(path) {
			configWriteFailure(w)
			return
		}
		writeJSON(w, 200, dashboardEnvRows(dotenv.ParseFile(path)))
		return
	}
	body, ok := dashboardRequest(w, r)
	if !ok {
		return
	}
	key, ok := dashboardString(w, body, "key")
	if !ok {
		return
	}
	var value string
	if r.Method == http.MethodPut {
		value, ok = dashboardString(w, body, "value")
		if !ok {
			return
		}
		if modelpicker.IsPreview(value) {
			writeJSON(w, 400, map[string]string{"detail": modelpicker.RejectedPreview})
			return
		}
	}
	if r.Method == http.MethodPost && !s.revealWindow.accept(time.Now()) {
		writeJSON(w, 429, map[string]string{"detail": "Too many reveal requests. Try again shortly."})
		return
	}
	scope, ok := dashboardRequestScope(w, r, body)
	if !ok {
		return
	}
	path := filepath.Join(scope.Home, ".env")
	if !dashboardFileAllowed(path) {
		configWriteFailure(w)
		return
	}
	missing := map[string]string{"detail": key + " not found in .env"}
	if r.Method == http.MethodPost {
		// Never consult process exports, managed secrets or another profile.
		v, found := dotenv.ParseFile(path)[key]
		if !found {
			writeJSON(w, 404, missing)
			return
		}
		writeJSON(w, 200, map[string]string{"key": key, "value": v})
		return
	}
	remove := r.Method == http.MethodDelete
	action := "set"
	if remove {
		action = "remove"
	}
	if err := modelpicker.CheckEnv(scope.Home, key, action); err != nil {
		writeJSON(w, 400, map[string]string{"detail": err.Error()})
		return
	}
	dashboardConfigLock.Lock()
	result, err := modelpicker.UpdateEnv(scope.Home, key, value, remove)
	dashboardConfigLock.Unlock()
	if err != nil {
		configWriteFailure(w)
		return
	}
	if remove && result["found"] == false {
		writeJSON(w, 404, missing)
		return
	}
	writeJSON(w, 200, result)
}
