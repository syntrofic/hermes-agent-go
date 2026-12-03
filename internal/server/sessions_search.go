package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official GET /api/sessions/search typography (search_router.search_sessions).
// Token-gated; an empty q returns {"results":[]} without opening the store.
// A non-empty q on a missing/empty state.db is the official 503 typography
// and does not create the file. Writes stay unimplemented.

func (s *Server) handleSessionSearch(w http.ResponseWriter, r *http.Request) {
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
	q := r.URL.Query().Get("q")
	if strings.TrimSpace(q) == "" {
		empty := pyval.NewMap()
		empty.Set("results", []any{})
		body, err := compactJSON(empty)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Search failed"})
			return
		}
		writeRawJSON(w, http.StatusOK, body)
		return
	}
	limit, errStatus, errBody := parseSearchLimit(r)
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
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Search failed"})
		return
	}
	defer db.Close()
	page, err := db.SearchDashboardSessions(store.DashboardSearchOpts{
		Query:          q,
		Limit:          limit,
		Source:         strings.TrimSpace(r.URL.Query().Get("source")),
		Sources:        store.CSVList(r.URL.Query().Get("sources")),
		ExcludeSources: store.CSVList(r.URL.Query().Get("exclude_sources")),
		Profile:        servingProfileName(),
		Now:            float64(time.Now().UnixNano()) / 1e9,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Search failed"})
		return
	}
	body, err := compactJSON(page)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Search failed"})
		return
	}
	writeRawJSON(w, http.StatusOK, body)
}

func parseSearchLimit(r *http.Request) (int, int, any) {
	raw, ok := r.URL.Query()["limit"]
	if !ok || len(raw) == 0 || raw[0] == "" {
		return store.DashboardSearchDefaultLimit, 0, nil
	}
	n, err := strconv.Atoi(raw[0])
	if err != nil {
		return 0, http.StatusUnprocessableEntity, fastapiIntParse("limit", raw[0])
	}
	return officialSearchLimitParam(n), 0, nil
}

func officialSearchLimitParam(n int) int {
	return n
}
