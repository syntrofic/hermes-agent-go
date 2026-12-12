package tools

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	kb "github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// boardCall holds identity and board state for just one request. Never switch
// the global board or accept a caller-supplied author, claim lock or run ID.
type boardCall struct {
	name, id, owned, attachments string
	run                          *int64
	args                         map[string]any
	db                           *sql.DB
}

func boardError(msg string) string           { return officialJSON(map[string]any{"error": msg}) }
func (c *boardCall) failed(err error) string { return boardError(c.name + ": " + err.Error()) }
func (c *boardCall) str(key string) string   { return argString(c.args, key, "") }
func optBoardText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
func (c *boardCall) ok(fields map[string]any) string {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["ok"] = true
	if c.id != "" {
		fields["task_id"] = c.id
	}
	return officialJSON(fields)
}

func kanbanTool(name string, args map[string]any, env Env) string {
	schema, err := RegistryFunction(name)
	if err != nil || !nameIn(name, env.ValidNames) {
		return InvalidNameResult(name, env.ValidNames)
	}
	params, _ := schema["parameters"].(map[string]any)
	props, _ := params["properties"].(map[string]any)
	var unknown, valid []string
	for k := range args {
		if _, ok := props[k]; ok {
			continue
		}
		if name == "kanban_create" && (k == "project_id" || k == "session_id") || name == "kanban_attach_url" && k == "title" {
			continue
		}
		unknown = append(unknown, k)
	}
	if len(unknown) > 0 {
		for k := range props {
			valid = append(valid, k)
		}
		sort.Strings(valid)
		sort.Strings(unknown)
		return boardError(fmt.Sprintf("%s: unknown parameter(s): %s. Valid parameters: %s. Nothing changed.", name, strings.Join(unknown, ", "), strings.Join(valid, ", ")))
	}
	child := env.DelegateDepth > 0 || os.Getenv("HERMES_DELEGATED_CHILD_CONTEXT") != ""
	inherited := strings.TrimSpace(os.Getenv("HERMES_KANBAN_TASK"))
	c := boardCall{name: name, args: args}
	if !child && !env.NonDispatcher {
		c.owned = inherited
	}
	if child && name != "kanban_show" && name != "kanban_attachments" {
		return boardError(name + " refused: delegate_task child agents are not Kanban run owners. Return findings to the parent agent; the dispatcher worker or an explicitly configured Kanban orchestrator must perform board mutations.")
	}
	if inherited != "" && (name == "kanban_list" || name == "kanban_unblock") {
		return boardError(name + " is orchestrator-only; dispatcher-spawned workers must use kanban_complete, kanban_request_review, kanban_request_changes, kanban_block, kanban_heartbeat, or kanban_comment for their assigned task.")
	}
	c.id = strings.TrimSpace(c.str("task_id"))
	switch name {
	case "kanban_list", "kanban_create", "kanban_link":
	case "kanban_comment", "kanban_unblock":
		if c.id == "" {
			if name == "kanban_unblock" {
				return boardError("task_id is required")
			}
			return boardError("task_id is required: comments are per-task and this session has no dispatcher-assigned task to default to. Discover task ids with kanban_list, or pass the task id you mean.")
		}
	default:
		if c.id == "" {
			c.id = c.owned
		}
		if c.id == "" {
			if name == "kanban_show" {
				return officialJSON(map[string]any{"current_task": nil, "hint": "No dispatcher-assigned task in this session, so there is no task to show by default. Call kanban_list to see task ids on the board, then kanban_show(task_id=<id>) for full state."})
			}
			if inherited != "" {
				return boardError("task_id is required: this session does not own the inherited HERMES_KANBAN_TASK, so it is not a valid default. Pass an explicit task_id.")
			}
			return boardError("task_id is required: this session has no dispatcher-assigned task to default to. Pass an explicit task_id; discover task ids with kanban_list.")
		}
	}
	if c.id != "" && name != "kanban_show" && name != "kanban_attachments" {
		if inherited == c.id && c.owned == "" {
			return boardError(fmt.Sprintf("refusing to mutate task %s: this run inherited it from the Kanban worker that fired it and does not own it. Report findings in this run's output or file a new card with kanban_create; only the card's own worker may change it.", c.id))
		}
		if c.owned != "" && c.id != c.owned && name != "kanban_comment" {
			return boardError(fmt.Sprintf("worker is scoped to task %s; refusing to mutate %s. Use kanban_comment to hand off information to other tasks, or kanban_create to spawn follow-up work.", c.owned, c.id))
		}
		if c.owned == c.id {
			if run, e := strconv.ParseInt(os.Getenv("HERMES_KANBAN_RUN_ID"), 10, 64); e == nil {
				c.run = &run
			}
			switch name {
			case "kanban_complete", "kanban_block", "kanban_schedule", "kanban_request_changes", "kanban_request_review":
				if c.run == nil {
					return boardError(name + " refused: this worker cannot resolve its HERMES_KANBAN_RUN_ID, so it cannot prove ownership of the card's current run. A stale or unbound worker must not terminate a run a live successor owns. Re-run through the dispatcher so the run id is pinned, or use an orchestrator/CLI path that passes an explicit expected_run_id.")
				}
			}
		}
	}
	board := c.str("board")
	if child {
		board = ""
	}
	c.db, c.attachments, err = kb.OpenToolBoard(board, child || inherited != "")
	if err != nil {
		return c.failed(err)
	}
	defer c.db.Close()
	switch name {
	case "kanban_list":
		return c.list()
	case "kanban_show":
		return c.show()
	case "kanban_create":
		return c.create(env)
	case "kanban_comment":
		if strings.TrimSpace(c.str("body")) == "" {
			return boardError("body is required")
		}
		cid, err := kb.AddComment(c.db, c.id, kb.WorkerAuthor(), redact.Force(c.str("body")))
		if err != nil {
			return c.failed(err)
		}
		return c.ok(map[string]any{"comment_id": cid})
	case "kanban_link":
		p, ch := c.str("parent_id"), c.str("child_id")
		if p == "" || ch == "" {
			return boardError("both parent_id and child_id are required")
		}
		gated, err := kb.LinkTasks(c.db, p, ch)
		if err != nil {
			return c.failed(err)
		}
		out := map[string]any{"parent_id": p, "child_id": ch, "gated": gated}
		if gated {
			out["gated_by"] = p
		}
		return c.ok(out)
	case "kanban_attachments", "kanban_attach", "kanban_attach_url":
		return c.attachment()
	default:
		return c.transition()
	}
}

