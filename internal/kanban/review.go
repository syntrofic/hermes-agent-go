package kanban

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// RequestReviewOpts are official request_review kwargs used by the CLI suite.
type RequestReviewOpts struct {
	AttachmentRoot string
	Summary        *string
	Metadata       map[string]any
	Reviewer       *string
	ExpectedRunID  *int64
	Force          bool
}

// RequestReview is official request_review (oracle-visible path; redact/artifacts hooks light).
// Returns (ok, reason). reason is set when !ok.
func RequestReview(db *sql.DB, taskID string, opts RequestReviewOpts) (bool, string, error) {
	summary := opts.Summary
	metadata := opts.Metadata

	tx, err := db.Begin()
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback()

	if !parentsSatisfied(tx, taskID) {
		return false, "parent dependencies are not satisfied", nil
	}
	var assignee sql.NullString
	var status string
	var claimLock sql.NullString
	var curRun sql.NullInt64
	var workerPID sql.NullInt64
	var workerStarted any
	err = tx.QueryRow(`SELECT assignee, status, claim_lock, current_run_id, worker_pid, worker_started_at
		FROM tasks WHERE id = ?`, taskID).Scan(&assignee, &status, &claimLock, &curRun, &workerPID, &workerStarted)
	if err == sql.ErrNoRows {
		return false, "task not found", nil
	}
	if err != nil {
		return false, "", err
	}
	if opts.ExpectedRunID == nil && !opts.Force && claimIsLive(status, claimLock, workerPID, workerStarted) {
		return false, "task is running under a live claim; pass expected_run_id " +
			"(worker ownership) or force=True (explicit operator override) instead of clearing the live run's claim", nil
	}

	var reviewer *string
	if opts.Reviewer != nil {
		reviewer = CanonicalAssignee(*opts.Reviewer)
	} else {
		prior, err := priorReviewer(tx, taskID)
		if err != nil {
			return false, "", err
		}
		if prior != nil && *prior == priorReviewerMissing {
			return false, "re-review has no durable reviewer provenance (the " +
				"latest changes_requested event is missing or malformed); pass reviewer= explicitly", nil
		}
		if prior != nil {
			reviewer = prior
		}
	}

	var implementer *string
	if curRun.Valid && curRun.Int64 != 0 {
		var prof sql.NullString
		_ = tx.QueryRow(`SELECT profile FROM task_runs WHERE id = ?`, curRun.Int64).Scan(&prof)
		implementer = scanNullString(prof)
	}
	if implementer == nil {
		a := scanNullString(assignee)
		if a != nil && (reviewer == nil || *a != *reviewer) {
			implementer = a
		}
	}

	sqlStr := `UPDATE tasks SET status = 'review', claim_lock = NULL, claim_expires = NULL, worker_pid = NULL`
	args := []any{}
	if reviewer != nil {
		sqlStr += `, assignee = ?`
		args = append(args, *reviewer)
	}
	sqlStr += ` WHERE id = ? AND status IN ('running', 'ready')`
	args = append(args, taskID)
	if opts.ExpectedRunID != nil {
		sqlStr += ` AND current_run_id = ?`
		args = append(args, *opts.ExpectedRunID)
	}
	res, err := tx.Exec(sqlStr, args...)
	if err != nil {
		return false, "", err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, "task is not in running/ready (or expected_run_id did not match the current run)", nil
	}

	var staged stagedCopies
	defer staged.close()
	metadata, err = stageHandoff(tx, taskID, opts.AttachmentRoot, "kanban_request_review", metadata, &staged)
	if err != nil {
		return false, "", err
	}
	synth := summary != nil || metadata != nil
	runID, err := endOrSynthesizeRunProfile(tx, taskID, "review_requested", "review", summary, metadata, synth, implementer)
	if err != nil {
		return false, "", err
	}
	payload := map[string]any{
		"summary":     nilIfEmpty(firstLine(summary, 400)),
		"implementer": ptrStr(implementer),
		"reviewer":    ptrStr(reviewer),
	}
	if err := AppendEvent(tx, taskID, "review_requested", payload, runID); err != nil {
		return false, "", err
	}
	if err := tx.Commit(); err != nil {
		return false, "", err
	}
	staged.committed = true
	return true, "", nil
}

const priorReviewerMissing = "MISSING"

