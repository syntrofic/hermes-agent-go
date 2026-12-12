package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// GatewayOwner is minted by the authenticated profile listener. Its identity
// must never be assembled from client-supplied request parameters.
type GatewayOwner struct {
	Profile, Principal, Instance string
	Epoch                        int64
}

const historyPrefix = "gateway.history_control.v1."
const processPrefix = "gateway.owner_process.v1."
const resultPrefix = "gateway.admission.result.v1."

type gatewayProcess struct {
	Profile   string `json:"profile"`
	Principal string `json:"principal"`
	Instance  string `json:"instance"`
	PID       int    `json:"pid"`
}

func ownerRefusal(reason string) error { return &AuthorityRefusal{Reason: reason} }

func ownerJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func ownerDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func ownerFence(tx *sql.Tx, owner GatewayOwner) error {
	var current bool
	err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM runtime_epoch WHERE singleton=1 AND epoch=? AND instance_id=?)", owner.Epoch, owner.Instance).Scan(&current)
	if err != nil {
		return err
	}
	if !current {
		return ownerRefusal("stale_epoch")
	}
	return nil
}

func ownerMeta(tx *sql.Tx, key string) (string, error) {
	var raw string
	err := tx.QueryRow("SELECT value FROM state_meta WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err == nil && raw == "" {
		return "", ownerRefusal("storage_unavailable")
	}
	return raw, err
}

func writeOwnerMeta(tx *sql.Tx, key string, v any) error {
	raw := ownerJSON(v)
	if raw == "" {
		return ownerRefusal("invalid_params")
	}
	_, err := tx.Exec("INSERT INTO state_meta(key,value) VALUES(?,?)", key, raw)
	return err
}

