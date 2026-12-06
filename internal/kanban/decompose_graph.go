package kanban

import (
	"database/sql"
	"fmt"
	"strings"
)

// DecomposeChildSpec is one LLM child before persistence (assignee already normalized).
type DecomposeChildSpec struct {
	Title         string
	Body          string
	Assignee      string
	Parents       []int
	WorkspaceKind *string
	WorkspacePath *string
}

// DecomposeTriageTask is official decompose_triage_task. Returns child ids in input
// order, or (nil, nil) when the root is missing / not triage / already decomposed.
func DecomposeTriageTask(db *sql.DB, taskID string, rootAssignee *string, children []DecomposeChildSpec, author string, autoPromote bool) ([]string, error) {
	if len(children) == 0 {
		return nil, nil
	}
	if rootAssignee != nil {
		rootAssignee = CanonicalAssignee(*rootAssignee)
	}
	if err := validateChildrenGraph(children); err != nil {
		return nil, err
	}
	now := nowUnix()
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var status string
	var tenant sql.NullString
	var wsKind sql.NullString
	var wsPath sql.NullString
	err = tx.QueryRow(
		`SELECT status, tenant, workspace_kind, workspace_path FROM tasks WHERE id = ?`, taskID,
	).Scan(&status, &tenant, &wsKind, &wsPath)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if status != "triage" {
		return nil, nil
	}
	var one int
	err = tx.QueryRow(
		`SELECT 1 FROM task_events WHERE task_id = ? AND kind = 'decomposed' LIMIT 1`, taskID,
	).Scan(&one)
	if err == nil {
		return nil, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}

	rootWSKind := "scratch"
	if wsKind.Valid && wsKind.String != "" {
		rootWSKind = wsKind.String
	}
	var rootWSPath *string
	if wsPath.Valid {
		p := wsPath.String
		rootWSPath = &p
	}
	var rootTenant *string
	if tenant.Valid {
		t := tenant.String
		rootTenant = &t
	}

	childIDs := make([]string, 0, len(children))
	for _, child := range children {
		cid, err := insertDecomposedChild(tx, taskID, rootWSKind, rootWSPath, rootTenant, child, author, now)
		if err != nil {
			return nil, err
		}
		childIDs = append(childIDs, cid)
	}
	for idx, child := range children {
		for _, pIdx := range child.Parents {
			parentID, childID := childIDs[pIdx], childIDs[idx]
			if _, err := tx.Exec(`INSERT OR IGNORE INTO task_links (parent_id, child_id) VALUES (?, ?)`, parentID, childID); err != nil {
				return nil, err
			}
			if err := AppendEvent(tx, childID, "linked", map[string]any{"parent": parentID, "child": childID}, nil); err != nil {
				return nil, err
			}
		}
	}
	for _, cid := range childIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO task_links (parent_id, child_id) VALUES (?, ?)`, cid, taskID); err != nil {
			return nil, err
		}
	}

	sets := []string{"status = 'todo'"}
	args := []any{}
	if rootAssignee != nil {
		sets = append(sets, "assignee = ?")
		args = append(args, *rootAssignee)
	}
	args = append(args, taskID)
	if _, err := tx.Exec(`UPDATE tasks SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, err
	}
	if strings.TrimSpace(author) != "" {
		msg := "Decomposed into " + strings.Join(childIDs, ", ") + ". Root will wake when all children complete."
		if _, err := tx.Exec(
			`INSERT INTO task_comments (task_id, author, body, created_at) VALUES (?, ?, ?, ?)`,
			taskID, strings.TrimSpace(author), msg, now,
		); err != nil {
			return nil, err
		}
	}
	if err := AppendEvent(tx, taskID, "decomposed", map[string]any{
		"child_ids": childIDs, "root_assignee": ptrStr(rootAssignee),
	}, nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if autoPromote {
		_, _ = RecomputeReady(db, DefaultFailureLimit)
	}
	return childIDs, nil
}

func validateChildrenGraph(children []DecomposeChildSpec) error {
	n := len(children)
	for idx, child := range children {
		if strings.TrimSpace(child.Title) == "" {
			return fmt.Errorf("child[%d].title is required", idx)
		}
		for _, p := range child.Parents {
			if p < 0 || p >= n {
				return fmt.Errorf("child[%d].parents[%d] is not a valid index into children", idx, p)
			}
			if p == idx {
				return fmt.Errorf("child[%d] cannot list itself as a parent", idx)
			}
		}
	}
	inDeg := make([]int, n)
	adj := make([][]int, n)
	for i, c := range children {
		for _, p := range c.Parents {
			adj[p] = append(adj[p], i)
			inDeg[i]++
		}
	}
	queue := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if inDeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	seen := 0
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		seen++
		for _, nb := range adj[cur] {
			inDeg[nb]--
			if inDeg[nb] == 0 {
				queue = append(queue, nb)
			}
		}
	}
	if seen != n {
		return fmt.Errorf("cyclic dependency detected in decomposed children list")
	}
	return nil
}

func insertDecomposedChild(tx *sql.Tx, rootID, rootWSKind string, rootWSPath, rootTenant *string, child DecomposeChildSpec, author string, now int64) (string, error) {
	childWSKind := rootWSKind
	if child.WorkspaceKind != nil && *child.WorkspaceKind != "" {
		childWSKind = *child.WorkspaceKind
	}
	var childWSPath *string
	if child.WorkspacePath != nil && *child.WorkspacePath != "" {
		childWSPath = child.WorkspacePath
	} else if childWSKind == "worktree" {
		childWSPath = nil
	} else if childWSKind == rootWSKind {
		childWSPath = rootWSPath
	}
	newID := newTaskID()
	var body any
	if child.Body != "" {
		body = child.Body
	}
	assignee := CanonicalAssignee(child.Assignee)
	createdBy := author
	if strings.TrimSpace(createdBy) == "" {
		createdBy = "decomposer"
	}
	_, err := tx.Exec(`
		INSERT INTO tasks
			(id, title, body, assignee, status, workspace_kind, workspace_path, tenant, created_at, created_by)
		VALUES (?, ?, ?, ?, 'todo', ?, ?, ?, ?, ?)`,
		newID, strings.TrimSpace(child.Title), body, ptrStr(assignee), childWSKind, ptrStr(childWSPath),
		ptrStr(rootTenant), now, createdBy,
	)
	if err != nil {
		return "", err
	}
	if err := AppendEvent(tx, newID, "created", map[string]any{
		"by": createdBy, "from_decompose_of": rootID,
	}, nil); err != nil {
		return "", err
	}
	if err := inheritCreatorOrigin(tx, newID, rootID, now); err != nil {
		return "", err
	}
	return newID, nil
}

func inheritCreatorOrigin(db execQuerier, taskID, creatorTaskID string, createdAt int64) error {
	if creatorTaskID == "" {
		return nil
	}
	if _, err := db.Exec(`
		UPDATE tasks SET session_id = COALESCE(session_id,
			(SELECT session_id FROM tasks WHERE id = ?)) WHERE id = ?`,
		creatorTaskID, taskID,
	); err != nil {
		return err
	}
	return inheritNotifySubs(db, taskID, []string{creatorTaskID}, createdAt)
}
