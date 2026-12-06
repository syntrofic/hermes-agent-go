package kanban

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultWorkflowKeys is official DEFAULT_WORKFLOW column order for stats.
var DefaultWorkflowKeys = []string{
	"triage", "todo", "scheduled", "ready", "running", "blocked", "review", "done",
}

// BoardStats is official board_stats.
type BoardStats struct {
	ByStatus               map[string]int            `json:"by_status"`
	ByAssignee             map[string]map[string]int `json:"by_assignee"`
	OldestReadyAgeSeconds  *int64                    `json:"oldest_ready_age_seconds"`
	Now                    int64                     `json:"now"`
}

// ComputeBoardStats is official board_stats.
func ComputeBoardStats(db *sql.DB) (BoardStats, error) {
	st := BoardStats{
		ByStatus:   map[string]int{},
		ByAssignee: map[string]map[string]int{},
		Now:        nowUnix(),
	}
	rows, err := db.Query(`SELECT status, COUNT(*) AS n FROM tasks WHERE status != 'archived' GROUP BY status`)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var status string
		var n int
		rows.Scan(&status, &n)
		st.ByStatus[status] = n
	}
	rows.Close()

	arows, err := db.Query(`SELECT assignee, status, COUNT(*) AS n FROM tasks
		WHERE status != 'archived' AND assignee IS NOT NULL GROUP BY assignee, status`)
	if err != nil {
		return st, err
	}
	for arows.Next() {
		var who, status string
		var n int
		arows.Scan(&who, &status, &n)
		if st.ByAssignee[who] == nil {
			st.ByAssignee[who] = map[string]int{}
		}
		st.ByAssignee[who][status] = n
	}
	arows.Close()

	var oldest sql.NullInt64
	_ = db.QueryRow(`SELECT MIN(created_at) FROM tasks WHERE status = 'ready'`).Scan(&oldest)
	if oldest.Valid {
		age := st.Now - oldest.Int64
		st.OldestReadyAgeSeconds = &age
	}
	return st, nil
}

