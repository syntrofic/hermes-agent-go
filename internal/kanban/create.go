package kanban

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
	"path/filepath"
	"strings"
)

var validInitialStatuses = map[string]bool{"running": true, "blocked": true}
var validWorkspaceKinds = map[string]bool{"scratch": true, "worktree": true, "dir": true}

// CreateOpts are official create_task kwargs used by the CLI.
type CreateOpts struct {
	Board              string
	ReasoningEffort    *string
	Title              string
	Body               *string
	Assignee           *string
	CreatedBy          *string
	WorkspaceKind      *string // nil = default scratch after resolve
	WorkspacePath      *string
	BranchName         *string
	Tenant             *string
	Priority           int
	Parents            []string
	Triage             bool
	IdempotencyKey     *string
	MaxRuntimeSeconds  *int
	Skills             []string
	MaxRetries         *int
	ModelOverride      *string
	ProviderOverride   *string
	GoalMode           bool
	GoalMaxTurns       *int
	InitialStatus      string
	CompletionContract *string
	ProjectID          *string
	SessionID          *string
	CreatorTaskID      *string
}

// CreateTask is official create_task; returns the task id.
func CreateTask(db *sql.DB, opts CreateOpts) (string, error) {
	contract := "local-only"
	if opts.CompletionContract != nil && *opts.CompletionContract != "" {
		c, err := validateCompletionContract(*opts.CompletionContract)
		if err != nil {
			return "", err
		}
		contract = c
	}
	assignee := (*string)(nil)
	if opts.Assignee != nil {
		assignee = CanonicalAssignee(*opts.Assignee)
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		return "", fmt.Errorf("title is required")
	}
	initial := opts.InitialStatus
	if initial == "" {
		initial = "running"
	}
	if !validInitialStatuses[initial] {
		return "", fmt.Errorf("initial_status must be one of %v", sortedKeys(validInitialStatuses))
	}
	wsKind := "scratch"
	if opts.WorkspaceKind != nil {
		wsKind = *opts.WorkspaceKind
	}
	if !validWorkspaceKinds[wsKind] {
		return "", fmt.Errorf("workspace_kind must be one of %v, got %q", sortedKeys(validWorkspaceKinds), wsKind)
	}
	var branch *string
	if opts.BranchName != nil {
		b := strings.TrimSpace(*opts.BranchName)
		if b != "" {
			branch = &b
		}
	}
	if branch != nil && wsKind != "worktree" {
		return "", fmt.Errorf("branch_name is only valid for worktree workspaces")
	}
	effort, err := normalizeReasoning(opts.ReasoningEffort)
	if err != nil {
		return "", err
	}
	board := opts.Board
	if board == "" {
		board = CurrentBoard()
	}
	if opts.ProjectID == nil && (opts.WorkspaceKind == nil || wsKind != "scratch") {
		if id, ok := ReadMetadata(board).ProjectID.(string); ok {
			opts.ProjectID = &id
		}
	}
	var projectID *string
	var project *projects.Project
	if opts.ProjectID != nil && strings.TrimSpace(*opts.ProjectID) != "" {
		id := strings.TrimSpace(*opts.ProjectID)
		all, _ := projects.DashboardList(home.Dir())
		for _, item := range all {
			if item.ID == id || item.Slug == id {
				projectID = &item.ID
				project = &item
				if wsKind == "scratch" && item.Primary != nil && *item.Primary != "" {
					wsKind = "worktree"
				}
				break
			}
		}
	}
	parents := make([]string, 0, len(opts.Parents))
	for _, p := range opts.Parents {
		if p != "" {
			parents = append(parents, p)
		}
	}
	skills, err := normalizeTaskSkills(opts.Skills)
	if err != nil {
		return "", err
	}
	if opts.IdempotencyKey != nil && *opts.IdempotencyKey != "" {
		var existing string
		err := db.QueryRow(
			`SELECT id FROM tasks WHERE idempotency_key = ? AND status != 'archived' ORDER BY created_at DESC LIMIT 1`,
			*opts.IdempotencyKey,
		).Scan(&existing)
		if err == nil {
			return existing, nil
		}
		if err != sql.ErrNoRows {
			return "", err
		}
	}
	wsPath := opts.WorkspacePath
	if wsPath == nil && wsKind != "scratch" && !(project != nil && project.Primary != nil && wsKind == "worktree") {
		// board default_workdir for dir/worktree when no project repo
		meta := ReadMetadata(board)
		if meta.DefaultWorkdir != nil {
			if s, ok := meta.DefaultWorkdir.(string); ok && s != "" {
				wsPath = &s
			}
		}
	}
	now := nowUnix()
	var taskID string
	for attempt := 0; attempt < 2; attempt++ {
		taskID = newTaskID()
		if project != nil && wsKind == "worktree" {
			if opts.WorkspacePath == nil && project.Primary != nil && *project.Primary != "" {
				path := filepath.Join(*project.Primary, ".worktrees", taskID)
				wsPath = &path
			}
			if opts.BranchName == nil {
				value := project.Branch(taskID, title)
				branch = &value
			}
		}
		tx, err := db.Begin()
		if err != nil {
			return "", err
		}
		status, tenant, err := initialTaskState(tx, parents, initial, opts.Triage, opts.Tenant)
		if err != nil {
			tx.Rollback()
			return "", err
		}
		var skillsJSON any
		if skills != nil {
			b, _ := json.Marshal(skills)
			skillsJSON = string(b)
		}
		_, err = tx.Exec(`
			INSERT INTO tasks (
				id, title, body, assignee, status, priority,
				created_by, created_at, workspace_kind, workspace_path,
				branch_name, project_id, tenant, idempotency_key,
				max_runtime_seconds, skills, max_retries, model_override, provider_override,
				reasoning_effort,goal_mode, goal_max_turns, session_id, completion_contract
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			taskID, title, ptrStr(opts.Body), ptrStr(assignee), status, opts.Priority,
			ptrStr(opts.CreatedBy), now, wsKind, ptrStr(wsPath),
			ptrStr(branch), ptrStr(projectID), ptrStr(tenant), ptrStr(opts.IdempotencyKey),
			optIntPtr(opts.MaxRuntimeSeconds), skillsJSON, optIntPtr(opts.MaxRetries),
			ptrStr(opts.ModelOverride), ptrStr(opts.ProviderOverride),
			ptrStr(effort), boolInt(opts.GoalMode), optIntPtr(opts.GoalMaxTurns), ptrStr(opts.SessionID), contract,
		)
		if err != nil {
			tx.Rollback()
			if attempt == 0 && strings.Contains(err.Error(), "UNIQUE") {
				continue
			}
			return "", err
		}
		for _, pid := range parents {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO task_links (parent_id, child_id) VALUES (?, ?)`, pid, taskID); err != nil {
				tx.Rollback()
				return "", err
			}
		}
		createdPayload := map[string]any{
			"assignee": ptrStr(assignee), "status": status, "parents": parents,
			"creator_task_id": ptrStr(opts.CreatorTaskID), "tenant": ptrStr(tenant),
			"workspace_kind": wsKind, "workspace_path": ptrStr(wsPath), "branch_name": ptrStr(branch),
			"project_id": ptrStr(projectID), "skills": skillsOrNil(skills),
			"goal_mode": boolOrNil(opts.GoalMode), "model_override": ptrStr(opts.ModelOverride),
			"provider_override": ptrStr(opts.ProviderOverride),
		}
		if err := AppendEvent(tx, taskID, "created", createdPayload, nil); err != nil {
			tx.Rollback()
			return "", err
		}
		if status == "blocked" {
			if err := AppendEvent(tx, taskID, "blocked", map[string]any{
				"reason": "initial_status", "status": "blocked", "actor": strOr(opts.CreatedBy, "user"),
			}, nil); err != nil {
				tx.Rollback()
				return "", err
			}
		}
		if status == "todo" {
			var gating []string
			for _, pid := range parents {
				st, ok := taskStatus(tx, pid)
				if ok && st != "done" && st != "archived" {
					gating = append(gating, pid)
				}
			}
			if len(gating) > 0 {
				if err := AppendEvent(tx, taskID, "dependency_wait", map[string]any{
					"reason": "parent_not_done", "parent": gating[0],
				}, nil); err != nil {
					tx.Rollback()
					return "", err
				}
			}
		}
		// inherit_creator_origin / notify subs: no-ops without creator/parents subs
		if err := inheritNotifySubs(tx, taskID, parents, now); err != nil {
			tx.Rollback()
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return taskID, nil
	}
	return "", fmt.Errorf("unreachable")
}

