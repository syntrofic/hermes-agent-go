package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Official persistence constants (persistence/sqlite/conversation/_store/core.py, retirement.py, local.py).
const (
	MaxTitleLength        = 100
	CanonicalBotChatTitle = "Bot Chat"
	retiredPrefix         = "gateway.retired_session.v1."
	viewerClosePrefix     = "gateway.viewer_close.v1:"
	localPolicyPrefix     = "gateway.local_policy.v1:"
	apiBindingPrefix      = "gateway.api.binding.v1."
	apiDeclaredPrefix     = "gateway.api.conversation.v1."
)

// ErrSessionWriteGuarded is official SessionWriteGuarded / SessionActiveWriteGuardError.
type ErrSessionWriteGuarded struct{ Msg string }

func (e *ErrSessionWriteGuarded) Error() string { return e.Msg }

// AuthorityRefusal is official persistence.core.errors.AuthorityRefusal (reason only).
type AuthorityRefusal struct{ Reason string }

func (e *AuthorityRefusal) Error() string { return e.Reason }

// TitleError is the ValueError text official set_title raises.
type TitleError struct{ Msg string }

func (e *TitleError) Error() string { return e.Msg }

func nonContinuationChildSQL(child, parent string) string {
	var b strings.Builder
	for _, m := range []string{"_branched_from", "_delegate_from", "_reset_from"} {
		fmt.Fprintf(&b, "  AND COALESCE(%s, '') != %s\n", jsonExtract(child+"model_config", "$."+m), parent)
	}
	fmt.Fprintf(&b, "  AND COALESCE(%ssource, '') != 'tool'\n", child)
	return b.String()
}

// lineageCTE is official _LINEAGE_CTE_SQL: the whole compression lineage of one id (binds the id twice).
func lineageCTE() string {
	nc := nonContinuationChildSQL("child.", "parent.id")
	return `WITH RECURSIVE
  ancestors(id) AS (
    SELECT ?
    UNION
    SELECT parent.id FROM ancestors a
    JOIN sessions child ON child.id = a.id
    JOIN sessions parent ON parent.id = child.parent_session_id
    WHERE parent.end_reason = 'compression'
` + nc + `  ),
  descendants(id) AS (
    SELECT ?
    UNION
    SELECT child.id FROM descendants d
    JOIN sessions parent ON parent.id = d.id
    JOIN sessions child ON child.parent_session_id = parent.id
    WHERE parent.end_reason = 'compression'
` + nc + `  ),
  lineage(id) AS (SELECT id FROM ancestors UNION SELECT id FROM descendants)
`
}

func (db *DB) withWrite(fn func(tx *sql.Tx) error) error {
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func setLineageColumn(tx *sql.Tx, column, id string, value any) ([]string, error) {
	extra := ""
	if column == "archived" {
		extra = ", auto_archived = 0"
	}
	rows, err := tx.Query(lineageCTE()+`UPDATE sessions SET `+column+` = ?`+extra+` WHERE id IN (SELECT id FROM lineage) RETURNING id`, id, id, value)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		ids = append(ids, s)
	}
	return ids, rows.Err()
}

// SetPinned is official set_session_pinned: the whole compression lineage; pinning unhides
// (except the hidden canonical Bot Chat).
func (db *DB) SetPinned(id string, pinned bool) (bool, error) {
	var changed bool
	err := db.withWrite(func(tx *sql.Tx) error {
		v := 0
		if pinned {
			v = 1
		}
		ids, err := setLineageColumn(tx, "pinned", id, v)
		if err != nil {
			return err
		}
		changed = len(ids) > 0
		return nil
	})
	if err != nil || !pinned {
		return changed, err
	}
	var title sql.NullString
	var hidden int
	err = db.SQL.QueryRow(`SELECT title, hidden FROM sessions WHERE id = ?`, id).Scan(&title, &hidden)
	if err == sql.ErrNoRows {
		return changed, nil
	}
	if err != nil {
		return changed, err
	}
	if !(hidden != 0 && title.String == CanonicalBotChatTitle) {
		err = db.withWrite(func(tx *sql.Tx) error {
			_, err := setLineageColumn(tx, "hidden", id, 0)
			return err
		})
	}
	return changed, err
}

