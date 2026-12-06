package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Archive format constants (official kanban_transfer).
const (
	ArchiveFormat        = "hermes-kanban-board"
	ArchiveFormatVersion = 1
)

// CountedTables is official _COUNTED_TABLES order.
var CountedTables = []string{"tasks", "task_links", "task_comments", "task_events", "task_runs", "task_attachments"}

var dispatchableStatuses = []string{"ready", "running", "todo", "scheduled"}

// AttachmentsRoot is official attachments_root(board) for an explicit board.
func AttachmentsRoot(slug string) string {
	s := slugOrDefault(slug)
	if s == DefaultBoard {
		return filepath.Join(Home(), "kanban", "attachments")
	}
	return filepath.Join(BoardDir(s), "attachments")
}

// WorkerLogsDir is official worker_logs_dir(board) for an explicit board.
func WorkerLogsDir(slug string) string {
	s := slugOrDefault(slug)
	if s == DefaultBoard {
		return filepath.Join(Home(), "kanban", "logs")
	}
	return filepath.Join(BoardDir(s), "logs")
}

// OrderedCounts keeps official dict insertion order in JSON output.
type OrderedCounts struct {
	Keys []string
	Vals map[string]int
}

func (o OrderedCounts) Get(k string) int { return o.Vals[k] }

func (o OrderedCounts) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range o.Keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		fmt.Fprintf(&b, ":%d", o.Vals[k])
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// CountRows is official _count_rows.
func CountRows(db *sql.DB) (OrderedCounts, error) {
	out := OrderedCounts{Vals: map[string]int{}}
	for _, t := range CountedTables {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + t).Scan(&n); err != nil {
			return out, err
		}
		out.Keys = append(out.Keys, t)
		out.Vals[t] = n
	}
	return out, nil
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// ScrubLocalState is official _scrub_local_state (caller owns the transaction).
func ScrubLocalState(db execer) error {
	for _, q := range []string{
		`DELETE FROM kanban_notify_subs`,
		`UPDATE tasks SET claim_lock = NULL, claim_expires = NULL, worker_pid = NULL,
			current_run_id = NULL, last_heartbeat_at = NULL, session_id = NULL,
			project_id = NULL, consecutive_failures = 0, last_failure_error = NULL`,
		`UPDATE tasks SET status = 'ready' WHERE status = 'running'`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`UPDATE task_runs SET status = 'released',
		outcome = COALESCE(outcome, 'reclaimed'), ended_at = COALESCE(ended_at, ?),
		last_heartbeat_at = NULL WHERE status = 'running'`, nowUnix()); err != nil {
		return err
	}
	_, err := db.Exec(`UPDATE task_runs SET claim_lock = NULL, worker_pid = NULL`)
	return err
}

// CopyRegularFiles is official archive_safe.copy_regular_files.
func CopyRegularFiles(src, dst string) (int, error) {
	st, err := os.Stat(src)
	if err != nil || !st.IsDir() {
		return 0, nil
	}
	var entries []string
	filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == src {
			return nil
		}
		entries = append(entries, p)
		return nil
	})
	// Python sorted(Path.rglob) sorts by path string.
	sortStrings(entries)
	n := 0
	for _, e := range entries {
		li, err := os.Lstat(e)
		if err != nil || li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() {
			continue
		}
		rel, _ := filepath.Rel(src, e)
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return n, err
		}
		b, err := os.ReadFile(e)
		if err != nil {
			return n, err
		}
		if err := os.WriteFile(target, b, 0o644); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// AvailableSlug is official _available_slug.
func AvailableSlug(preferred string) string {
	if !BoardExists(preferred) {
		return preferred
	}
	stem := preferred
	if len(stem) > 58 {
		stem = stem[:58]
	}
	stem = strings.TrimRight(stem, "-_")
	if stem == "" {
		stem = "board"
	}
	n := 2
	for BoardExists(fmt.Sprintf("%s-%d", stem, n)) {
		n++
	}
	return fmt.Sprintf("%s-%d", stem, n)
}

// RelocateStats is official _relocate_imported_rows stats.
type RelocateStats struct {
	Attachments int
	Parked      int
}

