package acp

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// ListSessionsPageSize is official _LIST_SESSIONS_PAGE_SIZE.
const ListSessionsPageSize = 50

// SessionInfo is official acp.schema.SessionInfo after model_dump
// (by_alias, exclude_none, exclude_unset).
type SessionInfo struct {
	SessionID string  `json:"sessionId"`
	CWD       string  `json:"cwd"`
	Title     string  `json:"title,omitempty"`
	UpdatedAt *string `json:"updatedAt,omitempty"`
}

// ListSessionsResult is official ListSessionsResponse typography.
type ListSessionsResult struct {
	Sessions   []SessionInfo `json:"sessions"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

type listParams struct {
	Cursor string `json:"cursor"`
	CWD    string `json:"cwd"`
}

// ListSessions is official session_manager.list_sessions + pagination
// over the persisted ACP catalog (no in-memory sessions). Serve uses
// memory.listSessions, which also includes in-memory sessions that have
// history — empty session/new probes stay invisible, as official does.
func ListSessions(cwd, cursor string) ListSessionsResult {
	return paginateSessions(catalogACP(home.Dir()), cwd, cursor)
}

func appendMemThenCatalog(mem, catalog []SessionInfo) []SessionInfo {
	seen := map[string]struct{}{}
	var out []SessionInfo
	for _, r := range mem {
		if _, ok := seen[r.SessionID]; ok {
			continue
		}
		seen[r.SessionID] = struct{}{}
		out = append(out, r)
	}
	for _, r := range catalog {
		if _, ok := seen[r.SessionID]; ok {
			continue
		}
		seen[r.SessionID] = struct{}{}
		out = append(out, r)
	}
	return out
}

func paginateSessions(rows []SessionInfo, cwd, cursor string) ListSessionsResult {
	if cwd != "" {
		want := normalizeCWD(cwd)
		var filtered []SessionInfo
		for _, r := range rows {
			if normalizeCWD(r.CWD) == want {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	if cursor != "" {
		found := false
		for i, r := range rows {
			if r.SessionID == cursor {
				rows = rows[i+1:]
				found = true
				break
			}
		}
		if !found {
			rows = nil
		}
	}
	out := ListSessionsResult{Sessions: []SessionInfo{}}
	if len(rows) == 0 {
		return out
	}
	hasMore := len(rows) > ListSessionsPageSize
	if len(rows) > ListSessionsPageSize {
		rows = rows[:ListSessionsPageSize]
	}
	out.Sessions = rows
	if hasMore && len(rows) > 0 {
		out.NextCursor = rows[len(rows)-1].SessionID
	}
	return out
}

func catalogACP(hermesHome string) []SessionInfo {
	path := store.DefaultPath(hermesHome)
	if !store.Exists(path) {
		return nil
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		return nil
	}
	defer db.Close()
	rows, err := db.ListACPCatalog()
	if err != nil {
		return nil
	}
	out := make([]SessionInfo, 0, len(rows))
	for _, r := range rows {
		info := SessionInfo{
			SessionID: r.ID,
			CWD:       r.SessionCWD(),
			Title:     buildSessionTitle(r.Title, r.Preview, r.SessionCWD()),
		}
		if r.HasLastActive || r.HasStarted {
			ts := r.StartedAt
			if r.HasLastActive {
				ts = r.LastActive
			}
			if formatted := formatUnixISO(ts); formatted != "" {
				u := formatted
				info.UpdatedAt = &u
			}
		}
		out = append(out, info)
	}
	return out
}

func buildSessionTitle(title, preview, cwd string) string {
	if s := strings.TrimSpace(title); s != "" {
		return s
	}
	if s := strings.TrimSpace(preview); s != "" {
		return s
	}
	leaf := filepath.Base(strings.TrimRight(strings.ReplaceAll(cwd, "\\", "/"), "/"))
	if leaf == "" || leaf == "." || leaf == string(filepath.Separator) {
		return "New thread"
	}
	return leaf
}

func formatUpdatedAt(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		if strings.TrimSpace(v) != "" {
			return v
		}
		return ""
	case float64:
		if v == 0 {
			return ""
		}
		return formatUnixISO(v)
	case int:
		if v == 0 {
			return ""
		}
		return formatUnixISO(float64(v))
	default:
		return ""
	}
}

func formatUnixISO(ts float64) string {
	if math.IsNaN(ts) || math.IsInf(ts, 0) {
		return ""
	}
	sec, frac := math.Modf(ts)
	nsec := int64(math.Round(frac * 1e9))
	if nsec >= 1e9 {
		sec++
		nsec -= 1e9
	}
	if nsec < 0 {
		sec--
		nsec += 1e9
	}
	t := time.Unix(int64(sec), nsec).UTC()
	if t.Nanosecond() == 0 {
		return t.Format("2006-01-02T15:04:05") + "+00:00"
	}
	return t.Format("2006-01-02T15:04:05.000000") + "+00:00"
}

func normalizeCWD(cwd string) string {
	expanded := strings.TrimSpace(cwd)
	if expanded == "" {
		expanded = "."
	}
	if strings.HasPrefix(expanded, "~") {
		if homeDir, err := os.UserHomeDir(); err == nil {
			if expanded == "~" {
				expanded = homeDir
			} else if strings.HasPrefix(expanded, "~/") {
				expanded = filepath.Join(homeDir, expanded[2:])
			}
		}
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return filepath.Clean(expanded)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

func parseListParams(raw json.RawMessage) (cwd, cursor string) {
	if len(raw) == 0 {
		return "", ""
	}
	var p listParams
	if json.Unmarshal(raw, &p) != nil {
		return "", ""
	}
	return p.CWD, p.Cursor
}