// GetTitle is sessions.get_title.
func (db *DB) GetTitle(id string) (string, error) {
	var t sql.NullString
	err := db.SQL.QueryRow(`SELECT title FROM sessions WHERE id = ?`, id).Scan(&t)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return t.String, err
}

// IsPinned reports the row's pinned flag (false when missing).
func (db *DB) IsPinned(id string) (bool, error) {
	var p int
	err := db.SQL.QueryRow(`SELECT pinned FROM sessions WHERE id = ?`, id).Scan(&p)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return p != 0, err
}

var (
	titleControlRE   = regexp.MustCompile("[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]")
	titleInvisibleRE = regexp.MustCompile("[\u200b-\u200f\u2028-\u202e\u2060-\u2069\ufeff\ufffc\ufff9-\ufffb]")
	titleSpaceRE     = regexp.MustCompile(`\s+`)
)

// SanitizeTitle is official titles.sanitize_title ("" means None).
func SanitizeTitle(title string) (string, error) {
	if title == "" {
		return "", nil
	}
	title = strings.ToValidUTF8(title, "")
	cleaned := titleInvisibleRE.ReplaceAllString(titleControlRE.ReplaceAllString(title, ""), "")
	cleaned = strings.TrimSpace(titleSpaceRE.ReplaceAllString(cleaned, " "))
	if cleaned == "" {
		return "", nil
	}
	if n := utf8.RuneCountInString(cleaned); n > MaxTitleLength {
		return "", &TitleError{fmt.Sprintf("Title too long (%d chars, max %d)", n, MaxTitleLength)}
	}
	return cleaned, nil
}

const emptySessionWhere = "message_count = 0 AND ended_at IS NOT NULL AND archived = 0 AND NOT EXISTS (" +
	"SELECT 1 FROM messages WHERE messages.session_id = sessions.id)"

