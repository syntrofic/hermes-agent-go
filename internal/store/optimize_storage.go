package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

func (db *DB) Vacuum() (int, error) {
	var check string
	if err := db.SQL.QueryRow("PRAGMA quick_check(1)").Scan(&check); err != nil {
		return 0, err
	}
	if check != "ok" {
		return 0, fmt.Errorf("database integrity check failed: %s", check)
	}
	count := 0
	for _, name := range []string{"messages_fts", "messages_fts_trigram"} {
		if _, err := db.SQL.Exec("INSERT INTO " + name + "(" + name + ") VALUES('optimize')"); err == nil {
			count++
		}
	}
	_, _ = db.SQL.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	if _, err := db.SQL.Exec("VACUUM"); err != nil {
		return count, err
	}
	_, _ = db.SQL.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return count, nil
}

const ftsProgressKey = "fts_rebuild_progress"
const ftsWaterKey = "fts_rebuild_high_water"

type ftsReader interface {
	QueryRow(string, ...any) *sql.Row
}

func compactFTSDDL() string {
	_, fts, _ := strings.Cut(schemaApplySQL, "-- FTS_SQL")
	ddl, _, _ := strings.Cut(fts, "-- TITLE_UNIQUE_INDEX")
	return ddl
}

func ftsNeedsUpgrade(q ftsReader) (bool, error) {
	var legacy bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table'
        AND name IN ('messages_fts','messages_fts_trigram') AND lower(sql) LIKE 'create virtual table%'
        AND (instr(lower(sql),'messages_fts_src')=0 AND name='messages_fts'
         OR name='messages_fts_trigram' AND (instr(lower(sql),'messages_fts_trigram_src')=0 OR instr(lower(sql),'tool_calls')>0)))`).Scan(&legacy)
	return legacy, err
}

func schemaForOpen(db *sql.DB) string {
	// Leave a v22 inline layout intact until the operator chooses the
	// foreground migration. v23 triggers would write incompatible rows.
	if legacy, err := ftsNeedsUpgrade(db); err == nil && legacy {
		prefix, _, _ := strings.Cut(schemaApplySQL, "-- FTS_SQL")
		_, tail, _ := strings.Cut(schemaApplySQL, "-- TITLE_UNIQUE_INDEX")
		return prefix + tail
	}
	return schemaApplySQL
}

type ftsState struct {
	legacy, trash, empty bool
	high, progress       sql.NullInt64
}

func inspectFTS(q ftsReader) (s ftsState, err error) {
	if s.legacy, err = ftsNeedsUpgrade(q); err != nil {
		return
	}
	err = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name GLOB 'fts_v22_trash_messages_fts*'),
    (SELECT CAST(value AS INTEGER) FROM state_meta WHERE key='fts_rebuild_high_water'),
    (SELECT CAST(value AS INTEGER) FROM state_meta WHERE key='fts_rebuild_progress')`).Scan(&s.trash, &s.high, &s.progress)
	if err == nil && !s.legacy {
		err = q.QueryRow("SELECT EXISTS(SELECT 1 FROM messages) AND NOT EXISTS(SELECT 1 FROM messages_fts_docsize)").Scan(&s.empty)
	}
	return
}

func (db *DB) FTSOptimizeAvailable() (bool, error) {
	s, err := inspectFTS(db.SQL)
	return s.legacy || s.trash || s.empty || s.high.Valid, err
}

