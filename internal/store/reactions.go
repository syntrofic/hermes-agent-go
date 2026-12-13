package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Reaction is one author's tapback on a durable transcript row.
type Reaction struct {
	Emoji  string  `json:"emoji"`
	Author string  `json:"author"`
	At     float64 `json:"at"`
	Seen   bool    `json:"seen,omitempty"`
}

// LatestUserRowID returns the latest active text-bearing user row, walking
// back through user messages when messagesBack is positive.
func (db *DB) LatestUserRowID(sessionID string, messagesBack int) (int64, bool, error) {
	if sessionID == "" || messagesBack < 0 {
		return 0, false, nil
	}
	var id int64
	err := db.SQL.QueryRow(`SELECT id FROM messages
		WHERE session_id=? AND role='user' AND active=1
		AND content IS NOT NULL AND TRIM(content)!=''
		ORDER BY id DESC LIMIT 1 OFFSET ?`, sessionID, messagesBack).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	return id, err == nil, err
}

// MessageRoleInSession returns the role only when the active row belongs to
// the exact durable session. Compression ancestry is intentionally excluded.
func (db *DB) MessageRoleInSession(sessionID string, rowID int64) (string, bool, error) {
	var role string
	err := db.SQL.QueryRow(`SELECT role FROM messages
		WHERE id=? AND session_id=? AND active=1`, rowID, sessionID).Scan(&role)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return role, err == nil, err
}

// SetMessageReaction applies upstream tapback semantics. The same emoji from
// one author clears that author's slot, while other authors remain untouched.
// Rows must be active or compaction-archived in the visible resume lineage.
func (db *DB) SetMessageReaction(sessionID string, rowID int64, emoji, author string, now time.Time) ([]Reaction, bool, error) {
	if sessionID == "" || rowID <= 0 {
		return nil, false, nil
	}
	lineage := db.ResumeLineageIDs(sessionID)
	holders := make([]string, len(lineage))
	args := []any{rowID}
	for i, id := range lineage {
		holders[i] = "?"
		args = append(args, id)
	}
	var reactions []Reaction
	found := false
	err := db.withWrite(func(tx *sql.Tx) error {
		var raw sql.NullString
		if err := tx.QueryRow(`SELECT display_metadata FROM messages WHERE id=? AND session_id IN (`+
			strings.Join(holders, ",")+`) AND (active=1 OR compacted=1)`, args...).Scan(&raw); err != nil {
			if err == sql.ErrNoRows {
				return nil
			}
			return err
		}
		found = true
		meta := decodeReactionMetadata(raw.String)
		existing := reactionList(meta["reactions"])
		var previous *Reaction
		for i := range existing {
			if existing[i].Author == author {
				previous = &existing[i]
				break
			}
		}
		next := make([]Reaction, 0, len(existing)+1)
		for _, reaction := range existing {
			if reaction.Author != author {
				next = append(next, reaction)
			}
		}
		if emoji != "" && (previous == nil || previous.Emoji != emoji) {
			next = append(next, Reaction{Emoji: emoji, Author: author, At: float64(now.UnixNano()) / 1e9})
		}
		if len(next) == 0 {
			delete(meta, "reactions")
		} else {
			meta["reactions"] = next
		}
		encoded, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		var value any
		if len(meta) == 0 {
			value = nil
		} else {
			value = string(encoded)
		}
		if _, err := tx.Exec(`UPDATE messages SET display_metadata=? WHERE id=?`, value, rowID); err != nil {
			return err
		}
		reactions = next
		return nil
	})
	return reactions, found, err
}

// TakeUnseenReactions returns one author's unseen reactions and marks them
// announced. Message content is never rewritten.
func (db *DB) TakeUnseenReactions(sessionID, author string) ([]UnseenReaction, error) {
	if sessionID == "" {
		return nil, nil
	}
	lineage := db.ResumeLineageIDs(sessionID)
	holders := make([]string, len(lineage))
	args := make([]any, len(lineage))
	for i, id := range lineage {
		holders[i], args[i] = "?", id
	}
	var pending []UnseenReaction
	err := db.withWrite(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, role, content, display_metadata FROM messages
			WHERE session_id IN (`+strings.Join(holders, ",")+`) AND (active=1 OR compacted=1)
			AND json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END, '$.reactions') IS NOT NULL
			ORDER BY id`, args...)
		if err != nil {
			return err
		}
		type changedRow struct {
			id    int64
			meta  map[string]any
			items []Reaction
		}
		var changed []changedRow
		for rows.Next() {
			var id int64
			var role string
			var content, raw sql.NullString
			if err := rows.Scan(&id, &role, &content, &raw); err != nil {
				rows.Close()
				return err
			}
			meta := decodeReactionMetadata(raw.String)
			items := reactionList(meta["reactions"])
			next := append([]Reaction(nil), items...)
			rowChanged := false
			for i := range items {
				reaction := &items[i]
				if reaction.Author != author || reaction.Seen {
					continue
				}
				reaction.Seen = true
				next[i] = *reaction
				rowChanged = true
				text := content.String
				if strings.HasPrefix(text, contentJSONPrefix) {
					if decoded := decodeMessageContent(text); decoded != text {
						if s, ok := decoded.(string); ok {
							text = s
						} else {
							text = ""
						}
					}
				}
				pending = append(pending, UnseenReaction{RowID: id, Role: role, Emoji: reaction.Emoji, Text: text})
			}
			if rowChanged {
				meta["reactions"] = next
				changed = append(changed, changedRow{id: id, meta: meta, items: next})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, row := range changed {
			encoded, err := json.Marshal(row.meta)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE messages SET display_metadata=? WHERE id=?`, string(encoded), row.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("take unseen reactions: %w", err)
	}
	return pending, nil
}

// UnseenReaction is the next-turn model announcement for one tapback.
type UnseenReaction struct {
	RowID int64  `json:"row_id"`
	Role  string `json:"role"`
	Emoji string `json:"emoji"`
	Text  string `json:"text"`
}

func decodeReactionMetadata(raw string) map[string]any {
	meta := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return meta
	}
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return meta
	}
	if encoded, ok := value.(string); ok {
		if json.Unmarshal([]byte(encoded), &value) != nil {
			return meta
		}
	}
	if object, ok := value.(map[string]any); ok {
		meta = object
	}
	return meta
}

func reactionList(value any) []Reaction {
	items, ok := value.([]any)
	if !ok {
		if reactions, ok := value.([]Reaction); ok {
			return append([]Reaction(nil), reactions...)
		}
		return nil
	}
	out := make([]Reaction, 0, len(items))
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		emoji, _ := row["emoji"].(string)
		author, _ := row["author"].(string)
		at, _ := numberAsFloat(row["at"])
		seen, _ := row["seen"].(bool)
		out = append(out, Reaction{Emoji: emoji, Author: author, At: at, Seen: seen})
	}
	return out
}

func numberAsFloat(value any) (float64, bool) {
	switch n := value.(type) {
	case float64:
		return n, true
	case json.Number:
		v, err := n.Float64()
		return v, err == nil
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}
