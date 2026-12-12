package store

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

type RecoveryOptions struct {
	Source, Output, WorkDir   string
	InspectOnly, AllowPartial bool
	ChunkSize                 int
	Progress                  func(table string, copied, total int64)
}

type recoveryFields = map[string]any

var recoveryTables = []string{"system_prompts", "sessions", "messages", "session_model_usage", "compression_locks", "gateway_routing", "async_delegations", "state_meta", "telegram_dm_topic_mode", "telegram_dm_topic_bindings", "delivery_obligations"}
var recoveryRuntime = []string{"runtime_epoch", "session_admissions", "worker_executions", "worker_receipts"}
var recoveryGenerated = []string{"fts_cjk_rebuild_high_water", "fts_cjk_rebuild_progress", "fts_cjk_stale", "fts_optimize_available", "fts_rebuild_high_water", "fts_rebuild_progress", "fts_storage_version", "fts_tool_full_content_high_water", "telegram_dm_topic_schema_version"}
var recoverySuffixes = []string{"", "-wal", "-shm", "-journal"}

type recoveryInventory struct {
	Available bool     `json:"available"`
	Columns   []string `json:"columns"`
	Rows      *int64   `json:"rows"`
	Error     string   `json:"error,omitempty"`
}

type recoveryInspection struct {
	Journal  *string                      `json:"journal_mode"`
	Tables   map[string]recoveryInventory `json:"tables"`
	Warnings []string                     `json:"warnings"`
	Errors   []string                     `json:"errors"`
}

type recoveryFingerprint map[string]map[string]int64

func recoveryFiles(source string) (recoveryFingerprint, []string, int64, error) {
	files := recoveryFingerprint{}
	names := []string{}
	var total int64
	for _, suffix := range recoverySuffixes {
		st, err := os.Lstat(source + suffix)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, nil, 0, err
		}
		if !st.Mode().IsRegular() {
			return nil, nil, 0, fmt.Errorf("Source is not a file: %s", source+suffix)
		}
		name := suffix
		if name == "" {
			name = "main"
		}
		files[name] = map[string]int64{"size": st.Size(), "mtime_ns": st.ModTime().UnixNano()}
		names = append(names, filepath.Base(source)+suffix)
		total += st.Size()
	}
	return files, names, total, nil
}

func recoveryPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// ValidateRecoveryReport prevents an as-yet absent SQLite sidecar from
// becoming a JSON file, including when a parent directory is a symlink.
func ValidateRecoveryReport(path, source, output string) (string, error) {
	dir, err := recoveryPath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	path = filepath.Join(dir, filepath.Base(path))
	for _, target := range []string{source, output} {
		if target == "" {
			continue
		}
		base, err := recoveryPath(filepath.Dir(target))
		if err != nil {
			return "", err
		}
		db := filepath.Join(base, filepath.Base(target))
		if resolved, err := recoveryPath(db); err == nil {
			db = resolved
		}
		for _, suffix := range recoverySuffixes {
			if path == db+suffix {
				return "", errors.New("the recovery report must not overlap a database or one of its journal sidecars")
			}
		}
	}
	return path, nil
}

func checkRecoveryOutput(source, output string) error {
	for _, suffix := range recoverySuffixes {
		if output == source+suffix {
			return errors.New("The recovery output must not be the source database or one of its journal sidecars.")
		}
	}
	for _, suffix := range recoverySuffixes {
		if _, err := os.Lstat(output + suffix); !os.IsNotExist(err) {
			if err != nil {
				return err
			}
			return fmt.Errorf("Refusing to overwrite existing recovery output: %s", output+suffix)
		}
	}
	return nil
}

func recoverySpace(work, output string, size int64) (recoveryFields, error) {
	estimate := int64(0)
	if output != "" {
		estimate = size
	}
	head := max(int64(256<<20), (size+estimate)/20)
	free, err := FreeDisk(work)
	if err != nil {
		return nil, err
	}
	report := recoveryFields{"source_bundle_bytes": size, "estimated_output_bytes": estimate, "headroom_bytes": head, "work_dir": work, "work_dir_free_bytes": free}
	shared := true
	if output != "" {
		parent := filepath.Dir(output)
		if parent != work {
			otherFree, err := FreeDisk(parent)
			if err != nil {
				return nil, err
			}
			shared, err = sharedRecoveryFS(work, parent)
			if err != nil {
				return nil, err
			}
			if !shared {
				report["output_dir"] = parent
				report["output_dir_free_bytes"] = otherFree
				report["output_dir_required_bytes"] = estimate + head
				if otherFree < estimate+head {
					return nil, fmt.Errorf("Not enough free disk space for recovery output in %s", parent)
				}
			}
		}
	}
	required := size + head
	if shared {
		required += estimate
	}
	if free < required {
		return nil, fmt.Errorf("Not enough free disk space for recovery in %s", work)
	}
	report["shared_filesystem"], report["work_dir_required_bytes"] = shared, required
	return report, nil
}

