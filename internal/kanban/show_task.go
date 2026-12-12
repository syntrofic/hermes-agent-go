package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// DefaultFailureLimit is official DEFAULT_FAILURE_LIMIT (kanban_db_dispatch).
const DefaultFailureLimit = 2

// TaskShow is the read-only show payload (task + related rows).
type TaskShow struct {
	Task          Task          `json:"task"`
	LatestSummary *string       `json:"latest_summary"`
	Parents       []string      `json:"parents"`
	Children      []string      `json:"children"`
	Comments      []ShowComment `json:"comments"`
	Events        []ShowEvent   `json:"events"`
	Runs          []ShowRun     `json:"runs"`
	// Diagnostics is text-show only (official JSON omits it). Populated via
	// task_graph_context + compute_task_diagnostics when !JSON.
	Diagnostics []Diagnostic `json:"-"`
}

// ShowComment is the official show JSON comment subset.
type ShowComment struct {
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt *int64 `json:"created_at"`
}

// ShowEvent is the official show JSON event subset.
type ShowEvent struct {
	Kind      string `json:"kind"`
	Payload   any    `json:"payload"`
	CreatedAt *int64 `json:"created_at"`
	RunID     any    `json:"run_id"`
}

// ShowRun is the official show JSON run subset (_SHOW_RUN_FIELDS).
type ShowRun struct {
	ID        int64   `json:"id"`
	Profile   *string `json:"profile"`
	StepKey   *string `json:"step_key"`
	Status    string  `json:"status"`
	Outcome   *string `json:"outcome"`
	Summary   *string `json:"summary"`
	Error     *string `json:"error"`
	Metadata  any     `json:"metadata"`
	WorkerPID any     `json:"worker_pid"`
	StartedAt int64   `json:"started_at"`
	EndedAt   *int64  `json:"ended_at"`
}

// ShowTaskOpts are hermes kanban show filters.
type ShowTaskOpts struct {
	JSON      bool
	StateType string
	StateName string
	Now       int64 // 0 = time.Now(); used for show diagnostics
}

// ValidateRunState returns the official paired --state-type/--state-name error, or "".
func ValidateRunState(stateType, stateName string) string {
	st := strings.TrimSpace(stateType)
	sn := strings.TrimSpace(stateName)
	if (st == "") != (sn == "") {
		return "kanban show: pass both --state-type and --state-name, or omit both"
	}
	if st != "" && st != "status" && st != "outcome" {
		return "kanban show: --state-type must be status or outcome"
	}
	return ""
}

// GetTaskShow loads one task and related tables from the current board DB.
// Read-only; missing DB/task → (nil, false). Never creates schema or runs recompute_ready.
// When !JSON, also loads task_graph_context and compute_task_diagnostics for the
// text Diagnostics section (official show order).
func GetTaskShow(taskID string, opts ShowTaskOpts) (*TaskShow, bool) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, false
	}
	db, ok := openCurrentBoardRO()
	if !ok {
		return nil, false
	}
	defer db.Close()
	return ShowOnBoard(db, taskID, opts)
}

func ShowOnBoard(db *sql.DB, taskID string, opts ShowTaskOpts) (*TaskShow, bool) {
	t, ok := getTask(db, taskID)
	if !ok {
		return nil, false
	}
	out := &TaskShow{
		Task:     t,
		Parents:  linkedIDs(db, "parent_id", "child_id", taskID),
		Children: linkedIDs(db, "child_id", "parent_id", taskID),
		Comments: listComments(db, taskID),
		Events:   listEvents(db, taskID),
		Runs:     listRuns(db, taskID, strings.TrimSpace(opts.StateType), strings.TrimSpace(opts.StateName)),
	}
	if out.Parents == nil {
		out.Parents = []string{}
	}
	if out.Children == nil {
		out.Children = []string{}
	}
	if out.Comments == nil {
		out.Comments = []ShowComment{}
	}
	if out.Events == nil {
		out.Events = []ShowEvent{}
	}
	if out.Runs == nil {
		out.Runs = []ShowRun{}
	}
	out.LatestSummary = latestSummary(db, taskID)
	if !opts.JSON {
		g := graphContext(db, taskID)
		dt, ok := getDiagTask(db, taskID)
		if !ok {
			dt = DiagTask{Task: t}
		}
		now := opts.Now
		if now == 0 {
			now = time.Now().Unix()
		}
		cfg := RuntimeDiagConfig()
		out.Diagnostics = ComputeTaskDiagnostics(dt, out.Events, out.Runs, now, cfg, &g)
	}
	return out, true
}

