package kanban

import (
	"database/sql"
)

// RecordTaskFailureOpts mirrors official _record_task_failure kwargs.
type RecordTaskFailureOpts struct {
	Outcome           string
	FailureLimit      int
	ForceTrip         bool
	ReleaseClaim      bool
	EndRun            bool
	EventPayloadExtra map[string]any
	Infrastructure    bool
}

// RecordTaskFailure is official _record_task_failure. Returns true when auto-blocked.
func RecordTaskFailure(db *sql.DB, taskID, errorMsg string, opts RecordTaskFailureOpts) (bool, error) {
	if opts.FailureLimit <= 0 {
		opts.FailureLimit = DefaultFailureLimit
	}
	if len(errorMsg) > 500 {
		errorMsg = errorMsg[:500]
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var failures sql.NullInt64
	var status string
	var maxRetries sql.NullInt64
	var curRun sql.NullInt64
	err = tx.QueryRow(
		`SELECT consecutive_failures, status, max_retries, current_run_id FROM tasks WHERE id = ?`, taskID,
	).Scan(&failures, &status, &maxRetries, &curRun)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	retryStatus := "ready"
	if opts.ReleaseClaim {
		var runID *int64
		if curRun.Valid {
			v := curRun.Int64
			runID = &v
		}
		retryStatus = retryStatusForRun(tx, taskID, runID)
	} else if status == "review" {
		retryStatus = "review"
	}

	prev := 0
	if failures.Valid {
		prev = int(failures.Int64)
	}
	inc := 1
	if opts.Infrastructure {
		inc = 0
	}
	nextFailures := prev + inc

	effectiveLimit := opts.FailureLimit
	limitSource := "dispatcher"
	if maxRetries.Valid {
		effectiveLimit = int(maxRetries.Int64)
		limitSource = "task"
	}

	trip := !opts.Infrastructure && (opts.ForceTrip || nextFailures >= effectiveLimit)
	if !trip {
		if opts.ReleaseClaim {
			_, err = tx.Exec(`UPDATE tasks SET status = ?, claim_lock = NULL, claim_expires = NULL,
				worker_pid = NULL, worker_started_at = NULL,
				consecutive_failures = ?, last_failure_error = ?
				WHERE id = ? AND status = 'running'`,
				retryStatus, nextFailures, errorMsg, taskID)
		} else {
			_, err = tx.Exec(`UPDATE tasks SET consecutive_failures = ?, last_failure_error = ? WHERE id = ?`,
				nextFailures, errorMsg, taskID)
		}
		if err != nil {
			return false, err
		}
		if opts.EndRun {
			detail := map[string]any{"failures": nextFailures, "retry_status": retryStatus}
			if opts.Infrastructure {
				detail["infrastructure"] = true
			}
			runID, err := endRun(tx, taskID, opts.Outcome, opts.Outcome, nil, detail, &errorMsg)
			if err != nil {
				return false, err
			}
			payload := map[string]any{"error": errorMsg, "failures": nextFailures, "retry_status": retryStatus}
			if opts.Infrastructure {
				payload["infrastructure"] = true
			}
			if err := AppendEvent(tx, taskID, opts.Outcome, payload, runID); err != nil {
				return false, err
			}
		}
		return false, tx.Commit()
	}

	sqlStr := `UPDATE tasks SET status = 'blocked', `
	if opts.ReleaseClaim {
		sqlStr += `claim_lock = NULL, claim_expires = NULL, worker_pid = NULL, worker_started_at = NULL, `
	}
	sqlStr += `consecutive_failures = ?, last_failure_error = ? WHERE id = ? AND status IN ('running', 'ready', 'review')`
	if _, err := tx.Exec(sqlStr, nextFailures, errorMsg, taskID); err != nil {
		return false, err
	}
	payload := map[string]any{
		"failures": nextFailures, "effective_limit": effectiveLimit, "limit_source": limitSource,
		"error": errorMsg, "trigger_outcome": opts.Outcome, "retry_status": retryStatus,
	}
	var runID *int64
	if opts.EndRun {
		meta := map[string]any{
			"failures": nextFailures, "trigger_outcome": opts.Outcome,
			"effective_limit": effectiveLimit, "limit_source": limitSource, "retry_status": retryStatus,
		}
		runID, err = endRun(tx, taskID, "gave_up", "gave_up", nil, meta, &errorMsg)
		if err != nil {
			return false, err
		}
	}
	if opts.ForceTrip {
		payload["sticky"] = true
	}
	for k, v := range opts.EventPayloadExtra {
		payload[k] = v
	}
	if err := AppendEvent(tx, taskID, "gave_up", payload, runID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
