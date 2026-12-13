package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Session is a row in sessions (fields needed for first-pass CRUD / list).
type Session struct {
	ID            string
	Source        string
	CreatedSource string
	Title         string
	Model         string
	StartedAt     float64
	EndedAt       *float64
	EndReason     string
	MessageCount  int
	ParentID      string
	SessionKey    string
	CWD           string
	ModelConfig   string
}

// Message is a row in messages (fields needed for first-pass CRUD).
type Message struct {
	ID                int64
	SessionID         string
	Role              string
	Content           string
	APIContent        string
	Timestamp         float64
	ToolCallID        string
	ToolName          string
	ToolCalls         string // JSON array, official tool_calls column
	DisplayKind       string
	DisplayMetadata   string
	Reasoning         string
	ReasoningContent  string
	CompressedSummary bool
	Active            bool
	Compacted         bool
	MessageUID        string
	AbsorbedUIDs      string
	DisplayOrder      int64
	HasDisplayOrder   bool
	DisplayIdentity   []byte
}

// CreateSession inserts a new session row. Empty ID is filled with a UUID.
func (db *DB) CreateSession(s Session) (Session, error) {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.Source == "" {
		s.Source = "local"
	}
	if s.StartedAt == 0 {
		s.StartedAt = float64(time.Now().UnixNano()) / 1e9
	}
	_, err := db.SQL.Exec(`
INSERT INTO sessions (id, source, created_source, title, model, started_at, session_key, parent_session_id)
VALUES (?, ?, ?, nullif(?, ''), nullif(?, ''), ?, nullif(?, ''), nullif(?, ''))
`, s.ID, s.Source, nullStr(s.CreatedSource), s.Title, s.Model, s.StartedAt, s.SessionKey, s.ParentID)
	if err != nil {
		return s, fmt.Errorf("create session: %w", err)
	}
	return s, nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// LookupSession loads one sessions row including cwd / model_config (ACP restore).
func (db *DB) LookupSession(id string) (Session, bool, error) {
	var s Session
	var created, title, model, reason, parent, key, cwd, mc *string
	var ended *float64
	err := db.SQL.QueryRow(`
SELECT id, source, created_source, title, model, started_at, ended_at, end_reason,
       COALESCE(message_count, 0), parent_session_id, session_key,
       COALESCE(cwd, ''), COALESCE(model_config, '')
FROM sessions WHERE id = ?`, id).Scan(
		&s.ID, &s.Source, &created, &title, &model, &s.StartedAt, &ended, &reason,
		&s.MessageCount, &parent, &key, &cwd, &mc,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, false, nil
		}
		return Session{}, false, err
	}
	s.CreatedSource = deref(created)
	s.Title = deref(title)
	s.Model = deref(model)
	s.EndReason = deref(reason)
	s.ParentID = deref(parent)
	s.SessionKey = deref(key)
	s.EndedAt = ended
	s.CWD = deref(cwd)
	s.ModelConfig = deref(mc)
	return s, true, nil
}

// GetSession loads a session by id.
func (db *DB) GetSession(id string) (Session, bool, error) {
	var s Session
	var created, title, model, reason, parent, key *string
	var ended *float64
	err := db.SQL.QueryRow(`
SELECT id, source, created_source, title, model, started_at, ended_at, end_reason,
       COALESCE(message_count, 0), parent_session_id, session_key
FROM sessions WHERE id = ?`, id).Scan(
		&s.ID, &s.Source, &created, &title, &model, &s.StartedAt, &ended, &reason,
		&s.MessageCount, &parent, &key,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, false, nil
		}
		return Session{}, false, err
	}
	s.CreatedSource = deref(created)
	s.Title = deref(title)
	s.Model = deref(model)
	s.EndReason = deref(reason)
	s.ParentID = deref(parent)
	s.SessionKey = deref(key)
	s.EndedAt = ended
	return s, true, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ListSessions returns sessions ordered by started_at DESC (sessions list default).
func (db *DB) ListSessions() ([]Session, error) {
	rows, err := db.SQL.Query(`
SELECT id, source, created_source, title, model, started_at, ended_at, end_reason,
       COALESCE(message_count, 0), parent_session_id, session_key
FROM sessions ORDER BY started_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var s Session
		var created, title, model, reason, parent, key *string
		var ended *float64
		if err := rows.Scan(&s.ID, &s.Source, &created, &title, &model, &s.StartedAt, &ended, &reason,
			&s.MessageCount, &parent, &key); err != nil {
			return nil, err
		}
		s.CreatedSource = deref(created)
		s.Title = deref(title)
		s.Model = deref(model)
		s.EndReason = deref(reason)
		s.ParentID = deref(parent)
		s.SessionKey = deref(key)
		s.EndedAt = ended
		out = append(out, s)
	}
	return out, rows.Err()
}

// AppendMessage inserts a transcript row and bumps sessions.message_count.
func (db *DB) AppendMessage(m Message) (Message, error) {
	if m.Timestamp == 0 {
		m.Timestamp = float64(time.Now().UnixNano()) / 1e9
	}
	res, err := db.SQL.Exec(`
INSERT INTO messages (session_id, role, content, api_content, timestamp, active, tool_call_id, tool_name, tool_calls)
VALUES (?, ?, ?, nullif(?, ''), ?, 1, nullif(?, ''), nullif(?, ''), nullif(?, ''))`,
		m.SessionID, m.Role, m.Content, m.APIContent, m.Timestamp, m.ToolCallID, m.ToolName, m.ToolCalls)
	if err != nil {
		return m, fmt.Errorf("append message: %w", err)
	}
	id, _ := res.LastInsertId()
	m.ID = id
	if _, err := db.SQL.Exec(`UPDATE sessions SET message_count = COALESCE(message_count, 0) + 1, last_activity_at = ? WHERE id = ?`, m.Timestamp, m.SessionID); err != nil {
		return m, err
	}
	return m, nil
}

// ListMessages returns active messages for a session in timestamp/id order.
func (db *DB) ListMessages(sessionID string) ([]Message, error) {
	rows, err := db.SQL.Query(`
SELECT id, session_id, role, content, COALESCE(api_content, ''), timestamp, tool_call_id, tool_name, tool_calls
FROM messages WHERE session_id = ? AND COALESCE(active, 1) = 1
ORDER BY timestamp, id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var content, apiContent, tcid, tname, tcalls *string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &content, &apiContent, &m.Timestamp, &tcid, &tname, &tcalls); err != nil {
			return nil, err
		}
		m.Content = deref(content)
		m.APIContent = deref(apiContent)
		m.ToolCallID = deref(tcid)
		m.ToolName = deref(tname)
		m.ToolCalls = deref(tcalls)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SchemaVersion reads the stamped version.
func (db *DB) SchemaVersion() (int, error) {
	var v int
	err := db.SQL.QueryRow(`SELECT version FROM schema_version LIMIT 1`).Scan(&v)
	return v, err
}
