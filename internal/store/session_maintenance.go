package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type MarkerCleanup struct {
	IDs    []int64
	Backup string
}

func staleMarkerIDs(q interface {
	Query(string, ...any) (*sql.Rows, error)
}) ([]int64, error) {
	rows, err := q.Query(`SELECT id,content FROM messages WHERE role='assistant' AND tool_calls IS NOT NULL AND tool_calls!='' AND typeof(content)='text'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		var content string
		if err = rows.Scan(&id, &content); err != nil {
			return nil, err
		}
		if traceToolMarker.MatchString(strings.TrimSpace(content)) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// CleanMarkers takes a complete backup before any change, then rechecks the
// candidate set in the same transaction that clears the marker content.
func (db *DB) CleanMarkers(dry, backup bool) (MarkerCleanup, error) {
	ids, err := staleMarkerIDs(db.SQL)
	result := MarkerCleanup{IDs: ids}
	if err != nil || dry || len(ids) == 0 {
		return result, err
	}
	if backup {
		result.Backup = db.Path + ".pre-clean-markers-backup-" + time.Now().Format("20060102_150405")
		if _, err = db.SQL.Exec("VACUUM INTO ?", result.Backup); err != nil {
			return result, err
		}
	}
	err = db.withWrite(func(tx *sql.Tx) error {
		ids, err := staleMarkerIDs(tx)
		if err != nil {
			return err
		}
		result.IDs = ids
		for len(ids) > 0 {
			size := min(800, len(ids))
			args := make([]any, size)
			for i, id := range ids[:size] {
				args[i] = id
			}
			if _, err = tx.Exec("UPDATE messages SET content='' WHERE id IN ("+placeholders(size)+")", args...); err != nil {
				return err
			}
			ids = ids[size:]
		}
		return nil
	})
	return result, err
}

type PromptFinding struct {
	ID        string `json:"id"`
	Chars     int    `json:"prompt_chars"`
	Reason    string `json:"reason"`
	signature [32]byte
}

func toolPinNames(raw string) (map[string]bool, bool) {
	var pin any
	if json.Unmarshal([]byte(raw), &pin) != nil {
		return nil, false
	}
	if obj, ok := pin.(map[string]any); ok {
		pin = obj["tools"]
	}
	items, ok := pin.([]any)
	if !ok {
		return nil, false
	}
	names := map[string]bool{}
	for _, item := range items {
		name, _ := item.(string)
		if obj, ok := item.(map[string]any); ok {
			function, _ := obj["function"].(map[string]any)
			name, _ = function["name"].(string)
		}
		if name == "" {
			return nil, false
		}
		names[name] = true
	}
	return names, true
}

const promptRows = `SELECT s.id,COALESCE(p.prompt,s.system_prompt,''),COALESCE(t.prompt,s.tool_names,'')
 FROM sessions s LEFT JOIN system_prompts p ON p.hash=s.system_prompt_hash
 LEFT JOIN system_prompts t ON t.hash=s.tool_names`

func promptSignature(prompt, pin string) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("%d:%s%s", len(prompt), prompt, pin)))
}

// PromptRepairs distinguishes positive skill_manage evidence from legacy,
// malformed, or memory-only pins. Specifying an ID overrides the detector.
func (db *DB) PromptRepairs(id string) (findings, skipped []PromptFinding, err error) {
	findings, skipped = []PromptFinding{}, []PromptFinding{}
	rows, err := db.SQL.Query(promptRows+` WHERE (?='' OR s.id=?) AND (s.system_prompt IS NOT NULL OR s.system_prompt_hash IS NOT NULL) ORDER BY s.started_at DESC`, id, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec PromptFinding
		var prompt, pin string
		if err = rows.Scan(&rec.ID, &prompt, &pin); err != nil {
			return nil, nil, err
		}
		if prompt == "" {
			continue
		}
		rec.Chars = utf8.RuneCountInString(prompt)
		rec.signature = promptSignature(prompt, pin)
		if id != "" {
			rec.Reason = "targeted clear"
			findings = append(findings, rec)
			continue
		}
		if strings.TrimSpace(prompt) == "" || strings.Contains(prompt, "## Skill Safety Rule") || strings.Contains(prompt, "When you work out a non-trivial workflow, record it with skill_manage for future reuse.") {
			continue
		}
		names, ok := toolPinNames(pin)
		switch {
		case !ok:
			rec.Reason = "skills markers missing but the tools[] pin is unavailable or unreadable"
			skipped = append(skipped, rec)
		case names["skill_manage"]:
			rec.Reason = "skill_manage guidance missing while the tools[] pin carries skill_manage"
			findings = append(findings, rec)
		case len(names) == 1 && names["memory"]:
			rec.Reason = "memory-only tools[] pin may be a user toolset; clear explicitly by SESSION_ID"
			skipped = append(skipped, rec)
		}
	}
	return findings, skipped, rows.Err()
}

func deleteUnusedPrompts(tx *sql.Tx) error {
	_, err := tx.Exec(`DELETE FROM system_prompts WHERE NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.system_prompt_hash=system_prompts.hash)
      AND NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.tool_names=system_prompts.hash)`)
	return err
}

// ClearPrompts fails closed if the prompt or the tool evidence changed while
// an operator was reviewing the report. No partial batch is committed.
func (db *DB) ClearPrompts(findings []PromptFinding) error {
	if len(findings) == 0 {
		return nil
	}
	return db.withWrite(func(tx *sql.Tx) error {
		for _, rec := range findings {
			var id, prompt, pin string
			if err := tx.QueryRow(promptRows+" WHERE s.id=?", rec.ID).Scan(&id, &prompt, &pin); err != nil {
				return err
			}
			if promptSignature(prompt, pin) != rec.signature {
				return fmt.Errorf("session %q changed since it was reported", id)
			}
			if _, err := tx.Exec("UPDATE sessions SET system_prompt=NULL,system_prompt_hash=NULL WHERE id=?", id); err != nil {
				return err
			}
		}
		return deleteUnusedPrompts(tx)
	})
}

const refreshProfileKey = "prompt_refresh.epoch"

// RequestPromptRefresh records a single monotonic request across profile and
// per-session scopes. Target compressed sessions at their surviving tip.
func (db *DB) RequestPromptRefresh(id string) (target string, count, epoch int, err error) {
	err = db.withWrite(func(tx *sql.Tx) error {
		key := refreshProfileKey
		if id != "" {
			tip, _, err := resumeTip(tx, id)
			if err != nil {
				return err
			}
			target = tip
			key += ":" + tip
			if err = tx.QueryRow(`SELECT COUNT(*) FROM sessions s LEFT JOIN system_prompts p ON p.hash=s.system_prompt_hash WHERE s.id=? AND COALESCE(p.prompt,s.system_prompt,'')!=''`, tip).Scan(&count); err != nil {
				return err
			}
		} else if err := tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE system_prompt_hash IS NOT NULL OR system_prompt IS NOT NULL").Scan(&count); err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(value AS INTEGER)),0)+1 FROM state_meta WHERE key=? OR substr(key,1,?)=?`, refreshProfileKey, len(refreshProfileKey)+1, refreshProfileKey+":").Scan(&epoch); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO state_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, fmt.Sprint(epoch))
		return err
	})
	return
}

