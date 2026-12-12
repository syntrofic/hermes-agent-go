package store

import (
	"database/sql"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// AutomatedSources are hidden from the default `sessions list` (not --all / --source).
var AutomatedSources = []string{"cron", "webhook", "push", "kanban", "tool", "oneshot"}

// ListEntry is one `sessions list` row.
type ListEntry struct {
	ID            string
	Source        string
	CreatedSource string
	Title         string
	Preview       string
	LastActive    float64
	StartedAt     float64
	CWD           string
	GitRepoRoot   string
	MessageCount  int
}

// WorkspaceKey is persistence.conversation.sessions.workspace_key.
func (e ListEntry) WorkspaceKey() string {
	if s := strings.TrimSpace(e.GitRepoRoot); s != "" {
		return s
	}
	return strings.TrimSpace(e.CWD)
}

// WorkspaceLabel is the 16-char basename (or "—") shown in the list.
func (e ListEntry) WorkspaceLabel() string {
	key := e.WorkspaceKey()
	if key == "" {
		return "—"
	}
	base := path.Base(strings.TrimRight(strings.ReplaceAll(key, "\\", "/"), "/"))
	if base == "" || base == "." {
		base = key
	}
	return clip(base, 16)
}

// ListOpts is the `sessions list` / `browse` scope.
type ListOpts struct {
	Console   bool // use INTERNAL_LISTING_SOURCES and retain empty sessions
	Source    string
	All       bool
	Limit     int // 0 = no cap (Python --limit 0)
	Workspace string
	Now       time.Time
}

// ListRich is the supported subset of list_sessions_rich used by `hermes sessions list`.
func (db *DB) ListRich(opts ListOpts) ([]ListEntry, bool, error) {
	if opts.Limit < 0 {
		opts.Limit = 20
	}
	unfiltered := opts.All || opts.Source != ""
	var exclude []string
	if !opts.All {
		if opts.Source == "" {
			exclude = AutomatedSources
		}
	}
	minCount := 1
	if unfiltered {
		minCount = 0
	}
	if opts.Console {
		exclude = []string{"kanban", "tool", "oneshot"}
		minCount = 0
	}
	fetch := opts.Limit
	if opts.Limit > 0 {
		fetch = opts.Limit + 1
	}

	where := []string{
		"s.archived = 0",
		"s.hidden = 0",
		"(s.parent_session_id IS NULL OR " + listableChildSQL + ")",
		`json_extract((CASE WHEN json_valid(s.model_config) THEN s.model_config ELSE json_object() END), '$._delegate_from') IS NULL`,
	}
	var args []any
	if opts.Source != "" {
		// SurfaceLabelReader: --source cli also matches source=local created_source=cli
		// (and the stored-as-local surface group; the fixture covers the cli/local pair).
		where = append(where, `(s.source = ? OR (s.source = 'local' AND s.created_source = ?))`)
		args = append(args, opts.Source, opts.Source)
	}
	if len(exclude) > 0 {
		ph := placeholders(len(exclude))
		where = append(where, "s.source NOT IN ("+ph+")")
		for _, s := range exclude {
			args = append(args, s)
		}
	}
	if minCount > 0 {
		where = append(where, "s.message_count >= ?")
		args = append(args, minCount)
	}

	lastActive := `COALESCE(
		(SELECT MAX(_v.v) FROM (
			SELECT s.last_activity_at AS v
			UNION ALL
			SELECT MAX(m.timestamp) FROM messages m INDEXED BY idx_messages_session
			 WHERE m.session_id = s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
		) _v WHERE _v.v BETWEEN 0 AND 4200000000.0),
		CASE WHEN s.started_at BETWEEN 0 AND 4200000000.0 THEN s.started_at END
	)`
	previewRaw := `COALESCE((SELECT SUBSTR(LTRIM(m.content), 1, 2000) FROM messages m INDEXED BY idx_messages_session
		WHERE m.session_id = s.id AND m.role = 'user' AND m.content IS NOT NULL
		  AND COALESCE(m.display_kind, '') <> 'hidden'
		ORDER BY m.timestamp, m.id LIMIT 1), '')`

	q := `SELECT s.id, s.source, COALESCE(s.created_source, ''), COALESCE(s.title, ''),
		` + previewRaw + ` AS _preview_raw,
		` + lastActive + ` AS last_active,
		s.started_at, COALESCE(s.cwd, ''), COALESCE(s.git_repo_root, ''),
		COALESCE(s.message_count, 0)
		FROM sessions s
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY last_active DESC, s.started_at DESC, s.id DESC`
	if fetch > 0 {
		q += " LIMIT ?"
		args = append(args, fetch)
	}

	rows, err := db.SQL.Query(q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var entries []ListEntry
	for rows.Next() {
		var e ListEntry
		var raw string
		var last, started sql.NullFloat64
		if err := rows.Scan(&e.ID, &e.Source, &e.CreatedSource, &e.Title, &raw,
			&last, &started, &e.CWD, &e.GitRepoRoot, &e.MessageCount); err != nil {
			return nil, false, err
		}
		if last.Valid {
			e.LastActive = last.Float64
		}
		if started.Valid {
			e.StartedAt = started.Float64
		}
		e.Preview = shapePreview(raw)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	// Workspace filter is applied AFTER the LIMIT cut, matching _cmd_list.
	needle := strings.TrimSpace(strings.ToLower(opts.Workspace))
	if needle != "" {
		var filtered []ListEntry
		for _, e := range entries {
			key := strings.ToLower(e.WorkspaceKey())
			if key == "" {
				continue
			}
			base := strings.ToLower(path.Base(strings.TrimRight(strings.ReplaceAll(key, "\\", "/"), "/")))
			if strings.Contains(key, needle) || base == needle {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}

	truncated := opts.Limit > 0 && len(entries) > opts.Limit
	if truncated {
		entries = entries[:opts.Limit]
	}
	return entries, truncated, nil
}

// FormatList is the non-TTY `sessions list` renderer.
func FormatList(entries []ListEntry, truncated bool, limit int, workspaceFilter string, now time.Time) string {
	if len(entries) == 0 {
		return "No sessions found.\n"
	}
	hasWS := strings.TrimSpace(workspaceFilter) != ""
	hasTitles := false
	for _, e := range entries {
		if e.WorkspaceKey() != "" {
			hasWS = true
		}
		if e.Title != "" {
			hasTitles = true
		}
	}
	type layout struct {
		header string
		rule   int
		row    func(ListEntry) string
	}
	ago := func(e ListEntry) string { return RelativeTime(e.LastActive, now) }
	title := func(e ListEntry, n int) string {
		t := e.Title
		if t == "" {
			t = "—"
		}
		return clip(t, n)
	}
	preview := func(e ListEntry, n int) string { return clip(e.Preview, n) }
	src := func(e ListEntry) string {
		if e.CreatedSource != "" && e.CreatedSource != e.Source {
			return e.CreatedSource + "→" + e.Source
		}
		return e.Source
	}
	layouts := map[[2]bool]layout{
		{true, true}: {
			header: pad("Title", 28) + " " + pad("Workspace", 18) + " " + pad("Last Active", 13) + " " + "ID",
			rule:   110,
			row: func(e ListEntry) string {
				return pad(title(e, 26), 28) + " " + pad(e.WorkspaceLabel(), 18) + " " + pad(ago(e), 13) + " " + e.ID
			},
		},
		{true, false}: {
			header: pad("Preview", 38) + " " + pad("Workspace", 18) + " " + pad("Last Active", 13) + " " + pad("Src", 16) + " " + "ID",
			rule:   110,
			row: func(e ListEntry) string {
				return pad(preview(e, 36), 38) + " " + pad(e.WorkspaceLabel(), 18) + " " + pad(ago(e), 13) + " " + pad(src(e), 16) + " " + e.ID
			},
		},
		{false, true}: {
			header: pad("Title", 32) + " " + pad("Preview", 40) + " " + pad("Last Active", 13) + " " + "ID",
			rule:   110,
			row: func(e ListEntry) string {
				return pad(title(e, 30), 32) + " " + pad(preview(e, 38), 40) + " " + pad(ago(e), 13) + " " + e.ID
			},
		},
		{false, false}: {
			header: pad("Preview", 50) + " " + pad("Last Active", 13) + " " + pad("Src", 16) + " " + "ID",
			rule:   105,
			row: func(e ListEntry) string {
				return pad(preview(e, 48), 50) + " " + pad(ago(e), 13) + " " + pad(src(e), 16) + " " + e.ID
			},
		},
	}
	L := layouts[[2]bool{hasWS, hasTitles}]
	var b strings.Builder
	b.WriteString(L.header)
	b.WriteByte('\n')
	b.WriteString(strings.Repeat("─", L.rule))
	b.WriteByte('\n')
	for _, e := range entries {
		b.WriteString(L.row(e))
		b.WriteByte('\n')
	}
	if truncated {
		// print_truncated(None, f"use --limit {limit * 2} to see more")
		b.WriteString("  … more not shown (use --limit ")
		b.WriteString(itoa(limit * 2))
		b.WriteString(" to see more)\n")
	}
	return b.String()
}

// listableChildSQL keeps branch/reset children visible. Roots (NULL parent) already pass
// the IS NULL arm; this arm is for fixture-less future rows.
const listableChildSQL = `(
  json_extract((CASE WHEN json_valid(s.model_config) THEN s.model_config ELSE json_object() END), '$._branched_from') IS NOT NULL
  OR EXISTS (SELECT 1 FROM sessions p WHERE p.id = s.parent_session_id AND p.end_reason = 'branched' AND s.started_at >= p.ended_at)
  OR json_extract((CASE WHEN json_valid(s.model_config) THEN s.model_config ELSE json_object() END), '$._reset_from') IS NOT NULL
)`

func shapePreview(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\n", " "), "\r", " ")
	return clip(text, 60)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n <= 0 {
		return ""
	}
	return string(r[:n])
}

func pad(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}