func isCompressionAncestorTx(tx *sql.Tx, ancestor, descendant string) (bool, error) {
	if ancestor == "" || descendant == "" || ancestor == descendant {
		return false, nil
	}
	edge := "EXISTS (SELECT 1 FROM sessions p WHERE p.id = child.parent_session_id AND p.end_reason = 'compression')" +
		nonContinuationChildSQL("child.", "parent.id")
	var one int
	err := tx.QueryRow(`WITH RECURSIVE ancestors(id) AS (
    SELECT ?
    UNION
    SELECT parent.id FROM ancestors a
    JOIN sessions child ON child.id = a.id
    JOIN sessions parent ON parent.id = child.parent_session_id
    WHERE `+edge+`)
SELECT 1 FROM ancestors WHERE id = ? AND id != ? LIMIT 1`, descendant, ancestor, descendant).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// compressionTipTx walks forward through compression continuations (latest child first).
func compressionTipTx(tx *sql.Tx, id string) string {
	seen := map[string]bool{id: true}
	cur := id
	for {
		var child string
		err := tx.QueryRow(`SELECT child.id FROM sessions parent JOIN sessions child ON child.parent_session_id = parent.id
			WHERE parent.id = ? AND parent.end_reason = 'compression'`+nonContinuationChildSQL("child.", "parent.id")+`
			ORDER BY child.started_at DESC, child.id DESC LIMIT 1`, cur).Scan(&child)
		if err != nil || seen[child] {
			return cur
		}
		seen[child] = true
		cur = child
	}
}

var recoverableEndReasons = map[string]bool{"agent_close": true, "ws_orphan_reap": true, "superseded_by_resume": true, "startup_orphan_reap": true}

func botChatTitleReleased(archived, autoArchived int, tipEndReason string) bool {
	return archived != 0 && autoArchived == 0 && !recoverableEndReasons[tipEndReason]
}

// SetUserTitle is official set_session_title (user provenance). Returns whether the row changed.
func (db *DB) SetUserTitle(id, raw string) (bool, error) {
	var changed bool
	err := db.withWrite(func(tx *sql.Tx) error {
		var e error
		changed, e = setUserTitleTx(tx, id, raw)
		return e
	})
	return changed, err
}

func setUserTitleTx(tx *sql.Tx, id, raw string) (bool, error) {
	title, err := SanitizeTitle(raw)
	if err != nil {
		return false, err
	}
	var curTitle, curSource sql.NullString
	var hidden int
	err = tx.QueryRow(`SELECT title, title_source, hidden FROM sessions WHERE id = ?`, id).Scan(&curTitle, &curSource, &hidden)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if curTitle.String == CanonicalBotChatTitle && hidden != 0 && title != CanonicalBotChatTitle {
		return false, &TitleError{"This is the bot's canonical Bot Chat — its name is its identity, and renaming it would orphan the conversation. To start fresh, create a new bot instead."}
	}
	if title != "" {
		if err := resolveTitleConflictTx(tx, id, title); err != nil {
			return false, err
		}
	}
	var newTitle, newSource any
	if title != "" {
		newTitle, newSource = title, "user"
	}
	res, err := tx.Exec(`UPDATE sessions SET title = ?, title_source = ? WHERE id = ? AND title IS ? AND title_source IS ?`,
		newTitle, newSource, id, nullable(curTitle), nullable(curSource))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func nullable(s sql.NullString) any {
	if s.Valid {
		return s.String
	}
	return nil
}

func resolveTitleConflictTx(tx *sql.Tx, id, title string) error {
	var cid string
	var archived, autoArchived, hidden, ghost int
	err := tx.QueryRow(`SELECT id, archived, auto_archived, hidden, `+emptySessionWhere+` AS ghost
		FROM sessions WHERE title = ? AND id != ?`, title, id).Scan(&cid, &archived, &autoArchived, &hidden, &ghost)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	anc, err := isCompressionAncestorTx(tx, cid, id)
	if err != nil {
		return err
	}
	if anc {
		_, err := tx.Exec(`UPDATE sessions SET title = NULL WHERE id = ?`, cid)
		return err
	}
	retired := false
	if title == CanonicalBotChatTitle {
		var end sql.NullString
		tx.QueryRow(`SELECT end_reason FROM sessions WHERE id = ?`, compressionTipTx(tx, cid)).Scan(&end)
		retired = botChatTitleReleased(archived, autoArchived, end.String)
	}
	if retired || (ghost != 0 && hidden == 0) {
		_, err := tx.Exec(`UPDATE sessions SET title = NULL, title_source = NULL WHERE id = ?`, cid)
		return err
	}
	return &TitleError{fmt.Sprintf("Title '%s' is already in use by session %s", title, cid)}
}

// CountSessions is count_sessions() with official defaults (archived rows excluded).
func (db *DB) CountSessions() (int64, error) {
	var n int64
	err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sessions s WHERE s.archived = 0`).Scan(&n)
	return n, err
}

// CountMessages is messages.count_all.
func (db *DB) CountMessages() (int64, error) {
	var n int64
	err := db.SQL.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&n)
	return n, err
}

// surfaceGroups is gateway.session_policy.SURFACE_GROUPS (v0.23.6).
var surfaceGroups = map[string][]string{
	"gui": {"desktop", "gui"}, "desktop": {"desktop", "gui"}, "tui": {"tui"}, "acp": {"acp"}, "cli": {"cli"},
}

// SurfaceSessionCount is SurfaceLabelReader.session_count(source=src).
func (db *DB) SurfaceSessionCount(src string) (int64, error) {
	var n int64
	var err error
	if group, ok := surfaceGroups[src]; ok {
		live := append(append([]string{}, group...), src)
		liveSet := map[string]bool{}
		var nonLocal []any
		for _, l := range live {
			if !liveSet[l] && l != "local" {
				liveSet[l] = true
				nonLocal = append(nonLocal, l)
			}
		}
		args := append(nonLocal, toAny(group)...)
		q := `SELECT COUNT(*) FROM sessions s WHERE (s.source IN (` + placeholders(len(nonLocal)) +
			`) OR (s.source = 'local' AND s.created_source IN (` + placeholders(len(group)) + `))) AND s.archived = 0`
		err = db.SQL.QueryRow(q, args...).Scan(&n)
	} else {
		err = db.SQL.QueryRow(`SELECT COUNT(*) FROM sessions s WHERE s.source IN (?) AND s.archived = 0`, src).Scan(&n)
	}
	return n, err
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// ListPinned is `sessions pinned`: list_sessions(include_pinned, exclude tool, limit 1) filtered to pins.
func (db *DB) ListPinned(excludeSources []string) ([]map[string]any, error) {
	page, err := db.ListDashboardSessions(DashboardListOpts{Limit: 1, ExcludeSources: excludeSources, Now: float64(time.Now().Unix())})
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, s := range page.Sessions {
		if asTruthy(s["pinned"]) {
			out = append(out, s)
		}
	}
	return out, nil
}

// ── delete ──

func ownedLineageIDsTx(tx *sql.Tx, id string) []string {
	owner := id
	var chat sql.NullString
	if tx.QueryRow(`SELECT chat_id FROM sessions WHERE id = ?`, id).Scan(&chat) == nil && chat.String != "" && chat.String != id {
		if lin := policyLineage(tx, chat.String); containsStr(lin, id) {
			owner = chat.String
		}
	}
	out := []string{id}
	lin := policyLineage(tx, owner)
	if lin == nil {
		return out
	}
	for _, s := range append([]string{owner}, lin...) {
		if !containsStr(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// policyLineage is the receipt lineage of owner, or nil when absent/malformed.
func policyLineage(tx *sql.Tx, owner string) []string {
	var raw string
	if tx.QueryRow(`SELECT value FROM state_meta WHERE key = ?`, localPolicyPrefix+owner).Scan(&raw) != nil {
		return nil
	}
	var v map[string]any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return nil
	}
	arr, ok := v["lineage"].([]any)
	if !ok {
		return nil
	}
	out := []string{}
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func containsStr(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func collectDelegateChildIDsTx(tx *sql.Tx, parents []string) ([]string, error) {
	df := jsonExtract("model_config", "$._delegate_from")
	found := map[string]bool{}
	seeds := map[string]bool{}
	var frontier []string
	for _, p := range parents {
		if p != "" && !seeds[p] {
			seeds[p], found[p] = true, true
			frontier = append(frontier, p)
		}
	}
	var out []string
	for len(frontier) > 0 {
		var next []string
		ph := placeholders(len(frontier))
		args := append(toAny(frontier), toAny(frontier)...)
		rows, err := tx.Query(`SELECT id FROM sessions WHERE `+df+` IN (`+ph+`) OR (parent_session_id IN (`+ph+`) AND `+df+` IS NOT NULL)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			rows.Scan(&id)
			if !found[id] {
				found[id] = true
				next = append(next, id)
				out = append(out, id)
			}
		}
		rows.Close()
		frontier = next
	}
	return out, nil
}

