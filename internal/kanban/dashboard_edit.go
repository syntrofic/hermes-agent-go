package kanban

import (
	"database/sql"
	"fmt"
	"strings"
)

func normalizeReasoning(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	s := strings.ToLower(strings.TrimSpace(*raw))
	switch s {
	case "":
		return nil, nil
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return &s, nil
	}
	return nil, fmt.Errorf("reasoning_effort must be one of none, minimal, low, medium, high, xhigh, max, ultra, got '%s'", *raw)
}

func SetReasoningEffort(db *sql.DB, id string, raw *string) (bool, error) {
	value, err := normalizeReasoning(raw)
	if err != nil {
		return false, err
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	status, ok := taskStatus(tx, id)
	if !ok {
		return false, nil
	}
	if status == "archived" {
		return false, fmt.Errorf("cannot set reasoning effort on archived task %s", id)
	}
	if _, err = tx.Exec("UPDATE tasks SET reasoning_effort=? WHERE id=?", value, id); err != nil {
		return false, err
	}
	if err = AppendEvent(tx, id, "reasoning_effort_set", map[string]any{"reasoning_effort": ptrStr(value)}, nil); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func DashboardDeleteTask(db *sql.DB, id string) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("DELETE FROM tasks WHERE id=?", id)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return false, err
	}
	if _, err = tx.Exec("DELETE FROM task_links WHERE parent_id=? OR child_id=?", id, id); err != nil {
		return false, err
	}
	for _, table := range []string{"task_comments", "task_events", "task_runs", "kanban_notify_subs", "task_attachments"} {
		if _, err = tx.Exec("DELETE FROM "+table+" WHERE task_id=?", id); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	_, err = RecomputeReady(db, 0)
	return true, err
}

// DashboardEditText records an edited event without copying private text into
// the live event stream.
func DashboardEditText(db *sql.DB, id string, title, body *string) error {
	if title != nil {
		value := strings.TrimSpace(*title)
		if value == "" {
			return fmt.Errorf("title cannot be empty")
		}
		title = &value
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE tasks SET title=COALESCE(?,title),body=COALESCE(?,body) WHERE id=?", title, body, id); err != nil {
		return err
	}
	if err = AppendEvent(tx, id, "edited", nil, nil); err != nil {
		return err
	}
	return tx.Commit()
}

type dashboardClaim struct {
	id, status string
	runID      *int64
	pid        sql.NullInt64
	lock       *string
	started    any
}

func (c *dashboardClaim) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&c.id, &c.status, &c.runID, &c.pid, &c.lock, &c.started)
}

func invalidateDescendants(tx *sql.Tx, id string) ([]dashboardClaim, error) {
	rows, err := tx.Query(`WITH RECURSIVE descendants(id) AS (
  SELECT child_id FROM task_links WHERE parent_id=?
  UNION SELECT l.child_id FROM task_links l JOIN descendants d ON d.id=l.parent_id
 ) SELECT t.id,t.status,t.current_run_id,t.worker_pid,t.claim_lock,t.worker_started_at
 FROM descendants d JOIN tasks t ON t.id=d.id
 WHERE t.status IN ('ready','review','running','done') AND t.id<>? ORDER BY t.id`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var claims, release []dashboardClaim
	for rows.Next() {
		var c dashboardClaim
		if err = c.scan(rows); err != nil {
			return nil, err
		}
		claims = append(claims, c)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range claims {
		resume := "ready"
		var runID *int64
		switch c.status {
		case "review":
			resume = "review"
		case "running":
			resume = retryStatusForRun(tx, c.id, c.runID)
			reason := "ancestor " + id + " reopened"
			runID, err = endRun(tx, c.id, "reclaimed", "todo", &reason, nil, nil)
			if err != nil {
				return nil, err
			}
			release = append(release, c)
		}
		if _, err = tx.Exec(`UPDATE tasks SET status='todo',completed_at=NULL,claim_lock=NULL,claim_expires=NULL,
   worker_pid=NULL,worker_started_at=NULL,current_run_id=NULL,consecutive_failures=0 WHERE id=?`, c.id); err != nil {
			return nil, err
		}
		if err = AppendEvent(tx, c.id, "descendant_invalidated", map[string]any{"ancestor": id, "prior_status": c.status, "new_status": "todo", "resume_status": resume}, runID); err != nil {
			return nil, err
		}
		if err = AppendEvent(tx, c.id, "status", map[string]any{"status": "todo", "reason": "ancestor_reopened", "parent": id, "previous_status": c.status, "resume_status": resume}, runID); err != nil {
			return nil, err
		}
		note := fmt.Sprintf("Invalidated: ancestor %s was reopened; retracted from '%s' to 'todo' (will resume via '%s').", id, c.status, resume)
		if _, err = tx.Exec("INSERT INTO task_comments(task_id,author,body,created_at) VALUES (?,'dashboard',?,?)", c.id, note, nowUnix()); err != nil {
			return nil, err
		}
	}
	return release, nil
}

// DashboardMoveTask handles the three draggable, unclaimed states. Claims
// and descendants are withdrawn in the same transaction as the parent move.
func DashboardMoveTask(db *sql.DB, id, want string) (bool, error) {
	if want != "ready" && want != "todo" && want != "triage" {
		return false, fmt.Errorf("invalid destination")
	}
	if t, ok := GetTask(db, id); ok && want != "triage" {
		if want == "ready" && (t.Status == "blocked" || t.Status == "scheduled") {
			return UnblockTask(db, id)
		}
		if t.Status == "review" {
			return ReopenReviewTask(db, id)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var c dashboardClaim
	err = c.scan(tx.QueryRow("SELECT id,status,current_run_id,worker_pid,claim_lock,worker_started_at FROM tasks WHERE id=?", id))
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	effective := want
	if c.status == "running" && want == "ready" && retryStatusForRun(tx, id, c.runID) == "review" {
		effective = "review"
		if !parentsSatisfied(tx, id) {
			effective = "todo"
		}
	}
	if effective == "ready" && !parentsSatisfied(tx, id) {
		return false, nil
	}
	if _, err = tx.Exec("UPDATE tasks SET status=?,claim_lock=NULL,claim_expires=NULL,worker_pid=NULL WHERE id=?", effective, id); err != nil {
		return false, err
	}
	var runID *int64
	var release []dashboardClaim
	if c.status == "running" && c.runID != nil {
		reason := "status changed to " + effective + " (dashboard/direct)"
		runID, err = endRun(tx, id, "reclaimed", "reclaimed", &reason, nil, nil)
		if err != nil {
			return false, err
		}
		release = append(release, c)
	}
	if err = AppendEvent(tx, id, "status", map[string]any{"status": effective, "requested_status": want}, runID); err != nil {
		return false, err
	}
	if c.status == "done" || c.status == "archived" {
		release, err = invalidateDescendants(tx, id)
		if err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	for _, claim := range release {
		terminateReclaimedWorker(claim.id, claim.pid, claim.lock, claim.started)
	}
	if effective == "ready" || effective == "review" {
		_, err = RecomputeReady(db, 0)
	}
	return true, err
}
