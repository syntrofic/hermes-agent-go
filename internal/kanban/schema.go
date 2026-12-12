package kanban

import (
	"database/sql"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var SchemaSQL string

// InitDB is official init_db for a fresh board: create parent, apply SCHEMA_SQL,
// then the additive columns official connect() would migrate onto a new file
// (completion_contract is in _LATER_TASK_COLUMNS but not in SCHEMA_SQL).
func InitDB(slug string) (string, error) {
	return initDBAt(DBPath(slug))
}

func initDBAt(path string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	// Official _cross_process_init_lock leaves <db>.init.lock beside the DB.
	if lf, err := os.OpenFile(path+".init.lock", os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o644); err == nil {
		lf.Close()
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		return "", err
	}
	if _, err := db.Exec(SchemaSQL); err != nil {
		return "", fmt.Errorf("init kanban schema: %w", err)
	}
	if _, err := db.Exec(`ALTER TABLE tasks ADD COLUMN completion_contract TEXT`); err != nil {
		// already present (re-init) is fine
		if !isDupColumn(err) {
			return "", err
		}
	}
	for _, idx := range []string{
		`CREATE INDEX IF NOT EXISTS idx_tasks_assignee_status ON tasks(assignee, status)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_tenant ON tasks(tenant)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_idempotency ON tasks(idempotency_key)`,
	} {
		if _, err := db.Exec(idx); err != nil {
			return "", err
		}
	}
	return path, nil
}

func isDupColumn(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "duplicate column") || strings.Contains(s, "already exists")
}
