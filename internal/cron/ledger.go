package cron

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Official cron/executions.py, cron/incidents.py and cron/notepad.py: profile-local SQLite files
// under <HERMES_HOME>/cron (executions + incidents share executions.db).

const executionsSchema = `CREATE TABLE IF NOT EXISTS executions (
             id TEXT PRIMARY KEY,
             job_id TEXT NOT NULL,
             source TEXT NOT NULL,
             process_id TEXT NOT NULL,
             pid INTEGER NOT NULL,
             process_started_at INTEGER,
             status TEXT NOT NULL CHECK(status IN
               ('claimed','running','completed','failed','unknown','cancelled','missed')),
             handoff_pending INTEGER NOT NULL DEFAULT 0,
             handoff_started_at REAL,
             claimed_at TEXT NOT NULL,
             started_at TEXT,
             finished_at TEXT,
             error TEXT
           )`

const incidentsSchema = `CREATE TABLE IF NOT EXISTS cron_incidents (
             id            TEXT PRIMARY KEY,
             job_id        TEXT NOT NULL,
             error_sig     TEXT NOT NULL,
             state         TEXT NOT NULL,
             failure_type  TEXT NOT NULL DEFAULT 'unknown',
             first_seen_at TEXT NOT NULL,
             last_seen_at  TEXT NOT NULL,
             acked_at      TEXT,
             alerted_at    TEXT,
             closed_at     TEXT,
             error         TEXT NOT NULL,
             output_file   TEXT
           )`