func setFTSMeta(tx *sql.Tx, key string, value int64) error {
	_, err := tx.Exec("INSERT INTO state_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, fmt.Sprint(value))
	return err
}

var ftsNames = []string{"messages_fts", "messages_fts_trigram"}

func dropFTSTriggers(tx *sql.Tx) error {
	for _, name := range ftsNames {
		for _, ev := range []string{"insert", "update", "delete"} {
			if _, err := tx.Exec("DROP TRIGGER IF EXISTS " + name + "_" + ev); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DROP VIEW IF EXISTS " + name + "_src"); err != nil {
			return err
		}
	}
	return nil
}

// Stage both old indexes under reserved names in one transaction. ALTER TABLE
// uses FTS5's rename callback, keeping SQLite's catalog and shadow tables in
// sync without editing sqlite_master. A crash sees one complete layout.
func (db *DB) stageFTS() error {
	return db.withWrite(func(tx *sql.Tx) error {
		state, err := inspectFTS(tx)
		if err != nil {
			return err
		}
		if !state.legacy && state.high.Valid && state.progress.Valid && (!state.empty || state.progress.Int64 == 0) {
			return nil
		}
		if !state.legacy && !state.high.Valid && !state.empty {
			return nil
		}
		if err = dropFTSTriggers(tx); err != nil {
			return err
		}
		for _, name := range ftsNames {
			var exists bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name=? AND type='table' AND sql LIKE 'CREATE VIRTUAL TABLE%')", name).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				continue
			}
			if state.legacy {
				if _, err = tx.Exec("ALTER TABLE " + name + " RENAME TO fts_v22_trash_" + name); err != nil {
					return err
				}
			} else {
				if _, err = tx.Exec("DROP TABLE " + name); err != nil {
					return err
				}
			}
		}
		var high int64
		if err = tx.QueryRow("SELECT COALESCE(MAX(id),0) FROM messages").Scan(&high); err != nil {
			return err
		}
		if err = setFTSMeta(tx, ftsWaterKey, high); err != nil {
			return err
		}
		if err = setFTSMeta(tx, ftsProgressKey, 0); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM state_meta WHERE key IN ('fts_optimize_available','fts_storage_version')"); err != nil {
			return err
		}
		_, err = tx.Exec(compactFTSDDL())
		return err
	})
}

type OptimizeProgress struct {
	Phase, Table           string
	Total, Indexed         int64
	TableIndex, TableCount int
	Paced                  bool
}

type OptimizeResult struct{ VacuumSkipped, VacuumFailed bool }

