package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	// Official search_sessions typography.
	DashboardSearchDefaultLimit = 20
	DashboardSearchMaxLimit     = 100
	maxFTS5QueryChars           = 2048
)

var (
	quotedPhraseRe = regexp.MustCompile(`"[^"]*"`)
	ftsSpecialRe   = regexp.MustCompile(`[+\{\}():"^@/#&|~\[\]<>,;!?$=\\']`)
	searchTokenRe  = regexp.MustCompile(`"[^"]*"|\S+`)
	dottedTermRe   = regexp.MustCompile(`\b(\w+(?:[._-]\w+)+)\b`)
	leadingOpRe    = regexp.MustCompile(`(?i)^(AND|OR|NOT)\b\s*`)
	trailingOpRe   = regexp.MustCompile(`(?i)\s+(AND|OR|NOT)\s*$`)
	starRunRe      = regexp.MustCompile(`\*+`)
	leadingStarRe  = regexp.MustCompile(`(^|\s)\*`)
)

// DashboardSearchOpts is official GET /api/sessions/search filters.
type DashboardSearchOpts struct {
	Query          string
	Limit          int
	Source         string
	Sources        []string
	ExcludeSources []string
	Profile        string
	Now            float64
}

// SearchDashboardSessions is official GET /api/sessions/search typography for
// the process home. Empty Query is handled by the HTTP handler (no store
// open). ID matches run first, then FTS5 message hits, then a title
// supplement; results are deduped by compression lineage. Full official CJK /
// trigram / OR-relaxed / unindexed-gap FTS routes stay leftover.
func (db *DB) SearchDashboardSessions(opts DashboardSearchOpts) (*pyval.Map, error) {
	limit := officialSearchLimit(opts.Limit)
	include := includeSources(opts.Source, opts.Sources)
	exclude := opts.ExcludeSources
	profile := opts.Profile
	if profile == "" {
		profile = DashboardDefaultProfile
	}
	now := opts.Now

	seen := pyval.NewMap() // used as ordered dict: key=root, value=payload
	add := func(rawSID string, payload *pyval.Map) {
		if rawSID == "" || len(seen.Keys) >= limit {
			return
		}
		root := db.compressionRoot(rawSID)
		if _, ok := seen.Get(root); ok {
			return
		}
		sid := db.lineageTip(rawSID)
		payload.Set("session_id", sid)
		payload.Set("lineage_root", root)
		payload.Set("profile", profile)
		payload.Set("is_default_profile", profile == DashboardDefaultProfile)
		if sum, ok, err := db.searchSummary(sid, now); err == nil && ok {
			for _, k := range sum.Keys {
				payload.Set(k, sum.M[k])
			}
		} else {
			payload.Set("id", sid)
		}
		seen.Set(root, payload)
	}

	for _, hit := range db.searchSessionsByID(opts.Query, limit, include, exclude) {
		add(hit.id, hitPayload(hit.snippet, nil, hit.source, hit.model, hit.startedAt, hit.lastActive, true))
	}
	if len(seen.Keys) < limit {
		ftsLimit := limit * 5
		if ftsLimit < 50 {
			ftsLimit = 50
		}
		for _, hit := range db.searchMessagesFTS(prefixSearchQuery(opts.Query), include, exclude, ftsLimit) {
			if len(seen.Keys) >= limit {
				break
			}
			add(hit.id, hitPayload(hit.snippet, hit.role, hit.source, hit.model, hit.startedAt, nil, false))
		}
	}
	if len(seen.Keys) < limit {
		for _, hit := range db.searchSessionsByTitle(opts.Query, limit, include, exclude) {
			if len(seen.Keys) >= limit {
				break
			}
			snip := hit.snippet
			if strings.TrimSpace(snip) == "" {
				snip = "Session title matched: " + strings.TrimSpace(opts.Query)
			}
			add(hit.id, hitPayload(snip, nil, hit.source, hit.model, hit.startedAt, hit.lastActive, true))
		}
	}

	out := pyval.NewMap()
	results := make([]any, 0, len(seen.Keys))
	for _, k := range seen.Keys {
		results = append(results, seen.M[k])
	}
	out.Set("results", results)
	return out, nil
}

func officialSearchLimit(limit int) int {
	if limit == 0 {
		limit = DashboardSearchDefaultLimit
	}
	if limit < 1 {
		return 1
	}
	if limit > DashboardSearchMaxLimit {
		return DashboardSearchMaxLimit
	}
	return limit
}

func includeSources(source string, sources []string) []string {
	if source != "" {
		return []string{source}
	}
	if len(sources) > 0 {
		return sources
	}
	return nil
}