func initialTaskState(db execQuerier, parents []string, initialStatus string, triage bool, tenant *string) (string, *string, error) {
	rows := map[string]struct{ status, tenant string }{}
	if len(parents) > 0 {
		ph := placeholders(len(parents))
		args := make([]any, len(parents))
		for i, p := range parents {
			args[i] = p
		}
		rs, err := db.Query(`SELECT id, status, tenant FROM tasks WHERE id IN (`+ph+`)`, args...)
		if err != nil {
			return "", nil, err
		}
		for rs.Next() {
			var id, st string
			var ten sql.NullString
			rs.Scan(&id, &st, &ten)
			t := ""
			if ten.Valid {
				t = ten.String
			}
			rows[id] = struct{ status, tenant string }{st, t}
		}
		rs.Close()
		var missing []string
		for _, pid := range parents {
			if _, ok := rows[pid]; !ok {
				missing = append(missing, pid)
			}
		}
		if len(missing) > 0 {
			return "", nil, fmt.Errorf("unknown parent task(s): %s", strings.Join(missing, ", "))
		}
		if tenant == nil {
			for _, pid := range parents {
				if rows[pid].tenant != "" {
					t := rows[pid].tenant
					tenant = &t
					break
				}
			}
		}
	}
	if initialStatus == "blocked" {
		return "blocked", tenant, nil
	}
	if triage {
		return "triage", tenant, nil
	}
	for _, r := range rows {
		if r.status != "done" {
			return "todo", tenant, nil
		}
	}
	return "ready", tenant, nil
}

