package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type pruneRequest struct {
	Profile       string   `json:"profile"`
	Older         *float64 `json:"older_than_days"`
	StartedBefore *float64 `json:"started_before"`
	StartedAfter  *float64 `json:"started_after"`
	Source        *string  `json:"source"`
	Title         *string  `json:"title_like"`
	End           *string  `json:"end_reason"`
	Cwd           *string  `json:"cwd_prefix"`
	Model         *string  `json:"model_like"`
	Provider      *string  `json:"provider"`
	User          *string  `json:"user_id"`
	Chat          *string  `json:"chat_id"`
	ChatType      *string  `json:"chat_type"`
	Branch        *string  `json:"branch_like"`
	MinMessages   *int64   `json:"min_messages"`
	MaxMessages   *int64   `json:"max_messages"`
	MinTokens     *int64   `json:"min_tokens"`
	MaxTokens     *int64   `json:"max_tokens"`
	MinCost       *float64 `json:"min_cost"`
	MaxCost       *float64 `json:"max_cost"`
	MinTools      *int64   `json:"min_tool_calls"`
	MaxTools      *int64   `json:"max_tool_calls"`
	Archived      bool     `json:"include_archived"`
	Dry           bool     `json:"dry_run"`
}

func (p pruneRequest) filters(explicit bool) (store.PruneFilters, error) {
	hasAttrs := false
	field := func(s *string) string {
		if s != nil {
			hasAttrs = true
			return *s
		}
		return ""
	}
	f := store.PruneFilters{
		StartedBefore: p.StartedBefore, StartedAfter: p.StartedAfter,
		Source: field(p.Source), TitleLike: field(p.Title), EndReason: field(p.End), CwdPrefix: field(p.Cwd), ModelLike: field(p.Model),
		Provider: field(p.Provider), UserID: field(p.User), ChatID: field(p.Chat), ChatType: field(p.ChatType), BranchLike: field(p.Branch),
		MinMessages: p.MinMessages, MaxMessages: p.MaxMessages, MinTokens: p.MinTokens, MaxTokens: p.MaxTokens,
		MinCost: p.MinCost, MaxCost: p.MaxCost, MinToolCalls: p.MinTools, MaxToolCalls: p.MaxTools,
	}
	hasAttrs = hasAttrs || p.MinMessages != nil || p.MaxMessages != nil || p.MinTokens != nil || p.MaxTokens != nil || p.MinCost != nil || p.MaxCost != nil || p.MinTools != nil || p.MaxTools != nil
	if !p.Archived {
		no := false
		f.Archived = &no
	}
	if p.StartedBefore == nil && p.StartedAfter == nil {
		if p.Older != nil && *p.Older < 1 {
			return f, fmt.Errorf("older_than_days must be >= 1")
		}
		if !explicit && !hasAttrs {
			days := 90.0
			p.Older = &days
		}
		if p.Older != nil {
			cut := float64(time.Now().UnixNano())/1e9 - *p.Older*86400
			f.LastActiveBefore = &cut
		}
	}
	return f, nil
}

func previewPrune(db *store.DB, f store.PruneFilters) (map[string]any, error) {
	open, e := db.CountOpenPruneMatches(f)
	if e != nil {
		return nil, e
	}
	rows, e := db.ListPruneCandidates(f, true)
	if e != nil {
		return nil, e
	}
	out := map[string]any{"ok": true, "removed": 0, "matched": len(rows), "skipped_open": open, "oldest_last_active": nil, "newest_last_active": nil, "oldest_started_at": nil, "newest_started_at": nil}
	entries := make([]map[string]any, 0, len(rows))
	opt := func(s string) any {
		if s != "" {
			return s
		}
		return nil
	}
	for i, item := range rows {
		if i == 0 {
			out["oldest_last_active"] = item.LastActive.Float64
			out["oldest_started_at"] = item.StartedAt.Float64
			out["newest_started_at"] = item.StartedAt.Float64
		}
		out["newest_last_active"] = item.LastActive.Float64
		out["oldest_started_at"] = min(out["oldest_started_at"].(float64), item.StartedAt.Float64)
		out["newest_started_at"] = max(out["newest_started_at"].(float64), item.StartedAt.Float64)
		entries = append(entries, map[string]any{"id": item.ID, "source": item.Source, "model": opt(item.Model), "title": opt(item.Title), "started_at": item.StartedAt.Float64, "last_active": item.LastActive.Float64, "message_count": item.MessageCount})
	}
	out["sessions"] = entries
	return out, nil
}

