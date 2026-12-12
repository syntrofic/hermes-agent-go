package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Status icons from official DEFAULT_WORKFLOW + archived.
var statusIcons = map[string]string{
	"triage":    "◇",
	"todo":      "◻",
	"scheduled": "⏱",
	"ready":     "▶",
	"running":   "●",
	"blocked":   "⊘",
	"review":    "◎",
	"done":      "✓",
	"archived":  "—",
}

var validSortOrders = map[string]string{
	"created":        "created_at ASC, id ASC",
	"created-desc":   "created_at DESC, id DESC",
	"priority":       "priority DESC, created_at ASC",
	"priority-desc":  "priority ASC, created_at ASC",
	"status":         "status ASC, created_at ASC",
	"assignee":       "assignee ASC, created_at ASC",
	"title":          "title ASC, id ASC",
	"updated":        "started_at DESC NULLS LAST, created_at DESC",
	"completed-desc": "completed_at DESC NULLS LAST, id DESC",
}

// Task is the list/show subset of an official kanban Task row.
type Task struct {
	ID                 string   `json:"id"`
	Title              string   `json:"title"`
	Body               *string  `json:"body"`
	Assignee           *string  `json:"assignee"`
	Status             string   `json:"status"`
	Priority           int      `json:"priority"`
	Tenant             *string  `json:"tenant"`
	WorkspaceKind      string   `json:"workspace_kind"`
	WorkspacePath      *string  `json:"workspace_path"`
	BranchName         *string  `json:"branch_name"`
	ProjectID          *string  `json:"project_id"`
	CreatedBy          *string  `json:"created_by"`
	CreatedAt          *int64   `json:"created_at"`
	StartedAt          *int64   `json:"started_at"`
	CompletedAt        *int64   `json:"completed_at"`
	Result             *string  `json:"result"`
	Skills             []string `json:"skills"`
	MaxRuntimeSeconds  *int     `json:"max_runtime_seconds"`
	MaxRetries         *int     `json:"max_retries"`
	ModelOverride      *string  `json:"model_override"`
	ProviderOverride   *string  `json:"provider_override"`
	SessionID          *string  `json:"session_id"`
	WorkflowTemplateID *string  `json:"workflow_template_id"`
	CurrentStepKey     *string  `json:"current_step_key"`
	CompletionContract *string  `json:"completion_contract"`
	LastFailureError   *string  `json:"last_failure_error"`
}

// ListTaskOpts are hermes kanban list filters/formats.
type ListTaskOpts struct {
	JSON               bool
	Mine               bool
	Assignee           string
	Status             string
	Tenant             string
	Session            string
	Archived           bool
	Sort               string
	WorkflowTemplateID string
	CurrentStepKey     string
}

// ListTasks reads tasks for the current board. Read-only: never creates the DB,
// never runs recompute_ready (dependency refresh leftover — list reflects on-disk rows).
// Missing DB or missing tasks table → empty slice.
func ListTasks(opts ListTaskOpts) ([]Task, error) {
	path := DBPath(CurrentBoard())
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil
	}
	db, err := sql.Open("sqlite", "file:"+abs+"?mode=ro")
	if err != nil {
		return nil, nil
	}
	defer db.Close()
	return ListTasksOnBoard(db, opts, 0)
}

