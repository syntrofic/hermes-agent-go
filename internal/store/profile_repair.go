package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const oldNamespace = "agent:main:"

func SessionKeyProfile(key string) string {
	parts := strings.SplitN(key, ":", 3)
	if len(parts) != 3 || parts[0] != "agent" {
		return ""
	}
	switch parts[1] {
	case "main":
		return "default"
	case "main~":
		return "main"
	}
	return parts[1]
}

func ProfileNamespace(profile string) string {
	switch profile {
	case "default":
		return oldNamespace
	case "main":
		return "agent:main~:"
	}
	return "agent:" + profile + ":"
}

type ProfileSession struct {
	ID, Key, Label, Parent, ParentKey, Platform, Chat string
	Messages                                          int
	Ledgered                                          bool
}

func (db *DB) ProfileSessions() ([]ProfileSession, error) {
	ledger := "0"
	for _, pair := range [][2]string{{"session_admissions", "target_session_id"}, {"worker_executions", "session_id"}} {
		ok, err := db.HasTable(pair[0])
		if err != nil {
			return nil, err
		}
		if ok {
			ledger += " OR EXISTS(SELECT 1 FROM " + pair[0] + " a WHERE a." + pair[1] + "=s.id)"
		}
	}
	rows, err := db.SQL.Query(`SELECT s.id,s.session_key,COALESCE(s.profile_name,''),COALESCE(s.parent_session_id,''),COALESCE(p.session_key,''),COALESCE(s.source,''),COALESCE(s.chat_id,''),COALESCE(s.message_count,0),` + ledger + ` FROM sessions s LEFT JOIN sessions p ON p.id=s.parent_session_id WHERE s.session_key LIKE 'agent:%' ORDER BY s.started_at,s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ProfileSession
	for rows.Next() {
		var r ProfileSession
		if err = rows.Scan(&r.ID, &r.Key, &r.Label, &r.Parent, &r.ParentKey, &r.Platform, &r.Chat, &r.Messages, &r.Ledgered); err != nil {
			return nil, err
		}
		r.Label = strings.TrimSpace(r.Label)
		if SessionKeyProfile(r.Key) != "" {
			result = append(result, r)
		}
	}
	return result, rows.Err()
}

func (db *DB) StaleReceiptIDs(profile string) ([]string, error) {
	ns := ProfileNamespace(profile)
	rows, err := db.SQL.Query(`SELECT DISTINCT s.id FROM state_meta m JOIN sessions s ON m.key IN (?||s.id,?||s.id)
      WHERE substr(s.session_key,1,?)=? AND substr(`+jsonExtract("m.value", "$.route")+`,1,11)='agent:main:' ORDER BY s.id`, localPolicyPrefix, apiBindingPrefix, len(ns), ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}

func rekeyEntry(entry map[string]any, profile string, legacy map[string]bool) bool {
	changed := false
	if key, _ := entry["session_key"].(string); strings.HasPrefix(key, oldNamespace) {
		legacy[key] = true
		entry["session_key"] = ProfileNamespace(profile) + key[len(oldNamespace):]
		changed = true
	}
	if origin, ok := entry["origin"].(map[string]any); ok && origin["profile"] != profile {
		origin["profile"] = profile
		changed = true
	}
	return changed
}

func decodeRoute(raw string) map[string]any {
	var entry map[string]any
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if d.Decode(&entry) != nil {
		return nil
	}
	return entry
}

// RekeyProfile rewrites a session row, the durable local/API receipts and
// every matching routing entry together. Existing target routes always win.
func (db *DB) RekeyProfile(id, profile string) (int, error) {
	ns := ProfileNamespace(profile)
	count := 0
	err := db.withWrite(func(tx *sql.Tx) error {
		var key, origin string
		if err := tx.QueryRow("SELECT COALESCE(session_key,''),COALESCE(origin_json,'') FROM sessions WHERE id=?", id).Scan(&key, &origin); err != nil {
			return err
		}
		legacy := map[string]bool{oldNamespace + "local:dm:" + id: true}
		if strings.HasPrefix(key, oldNamespace) {
			legacy[key] = true
			key = ns + key[len(oldNamespace):]
			if _, err := tx.Exec("UPDATE sessions SET profile_name=?,session_key=? WHERE id=?", profile, key, id); err != nil {
				return err
			}
			count = 1
		}
		if !strings.HasPrefix(key, ns) {
			return fmt.Errorf("session %s changed namespace", id)
		}
		if data := decodeRoute(origin); data != nil && data["profile"] != profile {
			data["profile"] = profile
			encoded, err := json.Marshal(data)
			if err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE sessions SET origin_json=? WHERE id=?", string(encoded), id); err != nil {
				return err
			}
		}
		for _, prefix := range []string{localPolicyPrefix, apiBindingPrefix} {
			var value string
			err := tx.QueryRow("SELECT value FROM state_meta WHERE key=?", prefix+id).Scan(&value)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			data := decodeRoute(value)
			changed := false
			if route, _ := data["route"].(string); strings.HasPrefix(route, oldNamespace) {
				legacy[route] = true
				data["route"] = ns + route[len(oldNamespace):]
				changed = true
			}
			if entry, _ := data["entry"].(map[string]any); rekeyEntry(entry, profile, legacy) {
				changed = true
			}
			if changed {
				encoded, err := json.Marshal(data)
				if err != nil {
					return err
				}
				if _, err = tx.Exec("UPDATE state_meta SET value=? WHERE key=?", string(encoded), prefix+id); err != nil {
					return err
				}
			}
		}
		for old := range legacy {
			next := ns + old[len(oldNamespace):]
			rows, err := tx.Query("SELECT scope,entry_json FROM gateway_routing WHERE session_key=?", old)
			if err != nil {
				return err
			}
			entries := map[string]string{}
			for rows.Next() {
				var scope, payload string
				if err = rows.Scan(&scope, &payload); err != nil {
					rows.Close()
					return err
				}
				entries[scope] = payload
			}
			if err = rows.Err(); err != nil {
				return err
			}
			for scope, payload := range entries {
				if obj := decodeRoute(payload); rekeyEntry(obj, profile, map[string]bool{}) {
					b, err := json.Marshal(obj)
					if err != nil {
						return err
					}
					payload = string(b)
				}
				if _, err = tx.Exec("UPDATE OR IGNORE gateway_routing SET session_key=?,entry_json=? WHERE scope=? AND session_key=?", next, payload, scope, old); err != nil {
					return err
				}
				if _, err = tx.Exec("DELETE FROM gateway_routing WHERE scope=? AND session_key=?", scope, old); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return count, err
}

func (db *DB) RelabelTopic(chat, thread, key string) (map[string]int, error) {
	target := SessionKeyProfile(key)
	counts := map[string]int{"bindings_relabelled": 0, "bindings_duplicates_removed": 0, "mode_rows_relabelled": 0}
	if target == "" || target == "default" {
		return counts, nil
	}
	cols, err := tableInfo(db.SQL, "telegram_dm_topic_mode")
	if err != nil {
		return nil, err
	}
	err = db.withWrite(func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM telegram_dm_topic_bindings WHERE profile_name=? AND chat_id=? AND thread_id=?)", target, chat, thread).Scan(&exists); err != nil {
			return err
		}
		where := " WHERE profile_name='default' AND chat_id=? AND thread_id=? AND session_key=?"
		var result sql.Result
		label := "bindings_relabelled"
		var err error
		if exists {
			label = "bindings_duplicates_removed"
			result, err = tx.Exec("DELETE FROM telegram_dm_topic_bindings"+where, chat, thread, key)
		} else {
			result, err = tx.Exec("UPDATE telegram_dm_topic_bindings SET profile_name=?"+where, target, chat, thread, key)
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		counts[label] = int(n)
		if n > 0 && cols["profile_name"] {
			result, err = tx.Exec(`UPDATE telegram_dm_topic_mode SET profile_name=? WHERE profile_name='default' AND chat_id=?
             AND NOT EXISTS(SELECT 1 FROM telegram_dm_topic_mode WHERE profile_name=? AND chat_id=?)`, target, chat, target, chat)
			if err != nil {
				return err
			}
			n, err = result.RowsAffected()
			if err != nil {
				return err
			}
			counts["mode_rows_relabelled"] = int(n)
		}
		return nil
	})
	return counts, err
}

// ProfileMove copies immutable rows to the destination, then compares the
// complete transcript and usage rows before allowing the source to be retired.
// Both steps are independently retryable even for stores in WAL mode.
type ProfileMove struct {
	Session ProfileSession
	Profile string
	Status  string
	Moved   bool
}

func copyColumns(tx *sql.Tx, table string, skip []string) ([]string, error) {
	rows, err := tx.Query(`SELECT s.name FROM pragma_table_info(?, 'main') s JOIN pragma_table_info(?, 'peer') d ON s.name=d.name ORDER BY s.cid`, table, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		if !slices.Contains(skip, name) {
			columns = append(columns, `"`+strings.ReplaceAll(name, `"`, `""`)+`"`)
		}
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("no shared columns in %s", table)
	}
	return columns, rows.Err()
}