func openCurrentBoardRO() (*sql.DB, bool) {
	path := DBPath(CurrentBoard())
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, false
	}
	db, err := sql.Open("sqlite", "file:"+abs+"?mode=ro")
	if err != nil {
		return nil, false
	}
	return db, true
}

func getTask(db *sql.DB, id string) (Task, bool) {
	row := db.QueryRow(`SELECT id, title, body, assignee, status, priority, tenant, workspace_kind, workspace_path, branch_name, project_id, created_by, created_at, started_at, completed_at, result, skills, max_runtime_seconds, max_retries, model_override, provider_override, session_id, workflow_template_id, current_step_key, completion_contract, last_failure_error FROM tasks WHERE id = ?`, id)
	t, err := scanTaskRow(row)
	if err != nil {
		return Task{}, false
	}
	return t, true
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTaskRow(row rowScanner) (Task, error) {
	var t Task
	var body, assignee, tenant, wsp, branch, project, createdBy, result, skills, model, provider, session, wtid, step, contract, lastFail sql.NullString
	var createdAt, startedAt, completedAt sql.NullInt64
	var maxRuntime, maxRetries sql.NullInt64
	err := row.Scan(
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

func linkedIDs(db *sql.DB, want, where, taskID string) []string {
	rows, err := db.Query(fmt.Sprintf("SELECT %s FROM task_links WHERE %s = ? ORDER BY %s", want, where, want), taskID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && id != "" {
			out = append(out, id)
		}
	}
	return out
}

func listComments(db *sql.DB, taskID string) []ShowComment {
	rows, err := db.Query(`SELECT author, body, created_at FROM task_comments WHERE task_id = ? ORDER BY created_at ASC`, taskID)
	if err != nil {
		return []ShowComment{}
	}
	defer rows.Close()
	out := []ShowComment{}
	for rows.Next() {
		var c ShowComment
		var created sql.NullInt64
		if rows.Scan(&c.Author, &c.Body, &created) != nil {
			continue
		}
		c.CreatedAt = nullInt(created)
		out = append(out, c)
	}
	return out
}

func listEvents(db *sql.DB, taskID string) []ShowEvent {
	rows, err := db.Query(`SELECT kind, payload, created_at, run_id FROM task_events WHERE task_id = ? ORDER BY created_at ASC, id ASC`, taskID)
	if err != nil {
		return []ShowEvent{}
	}
	defer rows.Close()
	out := []ShowEvent{}
	for rows.Next() {
		var e ShowEvent
		var payload sql.NullString
		var created sql.NullInt64
		var runID sql.NullInt64
		if rows.Scan(&e.Kind, &payload, &created, &runID) != nil {
			continue
		}
		e.CreatedAt = nullInt(created)
		if payload.Valid && payload.String != "" {
			var v any
			if json.Unmarshal([]byte(payload.String), &v) == nil {
				e.Payload = v
			} else {
				e.Payload = payload.String
			}
		}
		if runID.Valid {
			e.RunID = runID.Int64
		}
		out = append(out, e)
	}
	return out
}

func listRuns(db *sql.DB, taskID, stateType, stateName string) []ShowRun {
	q := `SELECT id, profile, step_key, status, outcome, summary, error, metadata, worker_pid, started_at, ended_at FROM task_runs WHERE task_id = ?`
	args := []any{taskID}
	if stateType != "" && stateName != "" {
		if stateType != "status" && stateType != "outcome" {
			return []ShowRun{}
		}
		q += " AND " + stateType + " = ?"
		args = append(args, stateName)
	}
	q += " ORDER BY started_at ASC, id ASC"
	rows, err := db.Query(q, args...)
	if err != nil {
		return []ShowRun{}
	}
	defer rows.Close()
	out := []ShowRun{}
	for rows.Next() {
		var r ShowRun
		var profile, step, outcome, summary, errStr, meta sql.NullString
		var worker sql.NullInt64
		var ended sql.NullInt64
		if rows.Scan(&r.ID, &profile, &step, &r.Status, &outcome, &summary, &errStr, &meta, &worker, &r.StartedAt, &ended) != nil {
			continue
		}
		r.Profile = nullStr(profile)
		r.StepKey = nullStr(step)
		r.Outcome = nullStr(outcome)
		r.Summary = nullStr(summary)
		r.Error = nullStr(errStr)
		if meta.Valid && meta.String != "" {
			var v any
			if json.Unmarshal([]byte(meta.String), &v) == nil {
				r.Metadata = v
			}
		}
		if worker.Valid {
			r.WorkerPID = worker.Int64
		}
		r.EndedAt = nullInt(ended)
		out = append(out, r)
	}
	return out
}

func latestSummary(db *sql.DB, taskID string) *string {
	row := db.QueryRow(`SELECT summary FROM task_runs WHERE task_id = ? AND summary IS NOT NULL AND summary != '' ORDER BY COALESCE(ended_at, started_at) DESC, id DESC LIMIT 1`, taskID)
	var s string
	if row.Scan(&s) != nil || s == "" {
		return nil
	}
	return &s
}

// FormatTaskShowNotFound is official stderr typography for missing tasks.
func FormatTaskShowNotFound(id string) string {
	return fmt.Sprintf("no such task: %s\n", id)
}

// FormatTaskShow is official non-TTY `hermes kanban show <id>` typography.
// Reads fixture `$HERMES_HOME` kanban.failure_limit for the max-retries line when
// task.max_retries is unset (P11s). Includes Diagnostics section when present (P11t).
func FormatTaskShow(s TaskShow) string {
	t := s.Task
	var b strings.Builder
	fmt.Fprintf(&b, "Task %s: %s\n", t.ID, t.Title)
	showField(&b, "status", t.Status)
	assignee := "-"
	if t.Assignee != nil && *t.Assignee != "" {
		assignee = *t.Assignee
	}
	showField(&b, "assignee", assignee)
	if t.Tenant != nil && *t.Tenant != "" {
		showField(&b, "tenant", *t.Tenant)
	}
	ws := t.WorkspaceKind
	if t.WorkspacePath != nil && *t.WorkspacePath != "" {
		ws += " @ " + *t.WorkspacePath
	}
	showField(&b, "workspace", ws)
	if t.BranchName != nil && *t.BranchName != "" {
		showField(&b, "branch", *t.BranchName)
	}
	if len(t.Skills) > 0 {
		showField(&b, "skills", strings.Join(t.Skills, ", "))
	}
	if t.ModelOverride != nil && *t.ModelOverride != "" {
		model := *t.ModelOverride
		if t.ProviderOverride != nil && *t.ProviderOverride != "" {
			model += " (provider: " + *t.ProviderOverride + ")"
		}
		showField(&b, "model", model)
	}
	b.WriteString(MaxRetriesShowLine(t.MaxRetries, LoadKanbanFailureLimit()))
	createdBy := "-"
	if t.CreatedBy != nil && *t.CreatedBy != "" {
		createdBy = *t.CreatedBy
	}
	showField(&b, "created", fmt.Sprintf("%s by %s", fmtTS(t.CreatedAt), createdBy))
	if len(s.Diagnostics) > 0 {
		fmt.Fprintf(&b, "\n  Diagnostics (%d):\n", len(s.Diagnostics))
		printDiagnostics(&b, s.Diagnostics, "    ", false)
	}
	if t.StartedAt != nil {
		showField(&b, "started", fmtTS(t.StartedAt))
	}
	if t.CompletedAt != nil {
		showField(&b, "completed", fmtTS(t.CompletedAt))
	}
	if len(s.Parents) > 0 {
		showField(&b, "parents", strings.Join(s.Parents, ", "))
	}
	if len(s.Children) > 0 {
		showField(&b, "children", strings.Join(s.Children, ", "))
	}
	if t.Body != nil && *t.Body != "" {
		b.WriteString("\nBody:\n")
		b.WriteString(*t.Body)
		b.WriteByte('\n')
	}
	if t.Result != nil && *t.Result != "" {
		b.WriteString("\nResult:\n")
		b.WriteString(*t.Result)
		b.WriteByte('\n')
	} else if s.LatestSummary != nil && *s.LatestSummary != "" {
		b.WriteString("\nLatest summary:\n")
		b.WriteString(*s.LatestSummary)
		b.WriteByte('\n')
	}
	if len(s.Comments) > 0 {
		fmt.Fprintf(&b, "\nComments (%d):\n", len(s.Comments))
		for _, c := range s.Comments {
			fmt.Fprintf(&b, "  [%s] %s: %s\n", fmtTS(c.CreatedAt), c.Author, c.Body)
		}
	}
	if len(s.Events) > 0 {
		events := s.Events
		if len(events) > 20 {
			events = events[len(events)-20:]
		}
		fmt.Fprintf(&b, "\nEvents (%d):\n", len(s.Events))
		for _, e := range events {
			run := ""
			if e.RunID != nil {
				run = fmt.Sprintf(" [run %v]", e.RunID)
			}
			payload := ""
			if e.Payload != nil {
				// Official uses Python dict repr; we emit compact JSON (D144).
				if raw, err := json.Marshal(e.Payload); err == nil {
					payload = " " + string(raw)
				} else {
					payload = fmt.Sprintf(" %v", e.Payload)
				}
			}
			fmt.Fprintf(&b, "  [%s]%s %s%s\n", fmtTS(e.CreatedAt), run, e.Kind, payload)
		}
	}
	if len(s.Runs) > 0 {
		fmt.Fprintf(&b, "\nRuns (%d):\n", len(s.Runs))
		for _, r := range s.Runs {
			el := "active"
			if r.EndedAt != nil {
				elapsed := *r.EndedAt - r.StartedAt
				if elapsed < 0 {
					elapsed = 0
				}
				el = fmt.Sprintf("%ds", elapsed)
			}
			outcome := r.Status
			if r.Outcome != nil && *r.Outcome != "" {
				outcome = *r.Outcome
			} else if outcome == "" {
				outcome = "active"
			}
			prof := "-"
			if r.Profile != nil && *r.Profile != "" {
				prof = *r.Profile
			}
			fmt.Fprintf(&b, "  #%-3d %-12s @%s  %s  %s\n", r.ID, outcome, prof, el, fmtTS(&r.StartedAt))
			if r.Summary != nil && *r.Summary != "" {
				line := strings.SplitN(*r.Summary, "\n", 2)[0]
				if len(line) > 160 {
					line = line[:160]
				}
				fmt.Fprintf(&b, "        → %s\n", line)
			}
			if r.Error != nil && *r.Error != "" {
				line := strings.SplitN(*r.Error, "\n", 2)[0]
				if len(line) > 160 {
					line = line[:160]
				}
				fmt.Fprintf(&b, "        ! %s\n", line)
			}
		}
	}
	return b.String()
}

// FormatTaskShowJSON is official --json show body.
func FormatTaskShowJSON(s TaskShow) string {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "{}\n"
	}
	return string(b) + "\n"
}

func showField(b *strings.Builder, label, value string) {
	// Official: f"  {label + ':':<11}{value}"
	fmt.Fprintf(b, "  %-11s%s\n", label+":", value)
}

func fmtTS(ts *int64) string {
	if ts == nil {
		return ""
	}
	return time.Unix(*ts, 0).Local().Format("2006-01-02 15:04")
}