// turnLeaseKeyTx is official _session_turn_lease_key_on_conn.
func turnLeaseKeyTx(tx *sql.Tx, id string) string {
	type row struct{ id, parent, source, cfg, end string }
	get := func(sid string) *row {
		var r row
		var p, src, cfg, end sql.NullString
		if tx.QueryRow(`SELECT id, parent_session_id, source, model_config, end_reason FROM sessions WHERE id = ?`, sid).Scan(&r.id, &p, &src, &cfg, &end) != nil {
			return nil
		}
		r.parent, r.source, r.cfg, r.end = p.String, src.String, cfg.String, end.String
		return &r
	}
	cur := get(id)
	seen := map[string]bool{id: true}
	for cur != nil {
		if cur.parent == "" || seen[cur.parent] || explicitForkChild(cur.source, cur.cfg, cur.parent, true) {
			break
		}
		parent := get(cur.parent)
		if parent == nil || parent.end != "compression" {
			break
		}
		seen[cur.parent] = true
		cur = parent
	}
	if cur == nil || cur.id == "" {
		return id
	}
	return cur.id
}

func explicitForkChild(source, cfgRaw, parent string, includeReset bool) bool {
	if source == "tool" {
		return true
	}
	var cfg map[string]any
	if cfgRaw == "" || json.Unmarshal([]byte(cfgRaw), &cfg) != nil || cfg == nil {
		return false
	}
	keys := []string{"_branched_from", "_delegate_from"}
	if includeReset {
		keys = append(keys, "_reset_from")
	}
	for _, k := range keys {
		m, ok := cfg[k]
		if !ok || m == nil {
			continue
		}
		if parent == "" {
			return true
		}
		if s, ok := m.(string); ok && s == parent {
			return true
		}
	}
	return false
}

