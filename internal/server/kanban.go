package server

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

const kanbanAPI = "/api/plugins/kanban"

type kbRow = map[string]any

type kanbanRequest struct {
	w         http.ResponseWriter
	r         *http.Request
	db        *sql.DB
	board, id string
}

func kanbanEnabled() bool {
	sel, err := plugins.ReadSelection(home.Dir())
	_, disabled := sel.Disabled["kanban"]
	return !disabled && (err == nil || os.IsNotExist(err))
}

func kbPathSafe(paths ...string) bool {
	for _, path := range paths {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

func kbBoardSlug(raw string, existing bool) (string, int, string) {
	slug, err := kanban.NormalizeSlug(raw)
	if err != nil {
		return "", 400, err.Error()
	}
	if slug == "" {
		if existing {
			return "", 404, "board '" + raw + "' does not exist"
		}
		slug = kanban.CurrentBoard()
	}
	if slug, err = kanban.RequireSlug(slug); err != nil {
		return "", 400, err.Error()
	}
	if !kbPathSafe(filepath.Join(kanban.Home(), "kanban"), kanban.BoardsRoot(), kanban.BoardDir(slug), kanban.MetadataPath(slug), kanban.DBPath(slug)) {
		return "", 400, "board path is unavailable"
	}
	if slug != kanban.DefaultBoard {
		if !kanban.BoardExists(slug) {
			return "", 404, "board '" + slug + "' does not exist"
		}
		if kanban.ReadMetadata(slug).Archived {
			return "", 404, "board '" + slug + "' is archived"
		}
	}
	return slug, 0, ""
}

func (s *Server) kanbanHandler(open bool, fn func(*kanbanRequest)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.requireToken(w, r) {
			return
		}
		if !kanbanEnabled() {
			dashboardFailure(w, 404, "Plugin not found")
			return
		}
		k := &kanbanRequest{w: w, r: r, id: r.PathValue("task_id")}
		if open {
			slug, status, msg := kbBoardSlug(r.URL.Query().Get("board"), false)
			if status != 0 {
				k.fail(status, msg)
				return
			}
			db, _, err := kanban.OpenRW(slug)
			if err != nil {
				k.fail(500, err.Error())
				return
			}
			defer db.Close()
			k.db, k.board = db, slug
		}
		fn(k)
	}
}

func (k *kanbanRequest) fail(status int, msg string) { dashboardFailure(k.w, status, msg) }
func (k *kanbanRequest) send(value any)              { writeJSON(k.w, 200, value) }
func (k *kanbanRequest) result(value any, err error) {
	if err != nil {
		k.fail(500, err.Error())
		return
	}
	k.send(value)
}
func (k *kanbanRequest) decode(body any) bool { return dashboardJSON(k.w, k.r, body) }
func (k *kanbanRequest) taskExists() bool {
	if _, ok := kanban.GetTask(k.db, k.id); !ok {
		k.fail(404, "task "+k.id+" not found")
		return false
	}
	return true
}

func (k *kanbanRequest) boardRead() {
	q := k.r.URL.Query()
	k.result(kanban.DashboardBoard(k.db, q.Get("tenant"), q.Get("workflow_template_id"), q.Get("current_step_key"), parseOfficialBool(q.Get("include_archived"))))
}
func (k *kanbanRequest) diagnostics() {
	value, err := kanban.DashboardDiagnostics(k.db, k.r.URL.Query().Get("severity"))
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	k.send(value)
}
func (k *kanbanRequest) stats() { k.result(kanban.ComputeBoardStats(k.db)) }
func (k *kanbanRequest) assignees() {
	list, err := kanban.KnownAssignees(k.db)
	if list == nil {
		list = []kanban.AssigneeEntry{}
	}
	k.result(kbRow{"assignees": list}, err)
}
func (k *kanbanRequest) taskRead() {
	q := k.r.URL.Query()
	if q.Has("run_state_type") != q.Has("run_state_name") {
		k.fail(400, "run_state_type and run_state_name must be passed together or omitted")
		return
	}
	state := q.Get("run_state_type")
	if q.Has("run_state_type") && state != "status" && state != "outcome" {
		k.fail(400, "run_state_type must be 'status' or 'outcome'")
		return
	}
	task, err := kanban.DashboardTaskDetail(k.db, k.id, state, q.Get("run_state_name"))
	if task == nil && err == nil {
		k.fail(404, "task "+k.id+" not found")
		return
	}
	k.result(task, err)
}
func (k *kanbanRequest) taskCreate() {
	var body struct {
		Title                  *string
		Body, Assignee, Tenant *string
		Priority               int
		WorkspaceKind          *string `json:"workspace_kind"`
		WorkspacePath          *string `json:"workspace_path"`
		Parents                []string
		Triage                 bool
		IdempotencyKey         *string `json:"idempotency_key"`
		MaxRuntimeSeconds      *int    `json:"max_runtime_seconds"`
		Skills                 []string
		GoalMode               bool    `json:"goal_mode"`
		GoalMaxTurns           *int    `json:"goal_max_turns"`
		ModelOverride          *string `json:"model_override"`
		ProviderOverride       *string `json:"provider_override"`
		ReasoningEffort        *string `json:"reasoning_effort"`
		ProjectID              *string `json:"project_id"`
	}
	if !k.decode(&body) {
		return
	}
	if body.Title == nil {
		k.fail(422, "title is required")
		return
	}
	by := "dashboard"
	id, err := kanban.CreateTask(k.db, kanban.CreateOpts{Board: k.board, Title: *body.Title, Body: body.Body, Assignee: body.Assignee, CreatedBy: &by, WorkspaceKind: body.WorkspaceKind, WorkspacePath: body.WorkspacePath, Tenant: body.Tenant, Priority: body.Priority, Parents: body.Parents, Triage: body.Triage, IdempotencyKey: body.IdempotencyKey, MaxRuntimeSeconds: body.MaxRuntimeSeconds, Skills: body.Skills, GoalMode: body.GoalMode, GoalMaxTurns: body.GoalMaxTurns, ModelOverride: body.ModelOverride, ProviderOverride: body.ProviderOverride, ReasoningEffort: body.ReasoningEffort, ProjectID: body.ProjectID})
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	task, err := kanban.DashboardTask(k.db, id, false)
	out := kbRow{"task": task}
	if task["status"] == "ready" && task["assignee"] != nil && !gateway.ProbeHome(home.Dir()).Running {
		out["warning"] = "No gateway is running — the task will sit in 'ready' until you start it. Run:\n    hermes gateway start\nThe gateway hosts an embedded dispatcher (tick interval 60s by default); your task will be picked up on the next tick after the gateway comes up."
	}
	k.result(out, err)
}
func (k *kanbanRequest) taskDelete() {
	ok, err := kanban.DashboardDeleteTask(k.db, k.id)
	if !ok && err == nil {
		k.fail(404, "task "+k.id+" not found")
		return
	}
	k.result(kbRow{"deleted": ok, "task_id": k.id}, err)
}
func (k *kanbanRequest) comment() {
	var body struct {
		Body   *string
		Author string
	}
	if !k.decode(&body) {
		return
	}
	if body.Body == nil {
		k.fail(422, "body is required")
		return
	}
	if strings.TrimSpace(*body.Body) == "" {
		k.fail(400, "body is required")
		return
	}
	if !k.taskExists() {
		return
	}
	if body.Author == "" {
		body.Author = "dashboard"
	}
	_, err := kanban.AddComment(k.db, k.id, body.Author, *body.Body)
	k.result(kbRow{"ok": true}, err)
}
func (k *kanbanRequest) link() {
	var body struct {
		Parent string `json:"parent_id"`
		Child  string `json:"child_id"`
	}
	if k.r.Method == "DELETE" {
		q := k.r.URL.Query()
		if !q.Has("parent_id") || !q.Has("child_id") {
			k.fail(422, "parent_id and child_id are required")
			return
		}
		ok, err := kanban.UnlinkTasks(k.db, q.Get("parent_id"), q.Get("child_id"))
		k.result(kbRow{"ok": ok}, err)
		return
	}
	if !k.decode(&body) {
		return
	}
	if body.Parent == "" || body.Child == "" {
		k.fail(422, "parent_id and child_id are required")
		return
	}
	gated, err := kanban.LinkTasks(k.db, body.Parent, body.Child)
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	k.send(kbRow{"ok": true, "gated": gated})
}
func (k *kanbanRequest) dispatch() {
	maxN, ok := profileQueryInt(k.w, k.r, "max", 8)
	if !ok {
		return
	}
	k.result(kanban.DispatchOnce(k.db, kanban.DispatchOnceOpts{Board: k.board, DryRun: parseOfficialBool(k.r.URL.Query().Get("dry_run")), MaxSpawn: &maxN}))
}
func (k *kanbanRequest) reclaim() {
	var b struct{ Reason *string }
	if !k.decode(&b) {
		return
	}
	ok, err := kanban.ReclaimTask(k.db, k.id, b.Reason)
	if !ok && err == nil {
		k.fail(409, fmt.Sprintf("cannot reclaim %s: not in a claimable state (not running, or unknown id)", k.id))
		return
	}
	k.result(kbRow{"ok": ok, "task_id": k.id}, err)
}
func (k *kanbanRequest) reassign() {
	var b struct {
		Reason, Profile *string
		Reclaim         bool `json:"reclaim_first"`
	}
	if !k.decode(&b) {
		return
	}
	if b.Profile != nil && *b.Profile == "" {
		b.Profile = nil
	}
	ok, err := kanban.ReassignTask(k.db, k.id, b.Profile, b.Reclaim, b.Reason)
	if !ok && err == nil {
		k.fail(409, fmt.Sprintf("cannot reassign %s: unknown id, or still running (pass reclaim_first=true to release the claim first)", k.id))
		return
	}
	k.result(kbRow{"ok": ok, "task_id": k.id, "assignee": b.Profile}, err)
}
func (k *kanbanRequest) activeWorkers() {
	rows, err := k.db.Query(`SELECT r.id,r.task_id,t.title,t.status,t.assignee,r.profile,r.worker_pid,r.started_at,r.claim_lock,r.claim_expires,r.last_heartbeat_at,r.max_runtime_seconds
 FROM task_runs r JOIN tasks t ON t.id=r.task_id WHERE r.ended_at IS NULL AND r.worker_pid IS NOT NULL AND t.status='running' ORDER BY r.started_at`)
	if err != nil {
		k.fail(500, err.Error())
		return
	}
	defer rows.Close()
	workers := []kbRow{}
	names := strings.Fields("run_id task_id task_title task_status task_assignee profile worker_pid started_at claim_lock claim_expires last_heartbeat_at max_runtime_seconds")
	for rows.Next() {
		info := kbRow{}
		vals := make([]any, len(names))
		ptrs := make([]any, len(names))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			k.fail(500, err.Error())
			return
		}
		for i, v := range vals {
			info[names[i]] = v
		}
		workers = append(workers, info)
	}
	k.result(kbRow{"workers": workers, "count": len(workers), "checked_at": time.Now().Unix()}, rows.Err())
}