func (s *Store) openLedgerDB(name string, busyMS int, syncFull bool, init func(*sql.DB) error) (*sql.DB, error) {
	path := filepath.Join(s.Dir(), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	stmts := []string{fmt.Sprintf("PRAGMA busy_timeout=%d", busyMS), "PRAGMA journal_mode=WAL"}
	if syncFull {
		stmts = append(stmts, "PRAGMA synchronous=FULL")
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	if err := init(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func addColumnIfMissing(db *sql.DB, table, column, ddl string) error {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk)
		if name == column {
			found = true
		}
	}
	rows.Close()
	if found {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + ddl)
	return err
}

func initExecutions(db *sql.DB) error {
	for _, q := range []string{executionsSchema} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	addColumnIfMissing(db, "executions", "handoff_pending", "handoff_pending INTEGER NOT NULL DEFAULT 0")
	addColumnIfMissing(db, "executions", "handoff_started_at", "handoff_started_at REAL")
	db.Exec(`CREATE INDEX IF NOT EXISTS idx_executions_job_claimed ON executions(job_id, claimed_at DESC, id DESC)`)
	db.Exec(`CREATE INDEX IF NOT EXISTS idx_executions_status_claimed ON executions(status, claimed_at DESC, id DESC)`)
	addColumnIfMissing(db, "executions", "delivery_outcome", "delivery_outcome TEXT")
	addColumnIfMissing(db, "executions", "scheduled_instant", "scheduled_instant TEXT")
	addColumnIfMissing(db, "executions", "progress_at", "progress_at TEXT")
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_executions_occurrence ON executions(job_id, scheduled_instant) WHERE status='completed'`)
	return err
}

func initIncidents(db *sql.DB) error {
	if _, err := db.Exec(incidentsSchema); err != nil {
		return err
	}
	addColumnIfMissing(db, "cron_incidents", "alerted_at", "alerted_at TEXT")
	db.Exec(`CREATE INDEX IF NOT EXISTS idx_cron_incidents_job ON cron_incidents(job_id)`)
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_cron_incidents_state ON cron_incidents(state)`)
	return err
}

func initNotepad(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS cron_notepad (
             job_id TEXT NOT NULL,
             key TEXT NOT NULL,
             value TEXT NOT NULL,
             updated_at TEXT NOT NULL,
             PRIMARY KEY (job_id, key)
           )`)
	return err
}

// Row is one ledger row as Python's dict(row): column -> value (nil for NULL).
type Row map[string]any

func scanRows(rows *sql.Rows) ([]Row, error) {
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []Row
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		r := Row{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				r[c] = string(b)
			} else {
				r[c] = vals[i]
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListExecutions is executions.list_executions: newest claim first, limit clamped to 1..500.
func (s *Store) ListExecutions(jobID *string, limit int) ([]Row, error) {
	db, err := s.openLedgerDB("executions.db", 30000, true, initExecutions)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	where, params := "", []any{}
	if jobID != nil {
		where = " WHERE job_id=?"
		params = append(params, *jobID)
	}
	limit = max(1, min(limit, 500))
	params = append(params, limit)
	rows, err := db.Query(`SELECT * FROM executions`+where+` ORDER BY julianday(claimed_at) DESC, claimed_at DESC, id DESC LIMIT ?`, params...)
	if err != nil {
		return nil, err
	}
	return scanRows(rows)
}

// IncidentStates is incidents.INCIDENT_STATES.
var IncidentStates = []string{"detected", "alerted", "resolved", "closed"}

// ListIncidents is incidents.list_incidents.
func (s *Store) ListIncidents(state string) ([]Row, error) {
	if state != "" {
		ok := false
		for _, st := range IncidentStates {
			ok = ok || st == state
		}
		if !ok {
			return nil, nil
		}
	}
	db, err := s.openLedgerDB("executions.db", 5000, true, initIncidents)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	where, params := "", []any{}
	if state != "" {
		where, params = " WHERE state=?", []any{state}
	}
	rows, err := db.Query(`SELECT * FROM cron_incidents`+where+` ORDER BY julianday(last_seen_at) DESC, last_seen_at DESC, id DESC`, params...)
	if err != nil {
		return nil, err
	}
	return scanRows(rows)
}

// AckIncident is incidents.ack_incident (set_incident_state(id, "closed")).
func (s *Store) AckIncident(id string) (bool, error) {
	db, err := s.openLedgerDB("executions.db", 5000, true, initIncidents)
	if err != nil {
		return false, err
	}
	defer db.Close()
	var state string
	if err := db.QueryRow(`SELECT state FROM cron_incidents WHERE id=?`, id).Scan(&state); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	if state == "closed" {
		return false, nil
	}
	now := s.nowISO()
	_, err = db.Exec(`UPDATE cron_incidents SET state='closed', closed_at=?, acked_at=? WHERE id=? AND state != 'closed'`, now, now, id)
	return err == nil, err
}

// nowISO is hermes_time.now().isoformat(): aware local time with microseconds when non-zero.
func (s *Store) nowISO() string { return formatPreciseISO(s.now()) }

func formatPreciseISO(t time.Time) string {
	layout := "2006-01-02T15:04:05"
	if t.Nanosecond()/1000 != 0 {
		layout += ".000000"
	}
	return t.Format(layout + "-07:00")
}

// Notepad caps (cron/notepad.py).
const (
	NotepadMaxValueBytes    = 16 * 1024
	NotepadMaxKeyChars      = 128
	NotepadMaxJobTotalBytes = 64 * 1024
)

func (s *Store) notepadDB() (*sql.DB, error) {
	return s.openLedgerDB("notepad.db", 5000, false, initNotepad)
}

// NoteError is the ValueError text notepad raises.
type NoteError struct{ Msg string }

func (e *NoteError) Error() string { return e.Msg }

// SetNote is notepad.set_note.
func (s *Store) SetNote(jobID, key, value string) error {
	switch {
	case jobID == "":
		return &NoteError{"job_id must be non-empty"}
	case key == "":
		return &NoteError{"key must be non-empty"}
	case len([]rune(key)) > NotepadMaxKeyChars:
		return &NoteError{fmt.Sprintf("key too long (max %d characters)", NotepadMaxKeyChars)}
	case len(value) > NotepadMaxValueBytes:
		return &NoteError{fmt.Sprintf("value too large (max %d bytes per key)", NotepadMaxValueBytes)}
	}
	now := s.nowISO()
	db, err := s.notepadDB()
	if err != nil {
		return err
	}
	defer db.Close()
	var other int64
	if err := db.QueryRow(`SELECT COALESCE(SUM(LENGTH(CAST(key AS BLOB)) + LENGTH(CAST(value AS BLOB))), 0) FROM cron_notepad WHERE job_id=? AND key<>?`, jobID, key).Scan(&other); err != nil {
		return err
	}
	if other+int64(len(key)+len(value)) > NotepadMaxJobTotalBytes {
		return &NoteError{fmt.Sprintf("notepad full: job '%s' would exceed %d bytes total; delete unused keys first", jobID, NotepadMaxJobTotalBytes)}
	}
	_, err = db.Exec(`INSERT INTO cron_notepad (job_id, key, value, updated_at) VALUES (?, ?, ?, ?)
               ON CONFLICT(job_id, key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, jobID, key, value, now)
	return err
}

// GetNote is notepad.get_note.
func (s *Store) GetNote(jobID, key string) (string, bool, error) {
	db, err := s.notepadDB()
	if err != nil {
		return "", false, err
	}
	defer db.Close()
	var v string
	err = db.QueryRow(`SELECT value FROM cron_notepad WHERE job_id=? AND key=?`, jobID, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return v, err == nil, err
}

// DeleteNote is notepad.delete_note.
func (s *Store) DeleteNote(jobID, key string) (bool, error) {
	db, err := s.notepadDB()
	if err != nil {
		return false, err
	}
	defer db.Close()
	res, err := db.Exec(`DELETE FROM cron_notepad WHERE job_id=? AND key=?`, jobID, key)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListNotes is notepad.list_notes (sorted by key).
func (s *Store) ListNotes(jobID string) ([]Row, error) {
	db, err := s.notepadDB()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT job_id, key, value, updated_at FROM cron_notepad WHERE job_id=? ORDER BY key`, jobID)
	if err != nil {
		return nil, err
	}
	return scanRows(rows)
}

// ClearNotepad is notepad.clear_notepad: no-op without creating the file.
func (s *Store) ClearNotepad(jobID string) {
	if _, err := os.Stat(filepath.Join(s.Dir(), "notepad.db")); err != nil {
		return
	}
	if db, err := s.notepadDB(); err == nil {
		db.Exec(`DELETE FROM cron_notepad WHERE job_id=?`, jobID)
		db.Close()
	}
}

var _ = time.Now