func recoveryColumns(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query("SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := []string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		cols = append(cols, name)
	}
	return cols, rows.Err()
}

func inventoryRecovery(db *sql.DB) recoveryInspection {
	data := recoveryInspection{Tables: map[string]recoveryInventory{}, Warnings: []string{}, Errors: []string{}}
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&data.Journal); err != nil {
		data.Warnings = append(data.Warnings, "journal mode: "+sqliteReason(err))
	}
	for _, table := range slices.Concat(recoveryTables, recoveryRuntime) {
		cols, err := recoveryColumns(db, table)
		if cols == nil {
			cols = []string{}
		}
		info := recoveryInventory{Available: len(cols) > 0, Columns: cols}
		if info.Available && err == nil {
			err = db.QueryRow("SELECT count(*) FROM " + table).Scan(&info.Rows)
		}
		info.Error = sqliteReason(err)
		data.Tables[table] = info
	}
	for _, table := range []string{"sessions", "messages"} {
		if data.Tables[table].Rows == nil {
			data.Errors = append(data.Errors, "required table "+table+" is not completely readable")
		}
	}
	return data
}

const recoveredTopicDDL = `CREATE TABLE IF NOT EXISTS telegram_dm_topic_mode(
 profile_name TEXT NOT NULL DEFAULT 'default',chat_id TEXT NOT NULL,user_id TEXT NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1,activated_at REAL NOT NULL,updated_at REAL NOT NULL,
 has_topics_enabled INTEGER,allows_users_to_create_topics INTEGER,capability_checked_at REAL,
 intro_message_id TEXT,pinned_message_id TEXT,PRIMARY KEY(profile_name,chat_id));
 CREATE TABLE IF NOT EXISTS telegram_dm_topic_bindings(
 profile_name TEXT NOT NULL DEFAULT 'default',chat_id TEXT NOT NULL,thread_id TEXT NOT NULL,
 user_id TEXT NOT NULL,session_key TEXT NOT NULL,session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 managed_mode TEXT NOT NULL DEFAULT 'auto',linked_at REAL NOT NULL,updated_at REAL NOT NULL,
 PRIMARY KEY(profile_name,chat_id,thread_id));
 INSERT OR REPLACE INTO state_meta(key,value) VALUES('telegram_dm_topic_schema_version','3');`

