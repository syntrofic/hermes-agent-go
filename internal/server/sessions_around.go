package server

import (
	"net/http"
	"strconv"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official GET /api/sessions/{session_id}/messages/around typography
// (manage_router.get_session_messages_around). Token-gated; missing/empty
// state.db is the official 503 typography and does not create the file.
// Session 404 is "Session not found"; a row that is not a timeline prompt is
// "Prompt not found". Exact ids only, same resolve as /timeline. Writes stay
// unimplemented so a serve cannot trigger a model.

func (s *Server) handleSessionMessagesAround(w http.ResponseWriter, r *http.Request) {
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
	rowID, limit, errStatus, errBody := parseSessionAroundQuery(r)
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
	page, foundSession, foundPrompt, err := db.GetDashboardPromptPage(r.PathValue("session_id"), rowID, limit, servingProfileName(), home.Dir())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	if !foundSession {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": store.SessionNotFound})
		return
	}
	if !foundPrompt {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": store.PromptNotFound})
		return
	}
	body, err := compactJSON(page)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	writeRawJSON(w, http.StatusOK, body)
}

func parseSessionAroundQuery(r *http.Request) (rowID int64, limit int, status int, errBody any) {
	q := r.URL.Query()
	limit = 120
	raw, ok := q["row_id"]
	if !ok || len(raw) == 0 {
		return 0, 0, http.StatusUnprocessableEntity, fastapiMissing("row_id")
	}
	if raw[0] == "" {
		return 0, 0, http.StatusUnprocessableEntity, fastapiIntParse("row_id", raw[0])
	}
	n, err := strconv.ParseInt(raw[0], 10, 64)
	if err != nil {
		return 0, 0, http.StatusUnprocessableEntity, fastapiIntParse("row_id", raw[0])
	}
	if n < 1 {
		return 0, 0, http.StatusUnprocessableEntity, fastapiGE("row_id", int(n), 1)
	}
	rowID = n
	if raw, ok := q["limit"]; ok && len(raw) > 0 {
		if raw[0] == "" {
			return 0, 0, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
		}
		lim, err := strconv.Atoi(raw[0])
		if err != nil {
			return 0, 0, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
		}
		if lim < 1 {
			return 0, 0, http.StatusUnprocessableEntity, fastapiGE("limit", lim, 1)
		}
		if lim > 120 {
			return 0, 0, http.StatusUnprocessableEntity, fastapiLE("limit", lim, 120)
		}
		limit = lim
	}
	return rowID, limit, 0, nil
}
