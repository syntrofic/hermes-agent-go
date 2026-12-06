package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban init", cmdKanbanInit)
	Register("kanban create", cmdKanbanCreate)
	Register("kanban assign", cmdKanbanAssign)
	Register("kanban edit", cmdKanbanEdit)
	Register("kanban comment", cmdKanbanComment)
	Register("kanban link", cmdKanbanLink)
	Register("kanban unlink", cmdKanbanUnlink)
}

func cmdKanbanInit(c *Ctx) int {
	path, err := kanban.InitDB("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Kanban DB initialized at %s\n\n", path)
	profiles := kanban.ListProfilesOnDisk()
	if len(profiles) > 0 {
		fmt.Fprintf(c.Stdout, "Discovered %d profile(s) on disk; any of these can be an --assignee:\n", len(profiles))
		for _, name := range profiles {
			fmt.Fprintf(c.Stdout, "  %s\n", name)
		}
	} else {
		fmt.Fprint(c.Stdout, "No profiles found under ~/.hermes/profiles/.\n"+
			"Create one with `hermes -p <name> setup` before assigning tasks.\n")
	}
	fmt.Fprint(c.Stdout, "\nNext step: start the gateway so ready tasks actually get picked up.\n"+
		"  hermes gateway start\n\n"+
		"The gateway hosts an embedded dispatcher that ticks every 60 seconds\n"+
		"by default (config: kanban.dispatch_interval_seconds). Without a\n"+
		"running gateway, tasks stay in 'ready' forever.\n")
	return 0
}