// StartGatewayOwner advances the singleton fence in the same transaction as
// crash recovery. An old started turn becomes unknown only for the same local
// principal, a provably exited process and no surviving conversation lease.
func (db *DB) StartGatewayOwner(profile, instance string) (GatewayOwner, error) {
	out := GatewayOwner{Profile: profile, Principal: fmt.Sprintf("uid:%d", os.Getuid()), Instance: instance}
	if filepath.Clean(filepath.Dir(db.Path)) != filepath.Clean(profile) || instance == "" {
		return out, ownerRefusal("profile_mismatch")
	}
	err := db.withWrite(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO runtime_epoch(singleton,epoch,instance_id) VALUES(1,1,?)
            ON CONFLICT(singleton) DO UPDATE SET epoch=epoch+1,instance_id=excluded.instance_id RETURNING epoch`, instance).Scan(&out.Epoch); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT admission_id,target_session_id,owner_epoch FROM session_admissions
            WHERE status='started' AND principal_id=? AND owner_epoch < ?`, out.Principal, out.Epoch)
		if err != nil {
			return err
		}
		type pending struct {
			id, session string
			epoch       int64
		}
		var candidates []pending
		for rows.Next() {
			var p pending
			if err = rows.Scan(&p.id, &p.session, &p.epoch); err != nil {
				rows.Close()
				return err
			}
			candidates = append(candidates, p)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, p := range candidates {
			raw, e := ownerMeta(tx, processPrefix+strconv.FormatInt(p.epoch, 10))
			var proc gatewayProcess
			if e != nil || json.Unmarshal([]byte(raw), &proc) != nil || proc.Profile != out.Profile || proc.Principal != out.Principal || proc.Instance == "" || proc.PID < 1 || !staleHolder(fmt.Sprintf("pid=%d", proc.PID), 1, 0) {
				continue
			}
			blocked, err := ownerGuarded(tx, p.session)
			if err != nil {
				return err
			}
			if blocked {
				continue
			}
			if _, err = tx.Exec("UPDATE session_admissions SET status='unknown' WHERE admission_id=? AND status='started' AND principal_id=? AND owner_epoch=?", p.id, out.Principal, p.epoch); err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE sessions SET runtime_revision=runtime_revision+1 WHERE id=?", p.session); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(`DELETE FROM state_meta WHERE key GLOB ? AND NOT EXISTS(
            SELECT 1 FROM session_admissions WHERE status='started' AND ? || owner_epoch=state_meta.key)`, processPrefix+"*", processPrefix); err != nil {
			return err
		}
		return writeOwnerMeta(tx, processPrefix+strconv.FormatInt(out.Epoch, 10), gatewayProcess{profile, out.Principal, instance, os.Getpid()})
	})
	return out, err
}

func ownerGuarded(tx *sql.Tx, sid string) (bool, error) {
	now := float64(time.Now().UnixNano()) / 1e9
	for _, q := range [][2]string{
		{"SELECT holder,expires_at FROM session_turn_leases WHERE conversation_id=?", turnLeaseKeyTx(tx, sid)},
		{"SELECT holder,expires_at FROM compression_locks WHERE session_id=?", sid},
	} {
		var holder string
		var until float64
		err := tx.QueryRow(q[0], q[1]).Scan(&holder, &until)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return true, err
		}
		if !staleHolder(holder, until, now) {
			return true, nil
		}
	}
	var busy bool
	err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM worker_executions WHERE session_id=? AND status IN ('registered','running'))", sid).Scan(&busy)
	return busy, err
}

type gatewayBinding struct {
	Profile   string         `json:"profile_id"`
	Principal string         `json:"principal_id"`
	Session   string         `json:"session_id"`
	Request   string         `json:"request_id"`
	Route     string         `json:"route"`
	Legacy    string         `json:"legacy_session_id,omitempty"`
	Lineage   []string       `json:"lineage,omitempty"`
	Entry     map[string]any `json:"entry"`
	Policy    map[string]any `json:"policy"`
}

func (db *DB) ownerProfile() string {
	profile, _ := db.profileOwner().(string)
	if profile == "" {
		return "default"
	}
	return profile
}

func ownerHistory(tx *sql.Tx, owner GatewayOwner, id string) (bool, error) {
	raw, err := ownerMeta(tx, historyPrefix+id)
	if err != nil || raw == "" {
		return false, err
	}
	var names []string
	if json.Unmarshal([]byte(raw), &names) != nil || !slices.Equal(names, []string{owner.Profile, owner.Principal}) {
		return false, ownerRefusal("permission_denied")
	}
	return true, nil
}

// authorizeOwnerSession verifies the stored binding and the physical row it
// names, or validates an unrouted legacy conversation eligible to be claimed.
func (db *DB) authorizeOwnerSession(tx *sql.Tx, owner GatewayOwner, id string) (*gatewayBinding, error) {
	var source, route, chat, origin, login, profile string
	err := tx.QueryRow(`SELECT source,coalesce(session_key,''),coalesce(chat_id,''),coalesce(origin_json,''),coalesce(user_id,''),coalesce(profile_name,'')
        FROM sessions WHERE id=? AND NOT EXISTS(SELECT 1 FROM state_meta WHERE key=?)`, id, retiredPrefix+id).Scan(&source, &route, &chat, &origin, &login, &profile)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ownerRefusal("not_found")
	}
	if err != nil {
		return nil, err
	}
	if profile != "" && profile != db.ownerProfile() {
		return nil, ownerRefusal("not_found")
	}
	raw, err := ownerMeta(tx, localPolicyPrefix+id)
	if err != nil {
		return nil, err
	}
	if raw != "" {
		var receipt gatewayBinding
		if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.Policy == nil || receipt.Entry == nil {
			return nil, ownerRefusal("storage_unavailable")
		}
		if receipt.Session != id || receipt.Profile != owner.Profile || receipt.Principal != owner.Principal || login != owner.Principal ||
			receipt.Route == "" || receipt.Route != route || chat != id || receipt.Request == "" || receipt.Entry["session_id"] != id {
			return nil, ownerRefusal("not_found")
		}
		var bound string
		if err := tx.QueryRow("SELECT entry_json FROM gateway_routing WHERE scope='' AND session_key=?", route).Scan(&bound); err != nil {
			return nil, ownerRefusal("storage_unavailable")
		}
		var entry, stored, original map[string]any
		if json.Unmarshal([]byte(bound), &entry) != nil || entry["session_id"] != id || json.Unmarshal([]byte(origin), &stored) != nil ||
			json.Unmarshal([]byte(ownerJSON(receipt.Entry["origin"])), &original) != nil || stored["chat_id"] != id || original["chat_id"] != id || ownerJSON(stored) != ownerJSON(original) ||
			ownerJSON(entry["origin"]) != ownerJSON(original) {
			return nil, ownerRefusal("storage_unavailable")
		}
		if receipt.Legacy != "" {
			legacy, e := ownerMeta(tx, legacyBindingPrefix+id)
			var names map[string]string
			if e != nil || receipt.Legacy != id || json.Unmarshal([]byte(legacy), &names) != nil || names["session_id"] != id || names["legacy_session_id"] != id ||
				names["principal_id"] != owner.Principal || names["profile_id"] != owner.Profile {
				return nil, ownerRefusal("storage_unavailable")
			}
		}
		return &receipt, nil
	}
	bound, err := ownerHistory(tx, owner, id)
	if err != nil {
		return nil, err
	}
	if route != "" || chat != "" || origin != "" || (!legacyClientSource(source) && !(bound && source == "import")) || !legacyLogin(source, login, owner.Principal) {
		return nil, ownerRefusal("not_found")
	}
	if raw, err := ownerMeta(tx, legacyBindingPrefix+id); err != nil || raw != "" {
		return nil, ownerRefusal("storage_unavailable")
	}
	return nil, nil
}

func safeLaunchPolicy(row Session, digest string, options map[string]any) map[string]any {
	policy := map[string]any{"source": row.Source, "cwd": row.CWD, "model": row.Model, "request_json": ownerJSON(map[string]string{"digest": digest})}
	// Deliberately omit endpoint credentials, editor transport and process
	// environment. An exact retry is recognized by its digest alone.
	for _, name := range []string{"provider", "reasoning", "service_tier", "max_turns", "toolsets", "skills", "safe_mode", "checkpoints", "verbose", "follow_profile_config"} {
		value, ok := options[name]
		if !ok {
			continue
		}
		switch v := value.(type) {
		case string:
			if !strings.ContainsAny(v, "@?&\n\r") && !strings.Contains(v, "://") {
				policy[name] = v
			}
		case bool, int, int64, json.Number:
			policy[name] = v
		case []any:
			var names []string
			for _, s := range v {
				if n, ok := s.(string); ok && !strings.ContainsAny(n, "@?&\n\r") {
					names = append(names, n)
				}
			}
			if len(names) == len(v) {
				policy[name] = names
			}
		}
	}
	return policy
}

func (db *DB) bindOwnerSession(tx *sql.Tx, o GatewayOwner, row Session, request, digest string, options map[string]any, legacy bool) (*gatewayBinding, error) {
	if request == "" {
		request = uuid.NewString()
	}
	if legacy {
		busy, err := ownerGuarded(tx, row.ID)
		if err != nil {
			return nil, err
		}
		if busy {
			return nil, ownerRefusal("session_busy")
		}
		var pending bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM session_admissions WHERE target_session_id=? AND status!='terminal')", row.ID).Scan(&pending); err != nil {
			return nil, err
		}
		if pending {
			return nil, ownerRefusal("session_busy")
		}
		tip, _, err := resumeTip(tx, row.ID)
		if err != nil {
			return nil, err
		}
		if tip != row.ID {
			return nil, ownerRefusal("admission_conflict")
		}
		if !strings.Contains(" "+legacySources+" ", " "+row.Source+" ") {
			row.Source = "desktop"
		}
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	if row.StartedAt > 0 {
		stamp = time.Unix(int64(row.StartedAt), 0).UTC().Format(time.RFC3339Nano)
	}
	origin := map[string]any{"platform": "local", "chat_id": row.ID, "chat_type": "dm", "user_id": o.Principal}
	entry := map[string]any{"session_id": row.ID, "created_at": stamp, "updated_at": now.Format(time.RFC3339Nano), "origin": origin}
	profile := db.ownerProfile()
	prefix := profile
	if prefix == "default" {
		prefix = "main"
	}
	route := "agent:" + prefix + ":local:dm:" + row.ID
	receipt := gatewayBinding{Profile: o.Profile, Principal: o.Principal, Session: row.ID, Request: request, Route: route, Policy: safeLaunchPolicy(row, digest, options), Entry: entry}
	if legacy {
		receipt.Legacy = row.ID
		if err := writeOwnerMeta(tx, legacyBindingPrefix+row.ID, map[string]string{"session_id": row.ID, "profile_id": o.Profile, "principal_id": o.Principal, "legacy_session_id": row.ID}); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`UPDATE sessions SET source=?,session_key=?,chat_id=?,chat_type='dm',user_id=?,origin_json=? WHERE id=?`, row.Source, route, row.ID, o.Principal, ownerJSON(origin), row.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec("INSERT INTO gateway_routing(scope,session_key,entry_json,updated_at) VALUES('',?,?,?)", route, ownerJSON(entry), float64(now.UnixNano())/1e9); err != nil {
		return nil, err
	}
	if err := writeOwnerMeta(tx, localPolicyPrefix+row.ID, receipt); err != nil {
		return nil, err
	}
	return &receipt, nil
}

// ReserveGatewaySession commits the transcript, receipt, route and durable
// request-id record together. A restart can recognize an exact create retry.
func (db *DB) ReserveGatewaySession(o GatewayOwner, row Session, request, digest string, options map[string]any, hidden bool) (string, error) {
	id := row.ID
	err := db.withWrite(func(tx *sql.Tx) error {
		if err := ownerFence(tx, o); err != nil {
			return err
		}
		lookup := "gateway.create_request.v1." + ownerDigest(ownerJSON([]string{o.Profile, o.Principal, request}))
		if request != "" {
			raw, err := ownerMeta(tx, lookup)
			if err != nil {
				return err
			}
			if raw != "" {
				var record map[string]string
				if json.Unmarshal([]byte(raw), &record) != nil || record["session_id"] == "" {
					return ownerRefusal("storage_unavailable")
				}
				if record["digest"] != digest {
					return ownerRefusal("admission_conflict")
				}
				id = record["session_id"]
				receipt, err := db.authorizeOwnerSession(tx, o, id)
				if err != nil {
					return err
				}
				if receipt == nil || receipt.Request != request {
					return ownerRefusal("not_found")
				}
				return nil
			}
		}
		if raw, err := ownerMeta(tx, retiredPrefix+id); err != nil || raw != "" {
			return ownerRefusal("not_found")
		}
		if _, err := tx.Exec(`INSERT INTO sessions(id,source,created_source,title,cwd,model,started_at,hidden,profile_name)
            VALUES(?,?,?,NULLIF(?,''),?,NULLIF(?,''),?,?,?)`, id, row.Source, row.CreatedSource, row.Title, row.CWD, row.Model, row.StartedAt, hidden, db.profileOwner()); err != nil {
			return err
		}
		if _, err := db.bindOwnerSession(tx, o, row, request, digest, options, false); err != nil {
			return err
		}
		if request != "" {
			return writeOwnerMeta(tx, lookup, map[string]string{"session_id": id, "digest": digest})
		}
		return nil
	})
	return id, err
}

// GatewaySessionSnapshot rechecks any saved policy before exposing history.
// Only a local resume can bind a legacy row. A read cannot claim it.
func (db *DB) GatewaySessionSnapshot(o GatewayOwner, row Session, adopt bool) (map[string]any, []GatewayAdmission, error) {
	pending := []GatewayAdmission{}
	var policy map[string]any
	err := db.withWrite(func(tx *sql.Tx) error {
		if err := ownerFence(tx, o); err != nil {
			return err
		}
		saved, err := db.authorizeOwnerSession(tx, o, row.ID)
		if err != nil {
			return err
		}
		if saved == nil && adopt {
			digest := ownerDigest(ownerJSON([]string{o.Profile, o.Principal, row.ID}))
			saved, err = db.bindOwnerSession(tx, o, row, "legacy:"+digest, digest, nil, true)
			if err != nil {
				return err
			}
		}
		if saved != nil {
			policy = map[string]any{}
			for _, k := range []string{"provider", "toolsets", "max_turns", "cwd", "reasoning", "skills", "service_tier", "safe_mode", "checkpoints", "verbose", "follow_profile_config"} {
				if v, ok := saved.Policy[k]; ok {
					policy[k] = v
				}
			}
		}
		rows, err := tx.Query(receiptQuery+"status!='terminal' ORDER BY seq", row.ID, o.Principal)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r GatewayAdmission
			if err := rows.Scan(&r.ID, &r.SessionID, &r.Status, &r.Outcome, &r.Sequence, &r.Epoch, &r.Generation, &r.Digest); err != nil {
				return err
			}
			pending = append(pending, r)
		}
		return rows.Err()
	})
	return policy, pending, err
}

// ResolveUnknown closes an open transcript tail and settles exactly one lost
// admission atomically. A retry after a lost ACK never appends twice.
func (db *DB) ResolveUnknown(o GatewayOwner, id, admission string, generation int64) (GatewayAdmission, bool, error) {
	var result GatewayAdmission
	changed := false
	err := db.withWrite(func(tx *sql.Tx) error {
		if err := ownerFence(tx, o); err != nil {
			return err
		}
		binding, err := db.authorizeOwnerSession(tx, o, id)
		if err != nil {
			return err
		}
		if binding == nil {
			return ownerRefusal("permission_denied")
		}
		result, err = readAdmission(tx.QueryRow(receiptQuery+"admission_id=?", id, o.Principal, admission))
		if errors.Is(err, sql.ErrNoRows) {
			return ownerRefusal("admission_not_found")
		}
		if err != nil {
			return err
		}
		if result.Generation != generation {
			return ownerRefusal("stale_generation")
		}
		if result.Status == "terminal" {
			raw, err := ownerMeta(tx, resultPrefix+admission)
			if err != nil {
				return err
			}
			if result.Outcome == "interrupted" || raw != "" {
				return nil
			}
		}
		if result.Status != "unknown" {
			return ownerRefusal("stale_generation")
		}
		tip, _, err := resumeTip(tx, id)
		if err != nil {
			return err
		}
		if tip != id {
			var match bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sessions WHERE id=? AND session_key=? AND chat_id=? AND user_id=?)", tip, binding.Route, id, o.Principal).Scan(&match); err != nil {
				return err
			}
			if !match {
				return ownerRefusal("permission_denied")
			}
		}
		busy, err := ownerGuarded(tx, tip)
		if err != nil {
			return err
		}
		if busy {
			return ownerRefusal("session_busy")
		}
		var role, calls string
		err = tx.QueryRow(`SELECT role,coalesce(tool_calls,'') FROM messages WHERE session_id=? AND active=1 AND role NOT IN ('session_meta','system') ORDER BY id DESC LIMIT 1`, tip).Scan(&role, &calls)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if role == "user" || role == "assistant" && calls != "" && calls != "[]" {
			const message = "This turn did not complete. Some actions may already have run; verify their effects before resending."
			now := float64(time.Now().UnixNano()) / 1e9
			if _, err = tx.Exec(`INSERT INTO messages(session_id,role,content,timestamp,display_kind,message_uid) VALUES(?,'assistant',?,?,'failed_turn',?)`, tip, message, now, uuid.NewString()); err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE sessions SET message_count=coalesce(message_count,0)+1,last_activity_at=? WHERE id=?", now, tip); err != nil {
				return err
			}
		}
		res, err := tx.Exec(`UPDATE session_admissions SET status='terminal',outcome='interrupted' WHERE admission_id=? AND status='unknown' AND generation=? AND target_session_id=? AND principal_id=?`, admission, generation, id, o.Principal)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return ownerRefusal("stale_generation")
		}
		if _, err = tx.Exec("UPDATE sessions SET runtime_revision=runtime_revision+1 WHERE id=?", id); err != nil {
			return err
		}
		result.Status, result.Outcome = "terminal", "interrupted"
		changed = true
		return nil
	})
	return result, changed && err == nil, err
}
