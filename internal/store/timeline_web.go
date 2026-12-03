package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official synthetic-prompt typography (persistence.sqlite.conversation._store.timeline).
var syntheticPrompt = regexp.MustCompile(`(?i)^\s*(?:\[IMPORTANT: Background process |\[ASYNC (?:DELEGATION )?(?:BATCH )?COMPLETE\b|A background fan-out of \d+ subagent\(s\) you dispatched earlier has finished\.|A background subagent you dispatched earlier has finished\.)`)

const (
	compressionContinuationUserContent       = "Continue from the compressed conversation context above. This marker exists because no human user turn was available."
	legacyCompressionContinuationUserContent = "Continue from the compressed conversation context above. This marker exists because the compacted transcript contained no preserved user turn."
	timelinePreviewMax                       = 120
)

// DashboardTimelineOpts is official GET /api/sessions/{id}/timeline paging.
type DashboardTimelineOpts struct {
	Limit      int
	AfterRowID int64
	Profile    string
}

// GetDashboardSessionTimeline is official GET /api/sessions/{id}/timeline typography:
// exact session ids only (never prefix guesses), then the resume tip, then
// prompt metadata for the DISPLAY set (active or compacted, never rewind).
// Entries are human-authored previews only. Durable jump addresses use the
// first physical row id of a logical turn as the cursor (sort_id).
func (db *DB) GetDashboardSessionTimeline(ref string, opts DashboardTimelineOpts) (*pyval.Map, bool, error) {
	sid, ok, err := db.resolveTimelineSessionID(ref, opts.Profile)
	if err != nil || !ok {
		return nil, ok, err
	}
	entries, total, err := db.readSessionTimeline(sid, opts)
	if err != nil {
		return nil, false, err
	}
	hasMore := int64(len(entries)) > int64(opts.Limit)
	if int(len(entries)) > opts.Limit {
		entries = entries[:opts.Limit]
	}
	out := pyval.NewMap()
	out.Set("session_id", sid)
	profile := opts.Profile
	if profile == "" {
		profile = DashboardDefaultProfile
	}
	out.Set("profile", profile)
	rows := make([]any, 0, len(entries))
	for _, e := range entries {
		row := pyval.NewMap()
		row.Set("row_id", e.rowID)
		row.Set("preview", e.preview)
		row.Set("timestamp", e.timestamp)
		rows = append(rows, row)
	}
	out.Set("entries", rows)
	pag := pyval.NewMap()
	pag.Set("limit", int64(opts.Limit))
	pag.Set("after_row_id", opts.AfterRowID)
	pag.Set("returned", int64(len(rows)))
	pag.Set("total", total)
	pag.Set("has_more", hasMore)
	if hasMore && len(entries) > 0 {
		pag.Set("next_cursor", entries[len(entries)-1].sortID)
	} else {
		pag.Set("next_cursor", nil)
	}
	out.Set("pagination", pag)
	return out, true, nil
}

func (db *DB) resolveTimelineSessionID(ref, owner string) (string, bool, error) {
	if ref == "" {
		return "", false, nil
	}
	if owner == "" {
		owner = DashboardDefaultProfile
	}
	ok, err := db.timelineOwned(ref, owner)
	if err != nil || !ok {
		return "", ok, err
	}
	sid := db.ResolveResumeTarget(ref)
	if sid != ref {
		ok, err = db.timelineOwned(sid, owner)
		if err != nil || !ok {
			return "", ok, err
		}
	}
	return sid, true, nil
}

func (db *DB) timelineOwned(id, owner string) (bool, error) {
	var profile sql.NullString
	err := db.SQL.QueryRow(`SELECT profile_name FROM sessions WHERE id = ?`, id).Scan(&profile)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !profile.Valid || profile.String == "" || profile.String == owner {
		return true, nil
	}
	return false, nil
}

type timelineEntry struct {
	rowID     int64
	sortID    int64
	preview   string
	timestamp float64
	active    int
	ident     string
}