var holderPIDRE = regexp.MustCompile(`(?:^|:)pid=(\d+)(?::|$)`)

// staleHolder is official _stale_holder: expired, or a provably dead local pid=<n> holder.
func staleHolder(holder string, expires, now float64) bool {
	if expires <= now {
		return true
	}
	m := holderPIDRE.FindStringSubmatch(holder)
	if m == nil {
		return false
	}
	var pid int
	fmt.Sscanf(m[1], "%d", &pid)
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	// EPERM (or an indeterminate result) does not establish that the holder died.
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// guardedTx is official _guarded_ids with allow_closed_compression_parent: live compression
// lock or live turn lease; stale ones are reclaimed as a side effect.
func guardedTx(tx *sql.Tx, ids []string) (bool, error) {
	now := float64(time.Now().UnixNano()) / 1e9
	any := false
	for _, sid := range ids {
		var holder string
		var exp float64
		err := tx.QueryRow(`SELECT holder, expires_at FROM compression_locks WHERE session_id = ?`, sid).Scan(&holder, &exp)
		if err == nil {
			if staleHolder(holder, exp, now) {
				tx.Exec(`DELETE FROM compression_locks WHERE session_id = ? AND holder = ?`, sid, holder)
			} else {
				any = true
				continue
			}
		}
		key := turnLeaseKeyTx(tx, sid)
		err = tx.QueryRow(`SELECT holder, expires_at FROM session_turn_leases WHERE conversation_id = ?`, key).Scan(&holder, &exp)
		if err == nil {
			if !staleHolder(holder, exp, now) {
				any = true
				continue
			}
			tx.Exec(`DELETE FROM session_turn_leases WHERE conversation_id = ? AND holder = ?`, key, holder)
		}
	}
	return any, nil
}

// retireSessionsTx is the deletion fence (retirement.retire_sessions) for permanent deletes.
// Terminal admission/worker receipts refuse with official reasons when still live.
func retireSessionsTx(tx *sql.Tx, ids []string) error { return retireSessionsExpiringTx(tx, ids, nil) }

// retireSessionsExpiringTx is retire_sessions(expiring=...): an id in expiring (a housekeeping
// sweep's) gets a marker that ages out at the retry horizon instead of a permanent one.
func retireSessionsExpiringTx(tx *sql.Tx, ids []string, expiring map[string]bool) error {
	for _, sid := range ids {
		states := map[string]bool{}
		for _, q := range []string{
			`SELECT status FROM session_admissions WHERE target_session_id = ?`,
			`SELECT status FROM worker_executions WHERE session_id = ?`,
		} {
			rows, err := tx.Query(q, sid)
			if err != nil {
				return err
			}
			for rows.Next() {
				var s string
				rows.Scan(&s)
				if s != "terminal" {
					states[s] = true
				}
			}
			rows.Close()
		}
		if len(states) > 0 {
			if states["unknown"] {
				return &AuthorityRefusal{"unknown_execution"}
			}
			return &AuthorityRefusal{"session_busy"}
		}
		if err := retireTerminalReceiptsTx(tx, sid); err != nil {
			return err
		}
	}
	if err := retireMutationReceiptsTx(tx, ids); err != nil {
		return err
	}
	now := float64(time.Now().UnixNano()) / 1e9
	for _, sid := range ids {
		if expiring[sid] {
			val := fmt.Sprintf(`{"retired_at": %s, "own": true, "expires": true}`, strconv.FormatFloat(now, 'g', -1, 64))
			if _, err := tx.Exec(`INSERT INTO state_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE `+
				`SET value=excluded.value WHERE json_valid(state_meta.value) `+
				`AND json_extract(state_meta.value, '$.expires')`, retiredPrefix+sid, val); err != nil {
				return err
			}
			tx.Exec(`DELETE FROM state_meta WHERE key = ?`, "gateway.api.settings.v1."+sid)
			tx.Exec(`DELETE FROM state_meta WHERE key = ?`, viewerClosePrefix+sid)
			continue
		}
		val, _ := json.Marshal(map[string]any{"retired_at": now, "own": true})
		if _, err := tx.Exec(`INSERT INTO state_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=CASE `+
			`WHEN NOT json_valid(state_meta.value) THEN json_remove(excluded.value, '$.own') `+
			`WHEN json_extract(state_meta.value, '$.own') IS NOT NULL `+
			`OR json_extract(state_meta.value, '$.expires') THEN excluded.value `+
			`ELSE json_remove(excluded.value, '$.own') END`, retiredPrefix+sid, string(val)); err != nil {
			return err
		}
		tx.Exec(`DELETE FROM state_meta WHERE key = ?`, "gateway.api.settings.v1."+sid)
		tx.Exec(`DELETE FROM state_meta WHERE key = ?`, viewerClosePrefix+sid)
	}
	target := map[string]bool{}
	for _, s := range ids {
		target[s] = true
	}
	type route struct{ scope, key string }
	var gone []route
	rows, err := tx.Query(`SELECT scope, session_key, entry_json FROM gateway_routing`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r route
		var entry string
		rows.Scan(&r.scope, &r.key, &entry)
		if target[entrySessionID(entry)] {
			gone = append(gone, r)
		}
	}
	rows.Close()
	for _, r := range gone {
		tx.Exec(`DELETE FROM gateway_routing WHERE scope = ? AND session_key = ?`, r.scope, r.key)
	}
	return retireLocalReceiptsTx(tx, target)
}

func entrySessionID(raw string) string {
	var v map[string]any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return ""
	}
	s, _ := v["session_id"].(string)
	return s
}

