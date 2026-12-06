package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// PruneFilters is the official PruneCriteria plus the epoch bounds build_prune_filters returns
// (persistence/sqlite/housekeeping/maintenance.py _PRUNE_FILTERS / _prune_filter_where).
type PruneFilters struct {
	LastActiveBefore, LastActiveAfter, StartedBefore, StartedAfter *float64

	Source, TitleLike, EndReason, CwdPrefix, ModelLike, Provider, UserID, ChatID, ChatType, BranchLike string

	MinMessages, MaxMessages, MinTokens, MaxTokens, MinToolCalls, MaxToolCalls *int64
	MinCost, MaxCost                                                           *float64

	Archived        *bool // nil = both
	IncludePinned   bool
	LineageTipsOnly bool
	IncludeOpen     bool
}

// PruneCandidate is one row of list_prune_candidates.
type PruneCandidate struct {
	ID, Source, Title, Model string
	StartedAt                sql.NullFloat64
	LastActive               sql.NullFloat64
	MessageCount             int64
}

const (
	tokensSQL     = "(COALESCE(s.input_tokens, 0) + COALESCE(s.output_tokens, 0))"
	costSQL       = "COALESCE(s.actual_cost_usd, s.estimated_cost_usd, 0)"
	retryHorizonS = 7 * 86400
)

func likeArg(v string) string { return "%" + escapeLike(strings.ToLower(v)) + "%" }

func continuationEdgeSQL() string {
	return "p.end_reason = 'compression'\n" + nonContinuationChildSQL("c.", "p.id")
}

func pinnedTailSQL() string {
	e := continuationEdgeSQL()
	return "WITH RECURSIVE tail(id) AS (" +
		" SELECT c.id FROM sessions c JOIN sessions p ON p.id = c.parent_session_id" +
		" WHERE COALESCE(p.pinned, 0) = 1 AND " + e +
		" UNION" +
		" SELECT c.id FROM tail t JOIN sessions p ON p.id = t.id JOIN sessions c ON c.parent_session_id = p.id" +
		" WHERE " + e +
		") SELECT id FROM tail"
}

func notPinnedSQL(alias string) string {
	return fmt.Sprintf("COALESCE(%s.pinned, 0) = 0 AND %s.id NOT IN (%s)", alias, alias, pinnedTailSQL())
}

func continuedAncestorsSQL(where string) string {
	e := continuationEdgeSQL()
	return "WITH RECURSIVE kept(id) AS (" +
		" SELECT p.id FROM sessions c JOIN sessions p ON p.id = c.parent_session_id" +
		" WHERE " + e +
		" AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.id = c.id AND " + where + ")" +
		" UNION" +
		" SELECT p.id FROM kept k JOIN sessions c ON c.id = k.id JOIN sessions p ON p.id = c.parent_session_id" +
		" WHERE " + e +
		") SELECT id FROM kept"
}

