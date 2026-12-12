package kanban

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultClaimTTLSeconds is official DEFAULT_CLAIM_TTL_SECONDS (15 minutes).
const DefaultClaimTTLSeconds = 15 * 60

// ClaimTask is official claim_task: ready -> running. Returns the claimed task
// or ok=false when the CAS lost / parents unfinished / missing.
func ClaimTask(db *sql.DB, taskID string, ttlSeconds int, claimer string) (Task, bool, error) {
	return ClaimTaskExpect(db, taskID, ttlSeconds, claimer, nil)
}

// ClaimTaskExpect is claim_task with optional expect_assignee CAS.
func ClaimTaskExpect(db *sql.DB, taskID string, ttlSeconds int, claimer string, expectAssignee *string) (Task, bool, error) {
	if ttlSeconds <= 0 {
		ttlSeconds = resolveClaimTTL(0)
	} else {
		ttlSeconds = resolveClaimTTL(ttlSeconds)
	}
	now := nowUnix()
	lock := claimer
	if lock == "" {
		lock = claimerID()
	}
	expires := now + int64(ttlSeconds)

	tx, err := db.Begin()
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()

	if !parentsSatisfied(tx, taskID) {
		_, _ = tx.Exec(`UPDATE tasks SET status = 'todo' WHERE id = ? AND status = 'ready'`, taskID)
		_ = AppendEvent(tx, taskID, "claim_rejected", map[string]any{"reason": "parents_not_done"}, nil)
		if err := tx.Commit(); err != nil {
			return Task{}, false, err
		}
		return Task{}, false, nil
	}
	if err := reclaimDanglingRun(tx, taskID, []string{"ready"}, now, "invariant recovery on re-claim"); err != nil {
		return Task{}, false, err
	}
	runID, err := claimAndOpenRun(tx, taskID, "ready", lock, expires, now, nil, expectAssignee)
	if err != nil {
		return Task{}, false, err
	}
	if runID == nil {
		if err := tx.Commit(); err != nil {
			return Task{}, false, err
		}
		return Task{}, false, nil
	}
	if err := tx.Commit(); err != nil {
		return Task{}, false, err
	}
	t, ok := GetTask(db, taskID)
	return t, ok, nil
}

// ClaimReviewTask is official claim_review_task.
func ClaimReviewTask(db *sql.DB, taskID string, ttlSeconds int, claimer string, expectAssignee *string) (Task, bool, error) {
	if ttlSeconds <= 0 {
		ttlSeconds = resolveClaimTTL(0)
	} else {
		ttlSeconds = resolveClaimTTL(ttlSeconds)
	}
	now := nowUnix()
	lock := claimer
	if lock == "" {
		lock = claimerID()
	}
	expires := now + int64(ttlSeconds)
	tx, err := db.Begin()
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	if err := reclaimDanglingRun(tx, taskID, []string{"review"}, now, "invariant recovery on re-claim"); err != nil {
		return Task{}, false, err
	}
	runID, err := claimAndOpenRun(tx, taskID, "review", lock, expires, now, nil, expectAssignee)
	if err != nil {
		return Task{}, false, err
	}
	if runID == nil {
		_ = tx.Commit()
		return Task{}, false, nil
	}
	if err := tx.Commit(); err != nil {
		return Task{}, false, err
	}
	t, ok := GetTask(db, taskID)
	return t, ok, nil
}