// retireTerminalReceiptsTx keeps settled admission/worker digests in state_meta (payload and
// lineage dropped) and removes the ledger rows, as official retire_terminal_receipts does.
func retireTerminalReceiptsTx(tx *sql.Tx, sid string) error {
	now := float64(time.Now().UnixNano()) / 1e9
	rows, err := tx.Query(`SELECT seq, admission_id, request_id, principal_id, target_session_id, payload_digest, intent, status, outcome, owner_epoch, generation FROM session_admissions WHERE target_session_id = ?`, sid)
	if err != nil {
		return err
	}
	type adm struct {
		m  map[string]any
		id string
	}
	var adms []adm
	for rows.Next() {
		var seq int64
		var aid, req, pr, tgt, dig, intent, status string
		var outcome sql.NullString
		var epoch, gen sql.NullInt64
		rows.Scan(&seq, &aid, &req, &pr, &tgt, &dig, &intent, &status, &outcome, &epoch, &gen)
		m := map[string]any{"seq": seq, "admission_id": aid, "request_id": req, "principal_id": pr,
			"target_session_id": tgt, "lineage_json": "[]", "payload_json": "{}", "payload_digest": dig,
			"intent": intent, "status": status, "outcome": nullable(outcome), "retired_at": now}
		if epoch.Valid {
			m["owner_epoch"] = epoch.Int64
		} else {
			m["owner_epoch"] = nil
		}
		if gen.Valid {
			m["generation"] = gen.Int64
		} else {
			m["generation"] = nil
		}
		adms = append(adms, adm{m, aid})
	}
	rows.Close()
	for _, a := range adms {
		b, _ := json.Marshal(a.m)
		if _, err := tx.Exec(`INSERT INTO state_meta(key,value) VALUES(?,?)`, "gateway.terminal_admission.v1."+a.id, string(b)); err != nil {
			return err
		}
		pr, _ := a.m["principal_id"].(string)
		req, _ := a.m["request_id"].(string)
		idv, _ := json.Marshal(a.id)
		if _, err := tx.Exec(`INSERT INTO state_meta(key,value) VALUES(?,?)`, terminalIdentityKey(pr, sid, req), string(idv)); err != nil {
			return err
		}
	}
	wrows, err := tx.Query(`SELECT execution_id FROM worker_executions WHERE session_id = ?`, sid)
	if err != nil {
		return err
	}
	var wids []string
	for wrows.Next() {
		var w string
		wrows.Scan(&w)
		wids = append(wids, w)
	}
	wrows.Close()
	for _, w := range wids {
		b, _ := json.Marshal(map[string]any{"execution_id": w, "session_id": sid, "status": "terminal", "receipts": []any{}, "retired_at": now})
		if _, err := tx.Exec(`INSERT INTO state_meta(key,value) VALUES(?,?)`, "gateway.terminal_worker.v1."+w, string(b)); err != nil {
			return err
		}
		tx.Exec(`DELETE FROM worker_receipts WHERE execution_id = ?`, w)
	}
	if _, err := tx.Exec(`DELETE FROM worker_executions WHERE session_id = ?`, sid); err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM session_admissions WHERE target_session_id = ?`, sid)
	return err
}

func retireMutationReceiptsTx(tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	idsJSON, _ := json.Marshal(ids)
	var named []string
	for _, p := range []string{"$.result.session_id", "$.result.target_message.session_id", "$.result.target_session_id", "$.result.previous_target_session_id"} {
		named = append(named, "json_extract(value,'"+p+"') IN (SELECT value FROM json_each(?1))")
	}
	rows, err := tx.Query(`SELECT key,value FROM state_meta WHERE key GLOB 'gateway.mutation.v1.*' AND CASE WHEN json_valid(value) THEN (`+strings.Join(named, " OR ")+`) END`, string(idsJSON))
	if err != nil {
		return err
	}
	type kv struct{ k, v string }
	var all []kv
	for rows.Next() {
		var r kv
		rows.Scan(&r.k, &r.v)
		all = append(all, r)
	}
	rows.Close()
	for _, r := range all {
		var receipt map[string]any
		if json.Unmarshal([]byte(r.v), &receipt) != nil {
			continue
		}
		res, ok := receipt["result"].(map[string]any)
		if !ok {
			continue
		}
		hit := false
		for _, f := range []string{"target_message", "summary", "title"} {
			if _, ok := res[f]; ok {
				res[f] = nil
				hit = true
			}
		}
		if hit {
			b, _ := json.Marshal(receipt)
			tx.Exec(`UPDATE state_meta SET value = ? WHERE key = ?`, string(b), r.k)
		}
	}
	return nil
}

func retireLocalReceiptsTx(tx *sql.Tx, targets map[string]bool) error {
	if len(targets) == 0 {
		return nil
	}
	var gone []string
	rows, err := tx.Query(`SELECT key, value FROM state_meta WHERE key GLOB ?`, localPolicyPrefix+"*")
	if err != nil {
		return err
	}
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		var m map[string]any
		if json.Unmarshal([]byte(v), &m) == nil {
			if e, ok := m["entry"].(map[string]any); ok {
				if s, _ := e["session_id"].(string); targets[s] {
					gone = append(gone, k)
				}
			}
		}
	}
	rows.Close()
	rows, err = tx.Query(`SELECT key, value FROM state_meta WHERE key GLOB ?`, apiDeclaredPrefix+"*")
	if err != nil {
		return err
	}
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		if targets[v] {
			gone = append(gone, k)
		}
	}
	rows.Close()
	for s := range targets {
		gone = append(gone, apiBindingPrefix+s)
	}
	for _, k := range gone {
		if _, err := tx.Exec(`DELETE FROM state_meta WHERE key = ?`, k); err != nil {
			return err
		}
	}
	return nil
}

// DeleteSession is official sessions.delete(refuse_guarded=True): the local lineage scope plus
// cascading delegate children are retired and removed; branch children are orphaned. Returns
// the removed ids (primary first) or nil when the row does not exist.
func (db *DB) DeleteSession(id string) ([]string, error) {
	return db.deleteSession(id, nil)
}

func (db *DB) deleteSession(id string, exports []*MarkdownExport) ([]string, error) {
	var removed []string
	err := db.withWrite(func(tx *sql.Tx) error {
		var err error
		removed, err = deleteSessionTx(tx, id, exports, nil)
		return err
	})
	return removed, err
}

// Both CLI and dashboard deletion retire exactly the same owned records.
// The gateway supplies an additional principal check inside this transaction.
func deleteSessionTx(tx *sql.Tx, id string, exports []*MarkdownExport, check func([]string) error) ([]string, error) {
	var removed []string
	err := func() error {
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM sessions WHERE id = ? LIMIT 1`, id).Scan(&one); err == sql.ErrNoRows {
			return nil
		} else if err != nil {
			return err
		}
		scope := ownedLineageIDsTx(tx, id)
		delegates, err := collectDelegateChildIDsTx(tx, scope)
		if err != nil {
			return err
		}
		if g, err := guardedTx(tx, append(append([]string{}, scope...), delegates...)); err != nil {
			return err
		} else if g {
			return &ErrSessionWriteGuarded{fmt.Sprintf("session '%s' (or a delegate child) has an active turn lease or compression lock", id)}
		}
		targets := orderedDeleteTargets(scope, delegates)
		if check != nil {
			if err := check(targets); err != nil {
				return err
			}
		}
		if exports != nil {
			unchanged, err := checkDisplaySnapshots(tx, targets, exports)
			if err != nil || !unchanged {
				return err
			}
		}
		if err := retireSessionsTx(tx, scope); err != nil {
			return err
		}
		// Delegate children: retire, then drop messages, orphan stragglers, delete.
		if err := retireSessionsTx(tx, delegates); err != nil {
			return err
		}
		for _, d := range delegates {
			if _, err := tx.Exec(`DELETE FROM messages WHERE session_id = ?`, d); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE sessions SET parent_session_id = NULL WHERE parent_session_id = ?`, d); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, d); err != nil {
				return err
			}
		}
		for _, sid := range scope {
			if _, err := tx.Exec(`UPDATE sessions SET parent_session_id = NULL WHERE parent_session_id = ?`, sid); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM messages WHERE session_id = ?`, sid); err != nil {
				return err
			}
		}
		for _, sid := range scope {
			if _, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, sid); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM system_prompts WHERE NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.system_prompt_hash = system_prompts.hash) AND NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.tool_names = system_prompts.hash)`); err != nil {
			return err
		}
		removed = targets
		return nil
	}()
	return removed, err
}

// RemoveSessionFiles is official remove_session_files (SessionArtifacts.remove_for): each id's
// <id>.json / <id>.jsonl, legacy session_<id>.json and request_dump_<id>_*.json. Errors are swallowed.
func RemoveSessionFiles(sessionsDir string, ids []string) {
	if sessionsDir == "" || len(ids) == 0 {
		return
	}
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		return
	}
	want := map[string]bool{}
	var dumps []string
	for _, id := range ids {
		want[id+".json"], want[id+".jsonl"], want["session_"+id+".json"] = true, true, true
		dumps = append(dumps, "request_dump_"+id+"_")
	}
	for _, e := range entries {
		name := e.Name()
		hit := want[name]
		if !hit && strings.HasSuffix(name, ".json") {
			for _, p := range dumps {
				if strings.HasPrefix(name, p) {
					hit = true
					break
				}
			}
		}
		if hit {
			os.Remove(filepath.Join(sessionsDir, name))
		}
	}
}
