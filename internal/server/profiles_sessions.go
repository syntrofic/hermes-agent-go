package server

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type sessionRows = []map[string]any
type profileError = map[string]string

// Scan read-only profile stores independently. A missing store is an unused
// profile, while a failed read must remain distinguishable from an empty one.
func readProfileSessions(scopes []dashboardScope, fn func(dashboardScope, *store.DB) error) ([]profileError, map[string]string) {
	problems := []profileError{}
	storage := map[string]string{}
	for _, scope := range scopes {
		path := dashboardStorePath(scope)
		if _, e := os.Lstat(path); os.IsNotExist(e) {
			continue
		}
		if !safeDashboardStore(scope) {
			problems = append(problems, profileError{"profile": scope.Name, "error": store.SessionStoreUninitialized})
			continue
		}
		db, e := store.OpenReadOnly(path)
		if e == nil {
			e = fn(scope, db)
			db.Close()
		}
		if e != nil {
			problems = append(problems, profileError{"profile": scope.Name, "error": "Session store unavailable"})
			msg := strings.ToLower(e.Error())
			if strings.Contains(msg, "corrupt") || strings.Contains(msg, "malformed") || strings.Contains(msg, "not a database") {
				storage[scope.Name] = "corrupt"
			}
		}
	}
	return problems, storage
}
func profileQueryInt(w http.ResponseWriter, r *http.Request, key string, def int) (int, bool) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def, true
	}
	n, e := strconv.Atoi(raw)
	if e != nil {
		writeJSON(w, 422, fastapiIntParse(key, raw))
		return 0, false
	}
	return n, true
}
func profileRecency(row map[string]any, recent bool) float64 {
	number := func(v any) float64 {
		switch n := v.(type) {
		case int:
			return float64(n)
		case int64:
			return float64(n)
		case float64:
			return n
		}
		return 0
	}
	if recent {
		if n := number(row["last_active"]); n != 0 {
			return n
		}
	}
	return number(row["started_at"])
}

func profileWindow(rows sessionRows, recent bool, offset, limit int) sessionRows {
	sort.SliceStable(rows, func(i, j int) bool { return profileRecency(rows[i], recent) > profileRecency(rows[j], recent) })
	start := min(len(rows), offset)
	end := start + min(len(rows)-start, limit)
	result := append(sessionRows{}, rows[start:end]...)
	for _, row := range rows[end:] {
		if row["pinned"] == true {
			result = append(result, row)
		}
	}
	return result
}

func (s *Server) handleProfileSessions(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	q := r.URL.Query()
	limit, ok := profileQueryInt(w, r, "limit", 20)
	if !ok {
		return
	}
	if limit < 0 {
		writeJSON(w, 422, fastapiGE("limit", limit, 0))
		return
	}
	if limit > 500 {
		writeJSON(w, 422, fastapiLE("limit", limit, 500))
		return
	}
	// Reuse the local listing parser except for its lower per-profile cap.
	clone := r.Clone(r.Context())
	q.Del("limit")
	clone.URL.RawQuery = q.Encode()
	opts, code, body := parseDashboardListQuery(clone)
	if code != 0 {
		writeJSON(w, code, body)
		return
	}
	if q.Get("order") == "" {
		opts.Order = "recent"
	}
	opts.CWDPrefix = ""
	scopes, code, body := dashboardTargets(q.Get("profile"))
	if code != 0 {
		writeJSON(w, code, body)
		return
	}
	offset := opts.Offset
	opts.Offset = 0
	opts.Limit = min(math.MaxInt-limit, offset) + limit
	var merged, archivedPins sessionRows
	totals := map[string]int{}
	total := 0
	problems, storage := readProfileSessions(scopes, func(scope dashboardScope, db *store.DB) error {
		opts.Profile = scope.Name
		page, e := db.ListDashboardSessions(opts)
		if e != nil {
			return e
		}
		if opts.Archived != "exclude" {
			pinOpts := opts
			pinOpts.Archived = "exclude"
			pinOpts.Limit = 0
			pins, e := db.ListDashboardSessions(pinOpts)
			if e != nil {
				return e
			}
			seen := map[any]bool{}
			for _, row := range page.Sessions {
				seen[row["id"]] = true
			}
			for _, row := range pins.Sessions {
				if row["pinned"] != true || seen[row["id"]] {
					continue
				}
				if opts.Archived == "only" && row["archived"] != true {
					archivedPins = append(archivedPins, row)
				} else {
					page.Sessions = append(page.Sessions, row)
				}
			}
		}
		totals[scope.Name] = page.Total
		total += page.Total
		merged = append(merged, page.Sessions...)
		return nil
	})
	window := profileWindow(merged, opts.Order == "recent", offset, limit)
	if len(archivedPins) > 0 {
		window = append(window, profileWindow(archivedPins, opts.Order == "recent", 0, len(archivedPins))...)
	}
	writeJSON(w, 200, map[string]any{"sessions": window, "total": total, "profile_totals": totals, "limit": limit, "offset": offset, "errors": problems, "storage": storage})
}