// CSVList is official _csv: split a comma-separated query param.
func CSVList(value string) []string {
	var out []string
	for _, p := range strings.Split(value, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type searchHit struct {
	id, snippet, source, model string
	role                       any
	startedAt                  any
	lastActive                 any
}

func hitPayload(snippet string, role any, source, model string, sessionStarted, lastActive any, hasLastActive bool) *pyval.Map {
	m := pyval.NewMap()
	m.Set("snippet", snippet)
	m.Set("role", role)
	m.Set("source", source)
	m.Set("model", model)
	m.Set("session_started", sessionStarted)
	if hasLastActive {
		m.Set("last_active", lastActive)
	} else {
		m.Set("last_active", nil)
	}
	return m
}

func dashboardSearchWhere(include, exclude []string) ([]string, []any) {
	where := []string{
		"(s.parent_session_id IS NULL OR " + listableChildSQL + ")",
		"s.hidden = 0",
	}
	var args []any
	if len(include) > 0 {
		ph := strings.Repeat("?,", len(include))
		where = append(where, "s.source IN ("+ph[:len(ph)-1]+")")
		for _, s := range include {
			args = append(args, s)
		}
	}
	if len(exclude) > 0 {
		ph := strings.Repeat("?,", len(exclude))
		where = append(where, "s.source NOT IN ("+ph[:len(ph)-1]+")")
		for _, s := range exclude {
			args = append(args, s)
		}
	}
	return where, args
}

const searchLastActiveSQL = `COALESCE(
		(SELECT MAX(_v.v) FROM (
			SELECT s.last_activity_at AS v
			UNION ALL
			SELECT MAX(m.timestamp) FROM messages m
			 WHERE m.session_id = s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
		) _v WHERE _v.v BETWEEN 0 AND 4200000000.0),
		CASE WHEN s.started_at BETWEEN 0 AND 4200000000.0 THEN s.started_at END
	)`

const searchPreviewSQL = `COALESCE((SELECT SUBSTR(LTRIM(m.content), 1, 63) FROM messages m
		WHERE m.session_id = s.id AND m.role = 'user' AND m.content IS NOT NULL
		  AND COALESCE(m.display_kind, '') <> 'hidden'
		ORDER BY m.timestamp, m.id LIMIT 1), '')`

func (db *DB) searchSessionsByID(query string, limit int, include, exclude []string) []searchHit {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" || limit <= 0 {
		return nil
	}
	where, args := dashboardSearchWhere(include, exclude)
	where = append(where, "LOWER(s.id) LIKE ? ESCAPE '\\'")
	args = append(args, "%"+escapeLike(needle)+"%")
	fetch := limit * 4
	if fetch < limit {
		fetch = limit
	}
	q := `SELECT s.id, s.source, s.model, s.started_at, ` + searchLastActiveSQL + ` AS last_active, ` + searchPreviewSQL + ` AS _preview_raw
		FROM sessions s WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY last_active DESC, s.started_at DESC, s.id DESC LIMIT ?`
	args = append(args, fetch)
	rows, err := db.SQL.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var cands []searchHit
	for rows.Next() {
		var h searchHit
		var model, preview sql.NullString
		var started, last sql.NullFloat64
		if err := rows.Scan(&h.id, &h.source, &model, &started, &last, &preview); err != nil {
			return nil
		}
		h.model = model.String
		if started.Valid {
			h.startedAt = started.Float64
		}
		if last.Valid {
			h.lastActive = last.Float64
		}
		h.snippet = strings.TrimSpace(shapeDashboardPreview(preview.String))
		if h.snippet == "" {
			h.snippet = "Session ID: " + h.id
		}
		cands = append(cands, h)
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	score := func(id string) int {
		low := strings.ToLower(id)
		if low == needle {
			return 0
		}
		if strings.HasPrefix(low, needle) {
			return 1
		}
		return 2
	}
	// Stable sort by score then original recency order.
	idx := make([]int, len(cands))
	for i := range idx {
		idx[i] = i
	}
	for i := 0; i < len(idx); i++ {
		for j := i + 1; j < len(idx); j++ {
			si, sj := score(cands[idx[i]].id), score(cands[idx[j]].id)
			if sj < si || (sj == si && idx[j] < idx[i]) {
				idx[i], idx[j] = idx[j], idx[i]
			}
		}
	}
	out := make([]searchHit, 0, limit)
	for _, i := range idx {
		out = append(out, cands[i])
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (db *DB) searchSessionsByTitle(query string, limit int, include, exclude []string) []searchHit {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" || limit <= 0 {
		return nil
	}
	where, args := dashboardSearchWhere(include, exclude)
	where = append(where, "LOWER(COALESCE(s.title, '')) LIKE ? ESCAPE '\\'")
	args = append(args, "%"+escapeLike(needle)+"%")
	q := `SELECT s.id, s.source, s.model, s.started_at, ` + searchLastActiveSQL + ` AS last_active, ` + searchPreviewSQL + ` AS _preview_raw, s.title
		FROM sessions s WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY last_active DESC, s.started_at DESC, s.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := db.SQL.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []searchHit
	for rows.Next() {
		var h searchHit
		var model, preview, title sql.NullString
		var started, last sql.NullFloat64
		if err := rows.Scan(&h.id, &h.source, &model, &started, &last, &preview, &title); err != nil {
			return nil
		}
		h.model = model.String
		if started.Valid {
			h.startedAt = started.Float64
		}
		if last.Valid {
			h.lastActive = last.Float64
		}
		h.snippet = strings.TrimSpace(shapeDashboardPreview(preview.String))
		out = append(out, h)
	}
	return out
}

func (db *DB) searchMessagesFTS(query string, include, exclude []string, limit int) []searchHit {
	q := sanitizeFTS5Query(query)
	if q == "" || limit <= 0 {
		return nil
	}
	where := []string{"messages_fts MATCH ?", "(m.active = 1 OR m.compacted = 1)", "COALESCE(m.display_kind, '') <> 'hidden'"}
	args := []any{q}
	if len(include) > 0 {
		ph := strings.Repeat("?,", len(include))
		where = append(where, "s.source IN ("+ph[:len(ph)-1]+")")
		for _, s := range include {
			args = append(args, s)
		}
	}
	if len(exclude) > 0 {
		ph := strings.Repeat("?,", len(exclude))
		where = append(where, "s.source NOT IN ("+ph[:len(ph)-1]+")")
		for _, s := range exclude {
			args = append(args, s)
		}
	}
	sqlText := `
		SELECT m.session_id, m.role, snippet(messages_fts, -1, '>>>', '<<<', '...', 40) AS snippet,
		       s.source, s.model, s.started_at AS session_started
		FROM messages_fts
		JOIN messages m ON m.id = messages_fts.rowid
		JOIN sessions s ON s.id = m.session_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY rank
		LIMIT ?`
	args = append(args, limit)
	rows, err := db.SQL.Query(sqlText, args...)
	if err != nil {
		return nil // official FTS syntax / missing index: no content hits
	}
	defer rows.Close()
	var out []searchHit
	for rows.Next() {
		var h searchHit
		var role, snippet, source, model sql.NullString
		var started sql.NullFloat64
		if err := rows.Scan(&h.id, &role, &snippet, &source, &model, &started); err != nil {
			return out
		}
		if role.Valid {
			h.role = role.String
		}
		h.snippet = snippet.String
		h.source = source.String
		h.model = model.String
		if started.Valid {
			h.startedAt = started.Float64
		}
		out = append(out, h)
	}
	return out
}

func prefixSearchQuery(q string) string {
	q = strings.TrimSpace(q)
	toks := searchTokenRe.FindAllString(q, -1)
	for i, tok := range toks {
		if strings.HasPrefix(tok, `"`) || strings.HasSuffix(tok, "*") {
			continue
		}
		toks[i] = tok + "*"
	}
	return strings.Join(toks, " ")
}

func sanitizeFTS5Query(query string) string {
	if len(query) > maxFTS5QueryChars {
		query = query[:maxFTS5QueryChars]
	}
	var held []string
	sanitized := quotedPhraseRe.ReplaceAllStringFunc(query, func(m string) string {
		held = append(held, m)
		return fmt.Sprintf("\x00Q%d\x00", len(held)-1)
	})
	sanitized = strings.ReplaceAll(sanitized, `"`, " ")
	sanitized = ftsSpecialRe.ReplaceAllString(sanitized, " ")
	if strings.Contains(sanitized, "%") && !containsCJK(sanitized) {
		sanitized = strings.ReplaceAll(sanitized, "%", " ")
	}
	sanitized = starRunRe.ReplaceAllString(sanitized, "*")
	sanitized = leadingStarRe.ReplaceAllString(sanitized, "$1")
	sanitized = strings.TrimSpace(sanitized)
	sanitized = leadingOpRe.ReplaceAllString(sanitized, "")
	sanitized = trailingOpRe.ReplaceAllString(sanitized, "")
	sanitized = dottedTermRe.ReplaceAllString(sanitized, `"$1"`)
	for i, q := range held {
		sanitized = strings.ReplaceAll(sanitized, fmt.Sprintf("\x00Q%d\x00", i), q)
	}
	return strings.TrimSpace(sanitized)
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana) {
			return true
		}
	}
	return false
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

