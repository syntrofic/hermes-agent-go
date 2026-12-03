package server

import (
	"net/http"
	"strconv"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official GET /api/sessions/{session_id}/messages typography
// (manage_router.get_session_messages). Token-gated; missing/empty state.db
// is the official 503 typography and does not create the file. 404 is
// "Session not found". Writes stay unimplemented so a serve cannot trigger
// a model.

func (s *Server) handleSessionMessages(w http.ResponseWriter, r *http.Request) {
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
	opts, errStatus, errBody := parseSessionMessagesQuery(r)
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
	page, ok, err := db.GetDashboardSessionMessages(r.PathValue("session_id"), opts)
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

func parseSessionMessagesQuery(r *http.Request) (store.DashboardMessagesOpts, int, any) {
	q := r.URL.Query()
	opts := store.DashboardMessagesOpts{Offset: 0}
	defaultPage := true
	if raw, ok := q["limit"]; ok && len(raw) > 0 {
		if raw[0] == "" {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
		}
		n, err := strconv.Atoi(raw[0])
		if err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
		}
		if n < 0 {
			return opts, http.StatusUnprocessableEntity, fastapiGE("limit", n, 0)
		}
		if n > 500 {
			n = 500
		}
		opts.Limit = n
		defaultPage = false
	} else {
		opts.Limit = 500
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
	order := ""
	if raw, ok := q["order"]; ok && len(raw) > 0 {
		order = raw[0]
		if order != "oldest" && order != "latest" {
			return opts, http.StatusBadRequest, map[string]string{"detail": "order must be one of: oldest, latest"}
		}
	}
	// Official: latest_page = order == "latest" or (order is None and default_page)
	opts.Latest = order == "latest" || (order == "" && defaultPage)
	// Official pagination.order = order or ("latest" if limit is None else "oldest")
	// DashboardMessagesOpts.Latest already encodes that (Latest true iff pagination order is latest).
	if raw, ok := q["include_compacted"]; ok && len(raw) > 0 {
		if raw[0] == "" {
			return opts, http.StatusUnprocessableEntity, fastapiBoolParse("include_compacted", raw[0])
		}
		v, err := parseFastAPIBool(raw[0])
		if err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiBoolParse("include_compacted", raw[0])
		}
		opts.IncludeCompacted = v
	}
	if raw, ok := q["inline_images"]; ok && len(raw) > 0 {
		if raw[0] == "" {
			return opts, http.StatusUnprocessableEntity, fastapiBoolParse("inline_images", raw[0])
		}
		if _, err := parseFastAPIBool(raw[0]); err != nil {
			return opts, http.StatusUnprocessableEntity, fastapiBoolParse("inline_images", raw[0])
		}
		// Official inline_images=false coerces data-URI image parts; leftover this slice.
	}
	return opts, 0, nil
}
