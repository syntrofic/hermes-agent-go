// Package store is the Go port of Hermes state.db (upstream SCHEMA_VERSION 34).
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

//go:embed schema_apply.sql
var schemaApplySQL string

// SchemaVersion is persistence.sqlite._schema_ddl.SCHEMA_VERSION.
const SchemaVersion = 34

// DefaultPath is $HERMES_HOME/state.db.
func DefaultPath(hermesHome string) string {
	return filepath.Join(hermesHome, "state.db")
}

// Exists reports whether path is already a state.db file (does not create one).
func Exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// DB is an open state.db handle.
type DB struct {
	SQL      *sql.DB
	Path     string
	ReadOnly bool
}

// Open creates or opens path, applies the official DDL, stamps schema_version,
// and applies the configured journal mode and foreign keys. Idempotent on an already-initialised file.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// A deferred SELECT followed by an UPDATE can fail with SQLITE_BUSY
	// immediately, even with busy_timeout, if another writer intervenes
	// after the snapshot was taken. Reserve the writer at BEGIN instead.
	// Read-only transactions opt out via beginRead below.
	dsn := ":memory:?_txlock=immediate"
	if path != ":memory:" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "_txlock=immediate"}
		dsn = uri.String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; matches typical SQLite use
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		db.Close()
		return nil, err
	}
	if err := openJournal(db, path); err != nil {
		db.Close()
		return nil, err
	}
	tables, rest := partitionSchema(schemaForOpen(db))
	if err := execStatements(db, tables); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := ReconcileColumns(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("reconcile columns: %w", err)
	}
	if err := execStatements(db, rest); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema indexes: %w", err)
	}
	if err := stampFresh(db); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{SQL: db, Path: path}, nil
}

// OpenReadOnly opens an existing state.db for reads only. It does not create
// the file, apply DDL, or change journal mode (official ACP catalog uses a
// reader and must not initialize storage).
func OpenReadOnly(path string) (*DB, error) {
	if !Exists(path) {
		return nil, os.ErrNotExist
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro"}
	dsn := uri.String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA query_only=ON`); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{SQL: db, Path: path, ReadOnly: true}, nil
}

func (db *DB) beginRead() (*sql.Tx, error) {
	return db.SQL.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
}

func (db *DB) Close() error {
	if db == nil || db.SQL == nil {
		return nil
	}
	return db.SQL.Close()
}

func stampFresh(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := db.Exec(`INSERT INTO schema_version (version) VALUES (?)`, SchemaVersion); err != nil {
			return err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	id := uuid.NewString()
	pairs := [][2]string{
		{"store_instance_id", id},
		{"store_created_at_utc", now},
		{"message_uid_backfill", "1"},
		{"legacy_refusal_repair", "1"},
	}
	for _, p := range pairs {
		if _, err := db.Exec(`INSERT OR IGNORE INTO state_meta (key, value) VALUES (?, ?)`, p[0], p[1]); err != nil {
			return err
		}
	}
	return nil
}

// partitionSchema splits official DDL so CREATE TABLE/VIEW run before indexes and triggers.
// ReconcileColumns can then ADD missing columns on an older sessions table before those indexes.
func partitionSchema(script string) (tables, rest []string) {
	for _, stmt := range splitSQL(script) {
		if isTableLike(stmt) {
			tables = append(tables, stmt)
		} else {
			rest = append(rest, stmt)
		}
	}
	return tables, rest
}

func isTableLike(stmt string) bool {
	s := stmt
	for {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "--") {
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = s[i+1:]
				continue
			}
			return false
		}
		if strings.HasPrefix(s, "/*") {
			if i := strings.Index(s, "*/"); i >= 0 {
				s = s[i+2:]
				continue
			}
			return false
		}
		break
	}
	u := strings.ToUpper(s)
	return strings.HasPrefix(u, "CREATE TABLE") ||
		strings.HasPrefix(u, "CREATE VIRTUAL TABLE") ||
		strings.HasPrefix(u, "CREATE VIEW") ||
		strings.HasPrefix(u, "INSERT")
}

// execScript runs a multi-statement DDL script (comments and string literals allowed).
func execScript(db *sql.DB, script string) error {
	return execStatements(db, splitSQL(script))
}

func execStatements(db *sql.DB, stmts []string) error {
	for i, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			head := stmt
			if len(head) > 160 {
				head = head[:160] + "..."
			}
			return fmt.Errorf("statement %d: %w\n%s", i+1, err, head)
		}
	}
	return nil
}

func splitSQL(script string) []string {
	var out []string
	var b strings.Builder
	runes := []rune(script)
	var inS, inD, inLine, inBlock bool
	beginDepth, caseDepth := 0, 0
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		if inLine {
			b.WriteRune(ch)
			if ch == '\n' {
				inLine = false
			}
			continue
		}
		if inBlock {
			b.WriteRune(ch)
			if ch == '*' && i+1 < len(runes) && runes[i+1] == '/' {
				b.WriteRune('/')
				i++
				inBlock = false
			}
			continue
		}
		if inS {
			b.WriteRune(ch)
			if ch == '\'' {
				if i+1 < len(runes) && runes[i+1] == '\'' {
					b.WriteRune('\'')
					i++
				} else {
					inS = false
				}
			}
			continue
		}
		if inD {
			b.WriteRune(ch)
			if ch == '"' {
				inD = false
			}
			continue
		}
		if ch == '-' && i+1 < len(runes) && runes[i+1] == '-' {
			inLine = true
			b.WriteString("--")
			i++
			continue
		}
		if ch == '/' && i+1 < len(runes) && runes[i+1] == '*' {
			inBlock = true
			b.WriteString("/*")
			i++
			continue
		}
		if ch == '\'' {
			inS = true
			b.WriteRune(ch)
			continue
		}
		if ch == '"' {
			inD = true
			b.WriteRune(ch)
			continue
		}
		if isIdentStart(ch) {
			j := i + 1
			for j < len(runes) && isIdent(runes[j]) {
				j++
			}
			word := string(runes[i:j])
			b.WriteString(word)
			switch strings.ToUpper(word) {
			case "BEGIN":
				beginDepth++
			case "CASE":
				caseDepth++
			case "END":
				if caseDepth > 0 {
					caseDepth--
				} else if beginDepth > 0 {
					beginDepth--
				}
			}
			i = j - 1
			continue
		}
		if ch == ';' && beginDepth == 0 && caseDepth == 0 {
			stmt := strings.TrimSpace(b.String())
			b.Reset()
			if stmt != "" && !isCommentOnly(stmt) {
				out = append(out, stmt)
			}
			continue
		}
		b.WriteRune(ch)
	}
	if stmt := strings.TrimSpace(b.String()); stmt != "" && !isCommentOnly(stmt) {
		out = append(out, stmt)
	}
	return out
}

func isIdentStart(ch rune) bool {
	return (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_'
}

func isIdent(ch rune) bool {
	return isIdentStart(ch) || (ch >= '0' && ch <= '9')
}

func isCommentOnly(s string) bool {
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "--") {
			continue
		}
		if strings.HasPrefix(t, "/*") {
			continue
		}
		return false
	}
	return true
}
