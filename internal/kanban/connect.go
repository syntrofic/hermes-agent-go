package kanban

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
)

// OpenRW opens the current board DB for writes, initializing schema if needed
// (official kanban_command always calls init_db before task verbs).
func OpenRW(slug string) (*sql.DB, string, error) {
	if slug == "" {
		slug = CurrentBoard()
	}
	path, err := InitDB(slug)
	if err != nil {
		return nil, "", err
	}
	return connectAt(path)
}

func connectAt(path string) (*sql.DB, string, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, "", err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA busy_timeout=5000`,
		`PRAGMA foreign_keys=ON`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, "", err
		}
	}
	return db, path, nil
}

// EnsureParentDir ensures path's parent exists.
func EnsureParentDir(path string) error {
	return os.MkdirAll(filepath.Dir(path), 0o755)
}

func quoteIdent(s string) string { return s }

func scanNullString(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := ns.String
	return &s
}

func ptrStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func optIntPtr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func errf(format string, args ...any) error { return fmt.Errorf(format, args...) }