// priorReviewer returns nil (first review), *string, or sentinel via error? Use special:
// returns (reviewer, okKind) where okKind: 0=none, 1=found, 2=malformed -> we use pointer to special.
func priorReviewer(db execQuerier, taskID string) (*string, error) {
	var runID sql.NullInt64
	err := db.QueryRow(`SELECT id FROM task_runs WHERE task_id = ? AND outcome = 'changes_requested'
		ORDER BY id DESC LIMIT 1`, taskID).Scan(&runID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !runID.Valid {
		return nil, nil
	}
	var payload sql.NullString
	err = db.QueryRow(`SELECT payload FROM task_events WHERE task_id = ? AND kind = 'changes_requested' AND run_id = ?
		ORDER BY id DESC LIMIT 1`, taskID, runID.Int64).Scan(&payload)
	if err == sql.ErrNoRows || !payload.Valid {
		miss := priorReviewerMissing
		return &miss, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if json.Unmarshal([]byte(payload.String), &m) != nil {
		miss := priorReviewerMissing
		return &miss, nil
	}
	r, _ := m["reviewer"].(string)
	r = strings.TrimSpace(r)
	if r == "" {
		miss := priorReviewerMissing
		return &miss, nil
	}
	return CanonicalAssignee(r), nil
}

// RequestChanges is official request_changes. Returns (ok, implementerOrDetail).
func RequestChanges(db *sql.DB, taskID, reason string, expectedRunID *int64) (bool, string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return false, "reason is required", nil
	}
	tx, err := db.Begin()
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback()

	var status string
	var assignee sql.NullString
	var curRun sql.NullInt64
	err = tx.QueryRow(`SELECT status, assignee, current_run_id FROM tasks WHERE id = ?`, taskID).
		Scan(&status, &assignee, &curRun)
	if err == sql.ErrNoRows {
		return false, "task not found", nil
	}
	if err != nil {
		return false, "", err
	}
	if status != "running" || !curRun.Valid || curRun.Int64 == 0 {
		return false, "task is not in an active review run", nil
	}
	if expectedRunID != nil && int64(*expectedRunID) != curRun.Int64 {
		return false, "run_id mismatch", nil
	}

	claimed := latestEventPayload(tx, taskID, "claimed", &curRun.Int64)
	if src, _ := claimed["source_status"].(string); src != "review" {
		return false, "active run was not claimed from review", nil
	}
	req := latestEventPayload(tx, taskID, "review_requested", nil)
	if req == nil {
		return false, "no prior review_requested event", nil
	}
	implementer := nonblankStr(req["implementer"])
	if implementer == nil {
		return false, "review handoff has no valid implementer provenance", nil
	}
	var reviewer *string
	if assignee.Valid && strings.TrimSpace(assignee.String) != "" {
		reviewer = CanonicalAssignee(assignee.String)
	}

	newStatus := "todo"
	if parentsSatisfied(tx, taskID) {
		newStatus = "ready"
	}
	res, err := tx.Exec(`UPDATE tasks SET status = ?, assignee = COALESCE(?, assignee),
		claim_lock = NULL, claim_expires = NULL, worker_pid = NULL, worker_started_at = NULL
		WHERE id = ? AND status = 'running' AND current_run_id = ?`,
		newStatus, *implementer, taskID, curRun.Int64)
	if err != nil {
		return false, "", err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, "task changed during review handoff", nil
	}
	runID, err := endRun(tx, taskID, "changes_requested", newStatus, &reason, nil, nil)
	if err != nil {
		return false, "", err
	}
	payload := map[string]any{
		"reason": reason, "implementer": *implementer, "reviewer": ptrStr(reviewer), "status": newStatus,
	}
	if err := AppendEvent(tx, taskID, "changes_requested", payload, runID); err != nil {
		return false, "", err
	}
	if err := tx.Commit(); err != nil {
		return false, "", err
	}
	return true, *implementer, nil
}

// ReopenReviewTask is official reopen_review_task.
func ReopenReviewTask(db *sql.DB, taskID string) (bool, error) {
	now := nowUnix()
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := reclaimDanglingRun(tx, taskID, []string{"review"}, now, "invariant recovery on review reopen"); err != nil {
		return false, err
	}
	newStatus := "todo"
	if parentsSatisfied(tx, taskID) {
		newStatus = "ready"
	}
	req := latestEventPayload(tx, taskID, "review_requested", nil)
	var implementer *string
	if req != nil {
		implementer = nonblankStr(req["implementer"])
	}
	sqlStr := `UPDATE tasks SET status = ?, current_run_id = NULL,
		claim_lock = NULL, claim_expires = NULL, worker_pid = NULL, worker_started_at = NULL`
	args := []any{newStatus}
	if implementer != nil {
		sqlStr += `, assignee = ?`
		args = append(args, *implementer)
	}
	sqlStr += ` WHERE id = ? AND status = 'review'`
	args = append(args, taskID)
	res, err := tx.Exec(sqlStr, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	payload := map[string]any{"status": newStatus}
	if implementer != nil {
		payload["implementer"] = *implementer
	}
	var ev any = payload
	// Official: payload if payload != {"status": "ready"} else None
	if implementer == nil && newStatus == "ready" {
		ev = nil
	}
	if err := AppendEvent(tx, taskID, "review_reopened", ev, nil); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// LatestRunSummary returns the latest task_runs.summary for display.
func LatestRunSummary(db *sql.DB, taskID string) *string {
	var s sql.NullString
	err := db.QueryRow(`SELECT summary FROM task_runs WHERE task_id = ? ORDER BY id DESC LIMIT 1`, taskID).Scan(&s)
	if err != nil || !s.Valid {
		return nil
	}
	v := s.String
	return &v
}

func latestEventPayload(db execQuerier, taskID, kind string, runID *int64) map[string]any {
	var payload sql.NullString
	var err error
	if runID != nil {
		err = db.QueryRow(`SELECT payload FROM task_events WHERE task_id = ? AND kind = ? AND run_id = ?
			ORDER BY id DESC LIMIT 1`, taskID, kind, *runID).Scan(&payload)
	} else {
		err = db.QueryRow(`SELECT payload FROM task_events WHERE task_id = ? AND kind = ?
			ORDER BY id DESC LIMIT 1`, taskID, kind).Scan(&payload)
	}
	if err != nil || !payload.Valid {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(payload.String), &m) != nil {
		return map[string]any{}
	}
	return m
}

func nonblankStr(v any) *string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}