func checkMove(tx *sql.Tx, r ProfileSession) error {
	var current string
	var ledger bool
	err := tx.QueryRow(`SELECT session_key,EXISTS(SELECT 1 FROM session_admissions WHERE target_session_id=s.id)
        OR EXISTS(SELECT 1 FROM worker_executions WHERE session_id=s.id) FROM sessions s WHERE id=?`, r.ID).Scan(&current, &ledger)
	if err != nil {
		return err
	}
	if ledger || r.Key != current {
		return fmt.Errorf("session %s is ledgered or changed during repair", r.ID)
	}
	active, err := guardedTx(tx, []string{r.ID})
	if err != nil {
		return err
	}
	if active {
		return fmt.Errorf("session %s has an active turn", r.ID)
	}
	return nil
}

func copyProfileSession(tx *sql.Tx, m *ProfileMove) error {
	r := m.Session
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM peer.sessions WHERE id=?)", r.ID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		m.Status = "present"
		return nil
	}
	cols, err := copyColumns(tx, "sessions", nil)
	if err != nil {
		return err
	}
	expr := slices.Clone(cols)
	var args []any
	tail := []rune(r.ID)
	suffix := " (" + string(tail[max(0, len(tail)-12):]) + ")"
	for i, col := range cols {
		name := strings.Trim(col, `"`)
		expr[i] = "s." + col
		switch name {
		case "profile_name":
			expr[i] = "?"
			args = append(args, m.Profile)
		case "parent_session_id":
			expr[i] = "(SELECT id FROM peer.sessions WHERE id=s.parent_session_id)"
		case "title":
			expr[i] = "CASE WHEN EXISTS(SELECT 1 FROM peer.sessions WHERE title=s.title) THEN substr(s.title,1,?)||? ELSE s.title END"
			args = append(args, MaxTitleLength-len([]rune(suffix)), suffix)
		case "system_prompt_hash", "tool_names":
			var hash, prompt sql.NullString
			if err = tx.QueryRow("SELECT s."+col+",p.prompt FROM sessions s LEFT JOIN system_prompts p ON p.hash=s."+col+" WHERE s.id=?", r.ID).Scan(&hash, &prompt); err != nil {
				return err
			}
			if prompt.Valid {
				digest := fmt.Sprintf("%x", sha256.Sum256([]byte(prompt.String)))
				if _, err = tx.Exec("INSERT OR IGNORE INTO peer.system_prompts(hash,prompt) VALUES(?,?)", digest, prompt.String); err != nil {
					return err
				}
				expr[i] = "?"
				args = append(args, digest)
			} else if name == "system_prompt_hash" || len(hash.String) == 64 {
				expr[i] = "NULL"
			}
		}
	}
	if _, err = tx.Exec("INSERT INTO peer.sessions("+strings.Join(cols, ",")+") SELECT "+strings.Join(expr, ",")+" FROM main.sessions s WHERE s.id=?", append(args, r.ID)...); err != nil {
		return err
	}
	for _, table := range []string{"messages", "session_model_usage"} {
		skip := []string{}
		if table == "messages" {
			skip = []string{"id", "display_order"}
		}
		cols, err := copyColumns(tx, table, skip)
		if err != nil {
			return err
		}
		list := strings.Join(cols, ",")
		order := ""
		if table == "messages" {
			order = " ORDER BY id"
		}
		if _, err = tx.Exec("INSERT INTO peer."+table+"("+list+") SELECT "+list+" FROM main."+table+" WHERE session_id=?"+order, r.ID); err != nil {
			return err
		}
	}
	m.Status = "imported"
	return nil
}

