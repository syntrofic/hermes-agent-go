package server

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official GET /api/sessions typography (web_routers.sessions.list_router).
// Token-gated on loopback (not in PUBLIC_API_PATHS). POST and other methods
// stay unimplemented so a serve cannot trigger a model.

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireToken(w, r) {
		return
	}
	opts, errStatus, errBody := parseDashboardListQuery(r)
	if errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	scope, errStatus, errBody := resolveSessionProfile(r)
	if errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	opts.Profile = scope.Name
	path := dashboardStorePath(scope)
	if !store.InitializedSessionStore(path) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": store.SessionStoreUninitialized})
		return
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	defer db.Close()
	page, err := db.ListDashboardSessions(opts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func parseDashboardListQuery(r *http.Request) (store.DashboardListOpts, int, any) {
	q := r.URL.Query()
	opts := store.DashboardListOpts{
		Limit:    store.DashboardListDefaultLimit,
		Offset:   0,
		Archived: "exclude",
		Order:    "created",
		Now:      float64(time.Now().UnixNano()) / 1e9,
	}
	if raw, ok := q["limit"]; ok && len(raw) > 0 && raw[0] != "" {
		n, err := strconv.Atoi(raw[0])
		if err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
		}
		if n < 0 {
			return opts, http.StatusUnprocessableEntity, fastapiGE("limit", n, 0)
		}
		if n > store.DashboardListMaxLimit {
			return opts, http.StatusUnprocessableEntity, fastapiLE("limit", n, store.DashboardListMaxLimit)
		}
		opts.Limit = n
	}
	if raw, ok := q["offset"]; ok && len(raw) > 0 && raw[0] != "" {
		n, err := strconv.Atoi(raw[0])
		if err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("offset", raw[0])
		}
		if n < 0 {
			return opts, http.StatusUnprocessableEntity, fastapiGE("offset", n, 0)
		}
		opts.Offset = n
	}
	if raw, ok := q["min_messages"]; ok && len(raw) > 0 && raw[0] != "" {
		n, err := strconv.Atoi(raw[0])
		if err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("min_messages", raw[0])
		}
		opts.MinMessages = n
	}
	if v := q.Get("archived"); v != "" {
		if v != "exclude" && v != "only" && v != "include" {
			return opts, http.StatusBadRequest, map[string]string{"detail": "archived must be one of: exclude, only, include"}
		}
		opts.Archived = v
	}
	if v := q.Get("order"); v != "" {
		if v != "created" && v != "recent" {
			return opts, http.StatusBadRequest, map[string]string{"detail": "order must be one of: created, recent"}
		}
		opts.Order = v
	}
	opts.Source = strings.TrimSpace(q.Get("source"))
	opts.Sources = csvQuery(q.Get("sources"))
	opts.ExcludeSources = csvQuery(q.Get("exclude_sources"))
	opts.CWDPrefix = q.Get("cwd_prefix")
	opts.Full = parseOfficialBool(q.Get("full"))
	return opts, 0, nil
}

func csvQuery(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseOfficialBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func fastapiIntParse(loc, input string) map[string]any {
	return map[string]any{"detail": []any{map[string]any{
		"type": "int_parsing", "loc": []any{"query", loc},
		"msg": "Input should be a valid integer, unable to parse string as an integer", "input": input,
	}}}
}

func fastapiLE(loc string, input, le int) map[string]any {
	return map[string]any{"detail": []any{map[string]any{
		"type": "less_than_equal", "loc": []any{"query", loc},
		"msg": "Input should be less than or equal to " + strconv.Itoa(le), "input": input,
		"ctx": map[string]any{"le": le},
	}}}
}

func fastapiGE(loc string, input, ge int) map[string]any {
	return map[string]any{"detail": []any{map[string]any{
		"type": "greater_than_equal", "loc": []any{"query", loc},
		"msg": "Input should be greater than or equal to " + strconv.Itoa(ge), "input": input,
		"ctx": map[string]any{"ge": ge},
	}}}
}

// Official GET /api/sessions/{session_id} typography (manage_router.get_session_detail).
// Token-gated; 404 is "Session not found"; missing/empty state.db is the same
// 503 typography as the list and does not create the file. Writes stay
// unimplemented so a serve cannot trigger a model.

func (s *Server) handleSessionDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		s.handleSessionEdit(w, r)
		return
	}
	if !s.requireToken(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	scope, errStatus, errBody := resolveSessionProfile(r)
	if errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	path := dashboardStorePath(scope)
	if !store.InitializedSessionStore(path) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": store.SessionStoreUninitialized})
		return
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	defer db.Close()
	row, ok, err := db.GetDashboardSession(r.PathValue("session_id"), scope.Name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": store.SessionNotFound})
		return
	}
	body, err := compactJSON(row)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	writeRawJSON(w, http.StatusOK, body)
}

func servingProfileName() string {
	dir := home.Dir()
	if dir == "" {
		return store.DashboardDefaultProfile
	}
	norm := filepath.Clean(dir)
	if filepath.Base(filepath.Dir(norm)) == "profiles" {
		return filepath.Base(norm)
	}
	return store.DashboardDefaultProfile
}
