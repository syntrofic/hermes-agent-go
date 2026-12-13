package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func latestResumeID(tx *sql.Tx, workspace string, tui bool) (string, error) {
	var admissions bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='session_admissions')`).Scan(&admissions); err != nil {
		return "", err
	}
	hasContent := "s.message_count>0"
	if admissions {
		hasContent += " OR EXISTS (SELECT 1 FROM session_admissions a WHERE a.target_session_id=s.id)"
	}
	filters := []string{`(s.source IN ('cli','oneshot') OR (s.source='local' AND s.created_source IN ('cli','oneshot')))`}
	if tui {
		filters = append([]string{`(s.source='tui' OR (s.source='local' AND s.created_source='tui'))`}, filters...)
	}
	for _, filter := range filters {
		var id string
		// Prefer an exact git-root (or unversioned cwd) match; fall back
		// to the same surface's global MRU only if that workspace is new.
		err := tx.QueryRow(`SELECT s.id FROM sessions s WHERE (`+hasContent+`) AND `+filter+`
			ORDER BY CASE WHEN COALESCE(NULLIF(trim(s.git_repo_root),''),trim(s.cwd))=? AND ?!='' THEN 0 ELSE 1 END,
			`+lastActiveSQL+` DESC,s.started_at DESC,s.id DESC LIMIT 1`, workspace, workspace).Scan(&id)
		if err == sql.ErrNoRows {
			continue
		}
		return id, err
	}
	return "", nil
}

// ResolveResume resolves an exact ID before a title, prefers the newest
// numbered title continuation, and follows compression to the live tip.
func (db *DB) ResolveResume(ref, workspace string, latest, tui bool) (Session, bool, error) {
	tx, err := db.beginRead()
	if err != nil {
		return Session{}, false, err
	}
	defer tx.Rollback()
	var id string
	var canonical bool
	if latest {
		id, err = latestResumeID(tx, workspace, tui)
	} else {
		err = tx.QueryRow("SELECT id FROM sessions WHERE id=?", ref).Scan(&id)
		if err == sql.ErrNoRows {
			canonical = ref == CanonicalBotChatTitle
			if !canonical {
				err = tx.QueryRow(`SELECT id FROM sessions WHERE title LIKE ? ESCAPE '\' ORDER BY started_at DESC LIMIT 1`, escapeLike(ref)+" #%").Scan(&id)
			}
			if err == sql.ErrNoRows {
				err = tx.QueryRow("SELECT id FROM sessions WHERE title=?", ref).Scan(&id)
			}
			if err == sql.ErrNoRows && strings.HasPrefix(ref, "local-") {
				err = tx.QueryRow(`SELECT min(id) FROM sessions WHERE id LIKE ? ESCAPE '\' HAVING count(*)=1`, escapeLike(ref)+"%").Scan(&id)
			}
		}
	}
	if err == sql.ErrNoRows || err == nil && id == "" {
		return Session{}, false, nil
	}
	if err != nil {
		return Session{}, false, err
	}
	tip, title, err := resumeTip(tx, id)
	if err != nil {
		return Session{}, false, err
	}
	if canonical {
		var archived, auto int
		var reason string
		err = tx.QueryRow(`SELECT s.archived,s.auto_archived,COALESCE(t.end_reason,'') FROM sessions s JOIN sessions t ON t.id=? WHERE s.id=?`, tip, id).Scan(&archived, &auto, &reason)
		if err != nil || botChatTitleReleased(archived, auto, reason) {
			return Session{}, false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Session{}, false, err
	}
	session, ok, err := db.LookupSession(tip)
	if session.Title == "" {
		session.Title = title
	}
	return session, ok, err
}

// ResumeTurn owns a durable conversation lease for one provider turn.
// No database transaction is held across a model or tool request.
type ResumeTurn struct {
	db              *DB
	id, key, holder string
	last            int64
}

const resumeLeaseSeconds = 300