func (c *boardCall) flag(key string) (bool, string) {
	if c.args[key] == nil {
		return false, ""
	}
	switch strings.ToLower(strings.TrimSpace(c.str(key))) {
	case "false", "0", "no":
		return false, ""
	case "true", "1", "yes":
		return true, ""
	}
	return false, boardError(key + " must be a boolean or 'true'/'false'")
}

func (c *boardCall) taskFields(t kb.Task, summary bool) map[string]any {
	out := map[string]any{"id": t.ID, "title": t.Title, "assignee": t.Assignee, "status": t.Status, "priority": t.Priority, "tenant": t.Tenant, "workspace_kind": t.WorkspaceKind, "workspace_path": t.WorkspacePath, "created_by": t.CreatedBy, "created_at": t.CreatedAt, "started_at": t.StartedAt, "completed_at": t.CompletedAt, "current_run_id": kb.TaskRunID(c.db, t.ID), "model_override": t.ModelOverride, "provider_override": t.ProviderOverride}
	if summary {
		parents, children := kb.TaskRelations(c.db, t.ID)
		out["parents"], out["children"], out["parent_count"], out["child_count"], out["project_id"] = parents, children, len(parents), len(children), t.ProjectID
	} else {
		out["body"], out["result"], out["completion_contract"], out["last_failure_error"] = t.Body, t.Result, t.CompletionContract, t.LastFailureError
	}
	return out
}

func (c *boardCall) list() string {
	archived, msg := c.flag("include_archived")
	if msg != "" {
		return msg
	}
	limit := 50
	if c.args["limit"] != nil {
		var err error
		limit, err = strconv.Atoi(strings.TrimSpace(c.str("limit")))
		if err != nil {
			return boardError("limit must be an integer")
		}
	}
	if limit < 1 {
		return boardError("limit must be >= 1")
	}
	if limit > 200 {
		return boardError("limit must be <= 200")
	}
	promoted, err := kb.RecomputeReady(c.db, kb.DefaultFailureLimit)
	if err != nil {
		return c.failed(err)
	}
	rows, err := kb.ListTasksOnBoard(c.db, kb.ListTaskOpts{Assignee: c.str("assignee"), Status: c.str("status"), Tenant: c.str("tenant"), Archived: archived}, limit+1)
	if err != nil {
		return c.failed(err)
	}
	tasks := make([]map[string]any, 0, len(rows))
	for _, t := range rows[:min(limit, len(rows))] {
		tasks = append(tasks, c.taskFields(t, true))
	}
	var next any
	if len(rows) > limit && limit < 200 {
		next = min(limit*2, 200)
	}
	return officialJSON(map[string]any{"tasks": tasks, "count": len(tasks), "limit": limit, "truncated": len(rows) > limit, "next_limit": next, "promoted": promoted})
}

func (c *boardCall) show() string {
	data, ok := kb.ShowOnBoard(c.db, c.id, kb.ShowTaskOpts{JSON: true})
	if !ok {
		return boardError("task " + c.id + " not found")
	}
	open, err := kb.UnsatisfiedParents(c.db, c.id)
	if err != nil {
		return c.failed(err)
	}
	pending := []map[string]string{}
	for _, pair := range open {
		pending = append(pending, map[string]string{"id": pair[0], "status": pair[1]})
	}
	runs := []map[string]any{}
	for _, r := range data.Runs {
		runs = append(runs, map[string]any{"id": r.ID, "profile": r.Profile, "status": r.Status, "outcome": r.Outcome, "summary": r.Summary, "error": r.Error, "metadata": r.Metadata, "started_at": r.StartedAt, "ended_at": r.EndedAt})
	}
	context, err := kb.BuildWorkerContext(c.db, c.id)
	if err != nil {
		return c.failed(err)
	}
	return officialJSON(map[string]any{"task": c.taskFields(data.Task, false), "parents": data.Parents, "unsatisfied_parents": pending, "children": data.Children, "comments": data.Comments, "events": data.Events[max(0, len(data.Events)-50):], "runs": runs, "worker_context": context})
}