type sessEdge struct {
	id, parent, endReason, modelConfig string
	startedAt, endedAt                 sql.NullFloat64
}

func (db *DB) loadSessEdge(id string) (sessEdge, bool) {
	var e sessEdge
	var parent, reason, mc sql.NullString
	err := db.SQL.QueryRow(`SELECT id, parent_session_id, end_reason, started_at, ended_at, COALESCE(model_config, '')
		FROM sessions WHERE id = ?`, id).Scan(&e.id, &parent, &reason, &e.startedAt, &e.endedAt, &mc)
	if err != nil {
		return sessEdge{}, false
	}
	e.parent = parent.String
	e.endReason = reason.String
	e.modelConfig = mc.String
	return e, true
}

func isCompressionEdge(child, parent sessEdge) bool {
	if parent.endReason != "compression" || !parent.endedAt.Valid || !child.startedAt.Valid {
		return false
	}
	return child.startedAt.Float64 >= parent.endedAt.Float64
}

func (db *DB) compressionRoot(sessionID string) string {
	chain := []string{}
	seen := map[string]bool{}
	cur, root := sessionID, sessionID
	for cur != "" && !seen[cur] {
		seen[cur] = true
		chain = append(chain, cur)
		s, ok := db.loadSessEdge(cur)
		if !ok || s.parent == "" {
			root = cur
			break
		}
		p, pok := db.loadSessEdge(s.parent)
		if !pok || !isCompressionEdge(s, p) {
			root = cur
			break
		}
		cur = s.parent
	}
	return root
}

