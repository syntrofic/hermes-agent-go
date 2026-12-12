package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// BranchDisplay copies the visible transcript into a distinct conversation.
// The parent pointer records provenance, not a compression continuation.
func (db *DB) BranchDisplay(parent, id, title, cwd string, limit int) (Session, error) {
	src, ok, err := db.LookupSession(parent)
	if err != nil {
		return Session{}, err
	}
	if !ok {
		return Session{}, sql.ErrNoRows
	}
	var rows []Message
	for _, key := range db.ResumeLineageIDs(parent) {
		history, e := db.ListDisplayMessages(key)
		if e != nil {
			return Session{}, e
		}
		for _, m := range history {
			if m.Role != "user" && m.Role != "assistant" || m.DisplayKind == "hidden" || m.CompressedSummary || strings.TrimSpace(m.Content) == "" {
				continue
			}
			rows = append(rows, m)
		}
	}
	if len(rows) == 0 {
		return Session{}, sql.ErrNoRows
	}
	if limit > 0 && limit < len(rows) {
		rows = rows[:limit]
	}
	titleSource := "user"
	if title == "" {
		titleSource = "derived"
		base := src.Title
		if base == "" {
			base = "branch"
		}
		title, err = db.NextTitleInLineage(base)
	} else {
		title, err = SanitizeTitle(title)
	}
	if err != nil {
		return Session{}, err
	}
	config, _ := json.Marshal(map[string]any{"_branched_from": parent})
	now := float64(time.Now().UnixNano()) / 1e9
	err = db.withWrite(func(tx *sql.Tx) error {
		_, e := tx.Exec(`INSERT INTO sessions(id,source,created_source,title,title_source,model,model_config,started_at,
			parent_session_id,cwd,message_count,last_activity_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, id, src.Source, src.Source, title, titleSource, nullStr(src.Model), string(config), now, parent, nullStr(cwd), len(rows), now)
		if e != nil {
			return e
		}
		for _, r := range rows {
			_, e = tx.Exec(`INSERT INTO messages(session_id,role,content,timestamp,active,message_uid,
				display_kind,display_metadata,reasoning,reasoning_content) VALUES(?,?,?,?,1,?,?,?,?,?)`,
				id, r.Role, r.Content, r.Timestamp, uuid.NewString(), nullStr(r.DisplayKind), nullStr(r.DisplayMetadata), nullStr(r.Reasoning), nullStr(r.ReasoningContent))
			if e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return Session{}, err
	}
	child, _, err := db.LookupSession(id)
	return child, err
}

type RewindTarget struct {
	Selected              *EditPoint
	RowID                 int64
	UID                   string
	Ordinal               *int
	Undo                  int
	AllowEmpty, AllowDeep bool
}

type RewindRefusal struct {
	Code    int
	Message string
}

func (e *RewindRefusal) Error() string { return e.Message }

// Rewind keeps removed rows for recovery and invalidates their display copies.
// The provider, undo, and edit paths use the same exclusive lease.
func (r *ResumeTurn) Rewind(t RewindTarget) (int, error) {
	removed := 0
	err := r.db.withWrite(func(tx *sql.Tx) error {
		var held bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM session_turn_leases WHERE conversation_id=? AND holder=? AND expires_at>?)
			AND (SELECT COALESCE(MAX(id),0) FROM messages WHERE session_id=?)=?`, r.key, r.holder, time.Now().Unix(), r.id, r.last).Scan(&held); err != nil {
			return err
		}
		if !held {
			return errors.New("conversation has changed")
		}
		if p := t.Selected; p != nil {
			var revision int64
			if err := tx.QueryRow(`SELECT transcript_revision FROM sessions WHERE id=?`, r.id).Scan(&revision); err != nil {
				return err
			}
			if p.Last != r.last || p.Revision != revision || p.Row != t.RowID {
				return ErrEditChanged
			}
		}
		rows, err := tx.Query(`SELECT id,coalesce(message_uid,'') FROM messages WHERE session_id=? AND active=1
			AND role='user' AND COALESCE(display_kind,'') NOT IN ('hidden','steer') AND COALESCE(_compressed_summary,0)=0 ORDER BY id`, r.id)
		if err != nil {
			return err
		}
		var ids []int64
		index := -1
		for rows.Next() {
			var id int64
			var uid string
			if err = rows.Scan(&id, &uid); err != nil {
				rows.Close()
				return err
			}
			if (t.RowID != 0 || t.UID != "") && (t.RowID == 0 || id == t.RowID) && (t.UID == "" || uid == t.UID) {
				index = len(ids)
			}
			ids = append(ids, id)
		}
		if err = rows.Close(); err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if t.Undo > 0 {
			if len(ids) == 0 {
				return nil
			}
			index = max(0, len(ids)-t.Undo)
		} else {
			if t.RowID == 0 && t.UID == "" {
				return &RewindRefusal{4004, "ordinal-only truncation is unsafe for durable session history; include truncate_before_row_id"}
			}
			if index < 0 {
				return &RewindRefusal{4018, "truncation target not found; refresh the session history"}
			}
			if t.Ordinal != nil && *t.Ordinal != index {
				target := "truncate_before_row_id"
				if t.RowID == 0 {
					target = "truncate_before_message_id"
				}
				return &RewindRefusal{4030, fmt.Sprintf("truncate_before_user_ordinal (%d) does not match %s target turn (%d)", *t.Ordinal, target, index)}
			}
			if index == 0 && !t.AllowEmpty {
				return &RewindRefusal{4028, "truncation would erase the entire session transcript; resubmit with confirm_empty_truncate=true if this is intended"}
			}
			if len(ids)-index > 1 && !t.AllowDeep {
				return &RewindRefusal{4033, "truncation would archive later user turns; resubmit with confirm_deep_truncate=true if this is intended"}
			}
		}
		res, err := tx.Exec(`UPDATE messages SET active=0,compacted=0 WHERE session_id=? AND id>=? AND (active=1 OR compacted=1)`, r.id, ids[index])
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		removed = int(n)
		_, err = tx.Exec(`UPDATE sessions SET transcript_revision=transcript_revision+1,
			message_count=(SELECT count(*) FROM messages WHERE session_id=? AND active=1),
			tool_call_count=(SELECT coalesce(sum(CASE WHEN json_valid(tool_calls) THEN json_array_length(tool_calls) ELSE 0 END),0)
				FROM messages WHERE session_id=? AND active=1),last_activity_at=? WHERE id=?`, r.id, r.id, float64(time.Now().UnixNano())/1e9, r.id)
		return err
	})
	return removed, err
}