func (c *boardCall) values(key, description string) ([]string, string) {
	switch v := c.args[key].(type) {
	case nil:
		return nil, ""
	case string:
		return []string{v}, ""
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			out = append(out, fmt.Sprint(x))
		}
		return out, ""
	default:
		return nil, boardError(fmt.Sprintf("%s must be a list of %s, got %s", key, description, pyTypeName(v)))
	}
}

func boardSession(home, id string) *string {
	if id == "" || home == "" {
		return nil
	}
	db, err := store.OpenReadOnly(filepath.Join(home, "state.db"))
	if err != nil {
		return nil
	}
	defer db.Close()
	if _, ok, err := db.GetSession(id); err == nil && ok {
		return &id
	}
	return nil
}

func (c *boardCall) create(env Env) string {
	title := strings.TrimSpace(c.str("title"))
	if title == "" {
		return boardError("title is required")
	}
	if c.str("assignee") == "" {
		return boardError("assignee is required — name the profile that should execute this task (the dispatcher will only spawn tasks with an assignee)")
	}
	triage, msg := c.flag("triage")
	if msg != "" {
		return msg
	}
	skills, msg := c.values("skills", "skill names")
	if msg != "" {
		return msg
	}
	goal, msg := c.flag("goal_mode")
	if msg != "" {
		return msg
	}
	if c.str("provider") != "" && c.str("model") == "" {
		return boardError("'provider' requires 'model' to be set as well")
	}
	parents, msg := c.values("parents", "task ids")
	if msg != "" {
		return msg
	}
	project := argString(c.args, "project", c.str("project_id"))
	session := boardSession(env.HermesHome, c.str("session_id"))
	if c.owned != "" {
		if task, ok := kb.GetTask(c.db, c.owned); ok {
			if session == nil {
				session = task.SessionID
			}
			if project == "" && task.ProjectID != nil && c.str("workspace_kind") == "" && c.str("workspace_path") == "" {
				project = *task.ProjectID
			}
		}
	}
	if session == nil {
		session = boardSession(env.HermesHome, os.Getenv("HERMES_SESSION_ID"))
	}
	opts := kb.CreateOpts{Title: redact.Force(title), Body: optBoardText(redact.Force(c.str("body"))), Assignee: optBoardText(c.str("assignee")), CreatedBy: optBoardText(kb.WorkerAuthor()), WorkspaceKind: optBoardText(c.str("workspace_kind")), WorkspacePath: optBoardText(c.str("workspace_path")), ProjectID: optBoardText(project), CreatorTaskID: optBoardText(c.owned), SessionID: session, Parents: parents, Triage: triage, GoalMode: goal, Skills: skills, ModelOverride: optBoardText(c.str("model")), ProviderOverride: optBoardText(c.str("provider")), CompletionContract: optBoardText(c.str("completion_contract")), InitialStatus: c.str("initial_status"), IdempotencyKey: optBoardText(c.str("idempotency_key")), Tenant: optBoardText(argString(c.args, "tenant", os.Getenv("HERMES_TENANT")))}
	for _, key := range []string{"priority", "max_runtime_seconds", "goal_max_turns"} {
		if c.args[key] == nil {
			continue
		}
		n, err := strconv.Atoi(c.str(key))
		if err != nil {
			return boardError(fmt.Sprintf("%s: invalid literal for int() with base 10: '%s'", c.name, c.str(key)))
		}
		switch key {
		case "priority":
			opts.Priority = n
		case "max_runtime_seconds":
			opts.MaxRuntimeSeconds = &n
		case "goal_max_turns":
			opts.GoalMaxTurns = &n
		}
	}
	id, err := kb.CreateTask(c.db, opts)
	if err != nil {
		return c.failed(err)
	}
	c.id = id
	t, ok := kb.GetTask(c.db, id)
	if !ok {
		return boardError("task " + id + " not found")
	}
	out := map[string]any{"status": t.Status, "workspace_kind": t.WorkspaceKind, "workspace_path": t.WorkspacePath, "project_id": t.ProjectID, "gated": false, "subscribed": c.autoSubscribe(env.HermesHome)}
	var payload string
	if c.db.QueryRow("SELECT payload FROM task_events WHERE task_id=? AND kind='dependency_wait' ORDER BY id DESC LIMIT 1", id).Scan(&payload) == nil {
		var details map[string]any
		if json.Unmarshal([]byte(payload), &details) == nil {
			out["gated"], out["gated_by"] = true, details["parent"]
		}
	}
	return c.ok(out)
}