// SystemPrompt restores the stored prefix until the requested epoch changes.
// The caller adds per-request instructions only after this cache boundary.
func (r *ResumeTurn) SystemPrompt(fresh string) (string, error) {
	var prompt string
	err := r.db.withWrite(func(tx *sql.Tx) error {
		var epoch, seen int
		err := tx.QueryRow(`SELECT COALESCE(p.prompt,s.system_prompt,''),
          (SELECT COALESCE(MAX(CAST(value AS INTEGER)),0) FROM state_meta WHERE key IN (?,?)),
          CASE WHEN json_valid(s.model_config) THEN CASE WHEN json_type(s.model_config,'$.prompt_refresh_epoch')='integer'
           THEN json_extract(s.model_config,'$.prompt_refresh_epoch') ELSE 0 END ELSE 0 END
          FROM sessions s LEFT JOIN system_prompts p ON p.hash=s.system_prompt_hash WHERE s.id=?
          AND EXISTS(SELECT 1 FROM session_turn_leases WHERE conversation_id=? AND holder=? AND expires_at>?)`,
			refreshProfileKey, refreshProfileKey+":"+r.id, r.id, r.key, r.holder, time.Now().Unix()).Scan(&prompt, &epoch, &seen)
		if err != nil {
			return err
		}
		if prompt != "" && seen >= epoch {
			return nil
		}
		prompt = fresh
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(prompt)))
		if _, err = tx.Exec("INSERT OR IGNORE INTO system_prompts(hash,prompt) VALUES(?,?)", hash, prompt); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE sessions SET system_prompt_hash=?,system_prompt=NULL,model_config=CASE WHEN ?>0 THEN
            json_set(CASE WHEN json_valid(model_config) AND json_type(model_config)='object' THEN model_config ELSE '{}' END,'$.prompt_refresh_epoch',?)
            ELSE model_config END WHERE id=?`, hash, epoch, epoch, r.id); err != nil {
			return err
		}
		return deleteUnusedPrompts(tx)
	})
	return prompt, err
}
