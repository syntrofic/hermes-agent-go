package store

import (
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official GET /api/sessions query typography (hermes_cli.web_routers.sessions).
const (
	DashboardListDefaultLimit = 20
	DashboardListMaxLimit     = 100
	DashboardActiveWindowS    = 300
	DashboardDefaultProfile   = "default"
	SessionStoreUninitialized = "Session store is not initialized. Start this profile's gateway to initialize it."
)

// compact-excluded official columns, plus model_config stripped unless ?full=1.
var dashboardCompactSkip = map[string]bool{
	"system_prompt": true, "system_prompt_hash": true, "git_metadata_generation": true,
}

// Official SESSION_ROW_COLUMNS order (v0.23.6).
var dashboardSessionColumns = []string{
	"id", "runtime_revision", "runtime_generation", "source", "created_source", "user_id",
	"session_key", "chat_id", "chat_type", "thread_id", "display_name", "origin_json",
	"expiry_finalized", "model", "model_config", "system_prompt", "system_prompt_hash",
	"parent_session_id", "started_at", "ended_at", "end_reason", "message_count",
	"tool_call_count", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens",
	"reasoning_tokens", "cwd", "git_branch", "git_repo_root", "git_metadata_generation",
	"billing_provider", "billing_base_url", "billing_mode", "estimated_cost_usd", "actual_cost_usd",
	"cost_status", "cost_source", "pricing_version", "title", "title_source", "last_activity_at",
	"last_activity_description", "last_activity_provenance", "api_call_count", "handoff_state",
	"handoff_platform", "handoff_error", "compression_failure_cooldown_until",
	"compression_failure_error", "compression_fallback_streak", "compression_ineffective_count",
	"compression_recovery_deadline", "compression_overload_streak", "profile_name",
	"transport_profile", "rewind_count", "archived", "auto_archived", "pinned", "hidden",
	"last_read_at", "tool_names", "transcript_revision", "prompt_cache_clock",
}

// DashboardListOpts is official GET /api/sessions filters.
type DashboardListOpts struct {
	Limit, Offset, MinMessages int
	Archived                   string // exclude, only, include
	Order                      string // created, recent
	Source                     string
	Sources                    []string
	ExcludeSources             []string
	CWDPrefix                  string
	Full                       bool
	Now                        float64
	Profile                    string
}

// DashboardListPage is official {sessions,total,limit,offset,storage}.
type DashboardListPage struct {
	Sessions []map[string]any `json:"sessions"`
	Total    int              `json:"total"`
	Limit    int              `json:"limit"`
	Offset   int              `json:"offset"`
	Storage  map[string]any   `json:"storage"`
}

// ErrSessionStoreUninitialized is official 503 when state.db is missing or empty.
var ErrSessionStoreUninitialized = fmt.Errorf("%s", SessionStoreUninitialized)

// InitializedSessionStore reports official read-list gate: file exists and size > 0.
func InitializedSessionStore(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Size() > 0
}

// ListDashboardSessions is official GET /api/sessions listing typography for
// the process home (default profile). It does not write. Compression-tip
// projection and sessions.show_subagents stay leftover; simple root sessions
// match official filters and row shape.
func (db *DB) ListDashboardSessions(opts DashboardListOpts) (DashboardListPage, error) {
	if opts.Limit < 0 {
		opts.Limit = 0
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	if opts.Archived == "" {
		opts.Archived = "exclude"
	}
	if opts.Order == "" {
		opts.Order = "created"
	}
	profile := opts.Profile
	if profile == "" {
		profile = DashboardDefaultProfile
	}

	where, args := dashboardWhere(opts)
	countQ := `SELECT COUNT(*) FROM sessions s WHERE ` + strings.Join(where, " AND ")
	var total int
	if err := db.SQL.QueryRow(countQ, args...).Scan(&total); err != nil {
		return DashboardListPage{}, err
	}

	lastActive := `COALESCE(
		(SELECT MAX(_v.v) FROM (
			SELECT s.last_activity_at AS v
			UNION ALL
			SELECT MAX(m.timestamp) FROM messages m
			 WHERE m.session_id = s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
		) _v WHERE _v.v BETWEEN 0 AND 4200000000.0),
		CASE WHEN s.started_at BETWEEN 0 AND 4200000000.0 THEN s.started_at END
	)`
	previewRaw := `COALESCE((SELECT SUBSTR(LTRIM(m.content), 1, 63) FROM messages m
		WHERE m.session_id = s.id AND m.role = 'user' AND m.content IS NOT NULL
		  AND COALESCE(m.display_kind, '') <> 'hidden'
		ORDER BY m.timestamp, m.id LIMIT 1), '')`

	orderSQL := "s.started_at DESC"
	if opts.Order == "recent" {
		orderSQL = "last_active DESC, s.started_at DESC, s.id DESC"
	}
	listArgs := append(append([]any{}, args...), opts.Limit, opts.Offset)
	q := `SELECT s.*, ` + previewRaw + ` AS _preview_raw, ` + lastActive + ` AS last_active
		FROM sessions s
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY ` + orderSQL + `
		LIMIT ? OFFSET ?`
	rows, err := db.SQL.Query(q, listArgs...)
	if err != nil {
		return DashboardListPage{}, err
	}
	defer rows.Close()
	sessions, err := scanDashboardRows(rows, opts)
	if err != nil {
		return DashboardListPage{}, err
	}
	if opts.Archived == "exclude" {
		// Official include_pinned back-fill: pins obey other filters except archived.
		pinned, err := db.listPinnedBackfill(opts, sessions)
		if err != nil {
			return DashboardListPage{}, err
		}
		sessions = append(sessions, pinned...)
	}
	for _, s := range sessions {
		decorateDashboardRow(s, opts.Now, profile)
	}
	if sessions == nil {
		sessions = []map[string]any{}
	}
	return DashboardListPage{
		Sessions: sessions,
		Total:    total,
		Limit:    opts.Limit,
		Offset:   opts.Offset,
		Storage:  map[string]any{},
	}, nil
}

func dashboardWhere(opts DashboardListOpts) ([]string, []any) {
	where := []string{
		"(s.parent_session_id IS NULL OR " + listableChildSQL + ")",
		`json_extract((CASE WHEN json_valid(s.model_config) THEN s.model_config ELSE json_object() END), '$._delegate_from') IS NULL`,
	}
	var args []any
	if opts.Archived == "only" {
		where = append(where, "s.archived = 1")
	} else if opts.Archived != "include" {
		where = append(where, "s.archived = 0")
		where = append(where, "s.hidden = 0")
	} else {
		where = append(where, "s.hidden = 0")
	}
	if src := strings.TrimSpace(opts.Source); src != "" {
		where = append(where, "s.source = ?")
		args = append(args, src)
	} else if len(opts.Sources) > 0 {
		where = append(where, "s.source IN ("+placeholders(len(opts.Sources))+")")
		for _, s := range opts.Sources {
			args = append(args, s)
		}
	}
	if len(opts.ExcludeSources) > 0 {
		where = append(where, "s.source NOT IN ("+placeholders(len(opts.ExcludeSources))+")")
		for _, s := range opts.ExcludeSources {
			args = append(args, s)
		}
	}
	if p := strings.TrimSpace(opts.CWDPrefix); p != "" {
		where = append(where, "s.cwd LIKE ?")
		args = append(args, p+"%")
	}
	if opts.MinMessages > 0 {
		where = append(where, "COALESCE(s.message_count, 0) >= ?")
		args = append(args, opts.MinMessages)
	}
	return where, args
}

func (db *DB) listPinnedBackfill(opts DashboardListOpts, already []map[string]any) ([]map[string]any, error) {
	seen := map[string]bool{}
	for _, s := range already {
		if id, _ := s["id"].(string); id != "" {
			seen[id] = true
		}
	}
	pinOpts := opts
	pinOpts.Archived = "include"
	where, args := dashboardWhere(pinOpts)
	where = append(where, "s.pinned = 1")
	lastActive := `COALESCE(
		(SELECT MAX(_v.v) FROM (
			SELECT s.last_activity_at AS v
			UNION ALL
			SELECT MAX(m.timestamp) FROM messages m
			 WHERE m.session_id = s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
		) _v WHERE _v.v BETWEEN 0 AND 4200000000.0),
		CASE WHEN s.started_at BETWEEN 0 AND 4200000000.0 THEN s.started_at END
	)`
	previewRaw := `COALESCE((SELECT SUBSTR(LTRIM(m.content), 1, 63) FROM messages m
		WHERE m.session_id = s.id AND m.role = 'user' AND m.content IS NOT NULL
		  AND COALESCE(m.display_kind, '') <> 'hidden'
		ORDER BY m.timestamp, m.id LIMIT 1), '')`
	q := `SELECT s.*, ` + previewRaw + ` AS _preview_raw, ` + lastActive + ` AS last_active
		FROM sessions s WHERE ` + strings.Join(where, " AND ") + ` ORDER BY s.started_at DESC`
	rows, err := db.SQL.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all, err := scanDashboardRows(rows, opts)
	if err != nil {
		return nil, err
	}
	var extra []map[string]any
	for _, s := range all {
		id, _ := s["id"].(string)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		extra = append(extra, s)
	}
	return extra, nil
}

func scanDashboardRows(rows *sql.Rows, opts DashboardListOpts) ([]map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		cells := map[string]any{}
		for i, name := range cols {
			cells[name] = sqlValue(raw[i])
		}
		out = append(out, projectDashboardRow(cells, opts.Full))
	}
	return out, rows.Err()
}

func projectDashboardRow(cells map[string]any, full bool) map[string]any {
	row := map[string]any{}
	for _, col := range dashboardSessionColumns {
		if !full && (dashboardCompactSkip[col] || col == "model_config") {
			continue
		}
		if !full && dashboardCompactSkip[col] {
			continue
		}
		if v, ok := cells[col]; ok {
			row[col] = v
		} else {
			row[col] = nil
		}
	}
	row["last_active"] = cells["last_active"]
	row["preview"] = shapeDashboardPreview(cells["_preview_raw"])
	row["unread"] = dashboardUnread(cells)
	return row
}

func shapeDashboardPreview(raw any) string {
	text := strings.TrimSpace(fmt.Sprint(raw))
	if raw == nil || text == "" || text == "<nil>" {
		return ""
	}
	if s, ok := raw.(string); ok {
		text = strings.TrimSpace(s)
	}
	if text == "" {
		return ""
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\n", " "), "\r", " ")
	if len(text) > 60 {
		return text[:60] + "..."
	}
	return text
}

func dashboardUnread(cells map[string]any) bool {
	lastRead := cells["last_read_at"]
	if lastRead == nil {
		return false
	}
	lr, ok := asFloat(lastRead)
	if !ok {
		return false
	}
	active, ok := asFloat(cells["last_active"])
	if !ok {
		active, _ = asFloat(cells["started_at"])
	}
	return active > lr
}

func decorateDashboardRow(s map[string]any, now float64, profile string) {
	s["archived"] = asTruthy(s["archived"])
	s["pinned"] = asTruthy(s["pinned"])
	s["is_active"] = dashboardIsActive(s, now)
	s["profile"] = profile
	s["is_default_profile"] = profile == DashboardDefaultProfile
}

func dashboardIsActive(s map[string]any, now float64) bool {
	if s["ended_at"] != nil {
		return false
	}
	last, ok := asFloat(s["last_active"])
	if !ok {
		last, ok = asFloat(s["started_at"])
	}
	if !ok {
		return false
	}
	return (now - last) < DashboardActiveWindowS
}

func sqlValue(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(t)
	default:
		return t
	}
}

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int64:
		return float64(t), true
	case int:
		return float64(t), true
	default:
		return 0, false
	}
}

func asTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case int64:
		return t != 0
	case int:
		return t != 0
	case float64:
		return t != 0
	default:
		return false
	}
}

// SessionNotFound is official GET /api/sessions/{id} 404 typography.
const SessionNotFound = "Session not found"

var dashboardFlagInts = map[string]bool{
	"expiry_finalized": true,
	"archived":         true,
	"auto_archived":    true,
	"pinned":           true,
	"hidden":           true,
}

// GetDashboardSession is official GET /api/sessions/{session_id} typography:
// resolve_id (exact, else a unique prefix), then as_session_row plus profile
// stamps. Flags stay 0/1 ints (not the list endpoint's JSON booleans). Does
// not write. Cron scheduler_owned stamping is leftover.
func (db *DB) GetDashboardSession(ref, profile string) (*pyval.Map, bool, error) {
	id, ok, err := db.ResolveID(ref)
	if err != nil || !ok {
		return nil, false, err
	}
	rows, err := db.SQL.Query(`SELECT s.* FROM sessions s WHERE s.id = ?`, id)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, false, rows.Err()
	}
	cols, err := rows.Columns()
	if err != nil {
		return nil, false, err
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, false, err
	}
	cells := map[string]any{}
	for i, name := range cols {
		cells[name] = sqlValue(raw[i])
	}
	if profile == "" {
		profile = DashboardDefaultProfile
	}
	return decorateDashboardDetail(cells, profile), true, rows.Err()
}

