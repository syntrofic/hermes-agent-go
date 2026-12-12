package kanban

import (
	"database/sql"
	"fmt"
	"strings"
)

// SpecifyTriageTask is official specify_triage_task: update title/body/assignee
// when given and move triage → todo. False when not in triage. Lands in todo
// (not ready); recompute_ready may promote parent-free tasks afterward.
func SpecifyTriageTask(db *sql.DB, taskID string, title, body, assignee, author *string) (bool, error) {
	if title != nil && strings.TrimSpace(*title) == "" {
		return false, fmt.Errorf("title cannot be blank")
	}
	var canon *string
	if assignee != nil {
		canon = CanonicalAssignee(*assignee)
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var curTitle string
	var curBody, curAssignee sql.NullString
	err = tx.QueryRow(
		`SELECT title, body, assignee FROM tasks WHERE id = ? AND status = 'triage'`, taskID,
	).Scan(&curTitle, &curBody, &curAssignee)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	sets := []string{"status = 'todo'"}
	args := []any{}
	changed := []string{}
	if title != nil && strings.TrimSpace(*title) != curTitle {
		sets = append(sets, "title = ?")
		args = append(args, strings.TrimSpace(*title))
		changed = append(changed, "title")
	}
	if body != nil {
		cur := ""
		if curBody.Valid {
			cur = curBody.String
		}
		if *body != cur {
			sets = append(sets, "body = ?")
			args = append(args, *body)
			changed = append(changed, "body")
		}
	}
	if canon != nil {
		curA := ""
		if curAssignee.Valid {
			curA = curAssignee.String
		}
		if *canon != curA {
			sets = append(sets, "assignee = ?")
			args = append(args, *canon)
			changed = append(changed, "assignee")
		}
	}
	args = append(args, taskID)
	res, err := tx.Exec(
		`UPDATE tasks SET `+strings.Join(sets, ", ")+` WHERE id = ? AND status = 'triage'`,
		args...,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	if len(changed) > 0 && author != nil && strings.TrimSpace(*author) != "" {
		msg := "Specified — updated " + strings.Join(changed, ", ") + " and promoted to todo."
		if _, err := tx.Exec(
			`INSERT INTO task_comments (task_id, author, body, created_at) VALUES (?, ?, ?, ?)`,
			taskID, strings.TrimSpace(*author), msg, nowUnix(),
		); err != nil {
			return false, err
		}
	}
	var payload any
	if len(changed) > 0 {
		payload = map[string]any{"changed_fields": changed}
	}
	if err := AppendEvent(tx, taskID, "specified", payload, nil); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	_, _ = RecomputeReady(db, DefaultFailureLimit)
	return true, nil
}

// ListTriageIDs is official list_triage_ids.
func ListTriageIDs(db *sql.DB, tenant *string) ([]string, error) {
	q := `SELECT id FROM tasks WHERE status = 'triage'`
	args := []any{}
	if tenant != nil && strings.TrimSpace(*tenant) != "" {
		q += ` AND tenant = ?`
		args = append(args, strings.TrimSpace(*tenant))
	}
	q += ` ORDER BY priority DESC, created_at ASC`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
