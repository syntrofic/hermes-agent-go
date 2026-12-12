package store

import (
	"database/sql"
	"strings"
)

// Sources excluded by the desktop workspace sidebar, independent of CLI
// browse filters. Session diagnostics and repo usage still see these rows.
var projectExcluded = strings.Fields("cron kanban oneshot telegram discord slack mattermost matrix signal whatsapp bluebubbles photon homeassistant email sms webhook api_server weixin wecom qqbot yuanbao dingtalk feishu")

// ProjectSessions reads compact sidebar rows in a single snapshot, including
// the live tip and full lineage of compressed conversations.
func (db *DB) ProjectSessions(limit int, profile string) ([]map[string]any, error) {
	tx, err := db.beginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	filter := " AND s.message_count>=1 AND s.source NOT IN (" + placeholders(len(projectExcluded)) + ")"
	roots, err := recentRoots(tx, filter, append(toAny(projectExcluded), limit))
	if err != nil {
		return nil, err
	}
	const preview = `COALESCE((SELECT SUBSTR(LTRIM(m.content),1,2000) FROM messages m INDEXED BY idx_messages_session
    WHERE m.session_id=s.id AND m.role='user' AND m.content IS NOT NULL AND COALESCE(m.display_kind,'')!='hidden'
    ORDER BY m.timestamp,m.id LIMIT 1),'')`
	stmt, err := tx.Prepare(`SELECT s.id,s.parent_session_id,` + jsonExtract("s.model_config", "$._reset_from") + "," + jsonExtract("s.model_config", "$._branched_from") + `,
 s.title,` + preview + `,COALESCE(s.started_at,0),s.ended_at,COALESCE(` + lastActiveSQL + `,s.started_at,0),s.source,
 COALESCE(s.message_count,0),COALESCE(s.tool_call_count,0),COALESCE(s.input_tokens,0),COALESCE(s.output_tokens,0),
 s.actual_cost_usd,s.estimated_cost_usd,s.model,s.cwd,s.git_branch,s.git_repo_root FROM sessions s WHERE s.id=?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	out := make([]map[string]any, 0, len(roots))
	for _, root := range roots {
		row, err := projectSessionRow(stmt, root.id, profile)
		if err != nil {
			return nil, err
		}
		if root.compressed {
			chain, title, err := resumeChain(tx, root.id)
			if err != nil {
				return nil, err
			}
			if len(chain) > 1 {
				tip, err := projectSessionRow(stmt, chain[len(chain)-1], profile)
				if err != nil {
					return nil, err
				}
				for _, k := range []string{"id", "ended_at", "message_count", "tool_call_count", "title", "last_active", "preview", "model", "cwd", "git_branch", "git_repo_root"} {
					row[k] = tip[k]
				}
				if row["title"] == nil && title != "" {
					row["title"] = title
				}
				row["_lineage_ids"], row["_lineage_root_id"] = chain, root.id
			}
		}
		out = append(out, row)
	}
	return out, nil
}

func projectSessionRow(stmt *sql.Stmt, id, profile string) (map[string]any, error) {
	cols := [...]string{"id", "parent_session_id", "_reset_from", "_branched_from", "title", "preview", "started_at", "ended_at", "last_active", "source", "message_count", "tool_call_count", "input_tokens", "output_tokens", "actual_cost_usd", "estimated_cost_usd", "model", "cwd", "git_branch", "git_repo_root"}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := stmt.QueryRow(id).Scan(ptrs...); err != nil {
		return nil, err
	}
	row := map[string]any{"_lineage_root_id": nil, "_lineage_ids": nil, "archived": false, "is_active": false, "profile": profile}
	for i, k := range cols {
		row[k] = sqlValue(vals[i])
	}
	if text, ok := row["preview"].(string); ok {
		row["preview"] = shapePreview(text)
	}
	return row, nil
}