// RelocateImportedRows is official _relocate_imported_rows.
func RelocateImportedRows(db *sql.DB, slug string) (RelocateStats, []string, error) {
	var stats RelocateStats
	warnings := []string{}
	now := nowUnix()
	attDir := AttachmentsRoot(slug)
	tx, err := db.Begin()
	if err != nil {
		return stats, nil, err
	}
	defer tx.Rollback()
	if err := ScrubLocalState(tx); err != nil {
		return stats, nil, err
	}
	type att struct {
		id     int64
		taskID string
		stored string
	}
	var atts []att
	rows, err := tx.Query(`SELECT id, task_id, stored_path FROM task_attachments`)
	if err != nil {
		return stats, nil, err
	}
	for rows.Next() {
		var a att
		if err := rows.Scan(&a.id, &a.taskID, &a.stored); err != nil {
			rows.Close()
			return stats, nil, err
		}
		atts = append(atts, a)
	}
	rows.Close()
	dropped := 0
	for _, a := range atts {
		landed := filepath.Join(attDir, a.taskID, filepath.Base(a.stored))
		if st, err := os.Stat(landed); err == nil && st.Mode().IsRegular() {
			if _, err := tx.Exec(`UPDATE task_attachments SET stored_path = ? WHERE id = ?`, landed, a.id); err != nil {
				return stats, nil, err
			}
			stats.Attachments++
		} else {
			if _, err := tx.Exec(`DELETE FROM task_attachments WHERE id = ?`, a.id); err != nil {
				return stats, nil, err
			}
			dropped++
		}
	}
	if dropped > 0 {
		warnings = append(warnings, fmt.Sprintf("%d attachment record(s) dropped — the files were not in the archive", dropped))
	}
	ph := strings.TrimSuffix(strings.Repeat("?, ", len(dispatchableStatuses)), ", ")
	args := make([]any, len(dispatchableStatuses))
	for i, s := range dispatchableStatuses {
		args[i] = s
	}
	prow, err := tx.Query(`SELECT id FROM tasks WHERE workspace_kind IN ('dir', 'worktree') AND status IN (`+ph+`)`, args...)
	if err != nil {
		return stats, nil, err
	}
	parked := map[string]bool{}
	var parkedIDs []any
	for prow.Next() {
		var id string
		prow.Scan(&id)
		parked[id] = true
		parkedIDs = append(parkedIDs, id)
	}
	prow.Close()
	if _, err := tx.Exec(`UPDATE tasks SET workspace_path = NULL, branch_name = NULL`); err != nil {
		return stats, nil, err
	}
	if len(parkedIDs) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?, ", len(parkedIDs)), ", ")
		if _, err := tx.Exec(`UPDATE tasks SET status = 'triage' WHERE id IN (`+ph+`)`, parkedIDs...); err != nil {
			return stats, nil, err
		}
		warnings = append(warnings, fmt.Sprintf("%d task(s) moved to triage — their workspace was a directory or git "+
			"worktree on the exporting machine and needs to be pointed somewhere on this one", len(parkedIDs)))
	}
	stats.Parked = len(parkedIDs)
	trow, err := tx.Query(`SELECT id FROM tasks`)
	if err != nil {
		return stats, nil, err
	}
	var ids []string
	for trow.Next() {
		var id string
		trow.Scan(&id)
		ids = append(ids, id)
	}
	trow.Close()
	for _, id := range ids {
		payload := fmt.Sprintf(`{"board": %s, "parked": %t}`, jsonStr(slug), parked[id])
		if _, err := tx.Exec(`INSERT INTO task_events (task_id, run_id, kind, payload, created_at) VALUES (?, NULL, 'imported', ?, ?)`,
			id, payload, now); err != nil {
			return stats, nil, err
		}
	}
	return stats, warnings, tx.Commit()
}

func jsonStr(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// FormatBytes is official sizefmt.format_bytes.
func FormatBytes(n int64) string {
	size := float64(n)
	if size < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	for _, u := range []string{"KB", "MB", "GB"} {
		size /= 1024
		if size < 1024 {
			return fmt.Sprintf("%.1f %s", size, u)
		}
	}
	return fmt.Sprintf("%.1f TB", size/1024)
}

// NowUnix is official int(time.time()) (stubbable in tests).
func NowUnix() int64 { return nowUnix() }
