package server

import (
	"net/http"
	"strconv"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official GET /api/sessions/{session_id}/timeline typography
// (manage_router.get_session_timeline). Token-gated; missing/empty state.db
// is the official 503 typography and does not create the file. 404 is
// "Session not found". Exact ids only (never prefix guesses). Writes stay
// unimplemented so a serve cannot trigger a model.

func (s *Server) handleSessionTimeline(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if errStatus, errBody := refuseOtherProfile(r); errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	opts, errStatus, errBody := parseSessionTimelineQuery(r)
	if errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	path := store.DefaultPath(home.Dir())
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
	opts.Profile = servingProfileName()
	page, ok, err := db.GetDashboardSessionTimeline(r.PathValue("session_id"), opts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": store.SessionNotFound})
		return
	}
	body, err := compactJSON(page)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	writeRawJSON(w, http.StatusOK, body)
}

func parseSessionTimelineQuery(r *http.Request) (store.DashboardTimelineOpts, int, any) {
	q := r.URL.Query()
	opts := store.DashboardTimelineOpts{Limit: 500, AfterRowID: 0}
	if raw, ok := q["limit"]; ok && len(raw) > 0 {
		if raw[0] == "" {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
		}
		n, err := strconv.Atoi(raw[0])
		if err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
		}
		if n < 1 {
			return opts, http.StatusUnprocessableEntity, fastapiGE("limit", n, 1)
		}
		if n > 500 {
			return opts, http.StatusUnprocessableEntity, fastapiLE("limit", n, 500)
		}
		opts.Limit = n
	}
	if raw, ok := q["after_row_id"]; ok && len(raw) > 0 {
		if raw[0] == "" {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("after_row_id", raw[0])
		}
		n, err := strconv.ParseInt(raw[0], 10, 64)
		if err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("after_row_id", raw[0])
		}
		if n < 0 {
			return opts, http.StatusUnprocessableEntity, fastapiGE("after_row_id", int(n), 0)
		}
		opts.AfterRowID = n
	}
	return opts, 0, nil
}