func cmdKanbanCreate(c *Ctx) int {
	body := optStr(c, "body")
	bodyFile := optStr(c, "body_file")
	if body != nil && bodyFile != nil {
		fmt.Fprintln(c.Stderr, "kanban: --body and --body-file are mutually exclusive")
		return 2
	}
	var bodyVal *string
	if body != nil {
		bodyVal = body
	} else if bodyFile != nil {
		var b []byte
		var err error
		if *bodyFile == "-" {
			b, err = io.ReadAll(c.Stdin)
		} else {
			b, err = os.ReadFile(expandUser(*bodyFile))
		}
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: --body-file: %v\n", err)
			return 2
		}
		text := strings.TrimPrefix(string(b), "\ufeff")
		bodyVal = &text
	}
	wsKind, wsPath, err := parseWorkspaceFlag(strArg(c, "workspace"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 2
	}
	branch, err := parseBranchFlag(optStr(c, "branch"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 2
	}
	if branch != nil && (wsKind == nil || *wsKind != "worktree") {
		fmt.Fprintln(c.Stderr, "kanban: --branch is only valid with --workspace worktree")
		return 2
	}
	maxRuntime, err := parseDurationOpt(optStr(c, "max_runtime"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: --max-runtime: %v\n", err)
		return 2
	}
	var maxRetries *int
	if v, ok := c.Args["max_retries"]; ok && v != nil {
		n := intArg(c, "max_retries", 0)
		if n < 1 {
			fmt.Fprintf(c.Stderr, "kanban: --max-retries must be >= 1 (got %d); use 1 to trip on the first failure.\n", n)
			return 2
		}
		maxRetries = &n
	}
	createdBy := strArg(c, "created_by")
	if createdBy == "" {
		createdBy = "user"
	}
	initial := strArg(c, "initial_status")
	if initial == "" {
		initial = "running"
	}
	var assignee *string
	if s := strArg(c, "assignee"); s != "" {
		assignee = &s
	}
	var tenant *string
	if s := strArg(c, "tenant"); s != "" {
		tenant = &s
	}
	var idem *string
	if s := strArg(c, "idempotency_key"); s != "" {
		idem = &s
	}
	var project *string
	if s := strArg(c, "project"); s != "" {
		project = &s
	}
	var modelOv, provOv, contract *string
	if s := strArg(c, "model_override"); s != "" {
		modelOv = &s
	}
	if s := strArg(c, "provider_override"); s != "" {
		provOv = &s
	}
	if s := strArg(c, "completion_contract"); s != "" {
		contract = &s
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	opts := kanban.CreateOpts{
		Title: strArg(c, "title"), Body: bodyVal, Assignee: assignee, CreatedBy: &createdBy,
		WorkspaceKind: wsKind, WorkspacePath: wsPath, BranchName: branch, ProjectID: project,
		Tenant: tenant, Priority: intArg(c, "priority", 0), Parents: listArgStrings(c, "parent"),
		Triage: boolArg(c, "triage"), IdempotencyKey: idem, MaxRuntimeSeconds: maxRuntime,
		Skills: listArgStrings(c, "skills"), MaxRetries: maxRetries, ModelOverride: modelOv,
		ProviderOverride: provOv, GoalMode: boolArg(c, "goal_mode"),
		CompletionContract: contract, InitialStatus: initial,
	}
	if v, ok := c.Args["goal_max_turns"]; ok && v != nil {
		n := intArg(c, "goal_max_turns", 0)
		opts.GoalMaxTurns = &n
	}
	id, err := kanban.CreateTask(db, opts)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	task, ok := kanban.GetTask(db, id)
	if !ok {
		fmt.Fprintf(c.Stderr, "kanban: created %s but could not reload\n", id)
		return 1
	}
	if boolArg(c, "json") {
		printTaskJSON(c.Stdout, task)
		return 0
	}
	as := "-"
	if task.Assignee != nil && *task.Assignee != "" {
		as = *task.Assignee
	}
	fmt.Fprintf(c.Stdout, "Created %s  (%s, assignee=%s)\n", id, task.Status, as)
	if task.Status == "ready" && task.Assignee != nil && *task.Assignee != "" {
		if running, msg := checkDispatcherPresence(); !running && msg != "" {
			fmt.Fprintf(c.Stderr, "\n⚠  %s\n", msg)
		}
	}
	return 0
}

func printTaskJSON(w io.Writer, t kanban.Task) {
	skills := t.Skills
	if skills == nil {
		skills = []string{}
	}
	// Official _TASK_DICT_FIELDS order (kanban_output._task_to_dict).
	type row struct {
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
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(row{
		ID: t.ID, Title: t.Title, Body: t.Body, Assignee: t.Assignee, Status: t.Status,
		Priority: t.Priority, Tenant: t.Tenant, WorkspaceKind: t.WorkspaceKind, WorkspacePath: t.WorkspacePath,
		BranchName: t.BranchName, ProjectID: t.ProjectID, CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt,
		StartedAt: t.StartedAt, CompletedAt: t.CompletedAt, Result: t.Result, Skills: skills,
		MaxRuntimeSeconds: t.MaxRuntimeSeconds, MaxRetries: t.MaxRetries, ModelOverride: t.ModelOverride,
		ProviderOverride: t.ProviderOverride, SessionID: t.SessionID, WorkflowTemplateID: t.WorkflowTemplateID,
		CurrentStepKey: t.CurrentStepKey, CompletionContract: t.CompletionContract, LastFailureError: t.LastFailureError,
	})
}

func cmdKanbanAssign(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	raw := strArg(c, "profile")
	var profile *string
	if strings.ToLower(raw) == "none" || raw == "-" || strings.ToLower(raw) == "null" {
		profile = nil
	} else {
		profile = &raw
	}
	ok, err := kanban.AssignTask(db, strArg(c, "task_id"), profile)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(c.Stderr, "no such task: %s\n", strArg(c, "task_id"))
		return 1
	}
	label := "(unassigned)"
	if profile != nil {
		label = *profile
	}
	fmt.Fprintf(c.Stdout, "Assigned %s to %s\n", strArg(c, "task_id"), label)
	return 0
}

func cmdKanbanEdit(c *Ctx) int {
	title, body := optStr(c, "title"), optStr(c, "body")
	result, summary := optStr(c, "result"), optStr(c, "summary")
	rawMeta := optStr(c, "metadata")
	var priority *int
	if v, ok := c.Args["priority"]; ok && v != nil {
		n := intArg(c, "priority", 0)
		priority = &n
	}
	if result == nil && (summary != nil || rawMeta != nil) {
		fmt.Fprintln(c.Stderr, "kanban edit: --summary and --metadata require --result")
		return 2
	}
	if title == nil && body == nil && priority == nil && result == nil {
		fmt.Fprintln(c.Stderr, "kanban edit: provide --title, --body, --priority, or --result")
		return 2
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	ok, err := kanban.EditTask(db, strArg(c, "task_id"), kanban.EditTaskOpts{
		Title: title, Body: body, Priority: priority, Result: result,
	})
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(c.Stderr, "cannot edit %s (unknown id, or --result used on a task that is not done)\n", strArg(c, "task_id"))
		return 1
	}
	fmt.Fprintf(c.Stdout, "Edited %s\n", strArg(c, "task_id"))
	return 0
}

func cmdKanbanComment(c *Ctx) int {
	parts := listArgStrings(c, "text")
	body := strings.TrimSpace(strings.Join(parts, " "))
	if v, ok := c.Args["max_len"]; ok && v != nil {
		n := intArg(c, "max_len", 0)
		if n < 1 {
			fmt.Fprintln(c.Stderr, "kanban: --max-len must be positive")
			return 2
		}
		if len(body) > n {
			suffix := fmt.Sprintf("\n\n[trimmed to %d chars by --max-len]", n)
			keep := n - len(suffix)
			if keep < 0 {
				keep = 0
			}
			body = strings.TrimRight(body[:keep], " \t\n\r") + suffix
		}
	}
	author := strArg(c, "author")
	if author == "" {
		author = kanban.ProfileAuthor()
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	if _, err := kanban.AddComment(db, strArg(c, "task_id"), author, body); err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Comment added to %s\n", strArg(c, "task_id"))
	return 0
}

func cmdKanbanLink(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	parent, child := strArg(c, "parent_id"), strArg(c, "child_id")
	gated, err := kanban.LinkTasks(db, parent, child)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Linked %s -> %s\n", parent, child)
	if gated {
		fmt.Fprintf(c.Stdout, "Note: %s was ready and is now todo — parent %s is not done yet. The ready -> running claim re-checks parents, so the child only runs after the parent completes; use `hermes kanban unlink %s %s` to run it now.\n",
			child, parent, parent, child)
	}
	return 0
}

func cmdKanbanUnlink(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	parent, child := strArg(c, "parent_id"), strArg(c, "child_id")
	ok, err := kanban.UnlinkTasks(db, parent, child)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(c.Stderr, "No such link: %s -> %s\n", parent, child)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Unlinked %s -> %s\n", parent, child)
	return 0
}

func parseWorkspaceFlag(value string) (*string, *string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil, nil
	}
	if value == "scratch" || value == "worktree" {
		v := value
		return &v, nil, nil
	}
	for _, prefix := range []struct{ p, kind string }{{"dir:", "dir"}, {"worktree:", "worktree"}} {
		if strings.HasPrefix(value, prefix.p) {
			path := strings.TrimSpace(value[len(prefix.p):])
			if path == "" {
				return nil, nil, fmt.Errorf("--workspace %s requires a path after the colon", prefix.p)
			}
			kind := prefix.kind
			exp := expandUser(path)
			return &kind, &exp, nil
		}
	}
	return nil, nil, fmt.Errorf("unknown --workspace value %s: use scratch, worktree, worktree:<path>, or dir:<path>", kanban.PyRepr(value))
}

func parseBranchFlag(v *string) (*string, error) {
	if v == nil {
		return nil, nil
	}
	branch := strings.TrimSpace(*v)
	if branch == "" {
		return nil, fmt.Errorf("--branch requires a non-empty name")
	}
	if strings.HasPrefix(branch, "-") {
		return nil, fmt.Errorf("--branch must not start with '-'")
	}
	if strings.ContainsAny(branch, " \t\n\r") {
		return nil, fmt.Errorf("--branch must not contain whitespace")
	}
	return &branch, nil
}

func parseDurationOpt(v *string) (*int, error) {
	if v == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return nil, nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		return &n, nil
	}
	units := map[byte]int{'s': 1, 'm': 60, 'h': 3600, 'd': 86400}
	if len(s) < 2 {
		return nil, fmt.Errorf("malformed duration %s (expected 30s, 5m, 2h, 1d, or a number)", kanban.PyRepr(*v))
	}
	u := s[len(s)-1]
	mult, ok := units[u]
	if !ok {
		return nil, fmt.Errorf("malformed duration %s (expected 30s, 5m, 2h, 1d, or a number)", kanban.PyRepr(*v))
	}
	f, err := strconv.ParseFloat(s[:len(s)-1], 64)
	if err != nil {
		return nil, fmt.Errorf("malformed duration %s", kanban.PyRepr(*v))
	}
	n := int(f * float64(mult))
	return &n, nil
}

// checkDispatcherPresence is official _check_dispatcher_presence (simplified: no live gateway → warn).
func checkDispatcherPresence() (bool, string) {
	return false, "No gateway is running — the task will sit in 'ready' until you start it. Run:\n" +
		"    hermes gateway start\n" +
		"The gateway hosts an embedded dispatcher (tick interval 60s by default); your task will be picked up on the next tick after the gateway comes up."
}