func (db *DB) BeginResumeTurn(id string) (*ResumeTurn, error) {
	r := &ResumeTurn{db: db, id: id, holder: fmt.Sprintf("cli:pid=%d:%s", os.Getpid(), uuid.NewString())}
	err := db.withWrite(func(tx *sql.Tx) error {
		var exists, busy bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?),
			EXISTS(SELECT 1 FROM session_admissions WHERE target_session_id=? AND status!='terminal')
			OR EXISTS(SELECT 1 FROM worker_executions WHERE session_id=? AND status!='terminal')`, id, id, id).Scan(&exists, &busy); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("session '%s' not found", id)
		}
		guarded, err := guardedTx(tx, []string{id})
		if err != nil {
			return err
		}
		if guarded || busy {
			return &ErrSessionWriteGuarded{fmt.Sprintf("session '%s' has an active turn lease or compression lock", id)}
		}
		tip, _, err := resumeTip(tx, id)
		if err != nil {
			return err
		}
		if tip != id {
			return errors.New("session rotated before resume; retry with the live tip")
		}
		r.key = turnLeaseKeyTx(tx, id)
		now := time.Now().Unix()
		_, err = tx.Exec(`INSERT INTO session_turn_leases(conversation_id,holder,acquired_at,expires_at) VALUES(?,?,?,?)`, r.key, r.holder, now, now+resumeLeaseSeconds)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err = db.ReopenSession(id); err == nil {
		err = db.SQL.QueryRow(`SELECT COALESCE(MAX(id),0) FROM messages WHERE session_id=?`, id).Scan(&r.last)
	}
	if err != nil {
		r.Release()
		return nil, err
	}
	return r, nil
}

func (r *ResumeTurn) Renew() error {
	now := time.Now().Unix()
	res, err := r.db.SQL.Exec(`UPDATE session_turn_leases SET expires_at=? WHERE conversation_id=? AND holder=? AND expires_at>?`, now+resumeLeaseSeconds, r.key, r.holder, now)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("resume turn lease lost")
	}
	return nil
}

func (r *ResumeTurn) Release() error {
	_, err := r.db.SQL.Exec(`DELETE FROM session_turn_leases WHERE conversation_id=? AND holder=?`, r.key, r.holder)
	return err
}

// Append atomically persists only the newly emitted rows. Lease drift or a
// concurrent append invalidates the response before any message is added.
func (r *ResumeTurn) Append(rows []Message, model string, apiCalls int) error {
	if len(rows) == 0 {
		return nil
	}
	return r.db.withWrite(func(tx *sql.Tx) error {
		var valid bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM session_turn_leases WHERE conversation_id=? AND holder=? AND expires_at>?)
			AND (SELECT COALESCE(MAX(id),0) FROM messages WHERE session_id=?)=?
			AND EXISTS(SELECT 1 FROM sessions WHERE id=? AND end_reason IS NULL)`, r.key, r.holder, time.Now().Unix(), r.id, r.last, r.id).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return errors.New("session changed or turn lease expired during resume")
		}
		tools := 0
		for _, m := range rows {
			if m.ToolCalls != "" {
				var calls []json.RawMessage
				if err = json.Unmarshal([]byte(m.ToolCalls), &calls); err != nil {
					return err
				}
				tools += len(calls)
			}
			_, err = tx.Exec(`INSERT INTO messages(session_id,role,content,api_content,timestamp,active,tool_call_id,tool_name,tool_calls,message_uid)
				VALUES(?,?,?,NULLIF(?,''),?,1,NULLIF(?,''),NULLIF(?,''),NULLIF(?,''),?)`, r.id, m.Role, m.Content, m.APIContent, m.Timestamp, m.ToolCallID, m.ToolName, m.ToolCalls, uuid.NewString())
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE sessions SET message_count=COALESCE(message_count,0)+?,tool_call_count=COALESCE(tool_call_count,0)+?,
			api_call_count=COALESCE(api_call_count,0)+?,last_activity_at=?,model=?,transcript_revision=transcript_revision+1 WHERE id=?`,
			len(rows), tools, apiCalls, rows[len(rows)-1].Timestamp, model, r.id)
		return err
	})
}

// History returns the active conversation in ledger order. Commands see
// display content, while provider replay prefers the original API sidecar.
func (r *ResumeTurn) History() ([]Message, error) {
	rows, _, err := r.db.TraceConversation(r.id)
	if err != nil {
		return nil, err
	}
	var messages []Message
	for _, row := range rows {
		role, _ := row.M["role"].(string)
		if role != "assistant" && role != "user" && role != "tool" {
			continue
		}
		content, ok := row.M["api_content"].(string)
		if !ok || content == "" {
			content = coerceMessageText(row.M["content"], false)
		}
		m := Message{SessionID: r.id, Role: role, Content: content, APIContent: content}
		if role == "tool" {
			m.ToolCallID, _ = row.M["tool_call_id"].(string)
			m.ToolName, _ = row.M["tool_name"].(string)
		}
		if calls, ok := row.M["tool_calls"].([]any); ok && len(calls) > 0 {
			m.ToolCalls = pyval.JSONDumps(calls)
		}
		messages = append(messages, m)
	}
	return messages, nil
}
