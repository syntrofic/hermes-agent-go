package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"modernc.org/sqlite"
)

type RepairReport struct {
	Reason, Strategy, Backup string
	Drift                    bool
	Sessions                 int
}

var trailingSQLiteCode = regexp.MustCompile(` \([0-9]+\)$`)

func sqliteReason(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimPrefix(err.Error(), "SQL logic error: ")
	return trailingSQLiteCode.ReplaceAllString(msg, "")
}

func missingSchema(err error) bool {
	s := sqliteReason(err)
	return strings.Contains(s, "no such column:") || strings.Contains(s, "no such table:") || strings.Contains(s, "has no column named")
}

func schemaDrift(db *sql.DB) (string, error) {
	declared := declaredColumns(schemaApplySQL)
	names := make([]string, 0, len(declared))
	for name := range declared {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var columns []string
		for _, column := range declared[name] {
			columns = append(columns, name+"."+column.name)
		}
		if len(columns) == 0 {
			continue
		}
		rows, err := db.Query("SELECT " + strings.Join(columns, ",") + " FROM " + name + " LIMIT 0")
		if err != nil {
			if missingSchema(err) {
				return sqliteReason(err), nil
			}
			return "", err
		}
		if err = rows.Close(); err != nil {
			return "", err
		}
	}
	return "", nil
}

func healthProbe(db *sql.DB) error {
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		return err
	}
	rows, err := db.Query("PRAGMA integrity_check(3)")
	if err != nil {
		return err
	}
	var problems []string
	for rows.Next() {
		var issue string
		if err = rows.Scan(&issue); err != nil {
			rows.Close()
			return err
		}
		if issue != "ok" {
			problems = append(problems, issue)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&count); err != nil {
		return err
	}
	for _, name := range ftsNames {
		err = db.QueryRow("SELECT 1 FROM " + name + " WHERE " + name + ` MATCH '""' LIMIT 1`).Scan(&count)
		if err != nil && err != sql.ErrNoRows && !missingSchema(err) {
			return fmt.Errorf("fts5 read probe failed on %s: %w", name, err)
		}
	}
	// FTS corruption can surface only on the flush of a new segment.
	// Exercise that path under rollback even when the read probes passed.
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := fmt.Sprintf("_hermes_fts_health_probe_%d", time.Now().UnixNano())
	if _, err = tx.Exec("INSERT INTO sessions(id,source,started_at) VALUES(?,'_health_probe',?)", id, time.Now().Unix()); err == nil {
		_, err = tx.Exec("INSERT INTO messages(session_id,role,content,timestamp) VALUES(?,'user','_fts_health_probe',?)", id, time.Now().Unix())
	}
	if err == nil {
		for _, name := range ftsNames {
			if _, err = tx.Exec("INSERT INTO " + name + "(" + name + ") VALUES('flush')"); err != nil && !missingSchema(err) {
				break
			}
		}
	}
	if err != nil && !missingSchema(err) {
		return fmt.Errorf("fts5 write probe failed: %s", sqliteReason(err))
	}
	return nil
}

func CheckSessionStore(path string) (RepairReport, error) {
	db, err := offlineSQLite(path)
	if err != nil {
		return RepairReport{}, err
	}
	defer db.Close()
	if err = healthProbe(db); err != nil {
		return RepairReport{Reason: sqliteReason(err)}, nil
	}
	reason, err := schemaDrift(db)
	return RepairReport{Reason: reason, Drift: reason != ""}, err
}

// Copy the complete SQLite family only with the store closed. Create the
// database file last in the backup namespace so partial bundles are never
// mistaken for complete backups.
func snapshotFamily(path, target string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal", ""} {
		input, err := os.Open(path + suffix)
		if err != nil {
			if suffix != "" && os.IsNotExist(err) {
				continue
			}
			return err
		}
		out, err := os.OpenFile(target+suffix, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			input.Close()
			return err
		}
		_, err = io.Copy(out, input)
		input.Close()
		if err == nil {
			err = out.Sync()
		}
		cerr := out.Close()
		if err != nil {
			return err
		}
		if cerr != nil {
			return cerr
		}
	}
	return nil
}

func backupFamily(path string) (string, error) {
	stem := path + ".malformed-backup-" + time.Now().Format("20060102_150405")
	target := stem
	for n := 1; ; n++ {
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", err
		}
		target = fmt.Sprintf("%s_%d", stem, n)
	}
	if err := snapshotFamily(path, target); err != nil {
		return "", err
	}
	return target, nil
}

type backupDriver interface {
	NewBackup(string) (*sqlite.Backup, error)
	NewRestore(string) (*sqlite.Backup, error)
}

func sqliteTransfer(db *sql.DB, path string, restore bool) error {
	conn, err := db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driver any) error {
		transfer, ok := driver.(backupDriver)
		if !ok {
			return errors.New("SQLite snapshot interface unavailable")
		}
		var b *sqlite.Backup
		var err error
		if restore {
			b, err = transfer.NewRestore(path)
		} else {
			b, err = transfer.NewBackup(path)
		}
		if err != nil {
			return err
		}
		more, stepErr := b.Step(-1)
		finishErr := b.Finish()
		if stepErr != nil {
			return stepErr
		}
		if more {
			return errors.New("incomplete SQLite snapshot")
		}
		return finishErr
	})
}