func (s *Server) handleProfileSidebar(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	q := r.URL.Query()
	scopes, code, body := dashboardTargets(q.Get("recents_profile"))
	if code != 0 {
		writeJSON(w, code, body)
		return
	}
	keys := []string{"recents", "cron", "messaging"}
	caps := map[string]int{"recents": 20, "cron": 50, "messaging": 100}
	for _, key := range keys {
		n, ok := profileQueryInt(w, r, key+"_limit", caps[key])
		if !ok {
			return
		}
		caps[key] = min(500, max(1, n))
	}
	merged := map[string]sessionRows{}
	truncated := map[string]bool{}
	totals := map[string]any{}
	now := float64(time.Now().UnixNano()) / 1e9
	problems, storage := readProfileSessions(scopes, func(scope dashboardScope, db *store.DB) error {
		values := map[string]sessionRows{}
		for _, key := range keys {
			opts := store.DashboardListOpts{Profile: scope.Name, Limit: caps[key], MinMessages: 1, Order: "recent", Archived: "exclude", Now: now}
			if key == "cron" {
				opts.Source = "cron"
			} else {
				opts.ExcludeSources = csvQuery(q.Get(key + "_exclude"))
			}
			page, e := db.ListDashboardSessions(opts)
			if e != nil {
				return e
			}
			values[key] = page.Sessions
		}
		var tokens int64
		var cost float64
		if e := db.SQL.QueryRow("SELECT COALESCE(SUM(COALESCE(input_tokens,0)+COALESCE(output_tokens,0)),0),COALESCE(SUM(COALESCE(actual_cost_usd,estimated_cost_usd,0)),0) FROM sessions WHERE parent_session_id IS NULL AND message_count>=1 AND COALESCE(archived,0)=0").Scan(&tokens, &cost); e != nil {
			return e
		}
		totals[scope.Name] = map[string]any{"tokens": tokens, "cost_usd": cost}
		truncated[scope.Name] = len(values["recents"]) >= caps["recents"]
		for _, key := range keys {
			merged[key] = append(merged[key], values[key]...)
		}
		return nil
	})
	out := map[string]any{"errors": problems, "storage": storage}
	failed := map[string]any{}
	for _, issue := range problems {
		if storage[issue["profile"]] == "" {
			failed[issue["profile"]] = map[string]any{"failed": true, "retry": true, "error": issue["error"]}
		}
	}
	allFailed := len(failed) > 0 && len(failed)+len(storage) == len(scopes)
	if len(failed) > 0 && !allFailed {
		out["profiles_failed"] = failed
	}
	for _, key := range keys {
		rec := map[string]any{}
		if allFailed {
			rec["failed"] = true
			rec["retry"] = true
			rec["errors"] = problems
		} else {
			rec["sessions"] = profileWindow(merged[key], true, 0, caps[key])
			if len(failed) > 0 {
				rec["profiles_failed"] = failed
				rec["errors"] = problems
			}
		}
		if key == "recents" {
			rec["profiles_truncated"] = truncated
			rec["profiles_usage"] = totals
		}
		if key == "messaging" {
			rec["total"] = len(merged[key])
		}
		out[key] = rec
	}
	writeJSON(w, 200, out)
}

var profilePR = regexp.MustCompile(`^https://github\.com/[\w.-]+/[\w.-]+/pull/(\d+)/?$`)

func (s *Server) handleProfilePRs(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	var data struct {
		IDs []string `json:"ids"`
	}
	if !dashboardJSON(w, r, &data) {
		return
	}
	scopes, code, problem := dashboardTargets(r.URL.Query().Get("profile"))
	if code != 0 {
		writeJSON(w, code, problem)
		return
	}
	ids := []any{}
	seen := map[string]bool{}
	for _, id := range data.IDs {
		if id != "" && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
		if len(ids) >= 2000 {
			break
		}
	}
	found := map[string]any{}
	if len(ids) > 0 {
		readProfileSessions(scopes, func(scope dashboardScope, db *store.DB) error {
			q := fmt.Sprintf("SELECT session_id,content FROM messages WHERE session_id IN (%s) AND role='tool' AND content LIKE '%%/pull/%%' ORDER BY id", strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","))
			rows, e := db.SQL.QueryContext(r.Context(), q, ids...)
			if e != nil {
				return e
			}
			defer rows.Close()
			for rows.Next() {
				var sid string
				var raw []byte
				if e := rows.Scan(&sid, &raw); e != nil {
					return e
				}
				var doc struct {
					Output string `json:"output"`
				}
				if json.Unmarshal(raw, &doc) != nil {
					continue
				}
				if hits := profilePR.FindStringSubmatch(strings.TrimSpace(doc.Output)); hits != nil {
					if num, e := strconv.Atoi(hits[1]); e == nil {
						found[sid] = map[string]any{"url": hits[0], "number": num}
					}
				}
			}
			return rows.Err()
		})
	}
	writeJSON(w, 200, map[string]any{"pull_requests": found, "scanned": ids})
}
