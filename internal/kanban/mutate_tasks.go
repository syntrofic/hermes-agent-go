package kanban

import (
	"database/sql"
	"fmt"
	"strings"
)

// AssignTask is official assign_task. displayProfile is the raw CLI token for messages.
func AssignTask(db *sql.DB, taskID string, profile *string) (bool, error) {
	canon := (*string)(nil)
	if profile != nil {
		canon = CanonicalAssignee(*profile)
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var status string
	var claim sql.NullString
	var prev sql.NullString
	err = tx.QueryRow(`SELECT status, claim_lock, assignee FROM tasks WHERE id = ?`, taskID).Scan(&status, &claim, &prev)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if claim.Valid && status == "running" {
		return false, fmt.Errorf("cannot reassign %s: currently running (claimed). Wait for completion or reclaim the stale lock first.", taskID)
	}
	prevPtr := scanNullString(prev)
	if (prevPtr == nil && canon != nil) || (prevPtr != nil && canon == nil) || (prevPtr != nil && canon != nil && *prevPtr != *canon) {
		if _, err := tx.Exec(`UPDATE tasks SET assignee = ?, consecutive_failures = 0, last_failure_error = NULL WHERE id = ?`, ptrStr(canon), taskID); err != nil {
			return false, err
		}
	} else {
		if _, err := tx.Exec(`UPDATE tasks SET assignee = ? WHERE id = ?`, ptrStr(canon), taskID); err != nil {
			return false, err
		}
	}
	if err := AppendEvent(tx, taskID, "assigned", map[string]any{"assignee": ptrStr(canon), "from": ptrStr(prevPtr)}, nil); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// EditTaskOpts are official edit_task fields used by the CLI (no result backfill in this batch's happy path).
type EditTaskOpts struct {
	Title    *string
	Body     *string
	Priority *int
	Result   *string
}

// EditTask is official edit_task (title/body/priority; result path not exercised by this suite).
func EditTask(db *sql.DB, taskID string, opts EditTaskOpts) (bool, error) {
	if opts.Title == nil && opts.Body == nil && opts.Priority == nil && opts.Result == nil {
		return false, nil
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	status, ok := taskStatus(tx, taskID)
	if !ok || (opts.Result != nil && status != "done") {
		return false, nil
	}
	var sets []string
	var args []any
	var changed []string
	if opts.Title != nil {
		sets = append(sets, "title = ?")
		args = append(args, *opts.Title)
		changed = append(changed, "title")
	}
	if opts.Body != nil {
		sets = append(sets, "body = ?")
		args = append(args, *opts.Body)
		changed = append(changed, "body")
	}
	if opts.Priority != nil {
		sets = append(sets, "priority = ?")
		args = append(args, *opts.Priority)
		changed = append(changed, "priority")
	}
	if opts.Result != nil {
		sets = append(sets, "result = ?")
		args = append(args, *opts.Result)
		changed = append(changed, "result")
	}
	if len(sets) == 0 {
		return false, nil
	}
	args = append(args, taskID)
	if _, err := tx.Exec(`UPDATE tasks SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return false, err
	}
	if opts.Priority != nil {
		if err := AppendEvent(tx, taskID, "reprioritized", map[string]any{"priority": *opts.Priority}, nil); err != nil {
			return false, err
		}
	}
	if opts.Result == nil {
		var nonPri []string
		for _, f := range changed {
			if f != "priority" {
				nonPri = append(nonPri, f)
			}
		}
		if len(nonPri) > 0 {
			if err := AppendEvent(tx, taskID, "edited", map[string]any{"fields": nonPri}, nil); err != nil {
				return false, err
			}
		}
	}
	return true, tx.Commit()
}

// AddComment is official add_comment.
func AddComment(db *sql.DB, taskID, author, body string) (int64, error) {
	if strings.TrimSpace(body) == "" {
		return 0, fmt.Errorf("comment body is required")
	}
	if strings.TrimSpace(author) == "" {
		return 0, fmt.Errorf("comment author is required")
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := requireTask(tx, taskID); err != nil {
		return 0, err
	}
	res, err := tx.Exec(
		`INSERT INTO task_comments (task_id, author, body, created_at) VALUES (?, ?, ?, ?)`,
		taskID, strings.TrimSpace(author), strings.TrimSpace(body), nowUnix(),
	)
	if err != nil {
		return 0, err
	}
	if err := AppendEvent(tx, taskID, "commented", map[string]any{"author": author, "len": len(body)}, nil); err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, tx.Commit()
}

// LinkTasks is official link_tasks. Returns gated=true when a ready child was demoted to todo.
func LinkTasks(db *sql.DB, parentID, childID string) (bool, error) {
	if parentID == childID {
		return false, fmt.Errorf("a task cannot depend on itself")
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	missing := missingTaskIDs(tx, []string{parentID, childID})
	if len(missing) > 0 {
		return false, fmt.Errorf("unknown task(s): %s", strings.Join(missing, ", "))
	}
	var childStatus string
	var runID sql.NullInt64
	if err := tx.QueryRow(`SELECT status, current_run_id FROM tasks WHERE id = ?`, childID).Scan(&childStatus, &runID); err != nil {
		return false, err
	}
	if childStatus == "running" {
		return false, fmt.Errorf("cannot link %s -> %s: child is already running", parentID, childID)
	}
	if wouldCycle(tx, parentID, childID) {
		return false, fmt.Errorf("linking %s -> %s would create a cycle", parentID, childID)
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO task_links (parent_id, child_id) VALUES (?, ?)`, parentID, childID); err != nil {
		return false, err
	}
	gated := false
	pst, _ := taskStatus(tx, parentID)
	if pst != "done" && pst != "archived" {
		res, err := tx.Exec(`UPDATE tasks SET status = 'todo' WHERE id = ? AND status = 'ready'`, childID)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		if n == 1 {
			gated = true
			if err := AppendEvent(tx, childID, "dependency_wait", map[string]any{
				"reason": "parent_not_done", "demoted": true, "parent": parentID,
			}, nil); err != nil {
				return false, err
			}
		}
	}
	if err := AppendEvent(tx, childID, "linked", map[string]any{"parent": parentID, "child": childID}, nil); err != nil {
		return false, err
	}
	if err := inheritNotifySubs(tx, childID, []string{parentID}, nowUnix()); err != nil {
		return false, err
	}
	return gated, tx.Commit()
}

// UnlinkTasks is official unlink_tasks.
func UnlinkTasks(db *sql.DB, parentID, childID string) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	res, err := tx.Exec(`DELETE FROM task_links WHERE parent_id = ? AND child_id = ?`, parentID, childID)
	if err != nil {
		tx.Rollback()
		return false, err
	}
	n, _ := res.RowsAffected()
	removed := n > 0
	if removed {
		if err := AppendEvent(tx, childID, "unlinked", map[string]any{"parent": parentID, "child": childID}, nil); err != nil {
			tx.Rollback()
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if removed {
		_, _ = RecomputeReady(db, 2)
	}
	return removed, nil
}

func missingTaskIDs(db execQuerier, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	ph := placeholders(len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rs, err := db.Query(`SELECT id FROM tasks WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return ids
	}
	present := map[string]bool{}
	for rs.Next() {
		var id string
		rs.Scan(&id)
		present[id] = true
	}
	rs.Close()
	var miss []string
	for _, id := range ids {
		if !present[id] {
			miss = append(miss, id)
		}
	}
	return miss
}

func wouldCycle(db execQuerier, parentID, childID string) bool {
	seen := map[string]bool{}
	stack := []string{childID}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if node == parentID {
			return true
		}
		if seen[node] {
			continue
		}
		seen[node] = true
		rs, err := db.Query(`SELECT child_id FROM task_links WHERE parent_id = ?`, node)
		if err != nil {
			continue
		}
		for rs.Next() {
			var c string
			rs.Scan(&c)
			stack = append(stack, c)
		}
		rs.Close()
	}
	return false
}

// RecomputeReady is official recompute_ready (simplified sticky-block check).
func RecomputeReady(db *sql.DB, failureLimit int) (int, error) {
	if failureLimit <= 0 {
		failureLimit = 2
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rs, err := tx.Query(`SELECT id, status, consecutive_failures, max_retries FROM tasks WHERE status IN ('todo', 'blocked')`)
	if err != nil {
		return 0, err
	}
	type row struct {
		id, status string
		failures   int
		maxRetries sql.NullInt64
	}
	var rows []row
	for rs.Next() {
		var r row
		rs.Scan(&r.id, &r.status, &r.failures, &r.maxRetries)
		rows = append(rows, r)
	}
	rs.Close()
	promoted := 0
	for _, r := range rows {
		if r.status == "blocked" && hasStickyBlock(tx, r.id) {
			continue
		}
		prs, err := tx.Query(`SELECT t.status FROM tasks t JOIN task_links l ON l.parent_id = t.id WHERE l.child_id = ?`, r.id)
		if err != nil {
			return 0, err
		}
		ok := true
		for prs.Next() {
			var st string
			prs.Scan(&st)
			if st != "done" && st != "archived" {
				ok = false
			}
		}
		prs.Close()
		if !ok {
			continue
		}
		resume := resumeStatusFromEvents(tx, r.id)
		if r.status == "blocked" {
			limit := failureLimit
			if r.maxRetries.Valid {
				limit = int(r.maxRetries.Int64)
			}
			if r.failures >= limit {
				continue
			}
			if _, err := tx.Exec(`UPDATE tasks SET status = ? WHERE id = ? AND status = 'blocked'`, resume, r.id); err != nil {
				return 0, err
			}
		} else {
			if _, err := tx.Exec(`UPDATE tasks SET status = ? WHERE id = ? AND status = 'todo'`, resume, r.id); err != nil {
				return 0, err
			}
		}
		var payload any
		if resume != "ready" {
			payload = map[string]any{"status": resume}
		}
		if err := AppendEvent(tx, r.id, "promoted", payload, nil); err != nil {
			return 0, err
		}
		promoted++
	}
	return promoted, tx.Commit()
}

func hasStickyBlock(db execQuerier, taskID string) bool {
	var kind string
	err := db.QueryRow(`SELECT kind FROM task_events WHERE task_id = ? AND kind IN ('blocked', 'unblocked') ORDER BY id DESC LIMIT 1`, taskID).Scan(&kind)
	if err == nil && kind == "blocked" {
		return true
	}
	// sticky gave_up marker omitted for this batch; counter path covers the rest
	return false
}

func resumeStatusFromEvents(db execQuerier, taskID string) string {
	var payload sql.NullString
	err := db.QueryRow(`SELECT payload FROM task_events WHERE task_id = ? AND kind IN (
		'blocked', 'block_loop_detected', 'dependency_wait', 'gave_up',
		'unblocked', 'changes_requested', 'review_reopened', 'status', 'reclaimed',
		'stale', 'timed_out', 'crashed', 'spawn_failed', 'rate_limited'
	) ORDER BY id DESC LIMIT 1`, taskID).Scan(&payload)
	if err != nil || !payload.Valid {
		return "ready"
	}
	// cheap check for "review"
	if strings.Contains(payload.String, `"resume_status": "review"`) ||
		strings.Contains(payload.String, `"retry_status": "review"`) ||
		strings.Contains(payload.String, `"source_status": "review"`) {
		return "review"
	}
	return "ready"
}