// backfillChunk claims the next N extant IDs, not an ID interval. Gaps left
// by pruned sessions do not create empty loops. Both indexes and the cursor
// commit atomically; new or already indexed rows are covered by the triggers.
func (db *DB) backfillChunk(limit int) (n int64, done bool, err error) {
	err = db.withWrite(func(tx *sql.Tx) error {
		var high, cursor sql.NullInt64
		if err := tx.QueryRow(`SELECT (SELECT CAST(value AS INTEGER) FROM state_meta WHERE key='fts_rebuild_high_water'),
        (SELECT CAST(value AS INTEGER) FROM state_meta WHERE key='fts_rebuild_progress')`).Scan(&high, &cursor); err != nil {
			return err
		}
		if !high.Valid {
			done = true
			return nil
		}
		if !cursor.Valid {
			return fmt.Errorf("missing FTS backfill cursor")
		}
		from, upper := cursor.Int64, high.Int64
		var last sql.NullInt64
		if err := tx.QueryRow("SELECT COUNT(*),MAX(id) FROM (SELECT id FROM messages WHERE id>? AND id<=? ORDER BY id LIMIT ?)", from, upper, limit).Scan(&n, &last); err != nil {
			return err
		}
		if n == int64(limit) {
			upper = last.Int64
		}
		if n > 0 {
			if _, err := tx.Exec(`INSERT INTO messages_fts(rowid,content,tool_name,tool_calls)
              SELECT id,content,tool_name,tool_calls FROM messages_fts_src WHERE id>? AND id<=?`, from, upper); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO messages_fts_trigram(rowid,content,tool_name)
              SELECT id,content,tool_name FROM messages_fts_trigram_src WHERE id>? AND id<=?`, from, upper); err != nil {
				return err
			}
		}
		if upper >= high.Int64 {
			done = true
			_, err := tx.Exec("DELETE FROM state_meta WHERE key IN ('fts_rebuild_high_water','fts_rebuild_progress')")
			return err
		}
		return setFTSMeta(tx, ftsProgressKey, upper)
	})
	return
}

// Accept only names owned by the FTS migration. Earlier Python builds leave
// detached shadow tables; native Go also recognizes complete renamed vtables.
func (db *DB) ftsTrash() ([]string, error) {
	var result []string
	for _, index := range ftsNames {
		for _, suffix := range []string{"", "_content", "_data", "_idx", "_docsize", "_config"} {
			name := "fts_v22_trash_" + index + suffix
			var ddl string
			err := db.SQL.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&ddl)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return nil, err
			}
			if suffix == "" && !strings.Contains(strings.ToLower(ddl), "using fts5") {
				return nil, fmt.Errorf("unrecognized FTS trash table %q", name)
			}
			result = append(result, name)
			if suffix == "" {
				break
			}
		}
	}
	return result, nil
}

func (db *DB) OptimizeFTS(ctx context.Context, vacuum bool, emit func(OptimizeProgress)) (OptimizeResult, error) {
	var result OptimizeResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := db.stageFTS(); err != nil {
		return result, err
	}
	state, err := inspectFTS(db.SQL)
	if err != nil {
		return result, err
	}
	var last time.Time
	held := false
	pace := func() error {
		if time.Since(last) > 5*time.Second {
			held = len(dbHolders(db.Path)) != 0
			last = time.Now()
		}
		if held {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(60 * time.Millisecond):
			}
		}
		return ctx.Err()
	}
	if state.high.Valid {
		progress := OptimizeProgress{Phase: "backfill"}
		if err = db.SQL.QueryRow("SELECT COUNT(*),COUNT(CASE WHEN id<=? THEN 1 END) FROM messages WHERE id<=?", state.progress.Int64, state.high.Int64).Scan(&progress.Total, &progress.Indexed); err != nil {
			return result, err
		}
		if emit != nil {
			emit(progress)
		}
		for {
			if err = pace(); err != nil {
				return result, err
			}
			size := 500
			if held {
				size = 64
			}
			n, done, err := db.backfillChunk(size)
			if err != nil {
				return result, err
			}
			progress.Indexed += n
			progress.Paced = held
			if emit != nil {
				emit(progress)
			}
			if done {
				break
			}
		}
	}
	trash, err := db.ftsTrash()
	if err != nil {
		return result, err
	}
	for i, name := range trash {
		if err = pace(); err != nil {
			return result, err
		}
		progress := OptimizeProgress{Phase: "teardown", Table: name, TableIndex: i + 1, TableCount: len(trash), Paced: held}
		if err = db.SQL.QueryRow("SELECT COUNT(*) FROM " + name).Scan(&progress.Total); err != nil {
			return result, err
		}
		if emit != nil {
			emit(progress)
		}
		if _, err = db.SQL.ExecContext(ctx, "DROP TABLE IF EXISTS "+name); err != nil {
			return result, err
		}
		progress.Indexed = progress.Total
		if emit != nil {
			emit(progress)
		}
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if vacuum {
		if len(dbHolders(db.Path)) > 0 {
			result.VacuumSkipped = true
		} else {
			if emit != nil {
				emit(OptimizeProgress{Phase: "vacuum"})
			}
			_, err = db.Vacuum()
			result.VacuumFailed = err != nil
		}
	}
	err = db.withWrite(func(tx *sql.Tx) error {
		s, err := inspectFTS(tx)
		if err != nil {
			return err
		}
		if s.legacy || s.empty || s.high.Valid || s.trash {
			return fmt.Errorf("search index rebuild incomplete")
		}
		if err = setFTSMeta(tx, "fts_storage_version", 3); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM state_meta WHERE key='fts_optimize_available'"); err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE schema_version SET version=? WHERE version<?", SchemaVersion, SchemaVersion)
		return err
	})
	return result, err
}
