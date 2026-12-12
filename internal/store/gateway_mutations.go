package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type GatewayMutation struct {
	SessionID, RequestID, Operation string
	Revision                        int64
	Generation                      *int64
	Payload                         map[string]any
}

func (m GatewayMutation) fingerprints(principal string) (string, string) {
	identity := func(value any) string {
		return ownerDigest(ownerJSON(map[string]any{"target": m.SessionID, "payload": value}))
	}
	key := "gateway.mutation.v1." + identity(map[string]string{"principal": principal, "request": m.RequestID})
	args := map[string]any{"operation": m.Operation, "payload": m.Payload, "expected_revision": m.Revision}
	if m.Generation != nil {
		args["expected_generation"] = *m.Generation
	}
	return key, identity(args)
}

func (m GatewayMutation) valid() bool {
	if strings.TrimSpace(m.RequestID) == "" || strings.TrimSpace(m.SessionID) == "" || m.Revision < 0 || m.Generation != nil && *m.Generation < 0 || (len(m.Payload) == 0 && m.Operation != "delete") {
		return false
	}
	switch m.Operation {
	case "import":
		sessions, ok := m.Payload["sessions"].([]any)
		return len(m.Payload) == 1 && ok && len(sessions) > 0 && len(sessions) <= 500
	case "archive":
		if len(m.Payload) != 1 || m.Payload["archived"] == nil {
			return false
		}
	case "rename":
		if len(m.Payload) != 1 || m.Payload["title"] == nil {
			return false
		}
	case "delete":
		return len(m.Payload) == 0
	case "sidebar":
	default:
		return false
	}
	for k, v := range m.Payload {
		switch k {
		case "title":
			if _, ok := v.(string); !ok {
				return false
			}
		case "archived", "hidden", "pinned", "unread":
			if _, ok := v.(bool); !ok {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// MutateGatewaySession commits an exact-retry receipt with its write. The
// runtime fence is checked even on a retry and the digest covers both fences.
func (db *DB) MutateGatewaySession(o GatewayOwner, m GatewayMutation) (map[string]any, error) {
	return db.mutateAsOwner(o, m, true)
}

// MutateReservedSession is for a standalone, same-user dashboard. Its
// caller holds the profile's exclusive gateway.lock for the entire write.
// An offline edit must not rotate the epoch or recover unrelated turns.
func (db *DB) MutateReservedSession(reservation *os.File, m GatewayMutation) (map[string]any, error) {
	dir := filepath.Dir(db.Path)
	if reservation == nil || reservation.Name() != filepath.Join(dir, "gateway.lock") {
		return nil, ownerRefusal("profile_mismatch")
	}
	file, err := reservation.Stat()
	if err != nil {
		return nil, err
	}
	path, err := os.Lstat(reservation.Name())
	if err != nil || !os.SameFile(file, path) || !file.Mode().IsRegular() {
		return nil, ownerRefusal("storage_unavailable")
	}
	return db.mutateAsOwner(GatewayOwner{Profile: dir, Principal: fmt.Sprintf("uid:%d", os.Getuid())}, m, false)
}

func (db *DB) mutateAsOwner(o GatewayOwner, m GatewayMutation, live bool) (map[string]any, error) {
	if !m.valid() {
		return nil, ownerRefusal("invalid_params")
	}
	key, digest := m.fingerprints(o.Principal)
	var result map[string]any
	err := db.withWrite(func(tx *sql.Tx) error {
		if live {
			if err := ownerFence(tx, o); err != nil {
				return err
			}
		}
		saved, err := ownerMeta(tx, key)
		if err != nil {
			return err
		}
		if saved != "" {
			var record struct {
				Digest string
				Result map[string]any
			}
			dec := json.NewDecoder(strings.NewReader(saved))
			dec.UseNumber()
			if dec.Decode(&record) != nil || record.Result == nil {
				return ownerRefusal("storage_unavailable")
			}
			if digest != record.Digest {
				return ownerRefusal("admission_conflict")
			}
			result = record.Result
			return nil
		}
		var revision, generation int64
		counters := func() error {
			return tx.QueryRow("SELECT runtime_revision,runtime_generation FROM sessions WHERE id=?", m.SessionID).Scan(&revision, &generation)
		}
		err = counters()
		existing := err == nil
		if !existing && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !existing && m.Operation != "import" {
			return ownerRefusal("not_found")
		}
		if existing && m.Operation != "import" {
			binding, err := db.authorizeOwnerSession(tx, o, m.SessionID)
			if err != nil {
				return err
			}
			if binding == nil {
				bound, err := ownerHistory(tx, o, m.SessionID)
				if err != nil {
					return err
				}
				if !bound {
					if err = writeOwnerMeta(tx, historyPrefix+m.SessionID, []string{o.Profile, o.Principal}); err != nil {
						return err
					}
				}
			}
		}
		result = map[string]any{"session_id": m.SessionID, "operation": m.Operation, "revision": revision, "execution_generation": generation}
		if revision != m.Revision {
			return ownerRefusal("revision_conflict")
		}
		if m.Generation != nil && (!existing || generation != *m.Generation) {
			return ownerRefusal("stale_generation")
		}
		if m.Operation == "delete" {
			removed, e := deleteSessionTx(tx, m.SessionID, nil, func(ids []string) error {
				for _, id := range ids {
					if _, e := ownerHistory(tx, o, id); e != nil {
						return e
					}
					var stamp string
					if e := tx.QueryRow("SELECT coalesce(user_id,'') FROM sessions WHERE id=?", id).Scan(&stamp); e != nil {
						return e
					}
					if stamp != "" && stamp != o.Principal {
						return ownerRefusal("permission_denied")
					}
				}
				return nil
			})
			var busy *ErrSessionWriteGuarded
			if errors.As(e, &busy) {
				return ownerRefusal("session_busy")
			}
			if e != nil {
				return e
			}
			result["deleted_ids"] = removed
			result["revision"] = revision + 1
			return writeOwnerMeta(tx, key, map[string]any{"digest": digest, "result": result})
		}
		var affected []string
		if m.Operation == "import" {
			affected, err = importGatewaySessions(tx, o, m, result)
		} else {
			affected, err = applyGatewayMetadata(tx, o, m, result)
		}
		if err != nil {
			return err
		}
		for _, id := range affected {
			if _, err = tx.Exec("UPDATE sessions SET runtime_revision=runtime_revision+1 WHERE id=?", id); err != nil {
				return err
			}
		}
		if err = counters(); err != nil {
			return err
		}
		result["revision"], result["execution_generation"] = revision, generation
		return writeOwnerMeta(tx, key, map[string]any{"digest": digest, "result": result})
	})
	return result, err
}

func applyGatewayMetadata(tx *sql.Tx, o GatewayOwner, m GatewayMutation, result map[string]any) ([]string, error) {
	rows, err := tx.Query(lineageCTE()+"SELECT id FROM lineage", m.SessionID, m.SessionID)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids[id] = true
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for id := range ids {
		if id == m.SessionID {
			continue
		}
		if _, err = ownerHistory(tx, o, id); err != nil {
			return nil, err
		}
		var stamp string
		if err = tx.QueryRow("SELECT coalesce(user_id,'') FROM sessions WHERE id=?", id).Scan(&stamp); err != nil {
			return nil, err
		}
		if stamp != "" && stamp != o.Principal {
			return nil, ownerRefusal("permission_denied")
		}
	}
	for _, name := range []string{"title", "archived", "hidden", "pinned", "unread"} {
		value, ok := m.Payload[name]
		if !ok {
			continue
		}
		if name == "title" {
			title, err := SanitizeTitle(value.(string))
			if err != nil {
				return nil, ownerRefusal("invalid_params")
			}
			tip, _, err := resumeTip(tx, m.SessionID)
			if err != nil {
				return nil, err
			}
			var old string
			if title != "" {
				err = tx.QueryRow("SELECT id FROM sessions WHERE title=? AND id!=?", title, tip).Scan(&old)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return nil, err
				}
			}
			for id := range ids {
				if id != tip && title != "" {
					continue
				}
				if _, err = setUserTitleTx(tx, id, title); err != nil {
					var conflict *TitleError
					if errors.As(err, &conflict) {
						return nil, ownerRefusal("title_conflict")
					}
					return nil, err
				}
			}
			if old != "" {
				ids[old] = true
			}
			result[name] = nullStr(title)
			continue
		}
		column := name
		var stored any = value
		if name == "unread" {
			column = "last_read_at"
			stored = float64(0)
			if !value.(bool) {
				stored = float64(time.Now().UnixNano()) / 1e9
			}
		}
		if _, err = setLineageColumn(tx, column, m.SessionID, stored); err != nil {
			return nil, err
		}
		result[name] = value
	}
	return slices.Sorted(maps.Keys(ids)), nil
}

type importRecord map[string]any

func (r importRecord) textFields(names ...string) bool {
	for _, key := range names {
		if r[key] != nil {
			if _, ok := r[key].(string); !ok {
				return false
			}
		}
	}
	return true
}

func importedInteger(v any, fallback int64) int64 {
	switch n := v.(type) {
	case bool:
		if n {
			return 1
		}
		return 0
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		if n >= math.MinInt64 && n < math.MaxInt64 {
			return int64(n)
		}
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
	case string:
		if i, err := strconv.ParseInt(n, 10, 64); err == nil {
			return i
		}
	}
	return fallback
}

func importedFloat(v any) any {
	if v == nil {
		return nil
	}
	n, err := strconv.ParseFloat(strings.Trim(ownerJSON(v), "\""), 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
		return nil
	}
	return n
}

func validImportedTime(v any) bool {
	if v == nil {
		return true
	}
	n, ok := importedFloat(v).(float64)
	return ok && n >= -62135596800 && n < 253402300800
}

func importedJSON(v any) any {
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ownerJSON(v)
}

func insertImportedRow(tx *sql.Tx, table string, row importRecord) error {
	// Callers build this map from fixed schema fields only.
	cols := slices.Sorted(maps.Keys(row))
	values := make([]any, len(cols))
	for i, k := range cols {
		values[i] = row[k]
	}
	_, err := tx.Exec("INSERT INTO "+table+"("+strings.Join(cols, ",")+") VALUES("+placeholders(len(cols))+")", values...)
	return err
}

func importGatewayMessages(tx *sql.Tx, id string, items []any, start float64) error {
	live, tools := 0, 0
	text := []string{"tool_call_id", "tool_name", "effect_disposition", "finish_reason", "reasoning", "reasoning_content", "platform_message_id"}
	for i, v := range items {
		raw, ok := v.(map[string]any)
		msg := importRecord(raw)
		role, _ := msg["role"].(string)
		if !ok || role == "" || !msg.textFields(text...) || !msg.textFields("message_id") || !validImportedTime(msg["timestamp"]) {
			return ownerRefusal("invalid_params")
		}
		var content any = msg["content"]
		switch typed := content.(type) {
		case map[string]any, []any:
			content = contentJSONPrefix + ownerJSON(typed)
		case string:
			if strings.HasPrefix(typed, contentJSONPrefix) {
				content = contentJSONPrefix + ownerJSON(typed)
			}
		case json.Number:
			if n, e := typed.Int64(); e == nil {
				content = n
			} else if n, e := typed.Float64(); e == nil && strings.ContainsAny(typed.String(), ".eE") {
				content = n
			} else {
				return ownerRefusal("invalid_params")
			}
		}
		active := importedInteger(msg["active"], 1) != 0
		row := importRecord{"role": role, "content": content, "session_id": id, "timestamp": start + float64(i)*.001, "message_uid": uuid.NewString(),
			"active": active, "compacted": !active && importedInteger(msg["compacted"], 0) != 0}
		if msg["timestamp"] != nil {
			row["timestamp"] = importedFloat(msg["timestamp"])
		}
		if msg["token_count"] != nil {
			n, err := strconv.ParseInt(ownerJSON(msg["token_count"]), 10, 64)
			if err != nil {
				return ownerRefusal("invalid_params")
			}
			row["token_count"] = n
		}
		for _, k := range text {
			row[k] = msg[k]
		}
		if row["platform_message_id"] == nil {
			row["platform_message_id"] = msg["message_id"]
		}
		for _, k := range []string{"reasoning_details", "codex_reasoning_items", "codex_message_items", "absorbed_message_uids", "tool_call_uids", "tool_calls"} {
			row[k] = importedJSON(msg[k])
		}
		if active {
			live++
			if s, ok := row["tool_calls"].(string); ok {
				var calls []any
				if json.Unmarshal([]byte(s), &calls) == nil {
					tools += len(calls)
				}
			}
		}
		if err := insertImportedRow(tx, "messages", row); err != nil {
			return err
		}
	}
	_, err := tx.Exec("UPDATE sessions SET message_count=?,tool_call_count=? WHERE id=?", live, tools, id)
	return err
}

func importGatewaySessions(tx *sql.Tx, o GatewayOwner, m GatewayMutation, result map[string]any) ([]string, error) {
	imported, skipped := []string{}, []string{}
	fresh, seen := map[string]bool{}, map[string]bool{}
	parents := map[string]string{}
	count, size := 0, 0
	text := []string{"user_id", "model", "end_reason", "cwd", "git_branch", "git_repo_root", "billing_provider", "billing_base_url", "billing_mode", "cost_status", "cost_source", "pricing_version", "title"}
	for i, v := range m.Payload["sessions"].([]any) {
		raw, ok := v.(map[string]any)
		input := importRecord(raw)
		id, _ := input["id"].(string)
		if !ok || strings.TrimSpace(id) == "" || seen[id] || i == 0 && id != m.SessionID || !input.textFields(text...) || !input.textFields("source", "parent_session_id", "system_prompt") || !validImportedTime(input["started_at"]) {
			return nil, ownerRefusal("invalid_params")
		}
		seen[id] = true
		measured := maps.Clone(input)
		delete(measured, "timings")
		n := len(ownerJSON(measured))
		size += n
		messages, valid := input["messages"].([]any)
		count += len(messages)
		if input["messages"] != nil && !valid || len(messages) > 10000 || count > 50000 || n > 5<<20 || size > 25<<20 {
			return nil, ownerRefusal("invalid_params")
		}
		if raw, e := ownerMeta(tx, retiredPrefix+id); e != nil || raw != "" {
			return nil, ownerRefusal("admission_conflict")
		}
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?)", id).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			skipped = append(skipped, id)
			continue
		}
		if err := writeOwnerMeta(tx, historyPrefix+id, []string{o.Profile, o.Principal}); err != nil {
			return nil, err
		}
		started := float64(time.Now().UnixNano()) / 1e9
		if input["started_at"] != nil {
			started = importedFloat(input["started_at"]).(float64)
		}
		source, _ := input["source"].(string)
		if source == "" {
			source = "import"
		}
		row := importRecord{"id": id, "source": source, "started_at": started}
		for _, key := range text {
			row[key] = input[key]
		}
		if config, ok := importedJSON(input["model_config"]).(string); ok {
			var obj map[string]any
			if json.Unmarshal([]byte(config), &obj) != nil || obj == nil {
				return nil, ownerRefusal("invalid_params")
			}
			row["model_config"] = config
		}
		if prompt, _ := input["system_prompt"].(string); prompt != "" {
			hash := ownerDigest(prompt)
			if _, err := tx.Exec("INSERT OR IGNORE INTO system_prompts(hash,prompt) VALUES(?,?)", hash, prompt); err != nil {
				return nil, err
			}
			row["system_prompt_hash"] = hash
		}
		for _, key := range []string{"input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "reasoning_tokens", "api_call_count"} {
			if num, ok := input[key].(json.Number); ok && !strings.ContainsAny(num.String(), ".eE") {
				if _, err := num.Int64(); err != nil {
					return nil, ownerRefusal("invalid_params")
				}
			}
			row[key] = importedInteger(input[key], 0)
		}
		for _, key := range []string{"archived", "pinned", "hidden", "auto_archived"} {
			row[key] = importedInteger(input[key], 0) != 0
		}
		if row["archived"] == false {
			row["auto_archived"] = false
		}
		for _, key := range []string{"ended_at", "estimated_cost_usd", "actual_cost_usd"} {
			row[key] = importedFloat(input[key])
		}
		if err := insertImportedRow(tx, "sessions", row); err != nil {
			return nil, err
		}
		if err := importGatewayMessages(tx, id, messages, started); err != nil {
			return nil, err
		}
		if parent, _ := input["parent_session_id"].(string); parent != "" {
			parents[id] = parent
		}
		imported = append(imported, id)
		fresh[id] = true
	}
	detached := 0
	for _, id := range imported {
		parent := parents[id]
		if parent == "" || fresh[parent] {
			continue
		}
		bound, err := ownerHistory(tx, o, parent)
		if err != nil || !bound {
			delete(parents, id)
			detached++
		}
	}
	for _, id := range imported {
		parent := parents[id]
		if parent == "" {
			continue
		}
		visited := map[string]bool{id: true}
		valid := true
		for target := parent; target != ""; {
			if visited[target] {
				valid = false
				break
			}
			visited[target] = true
			if next, ok := parents[target]; ok {
				target = next
				continue
			}
			var next string
			err := tx.QueryRow("SELECT coalesce(parent_session_id,'') FROM sessions WHERE id=?", target).Scan(&next)
			if errors.Is(err, sql.ErrNoRows) {
				valid = false
				break
			}
			if err != nil {
				return nil, err
			}
			target = next
		}
		if !valid {
			delete(parents, id)
			detached++
			continue
		}
		if _, err := tx.Exec("UPDATE sessions SET parent_session_id=? WHERE id=?", parent, id); err != nil {
			return nil, err
		}
	}
	maps.Copy(result, map[string]any{"ok": true, "imported": len(imported), "skipped": len(skipped), "imported_ids": imported, "skipped_ids": skipped, "detached": detached, "errors": []any{}})
	return imported, nil
}
