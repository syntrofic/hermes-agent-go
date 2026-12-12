package server

import (
	"net/http"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func (s *Server) handleSessionRead(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	scope, code, body := resolveSessionProfile(r)
	if code != 0 {
		writeJSON(w, code, body)
		return
	}
	path := dashboardStorePath(scope)
	if !store.InitializedSessionStore(path) {
		writeJSON(w, 503, map[string]string{"detail": store.SessionStoreUninitialized})
		return
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		writeJSON(w, 500, map[string]string{"detail": "Internal server error"})
		return
	}
	defer db.Close()
	id := r.PathValue("session_id")
	var result any
	switch {
	case strings.HasSuffix(r.URL.Path, "/empty/count"):
		var n int
		n, err = db.CountEmptySessions()
		result = map[string]any{"count": n}
	case strings.HasSuffix(r.URL.Path, "/mutation-snapshot"):
		result, err = db.SessionCounters(id)
	case strings.HasSuffix(r.URL.Path, "/latest-descendant"):
		var ids []string
		ids, err = db.LatestDescendant(id)
		if len(ids) > 0 {
			result = map[string]any{"requested_session_id": ids[0], "session_id": ids[len(ids)-1], "path": ids, "changed": len(ids) > 1}
		}
	case strings.HasSuffix(r.URL.Path, "/export"):
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		var started bool
		started, err = db.WriteDashboardExport(r.Context(), w, id)
		if started {
			if err != nil {
				panic(http.ErrAbortHandler)
			}
			return
		}
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"detail": "Internal server error"})
		return
	}
	if result == nil {
		writeJSON(w, 404, map[string]string{"detail": "Session not found"})
		return
	}
	writeJSON(w, 200, result)
}