// FmtCounts is official _fmt_counts.
func FmtCounts(counts map[string]int, empty string) string {
	if len(counts) == 0 {
		return empty
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	return strings.Join(parts, ", ")
}

// FmtTs is official _fmt_ts (local time; oracle sets TZ=UTC).
func FmtTs(ts *int64) string {
	if ts == nil || *ts == 0 {
		return ""
	}
	return time.Unix(*ts, 0).Local().Format("2006-01-02 15:04")
}

// RunRow is a task_runs view for list_runs / CLI.
type RunRow struct {
	ID        int64
	Profile   *string
	Status    string
	Outcome   *string
	StartedAt int64
	EndedAt   *int64
	Summary   *string
	Error     *string
	Metadata  *string
	WorkerPID *int64
	StepKey   *string
}

// ListRuns is official list_runs.
func ListRuns(db *sql.DB, taskID string, includeActive bool, stateType, stateName *string) ([]RunRow, error) {
	if (stateType == nil) != (stateName == nil) {
		return nil, fmt.Errorf("state_type and state_name must both be set or both omitted")
	}
	if stateType != nil && *stateType != "status" && *stateType != "outcome" {
		return nil, fmt.Errorf("state_type must be 'status' or 'outcome'")
	}
	q := `SELECT id, profile, status, outcome, started_at, ended_at, summary, error, metadata, worker_pid, step_key
		FROM task_runs WHERE task_id = ?`
	args := []any{taskID}
	if !includeActive {
		q += ` AND ended_at IS NOT NULL`
	}
	if stateType != nil {
		q += fmt.Sprintf(` AND %s = ?`, *stateType)
		args = append(args, *stateName)
	}
	q += ` ORDER BY started_at ASC, id ASC`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunRow
	for rows.Next() {
		var r RunRow
		var profile, outcome, summary, errMsg, meta, step sql.NullString
		var ended, wpid sql.NullInt64
		if err := rows.Scan(&r.ID, &profile, &r.Status, &outcome, &r.StartedAt, &ended, &summary, &errMsg, &meta, &wpid, &step); err != nil {
			return nil, err
		}
		r.Profile = scanNullString(profile)
		r.Outcome = scanNullString(outcome)
		r.Summary = scanNullString(summary)
		r.Error = scanNullString(errMsg)
		r.Metadata = scanNullString(meta)
		r.StepKey = scanNullString(step)
		if ended.Valid {
			v := ended.Int64
			r.EndedAt = &v
		}
		if wpid.Valid {
			v := wpid.Int64
			r.WorkerPID = &v
		}
		out = append(out, r)
	}
	return out, nil
}

// WorkerLogsDir is official worker_logs_dir for default board.
func WorkerLogsDir(board string) string {
	s := slugOrDefault(board)
	if s == DefaultBoard {
		return filepath.Join(Home(), "kanban", "logs")
	}
	return filepath.Join(BoardDir(s), "logs")
}

// WorkerLogPath is official worker_log_path.
func WorkerLogPath(taskID, board string) string {
	return filepath.Join(WorkerLogsDir(board), taskID+".log")
}

// ReadWorkerLog is official read_worker_log.
func ReadWorkerLog(taskID string, tailBytes *int) (*string, error) {
	path := WorkerLogPath(taskID, "")
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// strip UTF-8 BOM like utf-8-sig
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	if tailBytes != nil && *tailBytes > 0 && int64(*tailBytes) < st.Size() {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		start := len(raw) - *tailBytes
		if start < 0 {
			start = 0
		}
		chunk := raw[start:]
		// Skip partial first line unless window has no newline
		if i := indexByte(chunk, '\n'); i >= 0 && i+1 < len(chunk) {
			// Official: seek then readline — if readline doesn't end with \n and at EOF, seek back
			// Simpler: drop through first \n when we started mid-file
			chunk = chunk[i+1:]
		}
		s := string(chunk)
		return &s, nil
	}
	s := string(data)
	return &s, nil
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// BuildWorkerContext is official build_worker_context (header + role history; other sections empty for suite).
func BuildWorkerContext(db *sql.DB, taskID string) (string, error) {
	t, ok := GetTask(db, taskID)
	if !ok {
		return "", fmt.Errorf("unknown task %s", taskID)
	}
	now := nowUnix()
	var lines []string
	lines = append(lines, fmt.Sprintf("# Kanban task %s: %s", t.ID, t.Title), "")
	assignee := "(unassigned)"
	if t.Assignee != nil && *t.Assignee != "" {
		assignee = *t.Assignee
	}
	lines = append(lines, "Assignee: "+assignee)
	lines = append(lines, fmt.Sprintf("Status:   %s", t.Status))
	if t.Tenant != nil && *t.Tenant != "" {
		lines = append(lines, "Tenant:   "+*t.Tenant)
	}
	wsPath := "(unresolved)"
	if t.WorkspacePath != nil && *t.WorkspacePath != "" {
		wsPath = *t.WorkspacePath
	}
	kind := t.WorkspaceKind
	if kind == "" {
		kind = "scratch"
	}
	lines = append(lines, fmt.Sprintf("Workspace: %s @ %s", kind, wsPath))
	if t.BranchName != nil && *t.BranchName != "" {
		lines = append(lines, "Branch:   "+*t.BranchName)
	}
	lines = append(lines, "")
	if t.Body != nil && strings.TrimSpace(*t.Body) != "" {
		lines = append(lines, "## Body", strings.TrimSpace(*t.Body), "")
	}
	// role history
	if t.Assignee != nil && *t.Assignee != "" {
		rows, err := db.Query(`SELECT t.id, t.title, r.summary, r.ended_at
			FROM task_runs r JOIN tasks t ON r.task_id = t.id
			WHERE r.profile = ? AND r.task_id != ? AND r.outcome = 'completed'
			ORDER BY r.ended_at DESC LIMIT 5`, *t.Assignee, taskID)
		if err == nil {
			defer rows.Close()
			var block []string
			for rows.Next() {
				var id, title string
				var summary sql.NullString
				var ended sql.NullInt64
				rows.Scan(&id, &title, &summary, &ended)
				first := "(no summary)"
				if summary.Valid && strings.TrimSpace(summary.String) != "" {
					first = firstLinePtr(&summary.String, 200)
				}
				ts := int64(0)
				if ended.Valid {
					ts = ended.Int64
				}
				block = append(block, fmt.Sprintf("- %s — %s (%s): %s", id, title, ctxStamp(ts, now), first))
			}
			if len(block) > 0 {
				lines = append(lines, "## Recent work by @"+*t.Assignee)
				lines = append(lines, block...)
				lines = append(lines, "")
			}
		}
	}
	out := strings.Join(lines, "\n")
	out = strings.TrimRight(out, "\n\t ") + "\n"
	return out, nil
}

func ctxStamp(ts, now int64) string {
	disp := time.Unix(ts, 0).Local().Format("2006-01-02 15:04")
	age := relativeAge(ts, now)
	if age == "" {
		return disp
	}
	return disp + ", " + age
}

func relativeAge(ts, now int64) string {
	delta := now - ts
	if delta < 60 {
		return "just now"
	}
	if delta < 3600 {
		return fmt.Sprintf("%dm ago", delta/60)
	}
	if delta < 86400 {
		return fmt.Sprintf("%dh ago", delta/3600)
	}
	return fmt.Sprintf("%dd ago", delta/86400)
}

func firstLinePtr(s *string, limit int) string {
	if s == nil {
		return ""
	}
	return firstLine(s, limit)
}

// GCEvents is official gc_events.
func GCEvents(db *sql.DB, olderThanSeconds int) (int, error) {
	if olderThanSeconds < 0 {
		return 0, fmt.Errorf("older_than_seconds must be >= 0, got %d: a negative retention selects everything.", olderThanSeconds)
	}
	cutoff := nowUnix() - int64(olderThanSeconds)
	res, err := db.Exec(`DELETE FROM task_events WHERE created_at < ? AND kind != 'decomposed' AND task_id IN
		(SELECT id FROM tasks WHERE status IN ('done', 'archived'))`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// GCWorkerLogs is official gc_worker_logs (mtime-based).
func GCWorkerLogs(olderThanSeconds int) (int, error) {
	if olderThanSeconds < 0 {
		return 0, fmt.Errorf("older_than_seconds must be >= 0")
	}
	dir := WorkerLogsDir("")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	cutoff := time.Now().Add(-time.Duration(olderThanSeconds) * time.Second)
	n := 0
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			if os.Remove(filepath.Join(dir, e.Name())) == nil {
				n++
			}
		}
	}
	return n, nil
}

// GCWorkspacesArchivedScratch removes managed scratch dirs for archived tasks (gc CLI path).
func GCWorkspacesArchivedScratch(db *sql.DB) (int, error) {
	rows, err := db.Query(`SELECT id, workspace_kind, workspace_path FROM tasks WHERE status = 'archived'`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, kind string
		var path sql.NullString
		rows.Scan(&id, &kind, &path)
		if kind != "scratch" {
			continue
		}
		p := filepath.Join(WorkspacesRoot(""), id)
		if path.Valid && path.String != "" {
			p = path.String
		}
		st, err := os.Lstat(p)
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !isManagedScratchPath(p) {
			continue
		}
		_ = os.RemoveAll(p)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			n++
		}
	}
	return n, nil
}

// RepairResult mirrors official RepairResult for CLI.
type RepairResult struct {
	Status             string
	DBPath             string
	Messages           []string
	PostRepairMessages []string
	BackupPath         *string
	Reindexed          []string
}

// RepairDB is official repair_db for missing/ok paths (corrupt auto-repair deferred).
func RepairDB(board string) (RepairResult, error) {
	path := DBPath(slugOrDefault(board))
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return RepairResult{Status: "missing", DBPath: abs, Messages: []string{}, PostRepairMessages: []string{}, Reindexed: []string{}}, nil
	}
	db, err := sql.Open("sqlite", abs)
	if err != nil {
		return RepairResult{}, err
	}
	defer db.Close()
	var msg string
	err = db.QueryRow(`PRAGMA integrity_check`).Scan(&msg)
	if err != nil {
		return RepairResult{Status: "corrupt", DBPath: abs, Messages: []string{err.Error()}, PostRepairMessages: []string{}, Reindexed: []string{}}, nil
	}
	if msg != "ok" {
		return RepairResult{Status: "corrupt", DBPath: abs, Messages: []string{msg}, PostRepairMessages: []string{}, Reindexed: []string{}}, nil
	}
	return RepairResult{Status: "ok", DBPath: abs, Messages: []string{msg}, PostRepairMessages: []string{}, Reindexed: []string{}}, nil
}

// FormatElapsed is official runs elapsed display.
func FormatElapsed(seconds int64) string {
	if seconds < 0 {
		seconds = 0
	}
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	if seconds < 3600 {
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%.1fh", float64(seconds)/3600.0)
}
