package store

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// PromptNotFound is official GET /api/sessions/{id}/messages/around typography
// when the row is not a display-history human prompt.
const PromptNotFound = "Prompt not found"

const contentRefusedDisplayKind = "content_refused"

// GetDashboardPromptPage is official GET /api/sessions/{id}/messages/around:
// exact session ids only (same resolve as /timeline), then a bounded DISPLAY
// page starting at that timeline prompt's representative row_id. A missing
// store is handled by the HTTP layer (503). Session writes stay unimplemented.
// Returns foundSession=false for official "Session not found", and
// foundPrompt=false for official "Prompt not found".
func (db *DB) GetDashboardPromptPage(ref string, rowID int64, limit int, profile string) (page *pyval.Map, foundSession, foundPrompt bool, err error) {
	sid, ok, err := db.resolveTimelineSessionID(ref, profile)
	if err != nil || !ok {
		return nil, ok, false, err
	}
	ok, err = db.timelinePromptAnchor(sid, rowID)
	if err != nil || !ok {
		return nil, true, false, err
	}
	reps, err := db.loadDisplaySetReadOnly(sid)
	if err != nil {
		return nil, true, false, err
	}
	start := -1
	for i, m := range reps {
		if m.ID == rowID {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, true, false, nil
	}
	end := start + limit
	if end > len(reps) {
		end = len(reps)
	}
	pageRows := reps[start:end]
	ids := make([]int64, len(pageRows))
	for i, m := range pageRows {
		ids[i] = m.ID
	}
	wires, err := db.wireMessagesByIDs(ids)
	if err != nil {
		return nil, true, false, err
	}
	msgs := make([]any, 0, len(wires))
	for _, w := range wires {
		projectAroundDisplay(w)
		msgs = append(msgs, w)
	}
	if profile == "" {
		profile = DashboardDefaultProfile
	}
	out := pyval.NewMap()
	out.Set("session_id", sid)
	out.Set("profile", profile)
	out.Set("messages", msgs)
	pag := pyval.NewMap()
	pag.Set("row_id", rowID)
	pag.Set("limit", int64(limit))
	pag.Set("returned", int64(len(msgs)))
	pag.Set("order", "oldest")
	pag.Set("offset", int64(start))
	pag.Set("total", int64(len(reps)))
	pag.Set("has_older", start > 0)
	pag.Set("has_newer", end < len(reps))
	out.Set("pagination", pag)
	return out, true, true, nil
}

func (db *DB) timelinePromptAnchor(sessionID string, rowID int64) (bool, error) {
	var content, kind, meta sql.NullString
	var summary int
	err := db.SQL.QueryRow(`
		SELECT content, display_kind, _compressed_summary, display_metadata
		FROM messages
		WHERE session_id = ? AND id = ? AND role = 'user' AND (active = 1 OR compacted = 1)`,
		sessionID, rowID).Scan(&content, &kind, &summary, &meta)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m := Message{
		Role:              "user",
		Content:           content.String,
		DisplayKind:       kind.String,
		DisplayMetadata:   meta.String,
		CompressedSummary: summary != 0,
	}
	preview, _ := timelinePreview(m)
	return preview != "", nil
}

// loadDisplaySetReadOnly is official around display_rows typography without
// writing display_order (a GET on a read-only store must not backfill).
func (db *DB) loadDisplaySetReadOnly(sessionID string) ([]Message, error) {
	rows, err := db.SQL.Query(`
SELECT id, session_id, role, content, timestamp, tool_call_id, tool_name, tool_calls,
       COALESCE(display_kind, ''), COALESCE(display_metadata, ''),
       COALESCE(_compressed_summary, 0), COALESCE(active, 1), COALESCE(compacted, 0),
       COALESCE(message_uid, ''), COALESCE(absorbed_message_uids, ''), display_order, display_identity
FROM messages
WHERE session_id = ?
  AND (active = 1 OR compacted = 1)
  AND COALESCE(json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END, '$.model_only'), 0) = 0
ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []Message
	for rows.Next() {
		var m Message
		var content, tcid, tname, tcalls, dkind, dmeta *string
		var compressed, active, compacted int
		var order sql.NullInt64
		var ident []byte
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &content, &m.Timestamp, &tcid, &tname, &tcalls,
			&dkind, &dmeta, &compressed, &active, &compacted,
			&m.MessageUID, &m.AbsorbedUIDs, &order, &ident); err != nil {
			return nil, err
		}
		m.Content = deref(content)
		m.ToolCallID = deref(tcid)
		m.ToolName = deref(tname)
		m.ToolCalls = deref(tcalls)
		m.DisplayKind = deref(dkind)
		m.DisplayMetadata = deref(dmeta)
		m.CompressedSummary = compressed != 0
		m.Active = active != 0
		m.Compacted = compacted != 0
		if order.Valid {
			m.DisplayOrder = order.Int64
			m.HasDisplayOrder = true
		}
		m.DisplayIdentity = ident
		all = append(all, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return dedupeDisplayGenerations(all), nil
}

func (db *DB) wireMessagesByIDs(ids []int64) ([]*pyval.Map, error) {
	if len(ids) == 0 {
		return []*pyval.Map{}, nil
	}
	holders := make([]string, len(ids))
	args := make([]any, len(ids))
	index := map[int64]int{}
	for i, id := range ids {
		holders[i] = "?"
		args[i] = id
		index[id] = i
	}
	sel := "SELECT " + strings.Join(messageWireKeys, ", ") + ", _compressed_summary FROM messages WHERE id IN (" +
		strings.Join(holders, ",") + ")"
	rows, err := db.SQL.Query(sel, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	got := make([]*pyval.Map, len(ids))
	for rows.Next() {
		vals := make([]any, len(messageWireKeys)+1)
		ptrs := make([]any, len(vals))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		id, _ := sqlToPy(vals[0]).(int64)
		got[index[id]] = wireMessageRow(vals[:len(messageWireKeys)], vals[len(messageWireKeys)])
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]*pyval.Map, 0, len(ids))
	for i, row := range got {
		if row == nil {
			return nil, fmt.Errorf("missing message row %d", ids[i])
		}
		out = append(out, row)
	}
	return out, nil
}

// projectAroundDisplay is the official around-path subset of
// _project_for_display: a compaction carrier keeps physical content and
// surfaces the live ask as display_content (display_kind is dropped unless it
// is a content_refused tag). Untyped scaffold / inline_images / failed-turn
// kinds / history commentary stay leftover.
func projectAroundDisplay(row *pyval.Map) {
	if row == nil {
		return
	}
	role, _ := row.Get("role")
	if role != "user" {
		return
	}
	m := messageFromWire(row)
	if !isContextSummaryMessage(m) {
		return
	}
	live, ok := stripContextSummaryHandoff(m.Content)
	if !ok || isBlankUserContent(live) {
		return
	}
	row.Set("display_content", live)
	if kind, _ := row.Get("display_kind"); kind != contentRefusedDisplayKind {
		row.Delete("display_kind")
	}
}

func messageFromWire(row *pyval.Map) Message {
	var m Message
	if v, ok := row.Get("role"); ok {
		m.Role, _ = v.(string)
	}
	if v, ok := row.Get("content"); ok {
		m.Content = flattenTimelineContent(v)
	}
	if v, ok := row.Get("display_kind"); ok {
		m.DisplayKind, _ = v.(string)
	}
	if v, ok := row.Get("display_metadata"); ok {
		switch t := v.(type) {
		case string:
			m.DisplayMetadata = t
		case *pyval.Map:
			m.DisplayMetadata = pyval.JSONDumps(t)
		}
	}
	if v, ok := row.Get("_compressed_summary"); ok {
		m.CompressedSummary = v == true
	}
	return m
}