func decorateDashboardDetail(cells map[string]any, profile string) *pyval.Map {
	out := pyval.NewMap()
	for _, col := range dashboardSessionColumns {
		v, ok := cells[col]
		if !ok {
			out.Set(col, nil)
			continue
		}
		if dashboardFlagInts[col] {
			out.Set(col, officialFlagInt(v))
			continue
		}
		out.Set(col, v)
	}
	for _, key := range []string{"_reset_from", "_branched_from"} {
		if v, ok := dashboardModelConfigMarker(cells["model_config"], key); ok {
			out.Set(key, v)
		}
	}
	out.Set("profile", profile)
	out.Set("is_default_profile", profile == DashboardDefaultProfile)
	return out
}

func officialFlagInt(v any) int64 {
	if asTruthy(v) {
		return 1
	}
	return 0
}

func dashboardModelConfigMarker(raw any, key string) (any, bool) {
	text, ok := raw.(string)
	if !ok || text == "" {
		return nil, false
	}
	v, err := pyval.FromJSON([]byte(text))
	if err != nil {
		return nil, false
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		return nil, false
	}
	val, present := m.Get(key)
	if !present || !markerPresent(val) {
		return nil, false
	}
	return val, true
}

func markerPresent(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case int64:
		return t != 0
	case int:
		return t != 0
	case float64:
		return t != 0
	default:
		return true
	}
}