func prepareRecoveryOutput(path string, input recoveryInspection) (*DB, error) {
	db, err := Open(path)
	if err != nil {
		return nil, err
	}
	if _, err = db.SQL.Exec("PRAGMA foreign_keys=OFF"); err == nil && (input.Tables["telegram_dm_topic_mode"].Available || input.Tables["telegram_dm_topic_bindings"].Available) {
		_, err = db.SQL.Exec(recoveredTopicDDL)
	}
	if err == nil && input.Tables["delivery_obligations"].Available {
		_, ddl, _ := strings.Cut(lazySchemaSQL, "CREATE TABLE IF NOT EXISTS delivery_obligations")
		_, err = db.SQL.Exec("CREATE TABLE IF NOT EXISTS delivery_obligations" + ddl)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// RecoverSessions never opens the original with SQLite. Source rows are read
// from a complete disposable bundle. A private staged database is published
// with a no-clobber link, so even an intervening creation cannot be replaced.
func RecoverSessions(opts RecoveryOptions) (recoveryFields, error) {
	source, err := recoveryPath(opts.Source)
	if err != nil {
		return nil, err
	}
	before, names, size, err := recoveryFiles(source)
	if err != nil {
		return nil, err
	}
	work, output := opts.WorkDir, ""
	if !opts.InspectOnly {
		parent, err := recoveryPath(filepath.Dir(opts.Output))
		if err != nil {
			return nil, err
		}
		output = filepath.Join(parent, filepath.Base(opts.Output))
		if err = checkRecoveryOutput(source, output); err != nil {
			return nil, err
		}
		if opts.ChunkSize <= 0 {
			return nil, errors.New("chunk_size must be greater than zero")
		}
		if work == "" {
			work = parent
		}
	}
	if work == "" {
		work = filepath.Dir(source)
	}
	work, err = recoveryPath(work)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(work); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("Recovery work directory is not a directory: %s", work)
	}
	disk, err := recoverySpace(work, output, size)
	if err != nil {
		return nil, err
	}
	if filepath.Base(output) == "state.db" {
		lock, err := lockRecoveryHome(filepath.Dir(output))
		if err != nil {
			return nil, err
		}
		defer lock.Close()
		if err = checkRecoveryOutput(source, output); err != nil {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp(work, ".hermes-recover-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	copyPath := filepath.Join(dir, "snapshot.db")
	if err = snapshotFamily(source, copyPath); err != nil {
		return nil, err
	}
	unchanged := func() bool {
		after, _, _, err := recoveryFiles(source)
		return err == nil && reflect.DeepEqual(before, after)
	}
	if !unchanged() {
		return nil, errors.New("Source database changed while it was being copied. Stop all Hermes processes using this profile and retry.")
	}
	sourceDB, err := offlineSQLite(copyPath)
	if err != nil {
		return nil, err
	}
	defer sourceDB.Close()
	if _, err = sourceDB.Exec("PRAGMA writable_schema=ON; PRAGMA trusted_schema=OFF; PRAGMA query_only=ON"); err != nil {
		return nil, err
	}
	input := inventoryRecovery(sourceDB)
	report := recoveryFields{"operation": "inspect", "source": source, "source_bundle": names, "source_fingerprint": before, "source_unchanged": unchanged(), "disk_space": disk}
	if opts.InspectOnly {
		maps.Copy(report, recoveryFields{"tables": input.Tables, "journal_mode": input.Journal, "errors": input.Errors, "warnings": input.Warnings, "recoverable": len(input.Errors) == 0})
		return report, nil
	}
	if len(input.Errors) > 0 && !opts.AllowPartial {
		return nil, fmt.Errorf("Required canonical tables are not readable: %s. Re-run with --allow-partial to salvage every readable row into a new database (the source is never modified).", strings.Join(input.Errors, "; "))
	}
	var missing []string
	for _, name := range []string{"sessions", "messages"} {
		if !input.Tables[name].Available {
			missing = append(missing, name)
		}
	}
	pageSalvage := len(missing) > 0
	destinationSchema := input
	if pageSalvage {
		sourceDB.Close()
		var shellReport recoveryFields
		sourceDB, shellReport, err = recoverPageFile(copyPath, missing)
		if err != nil {
			return nil, err
		}
		defer sourceDB.Close()
		destinationSchema = inventoryRecovery(sourceDB)
		maps.Copy(report, recoveryFields{"mode": "lost_and_found_salvage", "best_effort": true, "unreadable_schemas": missing, "sqlite3_cli": shellReport})
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".hermes-output-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	destFile := filepath.Join(stage, "recovered.db")
	dst, err := prepareRecoveryOutput(destFile, destinationSchema)
	if err != nil {
		return nil, err
	}
	defer dst.Close()
	copies := map[string]recoveryFields{}
	var cleanup map[string]int64
	checkInput := input
	if pageSalvage {
		mapping, err := mapPageRows(sourceDB, dst)
		if err != nil {
			return nil, err
		}
		stubs, err := recoveredParents(dst)
		if err != nil {
			return nil, err
		}
		cleanup = map[string]int64{"sessions_reconstructed": stubs["sessions_stubbed"], "messages_retained": stubs["messages_retained"], "messages_removed": 0, "total_removed_or_relinked": 0}
		rebuilt := map[string]string{}
		for _, name := range ftsNames {
			rebuilt[name] = "rebuilt"
		}
		maps.Copy(report, recoveryFields{"lost_and_found": mapping, "session_stubs": stubs, "fts_rebuild": rebuilt})
		checkInput.Tables = map[string]recoveryInventory{}
		for _, table := range pageRecoveryKinds {
			checkInput.Tables[table] = recoveryInventory{Available: true}
			n := mapping["direct_table_rows"].(map[string]int64)[table] + mapping["mapped"].(map[string]int64)[table]
			copies[table] = recoveryFields{"mode": "lost_and_found_salvage", "status": "partial", "copied_rows": n, "error": "recovered via page-level lost_and_found salvage; row completeness cannot be verified against the source"}
		}
	} else {
		for _, table := range recoveryTables {
			copies[table] = copyRecoveryTable(sourceDB, dst, table, input.Tables[table], opts)
		}
		if opts.AllowPartial {
			cleanup, err = cleanRecoveryOrphans(dst)
			if err != nil {
				return nil, err
			}
		}
	}
	derived, err := finalizeRecovery(dst)
	if err != nil {
		return nil, err
	}
	verify, err := verifyRecovery(dst, checkInput, copies, opts.AllowPartial, cleanup)
	if err != nil {
		return nil, err
	}
	if pageSalvage {
		if err = verifyPageMapping(dst, report, verify); err != nil {
			return nil, err
		}
	}
	if err = dst.Close(); err != nil {
		return nil, err
	}
	if st, err := os.Stat(destFile + "-wal"); err == nil && st.Size() > 0 {
		return nil, errors.New("the recovered database has uncheckpointed changes")
	}
	if err = os.Chmod(destFile, 0600); err != nil {
		return nil, err
	}
	if err = checkRecoveryOutput(source, output); err != nil {
		return nil, err
	}
	if err = os.Link(destFile, output); err != nil {
		return nil, err
	}
	stable := unchanged()
	if !stable {
		verify["complete"] = false
		if pageSalvage {
			verify["healthy"] = false
		}
		verify["errors"] = append(verify["errors"].([]string), "the source database bundle changed during recovery")
	}
	excluded := map[string]recoveryInventory{}
	for _, name := range recoveryRuntime {
		excluded[name] = input.Tables[name]
	}
	maps.Copy(report, recoveryFields{"operation": "recover", "output": output, "source_unchanged": stable, "inspection": input,
		"allow_partial": opts.AllowPartial, "copy": copies, "orphan_cleanup": cleanup, "derived_metadata": derived, "verification": verify,
		"complete": verify["complete"] == true && stable, "partial": verify["loss_detected"], "verified": verify["healthy"] == true && stable, "installed": false,
		"runtime_state": recoveryFields{"policy": "transcript-only; runtime ledger excluded; fresh epoch on activation", "excluded_tables": excluded}})
	return report, nil
}

func copyRecoveryTable(src *sql.DB, dst *DB, table string, inv recoveryInventory, opts RecoveryOptions) recoveryFields {
	result := recoveryFields{"copied_rows": int64(0), "status": "missing"}
	if !inv.Available && slices.Index(recoveryTables, table) >= 7 {
		return result
	}
	total := int64(-1)
	if inv.Rows != nil {
		total = *inv.Rows
	}
	result["source_rows"] = inv.Rows
	cols, err := recoveryColumns(dst.SQL, table)
	if err != nil {
		result["status"], result["error"] = "failed", err.Error()
		return result
	}
	cols = slices.DeleteFunc(cols, func(s string) bool { return !slices.Contains(inv.Columns, s) })
	result["columns"] = cols
	if !inv.Available {
		return result
	}
	if len(cols) == 0 || table == "state_meta" && len(cols) != 2 {
		result["status"], result["error"] = "failed", "source and destination have no compatible columns"
		return result
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
	}
	list := strings.Join(quoted, ",")
	insert := "INSERT INTO " + table + "(" + list + ") VALUES(" + placeholders(len(cols)) + ")"
	if table == "state_meta" {
		result["source_meta_rows"] = inv.Rows
		delete(result, "source_rows")
		result["excluded_keys"] = recoveryGenerated
		insert += " ON CONFLICT(key) DO UPDATE SET value=excluded.value"
		if !opts.AllowPartial {
			if err = src.QueryRow("SELECT COUNT(*) FROM state_meta WHERE key NOT IN ('" + strings.Join(recoveryGenerated, "','") + "')").Scan(&total); err != nil {
				result["status"], result["error"] = "failed", sqliteReason(err)
				return result
			}
		}
	}
	var copied, excluded int64
	readRow := func(rows *sql.Rows) ([]any, error) {
		values := make([]any, len(cols))
		pointers := make([]any, len(cols))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		return values, nil
	}
	write := func(chunk [][]any) error {
		var n, skip int64
		err := dst.withWrite(func(tx *sql.Tx) error {
			stmt, err := tx.Prepare(insert)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, row := range chunk {
				if table == "state_meta" && slices.Contains(recoveryGenerated, fmt.Sprint(row[0])) {
					skip++
					continue
				}
				if _, err = stmt.Exec(row...); err != nil {
					return err
				}
				n++
			}
			return nil
		})
		if err != nil {
			return err
		}
		copied += n
		excluded += skip

		if n > 0 && opts.Progress != nil {
			opts.Progress(table, copied, total)
		}
		return nil
	}
	query := "SELECT " + list + " FROM " + table
	if !opts.AllowPartial {
		if table == "state_meta" {
			query += " WHERE key NOT IN ('" + strings.Join(recoveryGenerated, "','") + "')"
		}
		var rows *sql.Rows
		rows, err = src.Query(query)
		if err == nil {
			defer rows.Close()
			var chunk [][]any
			for rows.Next() {
				var row []any
				row, err = readRow(rows)
				if err != nil {
					break
				}
				chunk = append(chunk, row)
				if len(chunk) >= opts.ChunkSize {
					err = write(chunk)
					if err != nil {
						break
					}
					chunk = nil
				}
			}
			if err == nil {
				err = rows.Err()
			}
			if err == nil && len(chunk) > 0 {
				err = write(chunk)
			}
		}
	} else {
		err = salvageRows(src, table, list, len(cols), opts.ChunkSize, write, result)
		result["excluded_rows"] = excluded
		if total >= 0 {
			total -= excluded
		}
	}
	result["copied_rows"] = copied
	result["status"] = "complete"
	if err == nil && total >= 0 && copied != total {
		err = fmt.Errorf("copied %d of %d readable rows", copied, total)
	}
	if err != nil {
		result["status"], result["error"] = "partial", sqliteReason(err)
		if copied == 0 {
			result["status"] = "failed"
		}
	}
	return result
}

func cleanRecoveryOrphans(db *DB) (map[string]int64, error) {
	counts := map[string]int64{"sessions_reconstructed": 0, "messages_retained": 0, "session_prompt_refs_cleared": 0, "sessions_parent_cleared": 0, "system_prompts_removed": 0, "total_removed_or_relinked": 0}
	err := db.withWrite(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT m.session_id,COALESCE(min(m.timestamp),0),count(*) FROM messages m WHERE m.session_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM sessions WHERE id=m.session_id) GROUP BY m.session_id`)
		if err != nil {
			return err
		}
		type missing struct {
			id    string
			start float64
			n     int64
		}
		var orphans []missing
		for rows.Next() {
			var m missing
			if err = rows.Scan(&m.id, &m.start, &m.n); err != nil {
				rows.Close()
				return err
			}
			orphans = append(orphans, m)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		seq := 0
		for _, m := range orphans {
			var title string
			for {
				seq++
				title = fmt.Sprintf("[recovered %d] session metadata was unreadable", seq)
				var found bool
				if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sessions WHERE title=?)", title).Scan(&found); err != nil {
					return err
				}
				if !found {
					break
				}
			}
			if _, err = tx.Exec("INSERT INTO sessions(id,source,started_at,title,message_count) VALUES(?,'recovered',?,?,?)", m.id, m.start, title, m.n); err != nil {
				return err
			}
			counts["sessions_reconstructed"]++
			counts["messages_retained"] += m.n
		}
		steps := [][2]string{
			{"sessions_parent_cleared", "UPDATE sessions SET parent_session_id=NULL WHERE parent_session_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM sessions p WHERE p.id=sessions.parent_session_id)"},
			{"session_prompt_refs_cleared", "UPDATE sessions SET system_prompt_hash=NULL WHERE system_prompt_hash IS NOT NULL AND NOT EXISTS(SELECT 1 FROM system_prompts WHERE hash=sessions.system_prompt_hash)"},
			{"session_prompt_refs_cleared", "UPDATE sessions SET tool_names=NULL WHERE length(tool_names)=64 AND NOT EXISTS(SELECT 1 FROM system_prompts WHERE hash=sessions.tool_names)"},
			{"system_prompts_removed", "DELETE FROM system_prompts WHERE NOT EXISTS(SELECT 1 FROM sessions WHERE system_prompt_hash=system_prompts.hash OR tool_names=system_prompts.hash)"},
		}
		for _, table := range []string{"messages", "session_model_usage", "compression_locks", "telegram_dm_topic_bindings"} {
			var exists bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name=?)", table).Scan(&exists); err != nil {
				return err
			}
			counts[table+"_removed"] = 0
			if exists {
				steps = append(steps, [2]string{table + "_removed", "DELETE FROM " + table + " WHERE NOT EXISTS(SELECT 1 FROM sessions WHERE id=" + table + ".session_id)"})
			}
		}
		for _, step := range steps {
			res, err := tx.Exec(step[1])
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			counts[step[0]] += n
			if step[0] != "system_prompts_removed" {
				counts["total_removed_or_relinked"] += n
			}
		}
		return nil
	})
	return counts, err
}

func finalizeRecovery(db *DB) (recoveryFields, error) {
	var reset, repaired int64
	err := db.withWrite(func(tx *sql.Tx) error {
		for i, query := range []string{
			`UPDATE sessions SET model_config='{}' WHERE model_config IS NOT NULL AND json_valid(model_config)=0`,
			`UPDATE messages SET timestamp=COALESCE((SELECT p.timestamp FROM messages p WHERE p.session_id=messages.session_id AND p.id<messages.id AND p.timestamp BETWEEN 0 AND 4200000000 ORDER BY p.id DESC LIMIT 1),
            (SELECT n.timestamp FROM messages n WHERE n.session_id=messages.session_id AND n.id>messages.id AND n.timestamp BETWEEN 0 AND 4200000000 ORDER BY n.id LIMIT 1),
            (SELECT started_at FROM sessions WHERE id=messages.session_id AND started_at BETWEEN 0 AND 4200000000),unixepoch()) WHERE timestamp NOT BETWEEN 0 AND 4200000000`,
			`UPDATE sessions SET started_at=COALESCE((SELECT min(timestamp) FROM messages WHERE session_id=sessions.id AND timestamp BETWEEN 0 AND 4200000000),unixepoch()) WHERE started_at NOT BETWEEN 0 AND 4200000000`,
			"UPDATE sessions SET ended_at=NULL WHERE ended_at NOT BETWEEN 0 AND 4200000000",
			"UPDATE sessions SET last_activity_at=NULL WHERE last_activity_at NOT BETWEEN 0 AND 4200000000",
		} {
			res, err := tx.Exec(query)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if i == 0 {
				reset = n
			} else {
				repaired += n
			}
		}
		// A reconstructed parent or repaired model_config changes which
		// sessions contribute to the trigram view. Regenerate both indexes.
		for _, name := range ftsNames {
			if _, err := tx.Exec("INSERT INTO " + name + "(" + name + ") VALUES('rebuild')"); err != nil {
				return err
			}
		}
		return setFTSMeta(tx, "fts_storage_version", 3)
	})
	return recoveryFields{"finalized": err == nil, "fts_tables": ftsNames, "model_config_reset": reset, "timestamps_repaired": repaired}, err
}

func verifyRecovery(db *DB, input recoveryInspection, copies map[string]recoveryFields, allow bool, cleanup map[string]int64) (recoveryFields, error) {
	problems, warnings := []string{}, []string{}
	flag := func(message string, soft bool) {
		if soft {
			warnings = append(warnings, message)
		} else {
			problems = append(problems, message)
		}
	}
	health := healthProbe(db.SQL)
	if health != nil {
		flag("database health probe: "+sqliteReason(health), false)
	}
	var journal string
	var schema int
	if err := db.SQL.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		return nil, err
	}
	if err := db.SQL.QueryRow("SELECT version FROM schema_version").Scan(&schema); err != nil {
		return nil, err
	}
	if schema != SchemaVersion {
		flag(fmt.Sprintf("schema version is %d, expected %d", schema, SchemaVersion), false)
	}
	integrity := []string{}
	rows, err := db.SQL.Query("PRAGMA integrity_check")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var line string
		if err = rows.Scan(&line); err != nil {
			rows.Close()
			return nil, err
		}
		integrity = append(integrity, line)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if !slices.Equal(integrity, []string{"ok"}) {
		flag("PRAGMA integrity_check did not return exactly 'ok'", false)
	}
	fks := [][]any{}
	rows, err = db.SQL.Query("PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		row := make([]any, 4)
		if err = rows.Scan(&row[0], &row[1], &row[2], &row[3]); err != nil {
			rows.Close()
			return nil, err
		}
		fks = append(fks, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(fks) > 0 {
		flag("foreign key violations remain", false)
	}
	counts := map[string]int64{}
	for _, table := range slices.Concat(recoveryTables, recoveryRuntime) {
		exists, err := db.HasTable(table)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		var n int64
		if err = db.SQL.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			return nil, err
		}
		counts[table] = n
	}
	for _, table := range []string{"sessions", "messages", "delivery_obligations"} {
		if expected := input.Tables[table].Rows; expected != nil && *expected != counts[table] {
			flag(fmt.Sprintf("%s count is %d, expected %d", table, counts[table], *expected), allow)
		}
		if expected := input.Tables[table]; !expected.Available && table != "delivery_obligations" {
			flag(table+" source table is missing", allow && table == "sessions" && cleanup["sessions_reconstructed"] > 0)
		}
	}
	for _, table := range recoveryTables {
		status := copies[table]["status"]
		if status == "failed" || status == "partial" {
			soft := status == "partial" || table != "sessions" && table != "messages" || table == "sessions" && cleanup["sessions_reconstructed"] > 0
			flag(fmt.Sprintf("%s copy status is %s", table, status), allow && soft)
		}
	}
	if n := cleanup["total_removed_or_relinked"]; n > 0 {
		flag(fmt.Sprintf("%d orphaned reference(s) were removed or relinked", n), true)
	}
	if n := cleanup["sessions_reconstructed"]; n > 0 {
		flag(fmt.Sprintf("%d session(s) could not be salvaged and were reconstructed as placeholders to retain %d message(s); their metadata (title, model, timestamps, cost) is lost", n, cleanup["messages_retained"]), true)
	}
	checks := map[string]string{}
	for _, name := range ftsNames {
		if _, err := db.SQL.Exec("INSERT INTO " + name + "(" + name + ") VALUES('integrity-check')"); err != nil {
			checks[name] = sqliteReason(err)
			flag(name+" integrity check failed: "+sqliteReason(err), false)
		} else {
			checks[name] = "ok"
		}
	}
	meta := map[string]string{}
	rows, err = db.SQL.Query("SELECT key,value FROM state_meta WHERE key LIKE 'fts_%'")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			rows.Close()
			return nil, err
		}
		meta[k] = v
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if meta["fts_storage_version"] != "3" {
		flag("fresh FTS storage version was not established", false)
	}
	pending := []string{}
	for _, k := range recoveryGenerated {
		if _, ok := meta[k]; ok && strings.HasPrefix(k, "fts_") && k != "fts_storage_version" {
			pending = append(pending, k)
		}
	}
	if len(pending) > 0 {
		flag("unexpected pending FTS metadata", false)
	}
	return recoveryFields{"errors": problems, "warnings": warnings, "loss_detected": len(warnings) > 0, "opens_cleanly": health == nil,
		"integrity_check": integrity, "foreign_key_check": fks, "fts_checks": checks, "journal_mode": journal, "schema_version": schema,
		"fts_meta": meta, "pending_fts_keys": pending, "table_counts": counts, "healthy": len(problems) == 0, "complete": len(problems) == 0 && len(warnings) == 0}, nil
}

// Probe the healthy edge first and widen exponentially. Scanning a synthetic
// int64 domain one row at a time would spend the salvage budget on empty keys.
func recoveryEdge(db *sql.DB, table string, low bool, anchor int64) recoveryFields {
	name, op, order, bound := "high", ">", "ASC", int64(math.MaxInt64)
	if low {
		name, op, order, bound = "low", "<", "DESC", math.MinInt64
	}
	query := "SELECT rowid FROM " + table + " WHERE rowid " + op + " ? ORDER BY rowid " + order + " LIMIT 1"
	report := recoveryFields{"edge": name, "probes": 0, "capped": false, "bound": bound}
	for span := uint64(1); span != 0; span *= 2 {
		room := uint64(bound) - uint64(anchor)
		if low {
			room = uint64(anchor) - uint64(bound)
		}
		if span >= room {
			break
		}
		next := anchor + int64(span)
		if low {
			next = anchor - int64(span)
		}
		report["probes"] = report["probes"].(int) + 1
		var rowid int64
		err := db.QueryRow(query, next).Scan(&rowid)
		if errors.Is(err, sql.ErrNoRows) {
			report["bound"], report["capped"] = next, true
			break
		} else if err == nil {
			anchor = rowid
		}
	}
	return report
}

func recoveryBounds(src *sql.DB, table string) (recoveryFields, error) {
	failures := []string{}
	fields := recoveryFields{"errors": failures, "fallback_edges": []string{}}
	names := []string{"low", "high"}
	var keys [2]sql.NullInt64
	for i, order := range []string{"ASC", "DESC"} {
		err := src.QueryRow("SELECT rowid FROM " + table + " ORDER BY rowid " + order + " LIMIT 1").Scan(&keys[i])
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			failures = append(failures, names[i]+" rowid: "+sqliteReason(err))
		}
	}
	fields["errors"] = failures
	if !keys[0].Valid && !keys[1].Valid {
		if len(failures) == 0 {
			fields["empty"] = true
			return fields, nil
		}
		fields["unavailable"] = true
		return fields, errors.New("could not determine a rowid range for salvage: " + strings.Join(failures, "; "))
	}
	if !keys[0].Valid || !keys[1].Valid {
		var aggregate [2]sql.NullInt64
		if err := src.QueryRow("SELECT min(rowid),max(rowid) FROM "+table).Scan(&aggregate[0], &aggregate[1]); err != nil {
			fields["errors"] = append(failures, "aggregate rowid bounds: "+sqliteReason(err))
		}
		for i, key := range keys {
			if key.Valid {
				continue
			}
			if aggregate[i].Valid {
				fields["aggregate_edges"] = []string{names[i]}
				keys[i] = aggregate[i]
			} else {
				fields["fallback_edges"] = []string{names[i]}
				edge := recoveryEdge(src, table, i == 0, keys[1-i].Int64)
				fields["edge_probes"] = []recoveryFields{edge}
				keys[i].Int64 = edge["bound"].(int64)
			}
		}
	}
	fields["low"], fields["high"] = keys[0].Int64, keys[1].Int64
	return fields, nil
}

// salvageRows commits complete chunks and bisects only the unread suffix of
// a damaged range. Exact lookup can still recover a row immediately preceding
// a corrupt cell. Queries stay bounded even for a damaged, sparse b-tree.
func salvageRows(src *sql.DB, table, list string, width, chunkSize int, write func([][]any) error, result recoveryFields) error {
	bounds, err := recoveryBounds(src, table)
	result["mode"], result["rowid_bounds"] = "rowid_range_salvage", bounds
	skipped := []recoveryFields{}
	queries, exact, rejected := 0, 0, 0
	var span int64
	limited := false
	defer func() {
		result["skipped_rowid_ranges"], result["range_queries"] = skipped, queries
		result["exact_lookup_recovered"], result["destination_rejected_rows"] = exact, rejected
	}()
	if err != nil || bounds["empty"] == true {
		return err
	}
	skip := func(lo, hi int64, reason string) {
		if hi-lo < 0 || hi-lo >= math.MaxInt64-span {
			span = math.MaxInt64
		} else {
			span += hi - lo + 1
		}
		if n := len(skipped); n > 0 && skipped[n-1]["high"].(int64)+1 == lo && skipped[n-1]["error"] == reason {
			skipped[n-1]["high"] = hi
		} else {
			skipped = append(skipped, recoveryFields{"low": lo, "high": hi, "error": reason})
		}
	}
	selectSQL := "SELECT rowid," + list + " FROM " + table + " WHERE rowid BETWEEN ? AND ? ORDER BY rowid"
	pointer := func(values []any) []any {
		dest := make([]any, len(values))
		for i := range values {
			dest[i] = &values[i]
		}
		return dest
	}
	single := func(key int64, cause error) error {
		queries++
		values := make([]any, width)
		err := src.QueryRow("SELECT "+list+" FROM "+table+" WHERE rowid=?", key).Scan(pointer(values)...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			skip(key, key, sqliteReason(cause))
			return nil
		}
		if err = write([][]any{values}); err != nil {
			var code interface{ Code() int }
			if !errors.As(err, &code) || code.Code()&255 != 19 {
				return err
			}
			rejected++
			skip(key, key, "destination constraint rejected row: "+sqliteReason(err))
		} else if table != "state_meta" || !slices.Contains(recoveryGenerated, fmt.Sprint(values[0])) {
			exact++
		}
		return nil
	}
	var salvage func(int64, int64) error
	salvage = func(lo, hi int64) error {
		if lo > hi {
			return nil
		}
		if queries >= 10000 {
			limited = true
			skip(lo, hi, "salvage range query limit reached")
			return nil
		}
		queries++
		rows, e := src.Query(selectSQL, lo, hi)
		if e == nil {
			var chunk [][]any
			var last int64
			flush := func() error {
				if len(chunk) == 0 {
					return nil
				}
				err := write(chunk)
				chunk = nil
				if err == nil && last < hi {
					lo = last + 1
				}
				return err
			}
			for rows.Next() {
				values := make([]any, width)
				if e = rows.Scan(append([]any{&last}, pointer(values)...)...); e != nil {
					break
				}
				chunk = append(chunk, values)
				if len(chunk) >= chunkSize {
					if e = flush(); e != nil {
						break
					}
					if last == hi {
						rows.Close()
						return nil
					}
				}
			}
			if e == nil {
				e = rows.Err()
			}
			rows.Close()
			if e == nil {
				e = flush()
			}
		}
		if e == nil {
			return nil
		}
		if lo == hi {
			return single(lo, e)
		}
		mid := lo + int64((uint64(hi)-uint64(lo))/2)
		if e = salvage(lo, mid); e != nil {
			return e
		}
		return salvage(mid+1, hi)
	}
	err = salvage(bounds["low"].(int64), bounds["high"].(int64))
	result["query_limit_reached"], result["skipped_rowid_span"] = limited, span
	if err == nil && len(skipped) > 0 {
		err = fmt.Errorf("%d rowid range(s) skipped", len(skipped))
	}
	return err
}
