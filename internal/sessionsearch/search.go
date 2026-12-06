package sessionsearch

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"encoding/json"
	"strconv"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official session_search hidden sources (browse/search omit these).
var sessionSearchHiddenSources = map[string]bool{
	"kanban": true, "subagent": true, "tool": true,
}

const (
	sessionSearchReadMaxContent = 2000
	sessionSearchResumeHint     = "To resume one: `hermes --resume <session_id>`; it opens the latest continuation, " +
		"so any session_id from its lineage works."
	sessionSearchDBUnavailable = "Hermes can't open its session history right now: the session store is unavailable. " +
		"Start this profile's gateway (or run any command that opens the store) and try again."
)

func sessionSearchErr(msg string) string {
	return encodeJSON(map[string]any{"error": msg, "success": false})
}

func sessionSearchOK(payload map[string]any) string {
	out := map[string]any{"success": true}
	for k, v := range payload {
		out[k] = v
	}
	return encodeJSON(out)
}

func sessionSearchClampLimit(limit any, def, lo, hi int) int {
	n := def
	switch t := limit.(type) {
	case float64:
		n = int(t)
	case int:
		n = t
	case int64:
		n = int(t)
	case string:
		if t != "" {
			n = argInt(map[string]any{"limit": t}, "limit", def)
		}
	case nil:
		n = def
	default:
		n = def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// resolveSessionSearchDB picks the state.db path for the active or named profile.
func resolveSessionSearchDB(hermesHome string, profile string) (dbPath string, linkProfile string, errMsg string) {
	base := strings.TrimSpace(hermesHome)
	if base == "" {
		return "", "", sessionSearchDBUnavailable
	}
	profile = strings.TrimSpace(profile)
	linkProfile = profile
	if profile == "" {
		return store.DefaultPath(base), "", ""
	}
	canon, err := home.NormalizeProfileName(profile)
	if err != nil {
		return "", "", fmt.Sprintf("profile '%s': %v", profile, err)
	}
	root := home.RootForEnvHome(base, base)
	var dir string
	if canon == "default" {
		dir = root
	} else {
		dir = filepath.Join(root, "profiles", canon)
		if !home.NamedProfileIsLive(dir) {
			return "", "", fmt.Sprintf("profile '%s': Profile '%s' does not exist. Create it with: hermes profile create %s", profile, canon, canon)
		}
	}
	return store.DefaultPath(dir), canon, ""
}

func sessionLink(sessionID, profile string) string {
	profile = strings.TrimSpace(profile)
	if profile == "" || profile == "default" {
		return "@session:" + sessionID
	}
	return "@session:" + profile + "/" + sessionID
}

func clipSessionContent(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	// Prefer rune-safe cut near max.
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

func shapeSessionMessage(m store.Message, maxContent int) map[string]any {
	out := map[string]any{
		"id":        m.ID,
		"role":      m.Role,
		"content":   clipSessionContent(m.Content, maxContent),
		"timestamp": m.Timestamp,
	}
	if m.ToolName != "" {
		out["tool_name"] = m.ToolName
	}
	if m.ToolCallID != "" {
		out["tool_call_id"] = m.ToolCallID
	}
	return out
}

func openSessionSearchDB(path string) (*store.DB, string) {
	if !store.InitializedSessionStore(path) {
		return nil, sessionSearchDBUnavailable
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		return nil, sessionSearchDBUnavailable
	}
	return db, ""
}

// SessionSearch is the official session_search tool (browse / discover / read / scroll / search-in-session).
func Search(args map[string]any, hermesHome string) string {
	query := strings.TrimSpace(argString(args, "query", ""))
	sessionID := strings.TrimSpace(argString(args, "session_id", ""))
	profile := strings.TrimSpace(argString(args, "profile", ""))
	detail := strings.TrimSpace(strings.ToLower(argString(args, "detail", "adaptive")))
	if detail != "full" {
		detail = "adaptive"
	}
	sortRaw := strings.TrimSpace(strings.ToLower(argString(args, "sort", "")))
	var sortNorm string
	if sortRaw == "newest" || sortRaw == "oldest" {
		sortNorm = sortRaw
	}
	roleFilter := strings.TrimSpace(argString(args, "role_filter", ""))

	// @session:<profile>/<id> embed.
	if strings.Contains(sessionID, "/") {
		embProfile, embID, ok := strings.Cut(sessionID, "/")
		if ok && embID != "" {
			sessionID = embID
			if profile == "" && embProfile != "" {
				profile = embProfile
			}
		}
	}

	dbPath, linkProfile, errMsg := resolveSessionSearchDB(hermesHome, profile)
	if errMsg != "" {
		return sessionSearchErr(errMsg)
	}
	db, errMsg := openSessionSearchDB(dbPath)
	if errMsg != "" {
		return sessionSearchErr(errMsg)
	}
	defer db.Close()

	hasQuery := query != ""
	aroundRaw, hasAround := args["around_message_id"]
	if sessionID != "" && hasAround && aroundRaw != nil {
		aroundID := argInt(args, "around_message_id", 0)
		window := sessionSearchClampLimit(args["window"], 5, 1, 20)
		return sessionSearchScroll(db, sessionID, aroundID, window, linkProfile)
	}
	if sessionID != "" && !hasQuery {
		return sessionSearchRead(db, sessionID, linkProfile)
	}
	limit := sessionSearchClampLimit(args["limit"], 3, 1, 10)
	if !hasQuery {
		limit = sessionSearchClampLimit(args["limit"], 10, 1, 10)
		return sessionSearchBrowse(db, limit, linkProfile)
	}
	if sessionID != "" {
		return sessionSearchInSession(db, sessionID, query, roleFilter, limit, sortNorm, detail, linkProfile)
	}
	return sessionSearchDiscover(db, query, roleFilter, limit, sortNorm, detail, linkProfile, args)
}

func sessionSearchBrowse(db *store.DB, limit int, linkProfile string) string {
	entries, _, err := db.ListRich(store.ListOpts{All: true, Limit: limit + 30, Now: time.Now()})
	if err != nil {
		return sessionSearchErr("Failed to list recent sessions: " + err.Error())
	}
	results := make([]any, 0, limit)
	for _, e := range entries {
		if sessionSearchHiddenSources[e.Source] {
			continue
		}
		if e.MessageCount < 1 {
			continue
		}
		results = append(results, map[string]any{
			"session_id":    e.ID,
			"link":          sessionLink(e.ID, linkProfile),
			"title":         nullIfEmpty(e.Title),
			"source":        e.Source,
			"started_at":    e.StartedAt,
			"last_active":   e.LastActive,
			"message_count": e.MessageCount,
			"preview":       clipSessionContent(e.Preview, 240),
		})
		if len(results) >= limit {
			break
		}
	}
	return sessionSearchOK(map[string]any{
		"mode":    "browse",
		"results": results,
		"count":   len(results),
		"message": fmt.Sprintf("Showing %d most recent sessions. Pass a query= to search, or session_id+around_message_id to scroll. %s",
			len(results), sessionSearchResumeHint),
	})
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func sessionSearchDiscover(db *store.DB, query, roleFilter string, limit int, sort, detail, linkProfile string, args map[string]any) string {
	_ = roleFilter
	_ = sort
	_ = detail
	page, err := db.SearchDashboardSessions(store.DashboardSearchOpts{
		Query:          query,
		Limit:          limit,
		ExcludeSources: []string{"kanban", "subagent", "tool"},
		Profile:        linkProfile,
		Now:            float64(time.Now().UnixNano()) / 1e9,
	})
	if err != nil {
		return sessionSearchErr("Search failed: " + err.Error())
	}
	rawResults, _ := page.Get("results")
	list, _ := rawResults.([]any)
	if list == nil {
		list = []any{}
	}
	// exclude_session_ids (best-effort)
	exclude := map[string]bool{}
	if raw, ok := args["exclude_session_ids"]; ok {
		switch t := raw.(type) {
		case []any:
			for i, item := range t {
				if i >= 20 {
					break
				}
				exclude[strings.TrimSpace(fmt.Sprint(item))] = true
			}
		}
	}
	results := make([]any, 0, limit)
	for _, item := range list {
		m, ok := item.(*pyval.Map)
		if !ok || m == nil {
			continue
		}
		sid := strings.TrimSpace(pyval.Str(m.M["session_id"]))
		if sid == "" || exclude[sid] {
			continue
		}
		entry := map[string]any{
			"session_id":   sid,
			"link":         sessionLink(sid, linkProfile),
			"lineage_root": m.M["lineage_root"],
			"source":       m.M["source"],
			"model":        m.M["model"],
			"title":        m.M["title"],
			"snippet":      m.M["snippet"],
			"preview":      firstNonEmptyStr(m.M["_preview_raw"], m.M["snippet"]),
			"summary":      firstNonEmptyStr(m.M["snippet"], m.M["title"]),
			"when":         m.M["session_started"],
			"started_at":   m.M["session_started"],
			"last_active":  m.M["last_active"],
		}
		if mc, ok := m.M["message_count"]; ok {
			entry["message_count"] = mc
		}
		// Adaptive: hydrate top result with bookend messages.
		if (detail == "adaptive" && len(results) == 0) || detail == "full" {
			if msgs, err := db.ListMessages(sid); err == nil && len(msgs) > 0 {
				head, tail := 3, 2
				shaped := make([]any, 0, head+tail+1)
				for i, msg := range msgs {
					if i < head || i >= len(msgs)-tail {
						shaped = append(shaped, shapeSessionMessage(msg, sessionSearchReadMaxContent))
					}
				}
				entry["messages"] = shaped
				if len(msgs) > 0 {
					entry["match_message_id"] = msgs[0].ID
					for _, msg := range msgs {
						if strings.Contains(strings.ToLower(msg.Content), strings.ToLower(query)) {
							entry["match_message_id"] = msg.ID
							break
						}
					}
				}
			}
		}
		results = append(results, entry)
		if len(results) >= limit {
			break
		}
	}
	return sessionSearchOK(map[string]any{
		"mode":    "search",
		"query":   query,
		"results": results,
		"count":   len(results),
		"message": "Pass session_id+around_message_id=match_message_id to scroll. " + sessionSearchResumeHint,
	})
}

func firstNonEmptyStr(vals ...any) string {
	for _, v := range vals {
		s := strings.TrimSpace(pyval.Str(v))
		if s != "" && s != "<nil>" {
			return s
		}
	}
	return ""
}

func sessionSearchRead(db *store.DB, sessionID, linkProfile string) string {
	sess, ok, err := db.GetSession(sessionID)
	if err != nil {
		return sessionSearchErr("failed to load session: " + err.Error())
	}
	if !ok {
		hint := ""
		if linkProfile == "" {
			hint = " If this id came from another profile, pass profile= or use @session:<profile>/<id>."
		}
		return sessionSearchErr(fmt.Sprintf("session_id not found: %s.%s", sessionID, hint))
	}
	msgs, err := db.ListMessages(sessionID)
	if err != nil {
		return sessionSearchErr("failed to load session: " + err.Error())
	}
	const head, tail = 20, 10
	shaped := make([]any, 0, len(msgs))
	for _, m := range msgs {
		shaped = append(shaped, shapeSessionMessage(m, sessionSearchReadMaxContent))
	}
	total := len(shaped)
	truncated := total > head+tail
	outMsgs := shaped
	payload := map[string]any{
		"mode":       "read",
		"session_id": sessionID,
		"link":       sessionLink(sessionID, linkProfile),
		"session_meta": map[string]any{
			"when":   sess.StartedAt,
			"source": sess.Source,
			"model":  sess.Model,
			"title":  nullIfEmpty(sess.Title),
		},
		"message_count": total,
		"truncated":     truncated,
	}
	if truncated {
		outMsgs = append([]any{}, shaped[:head]...)
		outMsgs = append(outMsgs, shaped[total-tail:]...)
		payload["message"] = fmt.Sprintf("Session has %d messages; showing first %d + last %d. Pass around_message_id (any id above) to scroll the middle.", total, head, tail)
	}
	payload["messages"] = outMsgs
	return sessionSearchOK(payload)
}

func sessionSearchScroll(db *store.DB, sessionID string, aroundID, window int, linkProfile string) string {
	if aroundID <= 0 {
		return sessionSearchErr("around_message_id must be a positive message id")
	}
	sess, ok, err := db.GetSession(sessionID)
	if err != nil {
		return sessionSearchErr("failed to load session: " + err.Error())
	}
	if !ok {
		return sessionSearchErr(fmt.Sprintf("session_id not found: %s", sessionID))
	}
	msgs, err := db.ListMessages(sessionID)
	if err != nil {
		return sessionSearchErr("failed to load session: " + err.Error())
	}
	idx := -1
	for i, m := range msgs {
		if m.ID == int64(aroundID) {
			idx = i
			break
		}
	}
	// Snap to nearest when id is missing (official behaviour).
	if idx < 0 {
		bestDist := int64(1 << 62)
		for i, m := range msgs {
			d := m.ID - int64(aroundID)
			if d < 0 {
				d = -d
			}
			if d < bestDist {
				bestDist = d
				idx = i
			}
		}
	}
	if idx < 0 {
		return sessionSearchErr(fmt.Sprintf("around_message_id %d not found in session %s", aroundID, sessionID))
	}
	lo := idx - window
	if lo < 0 {
		lo = 0
	}
	hi := idx + window + 1
	if hi > len(msgs) {
		hi = len(msgs)
	}
	windowMsgs := make([]any, 0, hi-lo)
	for _, m := range msgs[lo:hi] {
		maxC := 8000
		if m.Role == "tool" {
			maxC = 1500
		}
		windowMsgs = append(windowMsgs, shapeSessionMessage(m, maxC))
	}
	_ = sess
	return sessionSearchOK(map[string]any{
		"mode":              "scroll",
		"session_id":        sessionID,
		"link":              sessionLink(sessionID, linkProfile),
		"around_message_id": msgs[idx].ID,
		"window":            window,
		"messages":          windowMsgs,
		"has_older":         lo > 0,
		"has_newer":         hi < len(msgs),
	})
}

func sessionSearchInSession(db *store.DB, sessionID, query, roleFilter string, limit int, sort, detail, linkProfile string) string {
	_ = sort
	_ = detail
	sess, ok, err := db.GetSession(sessionID)
	if err != nil {
		return sessionSearchErr("failed to load session: " + err.Error())
	}
	if !ok {
		return sessionSearchErr(fmt.Sprintf("session_id not found: %s", sessionID))
	}
	lineage := db.ResumeLineageIDs(sessionID)
	if len(lineage) == 0 {
		lineage = []string{sessionID}
	}
	roles := map[string]bool{}
	if roleFilter != "" {
		for _, r := range strings.Split(roleFilter, ",") {
			r = strings.TrimSpace(r)
			if r != "" {
				roles[r] = true
			}
		}
	} else {
		roles["user"] = true
		roles["assistant"] = true
	}
	qLower := strings.ToLower(query)
	hits := make([]any, 0, limit)
	for _, sid := range lineage {
		msgs, err := db.ListMessages(sid)
		if err != nil {
			continue
		}
		for _, m := range msgs {
			if !roles[m.Role] {
				continue
			}
			if !strings.Contains(strings.ToLower(m.Content), qLower) {
				continue
			}
			hits = append(hits, map[string]any{
				"session_id":       sid,
				"link":             sessionLink(sid, linkProfile),
				"match_message_id": m.ID,
				"role":             m.Role,
				"snippet":          clipSessionContent(m.Content, 400),
				"timestamp":        m.Timestamp,
			})
			if len(hits) >= limit {
				break
			}
		}
		if len(hits) >= limit {
			break
		}
	}
	_ = sess
	return sessionSearchOK(map[string]any{
		"mode":       "search_in_session",
		"query":      query,
		"session_id": sessionID,
		"results":    hits,
		"count":      len(hits),
		"message":    "Pass session_id+around_message_id=match_message_id to scroll around a hit.",
	})
}

func encodeJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	var out strings.Builder
	inStr, esc := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out.WriteByte(c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out.WriteByte(c)
			continue
		}
		if c == ':' {
			out.WriteString(": ")
			continue
		}
		if c == ',' {
			out.WriteString(", ")
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

func argString(args map[string]any, key, def string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func argInt(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil {
			return def
		}
		return n
	default:
		return def
	}
}
