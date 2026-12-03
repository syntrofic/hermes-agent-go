package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// ReopenSession is the core of official sessions.reopen: clear ended_at /
// end_reason so a later load can resume the row. Queue-row retirement,
// legacy _reset_from freezing, and auto-archive unarchive stay leftover.
func (db *DB) ReopenSession(id string) error {
	if id == "" {
		return nil
	}
	_, err := db.SQL.Exec(`UPDATE sessions SET ended_at = NULL, end_reason = NULL WHERE id = ?`, id)
	return err
}

// MergeSessionModelConfigCWD writes model_config.cwd, preserving other keys
// (official replace_session_config's cwd half, without an AIAgent).
func (db *DB) MergeSessionModelConfigCWD(id, cwd string) error {
	if id == "" || strings.TrimSpace(cwd) == "" {
		return nil
	}
	var raw sql.NullString
	if err := db.SQL.QueryRow(`SELECT model_config FROM sessions WHERE id = ?`, id).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	meta := map[string]any{}
	if raw.Valid && strings.TrimSpace(raw.String) != "" {
		_ = json.Unmarshal([]byte(raw.String), &meta)
		if meta == nil {
			meta = map[string]any{}
		}
	}
	meta["cwd"] = cwd
	blob, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	_, err = db.SQL.Exec(`UPDATE sessions SET model_config = ? WHERE id = ?`, string(blob), id)
	return err
}

// UpdateSessionCWD is official update_session_cwd: write the cwd column and
// claim git_metadata_generation. Git fields are only overwritten when the
// cwd changes (cleared) or a non-empty probe value is supplied.
func (db *DB) UpdateSessionCWD(id, cwd, gitBranch, gitRepoRoot string, replaceGitMeta bool) (int, bool, error) {
	if id == "" || strings.TrimSpace(cwd) == "" {
		return 0, false, nil
	}
	var current sql.NullString
	if err := db.SQL.QueryRow(`SELECT cwd FROM sessions WHERE id = ?`, id).Scan(&current); err != nil {
		if err == sql.ErrNoRows {
			return 0, false, nil
		}
		return 0, false, err
	}
	branch := strings.TrimSpace(gitBranch)
	root := strings.TrimSpace(gitRepoRoot)
	sets := []string{"cwd = ?", "git_metadata_generation = COALESCE(git_metadata_generation, 0) + 1"}
	params := []any{cwd}
	if current.String != cwd || replaceGitMeta {
		sets = append(sets, "git_branch = ?", "git_repo_root = ?")
		params = append(params, nullStr(branch), nullStr(root))
	} else {
		if branch != "" {
			sets = append(sets, "git_branch = ?")
			params = append(params, branch)
		}
		if root != "" {
			sets = append(sets, "git_repo_root = ?")
			params = append(params, root)
		}
	}
	params = append(params, id)
	if _, err := db.SQL.Exec(`UPDATE sessions SET `+strings.Join(sets, ", ")+` WHERE id = ?`, params...); err != nil {
		return 0, false, err
	}
	var gen int
	if err := db.SQL.QueryRow(`SELECT git_metadata_generation FROM sessions WHERE id = ?`, id).Scan(&gen); err != nil {
		return 0, false, err
	}
	return gen, true, nil
}

// PublishGitMetadata is official publish_session_git_metadata: write branch
// and/or root only while the cwd claim's generation is still current.
func (db *DB) PublishGitMetadata(id, cwd string, generation int, gitBranch, gitRepoRoot string) (bool, error) {
	if id == "" || strings.TrimSpace(cwd) == "" || generation < 1 {
		return false, nil
	}
	branch := strings.TrimSpace(gitBranch)
	root := strings.TrimSpace(gitRepoRoot)
	if branch == "" && root == "" {
		return false, nil
	}
	sets := []string{}
	params := []any{}
	if branch != "" {
		sets = append(sets, "git_branch = ?")
		params = append(params, branch)
	}
	if root != "" {
		sets = append(sets, "git_repo_root = ?")
		params = append(params, root)
	}
	params = append(params, id, cwd, generation)
	res, err := db.SQL.Exec(
		`UPDATE sessions SET `+strings.Join(sets, ", ")+
			` WHERE id = ? AND cwd = ? AND git_metadata_generation = ?`, params...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ListDisplayMessages is official TranscriptView.DISPLAY for ACP replay:
// active or compacted rows, skipping model_only display metadata, in
// timestamp/id order. Full display-identity dedup of compacted tool copies
// is leftover.
func (db *DB) ListDisplayMessages(sessionID string) ([]Message, error) {
	rows, err := db.SQL.Query(`
SELECT id, session_id, role, content, timestamp, tool_call_id, tool_name, tool_calls,
       COALESCE(display_kind, ''), COALESCE(display_metadata, ''),
       COALESCE(reasoning, ''), COALESCE(reasoning_content, ''),
       COALESCE(_compressed_summary, 0), COALESCE(active, 1), COALESCE(compacted, 0)
FROM messages
WHERE session_id = ?
  AND (COALESCE(active, 1) = 1 OR COALESCE(compacted, 0) = 1)
  AND COALESCE(json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END, '$.model_only'), 0) = 0
ORDER BY timestamp, id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var content, tcid, tname, tcalls, dkind, dmeta, reason, rcontent *string
		var compressed, active, compacted int
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &content, &m.Timestamp, &tcid, &tname, &tcalls,
			&dkind, &dmeta, &reason, &rcontent, &compressed, &active, &compacted); err != nil {
			return nil, err
		}
		m.Content = deref(content)
		m.ToolCallID = deref(tcid)
		m.ToolName = deref(tname)
		m.ToolCalls = deref(tcalls)
		m.DisplayKind = deref(dkind)
		m.DisplayMetadata = deref(dmeta)
		m.Reasoning = deref(reason)
		m.ReasoningContent = deref(rcontent)
		m.CompressedSummary = compressed != 0
		m.Active = active != 0
		m.Compacted = compacted != 0
		out = append(out, m)
	}
	return out, rows.Err()
}