func ensureHistoryTables(db *sql.DB) error {
	var count int
	err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('sessions','messages')").Scan(&count)
	if err != nil {
		return err
	}
	if count != 2 {
		return errors.New("canonical history tables are missing; use sessions recover, not additive reconciliation")
	}
	return nil
}

// repairScratch is intentionally private: catalog changes are only permitted
// on the disposable copy. Restore uses SQLite's atomic backup transaction.
func repairScratch(path, strategy string) error {
	db, err := offlineSQLite(path)
	if err != nil {
		return err
	}
	defer db.Close()
	switch strategy {
	case "reconcile_declarative_schema":
		if err = ensureHistoryTables(db); err != nil {
			return err
		}
		tables, rest := partitionSchema(schemaForOpen(db))
		if err = execStatements(db, tables); err != nil {
			return err
		}
		if err = ReconcileColumns(db); err != nil {
			return err
		}
		if err = execStatements(db, rest); err != nil {
			return err
		}
		if drift, err := schemaDrift(db); err != nil {
			return err
		} else if drift != "" {
			return errors.New(drift)
		}
	case "rebuild_fts":
		for _, name := range ftsNames {
			if _, err = db.Exec("INSERT INTO " + name + "(" + name + ") VALUES('rebuild')"); err != nil && !missingSchema(err) {
				return err
			}
		}
	case "reindex_btree":
		if _, err = db.Exec("REINDEX"); err != nil {
			return err
		}
	case "dedup_schema", "drop_fts_rebuild":
		if _, err = db.Exec("PRAGMA writable_schema=ON"); err != nil {
			return err
		}
		if strategy == "dedup_schema" {
			_, err = db.Exec(`DELETE FROM sqlite_master WHERE rowid NOT IN (SELECT MIN(rowid) FROM sqlite_master GROUP BY type,name)
              AND (type IN ('index','view','trigger') OR name GLOB 'messages_fts*')`)
		} else {
			_, err = db.Exec(`DELETE FROM sqlite_master WHERE name IN ('messages_fts','messages_fts_trigram','messages_fts_src','messages_fts_trigram_src')
              OR name GLOB 'messages_fts_*' AND (type IN ('view','trigger') OR name IN
              ('messages_fts_data','messages_fts_idx','messages_fts_docsize','messages_fts_content','messages_fts_config',
               'messages_fts_trigram_data','messages_fts_trigram_idx','messages_fts_trigram_docsize','messages_fts_trigram_content','messages_fts_trigram_config'))`)
		}
		if err != nil {
			return err
		}
		var cookie int
		if err = db.QueryRow("PRAGMA schema_version").Scan(&cookie); err != nil {
			return err
		}
		if _, err = db.Exec(fmt.Sprintf("PRAGMA schema_version=%d; PRAGMA writable_schema=RESET", cookie+1)); err != nil {
			return err
		}
		if err = ensureHistoryTables(db); err != nil {
			return err
		}
		if strategy == "drop_fts_rebuild" {
			if _, err = db.Exec("VACUUM"); err != nil {
				return err
			}
			if _, err = db.Exec(compactFTSDDL()); err != nil {
				return err
			}
			for _, name := range ftsNames {
				if _, err = db.Exec("INSERT INTO " + name + "(" + name + ") VALUES('rebuild')"); err != nil {
					return err
				}
			}
		}
	default:
		return errors.New("unknown repair strategy")
	}
	if err = ensureHistoryTables(db); err != nil {
		return err
	}
	return healthProbe(db)
}

// RepairSessionStore holds one exclusive SQLite generation while repairing a
// disposable snapshot. Never replace a file with a missing history table.
func RepairSessionStore(path string, report RepairReport, backup bool) (RepairReport, error) {
	if report.Reason == "" {
		return report, nil
	}
	if len(dbHolders(path)) != 0 {
		return report, errors.New("a live writer still holds state.db; stop it and retry")
	}
	var err error
	if backup {
		if report.Backup, err = backupFamily(path); err != nil {
			return report, fmt.Errorf("pre-repair backup refused: %w", err)
		}
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".session-repair-*")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(dir)
	guard, err := offlineSQLite(path)
	if err != nil {
		return report, err
	}
	defer guard.Close()
	if _, err = guard.Exec("PRAGMA locking_mode=EXCLUSIVE; PRAGMA synchronous=FULL; BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return report, fmt.Errorf("could not acquire exclusive state.db repair ownership: %w", err)
	}
	strategies := []string{"rebuild_fts", "reindex_btree", "dedup_schema", "drop_fts_rebuild"}
	if report.Drift {
		strategies = []string{"reconcile_declarative_schema"}
	}
	for _, strategy := range strategies {
		candidate := filepath.Join(dir, strategy+".db")
		if err = sqliteTransfer(guard, candidate, false); err != nil {
			return report, err
		}
		if err = repairScratch(candidate, strategy); err != nil {
			for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
				_ = os.Remove(candidate + suffix)
			}
			continue
		}
		if err = sqliteTransfer(guard, candidate, true); err != nil {
			return report, err
		}
		report.Strategy = strategy
		if err = guard.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&report.Sessions); err != nil {
			return report, err
		}
		return report, nil
	}
	return report, err
}