func inheritNotifySubs(db execQuerier, childID string, parents []string, createdAt int64) error {
	uniq := uniqueNonEmpty(parents)
	if len(uniq) == 0 {
		return nil
	}
	var cursor int64
	_ = db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM task_events WHERE task_id = ?`, childID).Scan(&cursor)
	ph := placeholders(len(uniq))
	args := []any{childID, createdAt, cursor}
	for _, p := range uniq {
		args = append(args, p)
	}
	_, err := db.Exec(`
		INSERT OR IGNORE INTO kanban_notify_subs
			(task_id, platform, chat_id, thread_id, user_id, user_id_alt,
			 chat_type, notifier_profile, delivery_mode, delivery_metadata,
			 created_at, last_event_id)
		SELECT ?, platform, chat_id, thread_id, user_id, user_id_alt,
			   COALESCE(chat_type, 'dm'), notifier_profile,
			   COALESCE(delivery_mode, 'notify'), delivery_metadata, ?, ?
		  FROM kanban_notify_subs
		 WHERE task_id IN (`+ph+`)`, args...)
	return err
}

func newTaskID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "t_" + hex.EncodeToString(b[:])
}

func validateCompletionContract(v string) (string, error) {
	if v == "" || v == "local-only" {
		return "local-only", nil
	}
	// Accept OWNER/REPO or github PR URL patterns loosely; reject others.
	if strings.Count(v, "/") == 1 && !strings.Contains(v, " ") {
		return v, nil
	}
	if strings.Contains(v, "github.com") && strings.Contains(v, "/pull/") {
		return v, nil
	}
	return "", fmt.Errorf("completion_contract must be local-only, OWNER/REPO, or an exact GitHub PR URL")
}

func normalizeTaskSkills(skills []string) ([]string, error) {
	if skills == nil {
		return nil, nil
	}
	var cleaned []string
	seen := map[string]bool{}
	for _, s := range skills {
		name := strings.TrimSpace(s)
		if name == "" {
			continue
		}
		if strings.Contains(name, ",") {
			return nil, fmt.Errorf("skill name cannot contain comma: %q (pass a list of separate names instead of a comma-joined string)", name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		cleaned = append(cleaned, name)
	}
	return cleaned, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimRight(strings.Repeat("?,", n), ",")
}

func uniqueNonEmpty(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
func boolOrNil(b bool) any {
	if b {
		return true
	}
	return nil
}
func skillsOrNil(s []string) any {
	if len(s) == 0 {
		return nil
	}
	return s
}
func strOr(p *string, d string) string {
	if p != nil && *p != "" {
		return *p
	}
	return d
}
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// GetTask loads a task by id (subset used by create --json / status line).
func GetTask(db *sql.DB, id string) (Task, bool) {
	row := db.QueryRow(`SELECT id, title, body, assignee, status, priority, tenant,
		workspace_kind, workspace_path, branch_name, project_id, created_by, created_at,
		started_at, completed_at, result, skills, max_runtime_seconds, max_retries,
		model_override, provider_override, session_id, workflow_template_id, current_step_key,
		completion_contract, last_failure_error FROM tasks WHERE id = ?`, id)
	t, err := scanTaskRow(row)
	if err != nil {
		return Task{}, false
	}
	return t, true
}