func (db *DB) lineageTip(sessionID string) string {
	cur := sessionID
	seen := map[string]bool{}
	for i := 0; i < 64; i++ {
		if seen[cur] {
			break
		}
		seen[cur] = true
		var child sql.NullString
		err := db.SQL.QueryRow(`
			SELECT c.id FROM sessions c
			JOIN sessions p ON c.parent_session_id = p.id
			WHERE p.id = ? AND p.end_reason = 'compression'
			  AND json_extract(COALESCE(c.model_config, '{}'), '$._branched_from') IS NULL
			  AND json_extract(COALESCE(c.model_config, '{}'), '$._delegate_from') IS NULL
			  AND COALESCE(c.source, '') != 'tool'
			ORDER BY c.started_at DESC, c.id DESC LIMIT 1`, cur).Scan(&child)
		if err != nil || !child.Valid || child.String == "" {
			break
		}
		cur = child.String
	}
	return cur
}

func (db *DB) searchSummary(id string, now float64) (*pyval.Map, bool, error) {
	q := `SELECT s.id, s.source, s.model, s.title, s.started_at, s.ended_at, s.parent_session_id,
		COALESCE(s.message_count, 0), COALESCE(s.tool_call_count, 0),
		COALESCE(s.input_tokens, 0), COALESCE(s.output_tokens, 0),
		COALESCE(s.archived, 0), ` + searchLastActiveSQL + ` AS last_active, ` + searchPreviewSQL + ` AS _preview_raw
		FROM sessions s WHERE s.id = ?`
	var sid, source string
	var model, title, parent sql.NullString
	var started sql.NullFloat64
	var ended sql.NullFloat64
	var msgs, tools, inTok, outTok, archived int64
	var last sql.NullFloat64
	var preview sql.NullString
	err := db.SQL.QueryRow(q, id).Scan(&sid, &source, &model, &title, &started, &ended, &parent,
		&msgs, &tools, &inTok, &outTok, &archived, &last, &preview)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var lastActive any
	if last.Valid {
		lastActive = last.Float64
	} else if started.Valid {
		lastActive = started.Float64
	}
	var startedAt any
	if started.Valid {
		startedAt = started.Float64
	}
	var endedAt any
	if ended.Valid {
		endedAt = ended.Float64
	}
	isActive := !ended.Valid
	if isActive {
		active, ok := asFloat(lastActive)
		isActive = ok && (now-active) < DashboardActiveWindowS
	}
	prev := strings.TrimSpace(shapeDashboardPreview(preview.String))
	var previewVal any
	if prev != "" {
		previewVal = prev
	}
	var parentVal any
	if parent.Valid && parent.String != "" {
		parentVal = parent.String
	}
	m := pyval.NewMap()
	m.Set("id", sid)
	m.Set("source", source)
	m.Set("model", model.String)
	var titleVal any
	if title.Valid {
		titleVal = title.String
	}
	m.Set("title", titleVal)
	m.Set("started_at", startedAt)
	m.Set("ended_at", endedAt)
	m.Set("last_active", lastActive)
	m.Set("is_active", isActive)
	m.Set("message_count", msgs)
	m.Set("tool_call_count", tools)
	m.Set("input_tokens", inTok)
	m.Set("output_tokens", outTok)
	m.Set("preview", previewVal)
	m.Set("parent_session_id", parentVal)
	m.Set("archived", archived != 0)
	return m, true, nil
}
