package server

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

type kbTaskPatch struct {
	IDs                                            []string
	Status, Assignee, Title, Body, Result, Summary *string
	Priority                                       *int
	Metadata                                       map[string]any
	BlockReason                                    *string `json:"block_reason"`
	Model                                          *string `json:"model_override"`
	Provider                                       *string `json:"provider_override"`
	ClearModel                                     bool    `json:"clear_model_override"`
	Reasoning                                      *string `json:"reasoning_effort"`
	ClearReasoning                                 bool    `json:"clear_reasoning_effort"`
	Reclaim                                        bool    `json:"reclaim_first"`
	Archive                                        bool
}

func (k *kanbanRequest) refused(id, status string, bulk bool) string {
	if status == "ready" && !bulk || status == "done" || status == "review" {
		parents, _ := kanban.TaskRelations(k.db, id)
		var blocked []string
		for _, p := range parents {
			t, ok := kanban.GetTask(k.db, p)
			if !ok || t.Status == "done" {
				continue
			}
			if status == "ready" {
				blocked = append(blocked, fmt.Sprintf("'%s' (%s, status=%s)", t.Title, p, t.Status))
			} else if t.Status != "archived" {
				blocked = append(blocked, fmt.Sprintf("%s (%s)", p, t.Status))
			}
		}
		if len(blocked) > 0 {
			names := strings.Join(blocked, ", ")
			if status == "ready" {
				return "Cannot move to 'ready': blocked by parent(s) not done — " + names
			}
			return fmt.Sprintf("cannot move %s to '%s': unsatisfied parent dependencies: %s; complete the parents first (done or archived)", id, status, names)
		}
	}
	if bulk {
		return fmt.Sprintf("transition to '%s' refused", status)
	}
	return fmt.Sprintf("status transition to '%s' not valid from current state", status)
}

func (k *kanbanRequest) transition(id string, p kbTaskPatch, bulk bool) (int, string) {
	status := *p.Status
	var ok bool
	var err error
	root := kanban.AttachmentsRoot(k.board)
	switch status {
	case "ready", "todo", "triage":
		ok, err = kanban.DashboardMoveTask(k.db, id, status)
	case "done":
		ok, err = kanban.CompleteTask(k.db, id, kanban.CompleteTaskOpts{AttachmentRoot: root, Result: p.Result, Summary: p.Summary, Metadata: p.Metadata, Force: true})
	case "review":
		reviewer := p.Assignee
		if reviewer != nil && *reviewer == "" {
			reviewer = nil
		}
		ok, _, err = kanban.RequestReview(k.db, id, kanban.RequestReviewOpts{AttachmentRoot: root, Summary: p.Summary, Metadata: p.Metadata, Reviewer: reviewer, Force: true})
		if ok && !bulk && p.Assignee != nil && reviewer == nil {
			ok, err = kanban.AssignTask(k.db, id, nil)
		}
	case "blocked":
		ok, err = kanban.BlockTask(k.db, id, p.BlockReason, nil, nil)
	case "scheduled":
		ok, err = kanban.ScheduleTask(k.db, id, p.BlockReason, nil)
	case "archived":
		if bulk && !p.Archive {
			return 400, "unknown status 'archived'"
		}
		ok, err = kanban.ArchiveTask(k.db, id)
	case "running":
		return 400, "Cannot set status to 'running' directly; use the dispatcher/claim path"
	default:
		if bulk {
			return 400, fmt.Sprintf("unknown status '%s'", status)
		}
		return 400, "unknown status: " + status
	}
	if err != nil {
		return 400, err.Error()
	}
	if !ok {
		return 409, k.refused(id, status, bulk)
	}
	return 0, ""
}

func (k *kanbanRequest) applyPatch(id string, p kbTaskPatch, bulk bool) (int, string) {
	if _, ok := kanban.GetTask(k.db, id); !ok {
		if bulk {
			return 404, "not found"
		}
		return 404, "task " + id + " not found"
	}
	code, problem := 0, ""
	record := func(ok bool, err error, status int, refusal string) bool {
		if err != nil {
			code, problem = status, err.Error()
		} else if !ok {
			code, problem = 404, "task not found"
			if bulk {
				problem = refusal
			}
		}
		return code != 0 && !bulk
	}
	if !bulk && p.Assignee != nil && (p.Status == nil || *p.Status != "review") {
		ok, err := kanban.AssignTask(k.db, id, p.Assignee)
		if record(ok, err, 409, "assign refused") {
			return code, problem
		}
	}
	if bulk && p.Archive {
		ok, err := kanban.ArchiveTask(k.db, id)
		record(ok, err, 400, "archive refused")
	} else if p.Status != nil {
		if bulk {
			p.BlockReason = nil
		}
		code, problem = k.transition(id, p, bulk)
		if code != 0 && (!bulk || code == 400) {
			return code, problem
		}
	}
	if bulk && p.Assignee != nil {
		var ok bool
		var err error
		if p.Reclaim {
			ok, err = kanban.ReassignTask(k.db, id, p.Assignee, true, nil)
		} else {
			ok, err = kanban.AssignTask(k.db, id, p.Assignee)
		}
		record(ok, err, 409, "assign refused")
	}
	priority := func() bool {
		if p.Priority == nil {
			return false
		}
		ok, err := kanban.EditTask(k.db, id, kanban.EditTaskOpts{Priority: p.Priority})
		return record(ok, err, 400, "priority refused")
	}
	if bulk {
		priority()
	}
	if p.ClearModel || p.Model != nil {
		model := p.Model
		if p.ClearModel || strings.TrimSpace(*model) == "" {
			model = nil
		} else {
			value := strings.TrimSpace(*model)
			model = &value
		}
		ok, err := kanban.SetModelOverride(k.db, id, model, p.Provider)
		if record(ok, err, 400, "model override refused") {
			return code, problem
		}
	}
	if p.ClearReasoning || p.Reasoning != nil {
		effort := p.Reasoning
		if p.ClearReasoning {
			effort = nil
		}
		ok, err := kanban.SetReasoningEffort(k.db, id, effort)
		if record(ok, err, 400, "reasoning override refused") {
			return code, problem
		}
	}
	if !bulk {
		if priority() {
			return code, problem
		}
		if p.Title != nil || p.Body != nil {
			if err := kanban.DashboardEditText(k.db, id, p.Title, p.Body); err != nil {
				return 400, err.Error()
			}
		}
	}
	return code, problem
}

func (k *kanbanRequest) taskEdit() {
	var body kbTaskPatch
	if !k.decode(&body) {
		return
	}
	if status, msg := k.applyPatch(k.id, body, false); status != 0 {
		k.fail(status, msg)
		return
	}
	task, err := kanban.DashboardTask(k.db, k.id, false)
	k.result(kbRow{"task": task}, err)
}

func (k *kanbanRequest) bulk() {
	var body kbTaskPatch
	if !k.decode(&body) {
		return
	}
	rows := []kbRow{}
	for _, id := range body.IDs {
		if id == "" {
			continue
		}
		code, msg := k.applyPatch(id, body, true)
		entry := kbRow{"id": id, "ok": code == 0}
		if code != 0 {
			entry["error"] = msg
		}
		rows = append(rows, entry)
	}
	if len(rows) == 0 {
		k.fail(400, "ids is required")
		return
	}
	k.send(kbRow{"results": rows})
}
