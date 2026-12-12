package kanban

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// OpenToolBoard resolves explicit orchestrator intent without changing global
// current-board state. A worker's injected DB and attachment paths stay pinned.
func OpenToolBoard(board string, fenced bool) (*sql.DB, string, error) {
	slug, err := NormalizeSlug(board)
	if err != nil {
		return nil, "", err
	}
	usePin := slug == "" || fenced
	if slug == "" {
		slug = CurrentBoard()
	}
	path := DBPath(slug)
	if pin := strings.TrimSpace(os.Getenv("HERMES_KANBAN_DB")); usePin && pin != "" {
		path = expandUser(pin)
	} else if slug != DefaultBoard {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if ReadMetadata(slug).Archived {
				return nil, "", fmt.Errorf("kanban board '%s' is archived; refusing to recreate its database", slug)
			}
			if _, err := os.Stat(MetadataPath(slug)); os.IsNotExist(err) {
				return nil, "", fmt.Errorf("kanban board '%s' does not exist; create it with `hermes kanban boards create %s`", slug, slug)
			}
		}
	}
	root := filepath.Join(Home(), "kanban", "attachments")
	if slug != DefaultBoard {
		root = filepath.Join(BoardDir(slug), "attachments")
	}
	if pin := strings.TrimSpace(os.Getenv("HERMES_KANBAN_ATTACHMENTS_ROOT")); usePin && pin != "" {
		root = expandUser(pin)
	}
	if _, err := initDBAt(path); err != nil {
		return nil, "", err
	}
	db, _, err := connectAt(path)
	return db, root, err
}

func TaskRelations(db *sql.DB, id string) ([]string, []string) {
	return linkedIDs(db, "parent_id", "child_id", id), linkedIDs(db, "child_id", "parent_id", id)
}

func TaskRunID(db *sql.DB, id string) *int64 { return currentRunID(db, id) }

func LastTaskRunID(db *sql.DB, id string) *int64 {
	var run int64
	if db.QueryRow("SELECT id FROM task_runs WHERE task_id=? ORDER BY started_at DESC,id DESC LIMIT 1", id).Scan(&run) != nil {
		return nil
	}
	return &run
}

// HeartbeatClaim extends the lease and the corresponding run in one transaction.
// A stale invocation may not extend a successor's lease even if the same host
// and process claimed it again.
func HeartbeatClaim(db *sql.DB, id, lock string, expected *int64) (bool, error) {
	if lock == "" {
		lock = claimerID()
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	until := nowUnix() + int64(resolveClaimTTL(0))
	q := "UPDATE tasks SET claim_expires=? WHERE id=? AND status='running' AND claim_lock=?"
	args := []any{until, id, lock}
	if expected != nil {
		q += " AND current_run_id=?"
		args = append(args, *expected)
	}
	res, err := tx.Exec(q, args...)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return false, err
	}
	if run := currentRunID(tx, id); run != nil {
		if _, err = tx.Exec("UPDATE task_runs SET claim_expires=? WHERE id=?", until, *run); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}