// HeartbeatWorker is official heartbeat_worker.
func HeartbeatWorker(db *sql.DB, taskID string, note *string, expectedRunID *int64) (bool, error) {
	now := nowUnix()
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	sqlStr := `UPDATE tasks SET last_heartbeat_at = ? WHERE id = ? AND status = 'running'`
	args := []any{now, taskID}
	if expectedRunID != nil {
		sqlStr += ` AND current_run_id = ?`
		args = append(args, *expectedRunID)
	}
	res, err := tx.Exec(sqlStr, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	var runID *int64
	if expectedRunID != nil {
		runID = expectedRunID
	} else {
		runID = currentRunID(tx, taskID)
	}
	if runID != nil {
		_, _ = tx.Exec(`UPDATE task_runs SET last_heartbeat_at = ? WHERE id = ?`, now, *runID)
	}
	var payload any
	if note != nil {
		payload = map[string]any{"note": *note}
	}
	if err := AppendEvent(tx, taskID, "heartbeat", payload, runID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// LiveClaimError mirrors official LiveClaimError.
type LiveClaimError struct{ TaskID string }

func (e LiveClaimError) Error() string {
	return e.TaskID + " is running under a live worker claim; pass expected_run_id " +
		"(worker ownership) or force=True (explicit operator override) instead " +
		"of closing the live run"
}

// EmptyCompletionError mirrors official EmptyCompletionError.
type EmptyCompletionError struct{ TaskID string }

func (e EmptyCompletionError) Error() string {
	return "completion blocked: " + e.TaskID + " has no result or summary evidence"
}

// CompleteTaskOpts are official complete_task kwargs used by the CLI suite.
type CompleteTaskOpts struct {
	CreatedCards   []string
	AttachmentRoot string
	Result         *string
	Summary        *string
	Metadata       map[string]any
	ExpectedRunID  *int64
	Force          bool
}

// CompleteTask is official complete_task (oracle-visible path; hooks/PR acceptance no-op for local-only).
func CompleteTask(db *sql.DB, taskID string, opts CompleteTaskOpts) (bool, error) {
	now := nowUnix()
	if !parentsSatisfied(db, taskID) {
		return false, nil
	}
	if err := gateEmptyCompletion(db, taskID, opts.Result, opts.Summary); err != nil {
		return false, err
	}
	handoff := opts.Summary
	if handoff == nil {
		handoff = opts.Result
	}

	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	if !parentsSatisfied(tx, taskID) {
		return false, nil
	}
	var status string
	var claimLock sql.NullString
	var workerPID sql.NullInt64
	var workerStarted any
	err = tx.QueryRow(`SELECT status, claim_lock, worker_pid, worker_started_at FROM tasks WHERE id = ?`, taskID).
		Scan(&status, &claimLock, &workerPID, &workerStarted)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	priorStatus := status
	if opts.ExpectedRunID == nil && !opts.Force && claimIsLive(status, claimLock, workerPID, workerStarted) {
		return false, LiveClaimError{TaskID: taskID}
	}
	sqlStr := `UPDATE tasks SET status = 'done', result = ?, completed_at = ?,
		claim_lock = NULL, claim_expires = NULL, worker_pid = NULL,
		block_kind = NULL, block_recurrences = 0
		WHERE id = ? AND status IN ('running', 'ready', 'blocked', 'review')`
	args := []any{ptrStr(opts.Result), now, taskID}
	if opts.ExpectedRunID != nil {
		sqlStr += ` AND current_run_id = ?`
		args = append(args, *opts.ExpectedRunID)
	}
	res, err := tx.Exec(sqlStr, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	verified, err := verifyCreatedCards(tx, taskID, opts.CreatedCards)
	if err != nil {
		return false, err
	}
	var staged stagedCopies
	defer staged.close()
	opts.Metadata, err = stageHandoff(tx, taskID, opts.AttachmentRoot, "kanban_complete", opts.Metadata, &staged)
	if err != nil {
		return false, err
	}
	runID, err := endRun(tx, taskID, "completed", "done", handoff, opts.Metadata, nil)
	if err != nil {
		return false, err
	}
	if runID == nil && (handoff != nil || opts.Result != nil || opts.Metadata != nil || priorStatus == "review") {
		synthSummary := handoff
		synthMeta := opts.Metadata
		if priorStatus == "review" && synthSummary == nil && synthMeta == nil {
			note := "Review approved without additional evidence."
			synthSummary = &note
			synthMeta = map[string]any{"source_status": "review", "approval": "manual"}
		}
		id, err := synthesizeEndedRun(tx, taskID, "completed", synthSummary, nil, synthMeta, nil)
		if err != nil {
			return false, err
		}
		runID = &id
	}
	eventSummary := handoff
	if priorStatus == "review" && eventSummary == nil {
		note := "Review approved without additional evidence."
		eventSummary = &note
	}
	payload := completedEventPayload(opts.Result, eventSummary, verified, opts.Metadata)
	if err := AppendEvent(tx, taskID, "completed", payload, runID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	staged.committed = true
	_ = clearFailureCounter(db, taskID)
	_, _ = RecomputeReady(db, 0)
	cleanupWorkspace(db, taskID)
	return true, nil
}

// BlockTask is official block_task (untyped / typed kinds used by CLI).
func BlockTask(db *sql.DB, taskID string, reason *string, kind *string, expectedRunID *int64) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var status string
	var blockKind sql.NullString
	var blockRec int
	err = tx.QueryRow(`SELECT status, block_kind, block_recurrences FROM tasks WHERE id = ?`, taskID).
		Scan(&status, &blockKind, &blockRec)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if status == "blocked" {
		if kind == nil || expectedRunID != nil || blockKind.Valid {
			return false, nil
		}
		res, err := tx.Exec(`UPDATE tasks SET block_kind = ?, block_recurrences = 1
			WHERE id = ? AND status = 'blocked' AND block_kind IS NULL AND current_run_id IS NULL`, *kind, taskID)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return false, nil
		}
		if err := AppendEvent(tx, taskID, "blocked", map[string]any{
			"kind": *kind, "reason": ptrStr(reason), "classified_in_place": true,
		}, nil); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}

	sourceStatus := "ready"
	if status == "running" {
		sourceStatus = retryStatusForRun(tx, taskID, nil)
	}
	reqKind := kind
	var rekind *string
	k := kind
	if k != nil && *k == "dependency" && parentsSatisfied(tx, taskID) {
		ni := "needs_input"
		k = &ni
		r := "no_open_parent"
		rekind = &r
	}
	newStatus, eventKind, setSQL, params, payload := routeBlock(k, reason, sourceStatus, scanNullString(blockKind), blockRec)
	if rekind != nil {
		payload["requested_kind"] = ptrStr(reqKind)
		payload["rekind_reason"] = *rekind
	}
	sqlStr := fmt.Sprintf(`UPDATE tasks SET status = '%s', claim_lock = NULL, claim_expires = NULL, worker_pid = NULL, %s
		WHERE id = ? AND status IN ('running', 'ready')`, newStatus, setSQL)
	params = append(params, taskID)
	if expectedRunID != nil {
		sqlStr += ` AND current_run_id = ?`
		params = append(params, *expectedRunID)
	}
	res, err := tx.Exec(sqlStr, params...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	runID, err := endOrSynthesizeRun(tx, taskID, "blocked", "blocked", reason, nil, reason != nil)
	if err != nil {
		return false, err
	}
	if err := AppendEvent(tx, taskID, eventKind, payload, runID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// UnblockTask is official unblock_task.
func UnblockTask(db *sql.DB, taskID string) (bool, error) {
	now := nowUnix()
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	cur, ok := taskStatus(tx, taskID)
	if !ok {
		return false, nil
	}
	resume := "ready"
	if cur == "blocked" {
		resume = resumeStatusFromEvents(tx, taskID)
	}
	if err := reclaimDanglingRun(tx, taskID, []string{"blocked", "scheduled"}, now, "invariant recovery on unblock"); err != nil {
		return false, err
	}
	landing := "todo"
	if parentsSatisfied(tx, taskID) {
		landing = "ready"
	}
	newStatus := landing
	if landing == "ready" && resume == "review" {
		newStatus = "review"
	}
	res, err := tx.Exec(`UPDATE tasks SET status = ?, current_run_id = NULL,
		consecutive_failures = 0, last_failure_error = NULL
		WHERE id = ? AND status IN ('blocked', 'scheduled')`, newStatus, taskID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	var payload any
	if newStatus != "ready" || resume != "ready" {
		payload = map[string]any{"status": newStatus, "resume_status": resume}
	}
	if err := AppendEvent(tx, taskID, "unblocked", payload, nil); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// ScheduleTask is official schedule_task.
func ScheduleTask(db *sql.DB, taskID string, reason *string, expectedRunID *int64) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	sqlStr := `UPDATE tasks SET status = 'scheduled', claim_lock = NULL, claim_expires = NULL, worker_pid = NULL
		WHERE id = ? AND status IN ('todo', 'ready', 'running', 'blocked')`
	args := []any{taskID}
	if expectedRunID != nil {
		sqlStr += ` AND current_run_id = ?`
		args = append(args, *expectedRunID)
	}
	res, err := tx.Exec(sqlStr, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	runID, err := endOrSynthesizeRun(tx, taskID, "scheduled", "scheduled", reason, nil, reason != nil)
	if err != nil {
		return false, err
	}
	if err := AppendEvent(tx, taskID, "scheduled", map[string]any{"reason": ptrStr(reason)}, runID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// PromoteTask is official promote_task. Returns (ok, reasonOrErrMsg).
func PromoteTask(db *sql.DB, taskID, actor string, reason *string, dryRun bool) (bool, string, error) {
	st, ok := taskStatus(db, taskID)
	if !ok {
		return false, "task " + taskID + " not found", nil
	}
	if st != "todo" && st != "blocked" {
		return false, fmt.Sprintf("task %s is %q; promote only applies to 'todo' or 'blocked'", taskID, st), nil
	}
	rows, err := db.Query(`SELECT t.id, t.status FROM tasks t
		JOIN task_links l ON l.parent_id = t.id WHERE l.child_id = ?`, taskID)
	if err != nil {
		return false, "", err
	}
	var unsat []string
	for rows.Next() {
		var pid, pst string
		rows.Scan(&pid, &pst)
		if pst != "done" && pst != "archived" {
			unsat = append(unsat, pid)
		}
	}
	rows.Close()
	if len(unsat) > 0 {
		msg := fmt.Sprintf("unsatisfied parent dependencies: %s (the ready -> running claim re-checks parents, so promotion cannot bypass them; complete the parents or drop the link with `hermes kanban unlink <parent_id> %s`)",
			strings.Join(unsat, ", "), taskID)
		return false, msg, nil
	}
	if dryRun {
		return true, "", nil
	}
	tx, err := db.Begin()
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE tasks SET status = 'ready' WHERE id = ? AND status IN ('todo', 'blocked')`, taskID)
	if err != nil {
		return false, "", err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, "task " + taskID + " status changed during promotion", nil
	}
	if err := AppendEvent(tx, taskID, "promoted_manual", map[string]any{"actor": actor, "reason": ptrStr(reason)}, nil); err != nil {
		return false, "", err
	}
	return true, "", tx.Commit()
}

// ReclaimTask is official reclaim_task.
func ReclaimTask(db *sql.DB, taskID string, reason *string) (bool, error) {
	return ReclaimRun(db, taskID, reason, nil)
}

// ReclaimRun also fences a run-specific request against a newer claim.
func ReclaimRun(db *sql.DB, taskID string, reason *string, expected *int64) (bool, error) {
	var status string
	var claimLock sql.NullString
	var workerPID sql.NullInt64
	var workerStarted any
	var previous *int64
	err := db.QueryRow("SELECT status,claim_lock,worker_pid,worker_started_at,current_run_id FROM tasks WHERE id=?", taskID).Scan(&status, &claimLock, &workerPID, &workerStarted, &previous)
	if err == nil && expected != nil && (previous == nil || *previous != *expected) {
		return false, nil
	}
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if status != "running" && !claimLock.Valid {
		return false, nil
	}
	prevLock := scanNullString(claimLock)

	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	retry := retryStatusForRun(tx, taskID, nil)
	res, err := tx.Exec(`UPDATE tasks SET status = ?, claim_lock = NULL, claim_expires = NULL,
		worker_pid = NULL, worker_started_at = NULL
		WHERE id = ? AND status IN ('running', 'ready', 'blocked') AND claim_lock IS ? AND current_run_id IS ? AND worker_pid IS ?`,
		retry, taskID, ptrStr(prevLock), previous, workerPID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	termination := terminateReclaimedWorker(taskID, workerPID, prevLock, workerStarted)
	errMsg := "manual_reclaim lock=" + strOr(prevLock, "")
	if reason != nil {
		errMsg = "manual_reclaim: " + *reason
	}
	payload := map[string]any{
		"manual": true, "reason": ptrStr(reason), "prev_lock": ptrStr(prevLock), "retry_status": retry,
	}
	for k, v := range termination {
		payload[k] = v
	}
	runID, err := endRun(tx, taskID, "reclaimed", "reclaimed", nil, termination, &errMsg)
	if err != nil {
		return false, err
	}
	if err := AppendEvent(tx, taskID, "reclaimed", payload, runID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	_ = clearFailureCounter(db, taskID)
	return true, nil
}

// ReassignTask is official reassign_task.
func ReassignTask(db *sql.DB, taskID string, profile *string, reclaimFirst bool, reason *string) (bool, error) {
	if reclaimFirst {
		_, _ = ReclaimTask(db, taskID, reasonOr(reason, "reassign"))
	}
	ok, err := AssignTask(db, taskID, profile)
	if err != nil {
		if strings.Contains(err.Error(), "currently running") {
			return false, nil
		}
		return false, err
	}
	return ok, nil
}

// ArchiveTask is official archive_task.
func ArchiveTask(db *sql.DB, taskID string) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var status string
	var claimLock sql.NullString
	var workerPID sql.NullInt64
	var workerStarted any
	err = tx.QueryRow(`SELECT status, claim_lock, worker_pid, worker_started_at FROM tasks WHERE id = ?`, taskID).
		Scan(&status, &claimLock, &workerPID, &workerStarted)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	wasRunning := status == "running"
	prevPID, prevLock, prevStarted := workerPID, scanNullString(claimLock), workerStarted
	res, err := tx.Exec(`UPDATE tasks SET status = 'archived',
		claim_lock = NULL, claim_expires = NULL, worker_pid = NULL, worker_started_at = NULL
		WHERE id = ? AND status != 'archived'`, taskID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	sum := "task archived with run still active"
	runID, err := endRun(tx, taskID, "reclaimed", "reclaimed", &sum, nil, nil)
	if err != nil {
		return false, err
	}
	if err := AppendEvent(tx, taskID, "archived", nil, runID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if wasRunning {
		termination := terminateReclaimedWorker(taskID, prevPID, prevLock, prevStarted)
		tx2, err := db.Begin()
		if err == nil {
			_ = AppendEvent(tx2, taskID, "archive_worker_termination", termination, runID)
			_ = tx2.Commit()
		}
	}
	_, _ = RecomputeReady(db, 0)
	cleanupWorkspace(db, taskID)
	return true, nil
}

// DeleteArchivedTask is official delete_archived_task.
func DeleteArchivedTask(db *sql.DB, taskID string) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	st, ok := taskStatus(tx, taskID)
	if !ok || st != "archived" {
		return false, nil
	}
	_, _ = tx.Exec(`DELETE FROM task_links WHERE parent_id = ? OR child_id = ?`, taskID, taskID)
	for _, table := range []string{"task_comments", "task_events", "task_runs", "kanban_notify_subs"} {
		_, _ = tx.Exec(`DELETE FROM `+table+` WHERE task_id = ?`, taskID)
	}
	res, err := tx.Exec(`DELETE FROM tasks WHERE id = ?`, taskID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	return true, tx.Commit()
}

// ResolveScratchWorkspace creates the scratch workspace dir for a task (oracle claim path).
func ResolveScratchWorkspace(t Task) (string, error) {
	kind := t.WorkspaceKind
	if kind == "" {
		kind = "scratch"
	}
	var p string
	switch kind {
	case "scratch":
		if t.WorkspacePath == nil || *t.WorkspacePath == "" {
			p = filepath.Join(WorkspacesRoot(""), t.ID)
		} else {
			p = expandUser(*t.WorkspacePath)
			if !filepath.IsAbs(p) {
				return "", fmt.Errorf("task %s has non-absolute workspace_path %q; workspace paths must be absolute", t.ID, *t.WorkspacePath)
			}
		}
	case "dir":
		if t.WorkspacePath == nil || *t.WorkspacePath == "" {
			return "", fmt.Errorf("task %s has workspace_kind=dir but no workspace_path", t.ID)
		}
		p = expandUser(*t.WorkspacePath)
		if !filepath.IsAbs(p) {
			return "", fmt.Errorf("task %s has non-absolute workspace_path %q", t.ID, *t.WorkspacePath)
		}
	default:
		return "", fmt.Errorf("unknown workspace_kind: %s", kind)
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		return "", err
	}
	return p, nil
}

// SetWorkspacePath is official set_workspace_path.
func SetWorkspacePath(db *sql.DB, taskID, path string) error {
	_, err := db.Exec(`UPDATE tasks SET workspace_path = ? WHERE id = ?`, path, taskID)
	return err
}

// WorkspacesRoot is official workspaces_root for the default/current board.
func WorkspacesRoot(board string) string {
	if v := strings.TrimSpace(os.Getenv("HERMES_KANBAN_WORKSPACES_ROOT")); v != "" {
		return expandUser(v)
	}
	s := slugOrDefault(board)
	if s == DefaultBoard {
		return filepath.Join(Home(), "kanban", "workspaces")
	}
	return filepath.Join(BoardDir(s), "workspaces")
}

// TaskStatusLock returns status + claim_lock for claim-error messages.
func TaskStatusLock(db *sql.DB, taskID string) (status, lock string, ok bool) {
	var st string
	var cl sql.NullString
	err := db.QueryRow(`SELECT status, claim_lock FROM tasks WHERE id = ?`, taskID).Scan(&st, &cl)
	if err != nil {
		return "", "", false
	}
	if cl.Valid {
		return st, cl.String, true
	}
	return st, "", true
}

// UnsatisfiedParents returns (parent_id, status) for open parents.
func UnsatisfiedParents(db *sql.DB, taskID string) ([][2]string, error) {
	rows, err := db.Query(`SELECT p.id, p.status FROM task_links l
		JOIN tasks p ON p.id = l.parent_id
		WHERE l.child_id = ? AND p.status NOT IN ('done', 'archived')
		ORDER BY p.id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var id, st string
		rows.Scan(&id, &st)
		out = append(out, [2]string{id, st})
	}
	return out, nil
}

// --- internals ---

func resolveClaimTTL(ttl int) int {
	if ttl > 0 {
		if ttl < 1 {
			return 1
		}
		return ttl
	}
	if v := strings.TrimSpace(os.Getenv("HERMES_KANBAN_CLAIM_TTL_SECONDS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 {
			return n
		}
	}
	return DefaultClaimTTLSeconds
}

func claimerID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	return fmt.Sprintf("%s:%d", host, os.Getpid())
}

func parentsSatisfied(db execQuerier, taskID string) bool {
	var one int
	err := db.QueryRow(`SELECT 1 FROM task_links l JOIN tasks p ON p.id = l.parent_id
		WHERE l.child_id = ? AND p.status NOT IN ('done', 'archived') LIMIT 1`, taskID).Scan(&one)
	return err == sql.ErrNoRows
}

func claimAndOpenRun(tx *sql.Tx, taskID, sourceStatus, lock string, expires, now int64, eventExtra map[string]any, expectAssignee *string) (*int64, error) {
	q := fmt.Sprintf(`UPDATE tasks SET status = 'running', claim_lock = ?, claim_expires = ?,
		started_at = COALESCE(started_at, ?)
		WHERE id = ? AND status = '%s' AND claim_lock IS NULL`, sourceStatus)
	args := []any{lock, expires, now, taskID}
	if expectAssignee != nil {
		q += ` AND assignee IS NOT NULL AND assignee = ?`
		args = append(args, *expectAssignee)
	}
	res, err := tx.Exec(q, args...)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return nil, nil
	}
	var assignee, stepKey sql.NullString
	var maxRT sql.NullInt64
	_ = tx.QueryRow(`SELECT assignee, max_runtime_seconds, current_step_key FROM tasks WHERE id = ?`, taskID).
		Scan(&assignee, &maxRT, &stepKey)
	r, err := tx.Exec(`INSERT INTO task_runs (task_id, profile, step_key, status, claim_lock, claim_expires, max_runtime_seconds, started_at)
		VALUES (?, ?, ?, 'running', ?, ?, ?, ?)`,
		taskID, ptrStr(scanNullString(assignee)), ptrStr(scanNullString(stepKey)), lock, expires, nullInt(maxRT), now)
	if err != nil {
		return nil, err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE tasks SET current_run_id = ? WHERE id = ?`, id, taskID); err != nil {
		return nil, err
	}
	payload := map[string]any{"lock": lock, "expires": expires, "run_id": id, "source_status": sourceStatus}
	for k, v := range eventExtra {
		payload[k] = v
	}
	if err := AppendEvent(tx, taskID, "claimed", payload, &id); err != nil {
		return nil, err
	}
	return &id, nil
}

func currentRunID(db execQuerier, taskID string) *int64 {
	var id sql.NullInt64
	err := db.QueryRow(`SELECT current_run_id FROM tasks WHERE id = ?`, taskID).Scan(&id)
	if err != nil || !id.Valid || id.Int64 == 0 {
		return nil
	}
	v := id.Int64
	return &v
}

func endRun(db execQuerier, taskID, outcome, status string, summary *string, metadata map[string]any, errMsg *string) (*int64, error) {
	now := nowUnix()
	runID := currentRunID(db, taskID)
	if runID == nil {
		return nil, nil
	}
	st := status
	if st == "" {
		st = outcome
	}
	var meta any
	if len(metadata) > 0 {
		b, err := jsonMarshalNoHTML(metadata)
		if err != nil {
			return nil, err
		}
		meta = string(b)
	}
	_, err := db.Exec(`UPDATE task_runs SET status = ?, outcome = ?, summary = ?, error = ?, metadata = ?,
		ended_at = ?, claim_expires = NULL WHERE id = ? AND ended_at IS NULL`,
		st, outcome, ptrStr(summary), ptrStr(errMsg), meta, now, *runID)
	if err != nil {
		return nil, err
	}
	_, _ = db.Exec(`UPDATE tasks SET current_run_id = NULL WHERE id = ?`, taskID)
	return runID, nil
}

func synthesizeEndedRun(db execQuerier, taskID, outcome string, summary *string, errMsg *string, metadata map[string]any, profileOverride *string) (int64, error) {
	now := nowUnix()
	var assignee, stepKey sql.NullString
	_ = db.QueryRow(`SELECT assignee, current_step_key FROM tasks WHERE id = ?`, taskID).Scan(&assignee, &stepKey)
	profile := scanNullString(assignee)
	if profileOverride != nil {
		profile = profileOverride
	}
	var meta any
	if len(metadata) > 0 {
		b, err := jsonMarshalNoHTML(metadata)
		if err != nil {
			return 0, err
		}
		meta = string(b)
	}
	r, err := db.Exec(`INSERT INTO task_runs (task_id, profile, step_key, status, outcome, summary, error, metadata, started_at, ended_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, ptrStr(profile), ptrStr(scanNullString(stepKey)),
		outcome, outcome, ptrStr(summary), ptrStr(errMsg), meta, now, now)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func endOrSynthesizeRun(db execQuerier, taskID, outcome, status string, summary *string, metadata map[string]any, synthesize bool) (*int64, error) {
	return endOrSynthesizeRunProfile(db, taskID, outcome, status, summary, metadata, synthesize, nil)
}

func endOrSynthesizeRunProfile(db execQuerier, taskID, outcome, status string, summary *string, metadata map[string]any, synthesize bool, profile *string) (*int64, error) {
	runID, err := endRun(db, taskID, outcome, status, summary, metadata, nil)
	if err != nil {
		return nil, err
	}
	if runID == nil && synthesize {
		id, err := synthesizeEndedRun(db, taskID, outcome, summary, nil, metadata, profile)
		if err != nil {
			return nil, err
		}
		return &id, nil
	}
	return runID, nil
}

func reclaimDanglingRun(db execQuerier, taskID string, statuses []string, now int64, note string) error {
	ph := strings.Repeat("?,", len(statuses))
	ph = ph[:len(ph)-1]
	args := []any{taskID}
	for _, s := range statuses {
		args = append(args, s)
	}
	var runID sql.NullInt64
	err := db.QueryRow(`SELECT current_run_id FROM tasks WHERE id = ? AND status IN (`+ph+`)`, args...).Scan(&runID)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if !runID.Valid || runID.Int64 == 0 {
		return nil
	}
	_, err = db.Exec(`UPDATE task_runs SET status = 'reclaimed', outcome = 'reclaimed',
		summary = COALESCE(summary, ?), ended_at = ?, claim_lock = NULL, claim_expires = NULL, worker_pid = NULL
		WHERE id = ? AND ended_at IS NULL`, note, now, runID.Int64)
	return err
}

func retryStatusForRun(db execQuerier, taskID string, runID *int64) string {
	if runID == nil {
		runID = currentRunID(db, taskID)
	}
	if runID == nil {
		return "ready"
	}
	var payload sql.NullString
	err := db.QueryRow(`SELECT payload FROM task_events WHERE task_id = ? AND kind = 'claimed' AND run_id = ?
		ORDER BY id DESC LIMIT 1`, taskID, *runID).Scan(&payload)
	if err != nil || !payload.Valid {
		return "ready"
	}
	if strings.Contains(payload.String, `"source_status": "review"`) || strings.Contains(payload.String, `"source_status":"review"`) {
		return "review"
	}
	return "ready"
}

func routeBlock(kind *string, reason *string, sourceStatus string, prevKind *string, prevRec int) (newStatus, eventKind, setSQL string, params []any, payload map[string]any) {
	payload = map[string]any{"reason": ptrStr(reason), "kind": ptrStr(kind), "source_status": sourceStatus}
	if kind != nil && *kind == "dependency" {
		return "todo", "dependency_wait", "block_kind = ?", []any{ptrStr(kind)}, payload
	}
	recurrences := 1
	if (prevKind == nil && kind == nil) || (prevKind != nil && kind != nil && *prevKind == *kind) {
		recurrences = prevRec + 1
	}
	setSQL = "block_kind = ?,\n                       block_recurrences = ?"
	payload = map[string]any{"reason": ptrStr(reason), "kind": ptrStr(kind), "recurrences": recurrences, "source_status": sourceStatus}
	const limit = 3 // BLOCK_RECURRENCE_LIMIT official
	if recurrences >= limit {
		payload["limit"] = limit
		return "triage", "block_loop_detected", setSQL, []any{ptrStr(kind), recurrences}, payload
	}
	return "blocked", "blocked", setSQL, []any{ptrStr(kind), recurrences}, payload
}

func completedEventPayload(result, summary *string, verified []string, metadata map[string]any) map[string]any {
	payload := map[string]any{"result_len": 0, "summary": nil}
	if result != nil {
		payload["result_len"] = len(*result)
	}
	if s := firstLine(summary, 400); s != "" {
		payload["summary"] = s
	}
	if len(verified) > 0 {
		payload["verified_cards"] = verified
	}
	if metadata != nil {
		if raw, ok := metadata["artifacts"]; ok {
			if arr, ok := raw.([]any); ok {
				var cleaned []string
				for _, x := range arr {
					if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
						cleaned = append(cleaned, strings.TrimSpace(s))
					}
				}
				if len(cleaned) > 0 {
					payload["artifacts"] = cleaned
				}
			}
		}
	}
	return payload
}

func firstLine(text *string, limit int) string {
	if text == nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(*text), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return ""
	}
	s := lines[0]
	if len(s) > limit {
		s = s[:limit]
	}
	return s
}

func gateEmptyCompletion(db *sql.DB, taskID string, result, summary *string) error {
	var status string
	var stored sql.NullString
	err := db.QueryRow(`SELECT status, result FROM tasks WHERE id = ?`, taskID).Scan(&status, &stored)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if status == "review" {
		return nil
	}
	if substantive(result) || substantive(summary) || (stored.Valid && strings.TrimSpace(stored.String) != "") {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	_ = AppendEvent(tx, taskID, "completion_blocked_empty_result", map[string]any{
		"result_preview":  nilIfEmpty(firstLine(result, 200)),
		"summary_preview": nilIfEmpty(firstLine(summary, 200)),
	}, nil)
	_ = tx.Commit()
	return EmptyCompletionError{TaskID: taskID}
}

func substantive(v *string) bool {
	return v != nil && strings.TrimSpace(*v) != ""
}

func claimIsLive(status string, claimLock sql.NullString, workerPID sql.NullInt64, workerStarted any) bool {
	return status == "running" && claimLock.Valid && workerPID.Valid && workerAlive(workerPID.Int64, workerStarted)
}

func clearFailureCounter(db *sql.DB, taskID string) error {
	_, err := db.Exec(`UPDATE tasks SET consecutive_failures = 0, last_failure_error = NULL WHERE id = ?`, taskID)
	return err
}

func cleanupWorkspace(db *sql.DB, taskID string) {
	defer func() { _ = recover() }()
	var kind sql.NullString
	var path sql.NullString
	err := db.QueryRow(`SELECT workspace_kind, workspace_path FROM tasks WHERE id = ?`, taskID).Scan(&kind, &path)
	if err != nil {
		return
	}
	k := "scratch"
	if kind.Valid && kind.String != "" {
		k = kind.String
	}
	if k != "scratch" {
		return
	}
	var p string
	if path.Valid && path.String != "" {
		p = path.String
	} else {
		p = filepath.Join(WorkspacesRoot(""), taskID)
	}
	if !isManagedScratchPath(p) {
		return
	}
	_ = os.RemoveAll(p)
}

func isManagedScratchPath(p string) bool {
	root := WorkspacesRoot("")
	absRoot, err1 := filepath.Abs(root)
	absP, err2 := filepath.Abs(p)
	if err1 != nil || err2 != nil {
		return false
	}
	absRoot = filepath.Clean(absRoot)
	absP = filepath.Clean(absP)
	if absP == absRoot {
		return false
	}
	sep := string(os.PathSeparator)
	return strings.HasPrefix(absP, absRoot+sep)
}

func reasonOr(p *string, def string) *string {
	if p != nil {
		return p
	}
	s := def
	return &s
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
