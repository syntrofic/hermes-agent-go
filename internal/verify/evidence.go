package verify

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/codingctx"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	_ "modernc.org/sqlite"
)

func evidenceEnabled() bool {
	if raw, ok := os.LookupEnv("HERMES_VERIFY_ON_STOP"); ok {
		return !slices.Contains([]string{"0", "false", "no", "off"}, strings.ToLower(strings.TrimSpace(raw)))
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil || cfg == nil {
		return false
	}
	val, _ := config.GetNested(cfg, []string{"agent", "verify_on_stop"})
	// verify is a CLI command; the legacy auto mode enables it for this surface.
	return val == true || slices.Contains([]string{"1", "true", "yes", "on", "auto"}, strings.ToLower(text(val)))
}

const evidenceSchema = `CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS verification_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT, created_at TEXT NOT NULL, session_id TEXT NOT NULL,
 cwd TEXT NOT NULL, root TEXT NOT NULL, command TEXT NOT NULL, canonical_command TEXT NOT NULL,
 kind TEXT NOT NULL, scope TEXT NOT NULL, status TEXT NOT NULL,
 exit_code INTEGER NOT NULL, output_summary TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS verification_state (
 session_id TEXT NOT NULL, root TEXT NOT NULL, last_event_id INTEGER, last_edit_at TEXT,
 changed_paths_json TEXT NOT NULL DEFAULT '[]', PRIMARY KEY(session_id,root)
);
CREATE INDEX IF NOT EXISTS idx_verification_events_session_root ON verification_events(session_id,root,id DESC);
INSERT OR REPLACE INTO meta(key,value) VALUES('schema_version','1');`

func summary(r *Recipe, result Result) string {
	var chunks []string
	for _, phase := range result.Phases {
		if phase.Output != "" {
			chunks = append(chunks, fmt.Sprintf("[%s] %s\n%s", phase.Phase, phase.Command, phase.Output))
		}
	}
	if result.Readiness != nil && r.Start != nil {
		chunks = append(chunks, "[start] "+*r.Start+" -> "+result.Readiness.Status())
	}
	raw := []rune(strings.TrimSpace(strings.Join(chunks, "\n")))
	if len(raw) <= tailChars {
		return string(raw)
	}
	return fmt.Sprintf("%s\n... [%d chars omitted] ...\n%s", string(raw[:tailChars/3]), len(raw)-tailChars, string(raw[len(raw)-tailChars+tailChars/3:]))
}

// Record stores evidence only when verify-on-stop is enabled. Keep the
// CLI result independent of ledger errors (read-only home, stale DB, etc.).
func Record(root string, r *Recipe, result Result, partial bool) error {
	if !evidenceEnabled() {
		return nil
	}
	session := os.Getenv("HERMES_SESSION_ID")
	if session == "" {
		session = "default"
	}
	workspace := root
	if facts, err := codingctx.ProjectFactsFor(root); err == nil && facts != nil && facts.Root != "" {
		workspace = facts.Root
	}
	dir := home.Dir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file := filepath.Join(dir, "verification_evidence.db")
	if st, err := os.Lstat(file); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("invalid verification evidence path")
	}
	uri := url.URL{Scheme: "file", Path: file, RawQuery: "_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(evidenceSchema); err != nil {
		return err
	}
	scope := "full"
	if partial {
		scope = "targeted"
	}
	status, exit := "failed", 1
	if result.OK {
		status, exit = "passed", 0
	}
	now := time.Now().UTC()
	const stamp = "2006-01-02T15:04:05.000000+00:00"
	row, err := tx.Exec(`INSERT INTO verification_events
 (created_at,session_id,cwd,root,command,canonical_command,kind,scope,status,exit_code,output_summary)
 VALUES (?,?,?,?,'hermes verify','hermes verify','verify',?,?,?,?)`,
		now.Format(stamp), session, root, workspace, scope, status, exit, summary(r, result))
	if err != nil {
		return err
	}
	id, err := row.LastInsertId()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO verification_state (session_id,root,last_event_id,last_edit_at,changed_paths_json)
 VALUES(?,?,?,NULL,'[]') ON CONFLICT(session_id,root) DO UPDATE SET last_event_id=excluded.last_event_id,
 last_edit_at=NULL,changed_paths_json='[]'`, session, workspace, id); err != nil {
		return err
	}
	if !partial && result.OK {
		if _, err = tx.Exec(`UPDATE verification_state SET last_event_id=?,last_edit_at=NULL,changed_paths_json='[]'
 WHERE root=? AND session_id!=?`, id, workspace, session); err != nil {
			return err
		}
	}
	cutoff := now.AddDate(0, 0, -30).Format(stamp)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM verification_events WHERE session_id=? AND root=? AND id NOT IN (
 SELECT id FROM verification_events WHERE session_id=? AND root=? ORDER BY id DESC LIMIT 100)
 AND id NOT IN (SELECT last_event_id FROM verification_state WHERE last_event_id IS NOT NULL)`, []any{session, workspace, session, workspace}},
		{`DELETE FROM verification_state WHERE (last_edit_at IS NOT NULL AND last_edit_at<?)
 OR (last_edit_at IS NULL AND last_event_id IN (SELECT id FROM verification_events WHERE created_at<?))`, []any{cutoff, cutoff}},
		{`DELETE FROM verification_events WHERE created_at<? AND id NOT IN (
 SELECT last_event_id FROM verification_state WHERE last_event_id IS NOT NULL)`, []any{cutoff}},
		{`DELETE FROM verification_events WHERE id NOT IN (SELECT id FROM verification_events ORDER BY id DESC LIMIT 10000)
 AND id NOT IN (SELECT last_event_id FROM verification_state WHERE last_event_id IS NOT NULL)`, nil},
	} {
		if _, err = tx.Exec(q.sql, q.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