func verifyMove(tx *sql.Tx, r ProfileSession) (bool, error) {
	var ownerOK bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM peer.sessions WHERE id=? AND session_key=?)", r.ID, r.Key).Scan(&ownerOK); err != nil || !ownerOK {
		return false, err
	}
	for _, table := range []string{"messages", "session_model_usage"} {
		var skip []string
		if table == "messages" {
			skip = []string{"id", "display_order"}
		}
		cols, err := copyColumns(tx, table, skip)
		if err != nil {
			return false, err
		}
		list := strings.Join(cols, ",")
		// EXCEPT over groups including multiplicity catches a partial earlier
		// copy, even with repeated identical messages and different row ids.
		query := "SELECT EXISTS(SELECT " + list + ",count(*) FROM main." + table + " WHERE session_id=? GROUP BY " + list + " EXCEPT SELECT " + list + ",count(*) FROM peer." + table + " WHERE session_id=? GROUP BY " + list + ")"
		var missing bool
		if err = tx.QueryRow(query, r.ID, r.ID).Scan(&missing); err != nil || missing {
			return false, err
		}
	}
	return true, nil
}

func (db *DB) MoveProfileSessions(dst *DB, moves []*ProfileMove) error {
	if len(moves) == 0 {
		return nil
	}
	if _, err := db.SQL.Exec("ATTACH DATABASE ? AS peer", dst.Path); err != nil {
		return err
	}
	defer db.SQL.Exec("DETACH DATABASE peer")
	if err := db.withWrite(func(tx *sql.Tx) error {
		pending := map[string]bool{}
		for _, m := range moves {
			pending[m.Session.ID] = true
		}
		for len(pending) > 0 {
			n := len(pending)
			for _, m := range moves {
				r := m.Session
				if !pending[r.ID] || pending[r.Parent] {
					continue
				}
				if err := checkMove(tx, r); err != nil {
					return err
				}
				if err := copyProfileSession(tx, m); err != nil {
					return err
				}
				delete(pending, r.ID)
			}
			if len(pending) == n {
				return errors.New("cyclic session parent links")
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return db.withWrite(func(tx *sql.Tx) error {
		incomplete := false
		for _, m := range moves {
			if err := checkMove(tx, m.Session); err != nil {
				return err
			}
			ok, err := verifyMove(tx, m.Session)
			if err != nil {
				return err
			}
			if !ok {
				m.Status = "copied_incomplete"
				incomplete = true
			}
		}
		if incomplete {
			return nil
		}
		for _, m := range moves {
			for _, query := range []string{"UPDATE sessions SET parent_session_id=NULL WHERE parent_session_id=?", "DELETE FROM messages WHERE session_id=?", "DELETE FROM session_model_usage WHERE session_id=?", "DELETE FROM sessions WHERE id=?"} {
				if _, err := tx.Exec(query, m.Session.ID); err != nil {
					return err
				}
			}
		}
		if err := deleteUnusedPrompts(tx); err != nil {
			return err
		}
		for _, m := range moves {
			m.Moved = true
		}
		return nil
	})
}

// ProfileRepairSnapshot publishes an owner-only snapshot before a cross-store
// mutation. Include both external mirrors which the repair may rewrite.
func ProfileRepairSnapshot(dir string) (string, error) {
	root := filepath.Join(dir, "state-snapshots")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() {
		return "", errors.New("unsafe snapshot directory")
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	stem := stamp + "-repair-profiles"
	id := stem
	for n := 2; ; n++ {
		if _, err := os.Lstat(filepath.Join(root, id)); os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", err
		}
		id = fmt.Sprintf("%s-%d", stem, n)
	}
	staging, err := os.MkdirTemp(root, ".repair-profiles-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	files := map[string]int64{}
	var size int64
	for _, name := range []string{"state.db", "config.yaml", ".env", "auth.json", "cron/jobs.json", "cron/executions.db", "gateway_state.json", "channel_directory.json", "channel_aliases.json", "processes.json", "gateway/discord_message_recovery.db", "projects.db", "response_store.db", "memory_store.db", "verification_evidence.db", "kanban.db", "feishu_comment_pairing.json", "gateway_voice_mode.json", "sessions/sessions.json"} {
		src := filepath.Join(dir, name)
		st, err := os.Lstat(src)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.Mode().IsRegular() {
			continue
		}
		if actual, err := filepath.EvalSymlinks(src); err != nil || actual != src {
			current, _ := filepath.EvalSymlinks(dir)
			if err != nil || actual != filepath.Join(current, name) {
				return "", fmt.Errorf("refusing external snapshot path %s", src)
			}
		}
		dest := filepath.Join(staging, name)
		if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return "", err
		}
		if strings.HasSuffix(name, ".db") {
			db, err := OpenReadOnly(src)
			if err != nil {
				return "", err
			}
			err = sqliteTransfer(db.SQL, dest, false)
			db.Close()
			if err != nil {
				return "", err
			}
			if err = os.Chmod(dest, 0600); err != nil {
				return "", err
			}
		} else {
			data, err := os.ReadFile(src)
			if err != nil {
				return "", err
			}
			if err = os.WriteFile(dest, data, 0600); err != nil {
				return "", err
			}
		}
		copied, err := os.Stat(dest)
		if err != nil {
			return "", err
		}
		files[name] = copied.Size()
		size += copied.Size()
	}
	info, err := json.MarshalIndent(map[string]any{"id": id, "label": "repair-profiles", "timestamp": stamp, "files": files, "file_count": len(files), "total_size": size, "failed_dbs": []string{}, "oversized_skipped": []string{}}, "", "  ")
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(staging, "manifest.json"), info, 0600); err != nil {
		return "", err
	}
	if err = os.Rename(staging, filepath.Join(root, id)); err != nil {
		return "", err
	}
	return id, nil
}