// ListTasksOnBoard uses the caller's board, including the worker's pinned DB.
func ListTasksOnBoard(db *sql.DB, opts ListTaskOpts, limit int) ([]Task, error) {
	assignee := strings.TrimSpace(opts.Assignee)
	if opts.Mine && assignee == "" {
		assignee = profileAuthor()
	}
	assignee = canonicalAssignee(assignee)

	query := "SELECT id, title, body, assignee, status, priority, tenant, workspace_kind, workspace_path, branch_name, project_id, created_by, created_at, started_at, completed_at, result, skills, max_runtime_seconds, max_retries, model_override, provider_override, session_id, workflow_template_id, current_step_key, completion_contract, last_failure_error FROM tasks WHERE 1=1"
	var args []any
	addEq := func(col, val string) {
		if val == "" {
			return
		}
		query += " AND " + col + " = ?"
		args = append(args, val)
	}
	addEq("assignee", assignee)
	addEq("status", strings.TrimSpace(opts.Status))
	addEq("tenant", strings.TrimSpace(opts.Tenant))
	addEq("session_id", strings.TrimSpace(opts.Session))
	addEq("workflow_template_id", strings.TrimSpace(opts.WorkflowTemplateID))
	addEq("current_step_key", strings.TrimSpace(opts.CurrentStepKey))
	if !opts.Archived && strings.TrimSpace(opts.Status) != "archived" {
		query += " AND status != 'archived'"
	}
	order := "priority DESC, created_at ASC"
	if s := strings.ToLower(strings.TrimSpace(opts.Sort)); s != "" {
		if o, ok := validSortOrders[s]; ok {
			order = o
		} else {
			return nil, fmt.Errorf("order_by must be one of %v", sortKeys())
		}
	}
	query += " ORDER BY " + order
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}

	rows, err := db.Query(query, args...)
	if err != nil {
		if limit == 0 {
			return nil, nil
		} // CLI read-only listing tolerates missing legacy schemas.
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func sortKeys() []string {
	keys := make([]string, 0, len(validSortOrders))
	for k := range validSortOrders {
		keys = append(keys, k)
	}
	return keys
}

func profileAuthor() string {
	return ProfileAuthor()
}

func canonicalAssignee(a string) string {
	a = strings.TrimSpace(a)
	if a == "" {
		return ""
	}
	return strings.ToLower(a)
}

func scanTask(rows *sql.Rows) (Task, error) {
	var t Task
	var body, assignee, tenant, wsp, branch, project, createdBy, result, skills, model, provider, session, wtid, step, contract, lastFail sql.NullString
	var createdAt, startedAt, completedAt sql.NullInt64
	var maxRuntime, maxRetries sql.NullInt64
	err := rows.Scan(
		&t.ID, &t.Title, &body, &assignee, &t.Status, &t.Priority, &tenant,
		&t.WorkspaceKind, &wsp, &branch, &project, &createdBy,
		&createdAt, &startedAt, &completedAt, &result, &skills,
		&maxRuntime, &maxRetries, &model, &provider, &session, &wtid, &step, &contract, &lastFail,
	)
	if err != nil {
		return t, err
	}
	t.Body = nullStr(body)
	t.Assignee = nullStr(assignee)
	t.Tenant = nullStr(tenant)
	t.WorkspacePath = nullStr(wsp)
	t.BranchName = nullStr(branch)
	t.ProjectID = nullStr(project)
	t.CreatedBy = nullStr(createdBy)
	t.CreatedAt = nullInt(createdAt)
	t.StartedAt = nullInt(startedAt)
	t.CompletedAt = nullInt(completedAt)
	t.Result = nullStr(result)
	t.Skills = parseSkills(skills.String)
	if t.Skills == nil {
		t.Skills = []string{}
	}
	t.MaxRuntimeSeconds = nullIntToInt(maxRuntime)
	t.MaxRetries = nullIntToInt(maxRetries)
	t.ModelOverride = emptyNull(model)
	t.ProviderOverride = emptyNull(provider)
	t.SessionID = nullStr(session)
	t.WorkflowTemplateID = nullStr(wtid)
	t.CurrentStepKey = nullStr(step)
	t.CompletionContract = nullStr(contract)
	t.LastFailureError = nullStr(lastFail)
	return t, nil
}

func nullStr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := ns.String
	return &s
}

func emptyNull(ns sql.NullString) *string {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	s := ns.String
	return &s
}

func nullInt(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func nullIntToInt(ni sql.NullInt64) *int {
	if !ni.Valid {
		return nil
	}
	v := int(ni.Int64)
	return &v
}

func parseSkills(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		if s, ok := e.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// FormatTaskList is official kanban list text/--json typography.
// Skips recompute_ready; multi-board header uses P11j list_boards.
func FormatTaskList(tasks []Task, opts ListTaskOpts) string {
	if opts.JSON {
		b, err := json.MarshalIndent(tasks, "", "  ")
		if err != nil {
			return "[]\n"
		}
		return string(b) + "\n"
	}
	var b strings.Builder
	boards := ListBoards(ListOpts{})
	if len(boards) > 1 {
		other := len(boards) - 1
		plural := "s"
		if other == 1 {
			plural = ""
		}
		fmt.Fprintf(&b, "Board: %s (%d other board%s — `hermes kanban boards list`)\n\n", CurrentBoard(), other, plural)
	}
	if len(tasks) == 0 {
		b.WriteString("(no matching tasks)\n")
		return b.String()
	}
	for _, t := range tasks {
		b.WriteString(formatTaskLine(t))
		b.WriteByte('\n')
	}
	return b.String()
}

func formatTaskLine(t Task) string {
	icon := statusIcons[t.Status]
	if icon == "" {
		icon = "?"
	}
	assignee := "(unassigned)"
	if t.Assignee != nil && *t.Assignee != "" {
		assignee = *t.Assignee
	}
	tenant := ""
	if t.Tenant != nil && *t.Tenant != "" {
		tenant = " [" + *t.Tenant + "]"
	}
	return fmt.Sprintf("%s %s  %-8s  %-20s%s  %s", icon, t.ID, t.Status, assignee, tenant, t.Title)
}