func (db *DB) readSessionTimeline(sessionID string, opts DashboardTimelineOpts) ([]timelineEntry, int64, error) {
	rows, err := db.SQL.Query(`
SELECT id, content, timestamp,
       COALESCE(display_kind, ''), COALESCE(display_metadata, ''),
       COALESCE(_compressed_summary, 0), COALESCE(active, 1), COALESCE(compacted, 0)
FROM messages
WHERE session_id = ?
  AND role = 'user'
  AND (active = 1 OR compacted = 1)
  AND COALESCE(json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END, '$.model_only'), 0) = 0
ORDER BY id`, sessionID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var cands []timelineEntry
	for rows.Next() {
		var id int64
		var content sql.NullString
		var ts float64
		var kind, meta string
		var compressed, active, compacted int
		if err := rows.Scan(&id, &content, &ts, &kind, &meta, &compressed, &active, &compacted); err != nil {
			return nil, 0, err
		}
		_ = compacted
		m := Message{
			ID:                id,
			SessionID:         sessionID,
			Role:              "user",
			Content:           content.String,
			Timestamp:         ts,
			DisplayKind:       kind,
			DisplayMetadata:   meta,
			CompressedSummary: compressed != 0,
			Active:            active != 0,
			Compacted:         compacted != 0,
		}
		preview, ident := timelinePreview(m)
		if preview == "" {
			continue
		}
		cands = append(cands, timelineEntry{
			rowID: id, preview: preview, timestamp: ts, active: active, ident: ident,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	// Official legacy display identity: one representative per logical turn
	// (live preferred, then newest), sort_id is the first physical row id.
	type group struct {
		first  int64
		chosen timelineEntry
	}
	seen := map[string]*group{}
	var order []string
	for _, c := range cands {
		g, ok := seen[c.ident]
		if !ok {
			g = &group{first: c.rowID, chosen: c}
			seen[c.ident] = g
			order = append(order, c.ident)
			continue
		}
		if c.rowID < g.first {
			g.first = c.rowID
		}
		if c.active > g.chosen.active || (c.active == g.chosen.active && c.rowID > g.chosen.rowID) {
			g.chosen = c
		}
	}
	var eligible []timelineEntry
	for _, key := range order {
		g := seen[key]
		e := g.chosen
		e.sortID = g.first
		eligible = append(eligible, e)
	}
	// Keep chronological sort_id order (group insertion is first-id order).
	total := int64(len(eligible))
	var page []timelineEntry
	for _, e := range eligible {
		if e.sortID > opts.AfterRowID {
			page = append(page, e)
		}
	}
	return page, total, nil
}

func timelinePreview(m Message) (preview, ident string) {
	contentVal := decodeMessageContent(m.Content)
	flat := flattenTimelineContent(contentVal)
	m.Content = flat
	text := ""
	if isContextSummaryMessage(m) {
		live, ok := stripContextSummaryHandoff(m.Content)
		if !ok || isBlankUserContent(live) {
			return "", ""
		}
		kind := strings.TrimSpace(m.DisplayKind)
		if kind != "" && kind != "hidden" {
			return "", ""
		}
		text = live
	} else if kind := strings.TrimSpace(m.DisplayKind); kind != "" && kind != steerDisplayKind {
		return "", ""
	} else {
		text = m.Content
	}
	trimmed := strings.TrimSpace(text)
	switch trimmed {
	case compressionContinuationUserContent, legacyCompressionContinuationUserContent:
		return "", ""
	}
	ident = fmt.Sprintf("%s\x00%g", text, m.Timestamp)
	text = strings.Join(strings.Fields(text), " ")
	if text == "" || syntheticPrompt.MatchString(text) {
		return "", ""
	}
	if utf8.RuneCountInString(text) > timelinePreviewMax {
		runes := []rune(text)
		text = strings.TrimRightFunc(string(runes[:timelinePreviewMax-1]), unicode.IsSpace) + "…"
	}
	return text, ident
}

func flattenTimelineContent(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		var parts []string
		for _, p := range x {
			switch t := p.(type) {
			case string:
				parts = append(parts, t)
			case *pyval.Map:
				if text, ok := t.Get("text"); ok {
					if s, ok := text.(string); ok {
						parts = append(parts, s)
					}
				}
			case map[string]any:
				if s, ok := t["text"].(string); ok {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, " ")
	default:
		return fmt.Sprint(v)
	}
}