// pruneFilterWhere is _prune_filter_where (alias s).
func pruneFilterWhere(f PruneFilters) (string, []any) {
	var clauses []string
	var params []any
	if !f.IncludeOpen {
		clauses = append(clauses, "s.ended_at IS NOT NULL")
	}
	if f.LineageTipsOnly {
		clauses = append(clauses, "COALESCE(s.end_reason, '') <> 'compression'", "COALESCE(s.title, '') <> 'Bot Chat'")
	}
	add := func(c string, p ...any) {
		clauses = append(clauses, c)
		params = append(params, p...)
	}
	if v := f.LastActiveBefore; v != nil {
		add(lastActiveSQL+" < ?", *v)
		add("(COALESCE(s.end_reason, '') != 'startup_orphan_reap' OR s.ended_at < ?)", *v)
	}
	if v := f.LastActiveAfter; v != nil {
		add(lastActiveSQL+" >= ?", *v)
	}
	if v := f.StartedBefore; v != nil {
		add("s.started_at < ?", *v)
	}
	if v := f.StartedAfter; v != nil {
		add("s.started_at >= ?", *v)
	}
	if f.Source != "" {
		add("s.source = ?", f.Source)
	}
	if f.TitleLike != "" {
		add(`LOWER(COALESCE(s.title, '')) LIKE ? ESCAPE '\'`, likeArg(f.TitleLike))
	}
	if f.EndReason != "" {
		add("s.end_reason = ?", f.EndReason)
	}
	if f.CwdPrefix != "" {
		prefix := strings.TrimRight(f.CwdPrefix, `/\`)
		if prefix == "" {
			prefix = f.CwdPrefix
		}
		esc := escapeLike(prefix)
		add(`(s.cwd = ? OR s.cwd LIKE ? ESCAPE '\' OR s.cwd LIKE ? ESCAPE '\')`, prefix, esc+"/%", esc+`\\%`)
	}
	ip := func(c string, v *int64) {
		if v != nil {
			add(c, *v)
		}
	}
	ip("s.message_count >= ?", f.MinMessages)
	ip("s.message_count <= ?", f.MaxMessages)
	if f.ModelLike != "" {
		add(`LOWER(COALESCE(s.model, '')) LIKE ? ESCAPE '\'`, likeArg(f.ModelLike))
	}
	if f.Provider != "" {
		add("LOWER(COALESCE(s.billing_provider, '')) = ?", strings.ToLower(f.Provider))
	}
	if f.UserID != "" {
		add("s.user_id = ?", f.UserID)
	}
	if f.ChatID != "" {
		add("s.chat_id = ?", f.ChatID)
	}
	if f.ChatType != "" {
		add("s.chat_type = ?", f.ChatType)
	}
	if f.BranchLike != "" {
		add(`LOWER(COALESCE(s.git_branch, '')) LIKE ? ESCAPE '\'`, likeArg(f.BranchLike))
	}
	ip(tokensSQL+" >= ?", f.MinTokens)
	ip(tokensSQL+" <= ?", f.MaxTokens)
	if f.MinCost != nil {
		add(costSQL+" >= ?", *f.MinCost)
	}
	if f.MaxCost != nil {
		add(costSQL+" <= ?", *f.MaxCost)
	}
	ip("COALESCE(s.tool_call_count, 0) >= ?", f.MinToolCalls)
	ip("COALESCE(s.tool_call_count, 0) <= ?", f.MaxToolCalls)
	if f.Archived != nil {
		v := 0
		if *f.Archived {
			v = 1
		}
		clauses = append(clauses, fmt.Sprintf("s.archived = %d", v))
	}
	if !f.IncludePinned {
		clauses = append(clauses, notPinnedSQL("s"))
	}
	return strings.Join(clauses, " AND "), params
}

// pruneWhere is _prune_where with older_than_days=None (the CLI always passes epoch bounds).
func pruneWhere(f PruneFilters, wholeLineages bool) (string, []any) {
	where, params := pruneFilterWhere(f)
	if !wholeLineages {
		return where, params
	}
	return where + " AND s.id NOT IN (" + continuedAncestorsSQL(where) + ")", append(append([]any{}, params...), params...)
}

// ListPruneCandidates is maintenance.list_prune_candidates: oldest activity first.
func (db *DB) ListPruneCandidates(f PruneFilters, wholeLineages bool) ([]PruneCandidate, error) {
	where, params := pruneWhere(f, wholeLineages)
	rows, err := db.SQL.Query(`SELECT s.id, s.source, s.title, s.model, s.started_at, `+lastActiveSQL+` AS last_active,
		s.message_count FROM sessions s WHERE `+where+` ORDER BY last_active ASC, s.started_at ASC`, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PruneCandidate
	for rows.Next() {
		var c PruneCandidate
		var src, title, model sql.NullString
		var mc sql.NullInt64
		if err := rows.Scan(&c.ID, &src, &title, &model, &c.StartedAt, &c.LastActive, &mc); err != nil {
			return nil, err
		}
		c.Source, c.Title, c.Model, c.MessageCount = src.String, title.String, model.String, mc.Int64
		out = append(out, c)
	}
	return out, rows.Err()
}

// CountPruneMatches is maintenance.count_prune_matches.
func (db *DB) CountPruneMatches(f PruneFilters, pinnedOnly bool) (int64, error) {
	if pinnedOnly {
		f.IncludePinned = true
	}
	where, params := pruneWhere(f, false)
	if pinnedOnly {
		where += " AND COALESCE(s.pinned, 0) = 1"
	}
	var n int64
	err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sessions s WHERE `+where, params...).Scan(&n)
	return n, err
}

// CountOpenPruneMatches is maintenance.count_open_prune_matches.
func (db *DB) CountOpenPruneMatches(f PruneFilters) (int64, error) {
	if f.IncludeOpen {
		return 0, nil
	}
	where, params := pruneWhere(f, false)
	const guard = "s.ended_at IS NOT NULL"
	if !strings.HasPrefix(where, guard) {
		return 0, fmt.Errorf("prune filter lost its ended-session safety guard")
	}
	var n int64
	err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sessions s WHERE s.ended_at IS NULL`+where[len(guard):], params...).Scan(&n)
	return n, err
}

const liveLedgerSQL = `SELECT 1 FROM session_admissions WHERE target_session_id=? AND status IN ('queued','started','unknown')
    UNION ALL SELECT 1 FROM worker_executions WHERE session_id=? AND status IN ('registered','running','unknown') LIMIT 1`

var derivedAPIIDRE = regexp.MustCompile(`^api-[0-9a-f]{16}$`)

// localConversationsTx is retirement._local_conversations.
func localConversationsTx(tx *sql.Tx) (map[string][]string, map[string]bool) {
	members, derived := map[string][]string{}, map[string]bool{}
	rows, err := tx.Query(`SELECT value FROM state_meta WHERE key GLOB ?`, localPolicyPrefix+"*")
	if err != nil {
		return members, derived
	}
	var raws []string
	for rows.Next() {
		var r string
		rows.Scan(&r)
		raws = append(raws, r)
	}
	rows.Close()
	for _, raw := range raws {
		var rec map[string]any
		if json.Unmarshal([]byte(raw), &rec) != nil || rec == nil {
			continue
		}
		var ids []string
		if s, ok := rec["session_id"].(string); ok {
			ids = append(ids, s)
		}
		if l, ok := rec["lineage"].([]any); ok {
			for _, x := range l {
				if s, ok := x.(string); ok {
					ids = append(ids, s)
				}
			}
		}
		if e, ok := rec["entry"].(map[string]any); ok {
			if s, ok := e["session_id"].(string); ok {
				ids = append(ids, s)
			}
		}
		for _, id := range ids {
			members[id] = ids
		}
		req := ""
		if s, ok := rec["request_id"].(string); ok {
			req = s
		}
		if strings.HasPrefix(req, "bot-chat:") || strings.HasPrefix(req, "a2a:") {
			for _, id := range ids {
				derived[id] = true
			}
		}
	}
	return members, derived
}

// retirePrunableTx is retirement.retire_prunable: the quiet ids, fenced with expiring markers
// (derived conversations keep permanent ones).
func retirePrunableTx(tx *sql.Tx, ids []string) ([]string, error) {
	swept := map[string]bool{}
	for _, id := range ids {
		swept[id] = true
	}
	conversations, derived := localConversationsTx(tx)
	var quiet []string
	for _, sid := range ids {
		whole, ok := conversations[sid]
		if !ok {
			whole = []string{sid}
		}
		removable := true
		for _, x := range whole {
			if !swept[x] {
				removable = false
				break
			}
		}
		if removable {
			for _, x := range whole {
				var one int
				if tx.QueryRow(liveLedgerSQL, x, x).Scan(&one) == nil {
					removable = false
					break
				}
			}
		}
		if removable {
			quiet = append(quiet, sid)
		}
	}
	for _, sid := range quiet {
		var src sql.NullString
		if tx.QueryRow(`SELECT source FROM sessions WHERE id = ?`, sid).Scan(&src) == nil {
			if src.String == "bot_room" || (src.String == "api_server" && derivedAPIIDRE.MatchString(sid)) {
				derived[sid] = true
			}
		}
	}
	expiring := map[string]bool{}
	for _, sid := range quiet {
		if !derived[sid] {
			expiring[sid] = true
		}
	}
	if err := retireSessionsExpiringTx(tx, quiet, expiring); err != nil {
		return nil, err
	}
	return quiet, nil
}

// pruneRetiredTombstonesTx is housekeeping._retirement.prune_retired_tombstones.
func pruneRetiredTombstonesTx(tx *sql.Tx) {
	const admissionPrefix, workerPrefix, resultPrefix = "gateway.terminal_admission.v1.", "gateway.terminal_worker.v1.", "gateway.admission.result.v1."
	now := float64(time.Now().UnixNano()) / 1e9
	for _, p := range []string{admissionPrefix, workerPrefix} {
		tx.Exec(`UPDATE state_meta SET value=json_set(value, '$.retired_at', ?) WHERE key GLOB ? `+
			`AND json_valid(value) AND json_extract(value, '$.retired_at') IS NULL`, now, p+"*")
	}
	cutoff := now - retryHorizonS
	const expired = "json_valid(value) AND json_extract(value, '$.retired_at') < ?"
	rows, err := tx.Query(`SELECT key, value FROM state_meta WHERE key GLOB ? AND `+expired, admissionPrefix+"*", cutoff)
	if err == nil {
		type kv struct{ k, v string }
		var got []kv
		for rows.Next() {
			var a kv
			rows.Scan(&a.k, &a.v)
			got = append(got, a)
		}
		rows.Close()
		for _, a := range got {
			var row map[string]any
			json.Unmarshal([]byte(a.v), &row)
			aid, _ := row["admission_id"].(string)
			pr, _ := row["principal_id"].(string)
			tgt, _ := row["target_session_id"].(string)
			req, _ := row["request_id"].(string)
			tx.Exec(`DELETE FROM state_meta WHERE key IN (?,?,?)`, a.k, resultPrefix+aid, terminalIdentityKey(pr, tgt, req))
		}
	}
	tx.Exec(`DELETE FROM state_meta WHERE key GLOB ? AND `+expired, workerPrefix+"*", cutoff)
	for _, p := range []string{retiredPrefix, "gateway.retired_route.v1."} {
		tx.Exec(`DELETE FROM state_meta WHERE key GLOB ? AND `+expired+` AND json_extract(value, '$.expires')`, p+"*", cutoff)
	}
}

// PruneSessions is maintenance.prune_sessions(exclude_active_write_guards=True): whole
// compression lineages, guarded and busy rows skipped. Returns the deleted ids.
func (db *DB) PruneSessions(f PruneFilters) ([]string, error) {
	if f.IncludeOpen {
		return nil, fmt.Errorf("prune_sessions() never deletes open sessions: include_open is archive-only")
	}
	where, params := pruneWhere(f, true)
	var removed []string
	err := db.withWrite(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT s.id FROM sessions s WHERE `+where, params...)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		var keep []string
		for _, id := range ids {
			g, err := guardedTx(tx, []string{id})
			if err != nil {
				return err
			}
			if !g {
				keep = append(keep, id)
			}
		}
		sort.Strings(keep)
		quiet, err := retirePrunableTx(tx, keep)
		if err != nil {
			return err
		}
		pruneRetiredTombstonesTx(tx)
		if len(quiet) == 0 {
			return nil
		}
		for _, id := range quiet {
			tx.Exec(`UPDATE sessions SET parent_session_id = NULL WHERE parent_session_id = ?`, id)
			tx.Exec(`DELETE FROM messages WHERE session_id = ?`, id)
			if _, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, id); err != nil {
				return err
			}
		}
		removed = quiet
		_, err = tx.Exec(`DELETE FROM system_prompts WHERE NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.system_prompt_hash = system_prompts.hash) AND NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.tool_names = system_prompts.hash)`)
		return err
	})
	return removed, err
}

// ArchiveSessions is session_retention.archive_sessions: each matched tip's lineage is
// archived as a unit; returns the number of matches.
func (db *DB) ArchiveSessions(f PruneFilters) (int, error) {
	if f.Archived == nil {
		no := false
		f.Archived = &no
	}
	f.LineageTipsOnly = true
	rows, err := db.ListPruneCandidates(f, false)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		if err := db.withWrite(func(tx *sql.Tx) error {
			_, err := setLineageColumn(tx, "archived", r.ID, 1)
			return err
		}); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// terminalIdentityKey is terminal.identity_key: IDENTITY_PREFIX + admission_fingerprint.
func terminalIdentityKey(principal, session, request string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(map[string]any{"payload": map[string]any{"principal": principal, "request": request}, "target": session})
	sum := sha256.Sum256([]byte(strings.TrimSuffix(b.String(), "\n")))
	return "gateway.terminal_identity.v1." + hex.EncodeToString(sum[:])
}

// NeverActiveSession is one row of routing.never_active_keyed_sessions.
type NeverActiveSession struct {
	ID, SessionKey, Source string
	StartedAt              any
}

// NeverActiveKeyedSessions is routing.never_active_keyed_sessions.
func (db *DB) NeverActiveKeyedSessions(days float64) ([]NeverActiveSession, error) {
	if days < 0 {
		return nil, fmt.Errorf("older_than_days must be >= 0, got %v", days)
	}
	cutoff := float64(time.Now().UnixNano())/1e9 - days*86400.0
	rows, err := db.SQL.Query(`SELECT s.id, s.session_key, s.source, s.started_at FROM sessions s
		WHERE s.session_key IS NOT NULL AND s.ended_at IS NULL AND s.title IS NULL AND s.last_activity_at IS NULL
		AND COALESCE(s.message_count, 0) = 0 AND COALESCE(s.tool_call_count, 0) = 0 AND COALESCE(s.api_call_count, 0) = 0
		AND COALESCE(s.input_tokens, 0) = 0 AND COALESCE(s.output_tokens, 0) = 0 AND COALESCE(s.pinned, 0) = 0
		AND COALESCE(s.archived, 0) = 0 AND s.started_at IS NOT NULL AND s.started_at < ?
		AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.session_id = s.id)
		ORDER BY s.started_at`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NeverActiveSession
	for rows.Next() {
		var r NeverActiveSession
		var key, src sql.NullString
		var st sql.NullFloat64
		if err := rows.Scan(&r.ID, &key, &src, &st); err != nil {
			return nil, err
		}
		r.SessionKey, r.Source = key.String, src.String
		if st.Valid {
			r.StartedAt = st.Float64
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NeverActivePrune is routing.NeverActivePrune.
type NeverActivePrune struct {
	Deleted, RoutingDeleted, Skipped int
	RemovedIDs                       []string
}

// PruneNeverActive is routing.prune_never_active: candidates that are their own whole local
// conversation, deleted one by one with guarded rows skipped.
func (db *DB) PruneNeverActive(days float64) (NeverActivePrune, error) {
	var out NeverActivePrune
	cands, err := db.NeverActiveKeyedSessions(days)
	if err != nil {
		return out, err
	}
	var ids []string
	tx, err := db.SQL.Begin()
	if err != nil {
		return out, err
	}
	for _, c := range cands {
		if lin := ownedLineageIDsTx(tx, c.ID); len(lin) == 1 && lin[0] == c.ID {
			ids = append(ids, c.ID)
		}
	}
	idset := map[string]bool{}
	for _, id := range ids {
		idset[id] = true
	}
	routed := map[string]int{}
	if rows, err := tx.Query(`SELECT entry_json FROM gateway_routing`); err == nil {
		for rows.Next() {
			var e string
			rows.Scan(&e)
			if sid := entrySessionID(e); idset[sid] {
				routed[sid]++
			}
		}
		rows.Close()
	}
	tx.Rollback()
	if len(ids) == 0 {
		return out, nil
	}
	sort.Strings(ids)
	kept := map[string]bool{}
	for _, id := range ids {
		removed, err := db.DeleteSession(id)
		var guarded *ErrSessionWriteGuarded
		if errors.As(err, &guarded) {
			kept[id] = true
			continue
		}
		if err != nil {
			return out, err
		}
		if len(removed) > 0 {
			out.Deleted++
			out.RemovedIDs = append(out.RemovedIDs, removed...)
		}
	}
	for sid, n := range routed {
		if !kept[sid] {
			out.RoutingDeleted += n
		}
	}
	out.Skipped = len(kept)
	sort.Strings(out.RemovedIDs)
	return out, nil
}