func dashboardFailure(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"detail": msg})
}
func dashboardJSON(w http.ResponseWriter, r *http.Request, body any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if dec.Decode(body) != nil || dec.Decode(new(any)) != io.EOF {
		dashboardFailure(w, 422, "Invalid request body")
		return false
	}
	return true
}
func dashboardTargets(name string) ([]dashboardScope, int, any) {
	if strings.TrimSpace(name) != "" && name != "all" {
		scope, code, problem := resolveDashboardProfile(name, true)
		if code != 0 {
			return nil, code, problem
		}
		return []dashboardScope{scope}, 0, nil
	}
	root := dashboardProfilesRoot()
	scopes := []dashboardScope{{Name: "default", Home: root}}
	dir := filepath.Join(root, "profiles")
	if st, e := os.Lstat(dir); e == nil && st.IsDir() {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			n := entry.Name()
			if !entry.IsDir() || n == "default" || officialValidateProfileName(n) != "" {
				continue
			}
			if path, ok := liveProfileHome(n); ok {
				scopes = append(scopes, dashboardScope{Name: n, Home: path})
			}
		}
	}
	return scopes, 0, nil
}
func safeDashboardStore(scope dashboardScope) bool {
	if st, e := os.Lstat(scope.Home); e != nil || !st.IsDir() {
		return false
	}
	path := dashboardStorePath(scope)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		st, e := os.Lstat(path + suffix)
		if suffix != "" && os.IsNotExist(e) {
			continue
		}
		if e != nil || !st.Mode().IsRegular() {
			return false
		}
	}
	return store.InitializedSessionStore(path)
}

func (s *Server) handleSessionCleanup(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	profile := r.URL.Query().Get("profile")
	var ids []string
	var filters store.PruneFilters
	var dry bool
	if op == "empty" {
		if r.Method != "DELETE" {
			http.Error(w, "method not allowed", 405)
			return
		}
	} else {
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return
		}
		var raw map[string]json.RawMessage
		if !dashboardJSON(w, r, &raw) {
			return
		}
		if raw == nil {
			dashboardFailure(w, 422, "Invalid request body")
			return
		}
		if v, ok := raw["profile"]; ok && json.Unmarshal(v, &profile) != nil {
			dashboardFailure(w, 422, "Invalid profile")
			return
		}
		switch op {
		case "bulk-delete":
			if json.Unmarshal(raw["ids"], &ids) != nil || ids == nil {
				dashboardFailure(w, 422, "ids must be a list of session ids")
				return
			}
			if len(ids) > 500 {
				dashboardFailure(w, 400, "ids must contain at most 500 entries")
				return
			}
		case "prune":
			var req pruneRequest
			data, _ := json.Marshal(raw)
			dec := json.NewDecoder(strings.NewReader(string(data)))
			dec.DisallowUnknownFields()
			if dec.Decode(&req) != nil {
				dashboardFailure(w, 422, "Invalid prune filters")
				return
			}
			_, explicit := raw["older_than_days"]
			var e error
			if filters, e = req.filters(explicit); e != nil {
				dashboardFailure(w, 400, e.Error())
				return
			}
			dry = req.Dry
		case "owner-backfill":
		default:
			http.NotFound(w, r)
			return
		}
	}
	if !dry && op != "owner-backfill" && strings.TrimSpace(profile) == "" {
		scopes, _, _ := dashboardTargets("all")
		if len(scopes) > 1 {
			dashboardFailure(w, 400, r.Method+" "+r.URL.Path+" requires an explicit profile: this backend serves several profiles, so an unnamed target would act on the wrong profile's data.")
			return
		}
	}
	scope, code, problem := resolveDashboardProfile(profile, true)
	if code != 0 {
		writeJSON(w, code, problem)
		return
	}
	if !safeDashboardStore(scope) {
		dashboardFailure(w, 503, store.SessionStoreUninitialized)
		return
	}
	open := store.OpenReadOnly
	if !dry {
		lock, e := store.ReserveDashboardMaintenance(scope.Home)
		if e != nil {
			dashboardFailure(w, 409, "A gateway owns this profile. Stop it before running offline session maintenance.")
			return
		}
		defer lock.Close()
		open = store.Open
	}
	db, e := open(dashboardStorePath(scope))
	if e != nil {
		dashboardFailure(w, 500, "Internal server error")
		return
	}
	defer db.Close()
	var result any
	var removed []string
	switch op {
	case "owner-backfill":
		var count int64
		count, e = db.BackfillSessionOwners(scope.Name)
		result = map[string]any{"ok": true, "stamped": count, "profile": scope.Name}
	case "bulk-delete":
		var count int
		var skipped []string
		count, skipped, e = db.DashboardBulkDelete(ids)
		result = map[string]any{"ok": true, "deleted": count, "skipped_active": skipped}
	case "empty":
		removed, e = db.DashboardDeleteEmpty()
		result = map[string]any{"ok": true, "deleted": len(removed)}
	case "prune":
		if dry {
			result, e = previewPrune(db, filters)
		} else {
			var openCount int64
			openCount, e = db.CountOpenPruneMatches(filters)
			if e == nil {
				removed, e = db.PruneSessions(filters)
			}
			result = map[string]any{"ok": true, "removed": len(removed), "skipped_open": openCount}
		}
	}
	if e != nil {
		dashboardFailure(w, 500, "Internal server error")
		return
	}
	if len(removed) > 0 {
		dir := filepath.Join(scope.Home, "sessions")
		if st, err := os.Lstat(dir); err == nil && st.IsDir() {
			store.RemoveSessionFiles(dir, removed)
		}
	}
	writeJSON(w, 200, result)
}
