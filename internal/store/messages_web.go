package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official as_wire_row key order (messages columns minus display index
// columns). _compressed_summary follows last and only when true.
var messageWireKeys = []string{
	"id", "session_id", "role", "content", "tool_call_id", "tool_calls", "tool_name", "effect_disposition",
	"timestamp", "token_count", "finish_reason", "reasoning", "reasoning_content", "reasoning_details",
	"codex_reasoning_items", "codex_message_items", "platform_message_id", "observed", "active", "compacted",
	"api_content", "display_kind", "display_metadata", "message_uid", "absorbed_message_uids", "tool_call_uids",
	"tool_call_uid",
}

const contentJSONPrefix = "\x00json:"

// DashboardMessagesOpts is official GET /api/sessions/{id}/messages paging.
type DashboardMessagesOpts struct {
	Limit            int
	Offset           int
	Latest           bool
	IncludeCompacted bool
	InlineImages     bool
	Profile          string
	Home             string
}

// GetDashboardSessionMessages is official GET /api/sessions/{id}/messages typography:
// resolve the id (unique prefix), redirect to the resume tip, then page the
// resume-lineage transcript (include_ancestors=True). Default view is ACTIVE
// (live rows only); include_compacted is the DISPLAY set (active or compacted,
// never rewind). Messages are then passed through official _project_for_display
// typography (ProjectForDisplay).
func (db *DB) GetDashboardSessionMessages(ref string, opts DashboardMessagesOpts) (*pyval.Map, bool, error) {
	sid, ok, err := db.ResolveID(ref)
	if err != nil || !ok {
		return nil, ok, err
	}
	sid = db.ResolveResumeTarget(sid)
	ids := db.ResumeLineageIDs(sid)
	rows, err := db.readTranscriptRows(ids, opts)
	if err != nil {
		return nil, false, err
	}
	rows = ProjectForDisplay(rows, DisplayProjectOpts{
		InlineImages: opts.InlineImages,
		Home:         opts.Home,
	})
	msgs := make([]any, 0, len(rows))
	for _, row := range rows {
		msgs = append(msgs, row)
	}
	page := pyval.NewMap()
	page.Set("session_id", sid)
	profile := opts.Profile
	if profile == "" {
		profile = DashboardDefaultProfile
	}
	page.Set("profile", profile)
	page.Set("messages", msgs)
	pag := pyval.NewMap()
	pag.Set("limit", int64(opts.Limit))
	pag.Set("offset", int64(opts.Offset))
	order := "oldest"
	if opts.Latest {
		order = "latest"
	}
	pag.Set("order", order)
	pag.Set("returned", int64(len(msgs)))
	page.Set("pagination", pag)
	return page, true, nil
}

// ResolveResumeTarget is official resolve_resume_session_id: follow the
// compression tip, then the deepest non-branch/delegate/reset/tool child that
// actually holds messages (depth cap 32).
func (db *DB) ResolveResumeTarget(sessionID string) string {
	if sessionID == "" {
		return sessionID
	}
	current := db.lineageTip(sessionID)
	seen := map[string]bool{current: true}
	best := ""
	for i := 0; i < 32; i++ {
		var one int
		if err := db.SQL.QueryRow(`SELECT 1 FROM messages WHERE session_id = ? LIMIT 1`, current).Scan(&one); err == nil {
			best = current
		}
		var child sql.NullString
		err := db.SQL.QueryRow(`
			SELECT id FROM sessions AS child WHERE child.parent_session_id = ?
			  AND json_extract(COALESCE(child.model_config, '{}'), '$._branched_from') IS NULL
			  AND json_extract(COALESCE(child.model_config, '{}'), '$._delegate_from') IS NULL
			  AND json_extract(COALESCE(child.model_config, '{}'), '$._reset_from') IS NULL
			  AND COALESCE(child.source, '') != 'tool'
			ORDER BY child.started_at DESC, child.id DESC LIMIT 1`, current).Scan(&child)
		if err != nil || !child.Valid || child.String == "" || seen[child.String] {
			break
		}
		current = child.String
		seen[current] = true
	}
	if best != "" {
		return best
	}
	return sessionID
}

// ResumeLineageIDs is official _resume_lineage_ids: verified compression
// lineage root → tip, or the session alone for an explicit fork/branch/tool child.
func (db *DB) ResumeLineageIDs(sessionID string) []string {
	if sessionID == "" {
		return []string{sessionID}
	}
	s, ok := db.loadSessEdge(sessionID)
	if !ok || db.sessionSource(sessionID) == "tool" || isExplicitForkChild(s) {
		return []string{sessionID}
	}
	chain := []string{sessionID}
	seen := map[string]bool{sessionID: true}
	cur := s
	for len(chain) < 100 {
		if cur.parent == "" {
			break
		}
		parent, pok := db.loadSessEdge(cur.parent)
		if !pok || seen[parent.id] || !isCompressionEdge(cur, parent) {
			break
		}
		seen[parent.id] = true
		chain = append(chain, parent.id)
		cur = parent
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

func isExplicitForkChild(s sessEdge) bool {
	if s.modelConfig == "" {
		return false
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(s.modelConfig), &cfg); err != nil {
		return false
	}
	markers := []any{cfg["_branched_from"], cfg["_delegate_from"]}
	if s.parent != "" {
		for _, m := range markers {
			if m != nil && m == s.parent {
				return true
			}
		}
		return false
	}
	for _, m := range markers {
		if m != nil {
			return true
		}
	}
	return false
}

func (db *DB) sessionSource(id string) string {
	var src sql.NullString
	_ = db.SQL.QueryRow(`SELECT source FROM sessions WHERE id = ?`, id).Scan(&src)
	return src.String
}

func (db *DB) readTranscriptRows(sessionIDs []string, opts DashboardMessagesOpts) ([]*pyval.Map, error) {
	if len(sessionIDs) == 0 {
		return []*pyval.Map{}, nil
	}
	activeClause := " AND active = 1"
	if opts.IncludeCompacted {
		// DISPLAY: live plus compaction-archived; never rewind. model_only rows
		// are hidden the same way official DISPLAY_VISIBLE_SQL does.
		activeClause = " AND (active = 1 OR compacted = 1)" +
			` AND COALESCE(json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END, '$.model_only'), 0) = 0`
	}
	holders := make([]string, len(sessionIDs))
	args := make([]any, 0, len(sessionIDs)+2)
	for i, id := range sessionIDs {
		holders[i] = "?"
		args = append(args, id)
	}
	dir := "ASC"
	if opts.Latest {
		dir = "DESC"
	}
	sel := "SELECT " + strings.Join(messageWireKeys, ", ") + ", _compressed_summary FROM messages WHERE session_id IN (" +
		strings.Join(holders, ",") + ")" + activeClause + " ORDER BY id " + dir + " LIMIT ? OFFSET ?"
	args = append(args, opts.Limit, opts.Offset)
	rows, err := db.SQL.Query(sel, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pyval.Map
	for rows.Next() {
		vals := make([]any, len(messageWireKeys)+1)
		ptrs := make([]any, len(vals))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		out = append(out, wireMessageRow(vals[:len(messageWireKeys)], vals[len(messageWireKeys)]))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if opts.Latest {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	if out == nil {
		out = []*pyval.Map{}
	}
	return out, nil
}

func wireMessageRow(vals []any, compressed any) *pyval.Map {
	m := pyval.NewMap()
	for i, col := range messageWireKeys {
		m.Set(col, wireField(col, vals[i]))
	}
	if truthyInt(compressed) {
		m.Set("_compressed_summary", true)
	}
	return m
}

func wireField(col string, v any) any {
	switch col {
	case "content":
		return decodeMessageContent(sqlToPy(v))
	case "tool_calls":
		return decodeToolCalls(sqlToPy(v))
	case "display_metadata":
		return decodeDisplayMetadata(sqlToPy(v))
	case "observed", "active", "compacted":
		if truthyInt(v) {
			return int64(1)
		}
		return int64(0)
	default:
		return sqlToPy(v)
	}
}

func decodeMessageContent(v any) any {
	s, ok := v.(string)
	if !ok || !strings.HasPrefix(s, contentJSONPrefix) {
		return v
	}
	parsed, err := pyval.FromJSON([]byte(s[len(contentJSONPrefix):]))
	if err != nil {
		return s
	}
	return parsed
}

func decodeToolCalls(v any) any {
	if v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return v
	}
	parsed, err := pyval.FromJSON([]byte(s))
	if err != nil {
		return []any{}
	}
	return parsed
}

func decodeDisplayMetadata(v any) any {
	if v == nil {
		return nil
	}
	cur := v
	for i := 0; i < 2; i++ {
		s, ok := cur.(string)
		if !ok {
			break
		}
		parsed, err := pyval.FromJSON([]byte(s))
		if err != nil {
			return nil
		}
		cur = parsed
	}
	if _, ok := cur.(*pyval.Map); !ok {
		return nil
	}
	return cur
}

func truthyInt(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	case bool:
		return x
	case []byte:
		return string(x) != "" && string(x) != "0"
	default:
		return false
	}
}
