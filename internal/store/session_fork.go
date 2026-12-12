package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// EditPoint pins the row and revision seen by the picker. A typed edit must
// never archive turns that appeared after the user chose the prompt.
type EditPoint struct {
	Row, Last, Revision int64
	Text                string
}

func (db *DB) EditPoints(id string) ([]EditPoint, error) {
	rows, err := db.SQL.Query(`SELECT m.id,coalesce(m.content,''),s.transcript_revision,
 (SELECT coalesce(max(id),0) FROM messages WHERE session_id=s.id)
 FROM messages m JOIN sessions s ON s.id=m.session_id WHERE s.id=? AND m.active=1 AND m.role='user'
 AND coalesce(m.display_kind,'') NOT IN ('hidden','steer') AND coalesce(m._compressed_summary,0)=0 ORDER BY m.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var points []EditPoint
	for rows.Next() {
		var p EditPoint
		if err = rows.Scan(&p.Row, &p.Text, &p.Revision, &p.Last); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

var ErrEditChanged = errors.New("the session changed since the prompt was selected")

// BranchConversation copies active model input, tool-call identities and
// provider sidecars. The original conversation and its messages stay intact.
// A non-nil stop excludes the selected user turn and everything after it.
func (db *DB) BranchConversation(parent, id, rawTitle string, stop *EditPoint) (Session, error) {
	title, err := SanitizeTitle(strings.TrimSpace(rawTitle))
	if err != nil {
		return Session{}, err
	}
	provenance := "user"
	if title == "" {
		base, e := db.GetTitle(parent)
		if e != nil {
			return Session{}, e
		}
		if base == "" {
			base = "branch"
		}
		title, err = db.NextTitleInLineage(base)
		if err != nil {
			return Session{}, err
		}
		provenance = "derived"
	}
	now := float64(time.Now().UnixNano()) / 1e9
	err = db.withWrite(func(tx *sql.Tx) error {
		var active bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM session_turn_leases WHERE conversation_id=? AND expires_at>?)
   OR EXISTS(SELECT 1 FROM worker_executions WHERE session_id=? AND status!='terminal')
   OR EXISTS(SELECT 1 FROM session_admissions WHERE target_session_id=? AND status!='terminal')`, turnLeaseKeyTx(tx, parent), time.Now().Unix(), parent, parent).Scan(&active)
		if err != nil {
			return err
		}
		if active {
			return errors.New("session busy")
		}
		var bound any
		if stop != nil {
			var valid bool
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages m JOIN sessions s ON m.session_id=s.id
      WHERE m.session_id=? AND m.id=? AND m.role='user' AND m.active=1 AND s.transcript_revision=?
      AND (SELECT max(id) FROM messages WHERE session_id=s.id)=?)`, parent, stop.Row, stop.Revision, stop.Last).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return ErrEditChanged
			}
			bound = stop.Row
		}
		result, err := tx.Exec(`INSERT INTO sessions(id,source,created_source,title,title_source,model,model_config,system_prompt,system_prompt_hash,started_at,
      parent_session_id,cwd,git_branch,git_repo_root,last_activity_at)
    SELECT ?,source,created_source,?,?,model,json_set(CASE WHEN json_valid(model_config) THEN CASE WHEN json_type(model_config)='object' THEN model_config ELSE '{}' END ELSE '{}' END,'$._branched_from',id),
      system_prompt,system_prompt_hash,?,id,cwd,git_branch,git_repo_root,? FROM sessions WHERE id=?`, id, title, provenance, now, now, parent)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		const fields = `role,content,tool_call_id,tool_calls,tool_name,effect_disposition,timestamp,token_count,finish_reason,
   reasoning,reasoning_content,reasoning_details,codex_reasoning_items,codex_message_items,platform_message_id,observed,
   _compressed_summary,active,compacted,api_content,display_kind,display_metadata,display_identity,display_order,
   message_uid,absorbed_message_uids,tool_call_uids,tool_call_uid`
		_, err = tx.Exec(`INSERT INTO messages(session_id,`+fields+`) SELECT ?,`+fields+` FROM messages
   WHERE session_id=? AND (active=1 OR compacted=1) AND (? IS NULL OR id<?) ORDER BY id`, id, parent, bound, bound)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE sessions SET
   message_count=(SELECT count(*) FROM messages WHERE session_id=? AND active=1),
   tool_call_count=(SELECT coalesce(sum(CASE WHEN json_valid(tool_calls) THEN json_array_length(tool_calls) ELSE 0 END),0)
      FROM messages WHERE session_id=? AND active=1) WHERE id=?`, id, id, id)
		return err
	})
	if err != nil {
		return Session{}, err
	}
	child, _, err := db.LookupSession(id)
	return child, err
}
