package tools

import (
	"database/sql"
	"errors"
	"fmt"
	kb "github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"os"
	"strings"
)

func (c *boardCall) landed(extra map[string]any) string {
	t, ok := kb.GetTask(c.db, c.id)
	if !ok {
		return boardError("task " + c.id + " not found")
	}
	if extra == nil {
		extra = map[string]any{}
	}
	extra["status"] = t.Status
	if c.name != "kanban_unblock" {
		extra["run_id"] = kb.LastTaskRunID(c.db, c.id)
	}
	return c.ok(extra)
}

func (c *boardCall) transition() string {
	db, id := c.db, c.id
	reason := redact.Force(c.str("reason"))
	var goal bool
	if err := db.QueryRow("SELECT COALESCE(goal_mode,0) FROM tasks WHERE id=?", id).Scan(&goal); err != nil && err != sql.ErrNoRows {
		return c.failed(err)
	}
	switch c.name {
	case "kanban_unblock":
		ok, err := kb.UnblockTask(db, id)
		if err != nil {
			return c.failed(err)
		}
		if !ok {
			return boardError("could not unblock " + id + " (not blocked or unknown)")
		}
		return c.landed(nil)
	case "kanban_heartbeat":
		lock := ""
		if id == c.owned {
			lock = os.Getenv("HERMES_KANBAN_CLAIM_LOCK")
		}
		if _, err := kb.HeartbeatClaim(db, id, lock, c.run); err != nil {
			return c.failed(err)
		}
		ok, err := kb.HeartbeatWorker(db, id, optBoardText(c.str("note")), c.run)
		if err != nil {
			return c.failed(err)
		}
		if !ok {
			return boardError("could not heartbeat " + id + " (unknown id or not running)")
		}
		return c.ok(nil)
	case "kanban_schedule":
		if _, ok := c.args["reason"].(string); !ok && c.args["reason"] != nil {
			return boardError("reason must be a string")
		}
		if goal {
			return boardError("goal_mode tasks cannot be scheduled: use kanban_block with kind in ['dependency', 'needs_input'] for a genuine external blocker, or kanban_complete so the completion judge can evaluate it.")
		}
		note := optBoardText(strings.TrimSpace(reason))
		ok, err := kb.ScheduleTask(db, id, note, c.run)
		if err != nil {
			return c.failed(err)
		}
		if !ok {
			return boardError("could not schedule " + id + " (unknown id or not in todo/ready/running/blocked)")
		}
		return c.landed(map[string]any{"reason": note})
	case "kanban_block":
		if strings.TrimSpace(reason) == "" {
			return boardError("reason is required — explain what input you need")
		}
		kind := c.str("kind")
		if c.args["kind"] != nil && !nameIn(kind, []string{"dependency", "needs_input", "transient", "capability"}) {
			return boardError("kind must be one of ['capability', 'dependency', 'needs_input', 'transient'] (or omit it)")
		}
		if goal && kind != "dependency" && kind != "needs_input" {
			shown := "'" + kind + "'"
			if kind == "" {
				shown = "None"
			}
			return boardError("goal_mode tasks can only block with kind in ['dependency', 'needs_input'] (got " + shown + "). If the task is actually finished or cannot proceed for another reason, call kanban_complete instead — the completion judge will evaluate it.")
		}
		ok, err := kb.BlockTask(db, id, &reason, optBoardText(kind), c.run)
		if err != nil {
			return c.failed(err)
		}
		if !ok {
			return boardError("could not block " + id + " (unknown id or not in running/ready)")
		}
		var landed *string
		if err := db.QueryRow("SELECT block_kind FROM tasks WHERE id=?", id).Scan(&landed); err != nil {
			return c.failed(err)
		}
		extra := map[string]any{"block_kind": landed}
		if kind == "dependency" && (landed == nil || *landed != kind) {
			extra["requested_kind"] = kind
			extra["note"] = "kind='dependency' only waits on an incomplete parent; no parent is open, so this was recorded as needs_input (sticky until a human unblocks) instead of parking in todo where the dispatcher would respawn it."
		}
		return c.landed(extra)
	case "kanban_request_changes":
		if strings.TrimSpace(reason) == "" {
			return boardError("reason is required — describe the changes needed")
		}
		ok, why, err := kb.RequestChanges(db, id, reason, c.run)
		if err != nil {
			return c.failed(err)
		}
		if !ok {
			if why == "" {
				why = "invalid review state"
			}
			return boardError("could not request changes for " + id + ": " + why)
		}
		return c.landed(map[string]any{"implementer": why})
	case "kanban_complete", "kanban_request_review":
		return c.handoff()
	}
	return NotImplementedResult(c.name)
}

func boardRedact(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, item := range x {
			if redact.IsSecretFieldName(k) {
				out[k] = "[REDACTED]"
			} else {
				out[k] = boardRedact(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = boardRedact(item)
		}
		return out
	case string:
		return redact.Force(x)
	}
	return v
}

func (c *boardCall) handoff() string {
	summary := redact.Force(c.str("summary"))
	result := redact.Force(c.str("result"))
	review := c.name == "kanban_request_review"
	if review && strings.TrimSpace(summary) == "" {
		return boardError("summary is required — describe what was implemented and how it was verified so the reviewer has context")
	}
	if !review && summary == "" && result == "" {
		return boardError("provide at least one of: summary (preferred), result")
	}
	metadata, ok := boardRedact(c.args["metadata"]).(map[string]any)
	if !ok && c.args["metadata"] != nil {
		return boardError("metadata must be an object/dict, got " + pyTypeName(c.args["metadata"]))
	}
	artifacts, msg := c.values("artifacts", "file paths")
	if msg != "" {
		return msg
	}
	if len(artifacts) > 0 {
		if metadata == nil {
			metadata = map[string]any{}
		}
		var merged []any
		seen := map[string]bool{}
		prev, _ := metadata["artifacts"].([]any)
		for _, p := range artifacts {
			prev = append(prev, p)
		}
		for _, p := range prev {
			v := strings.TrimSpace(fmt.Sprint(p))
			if v != "" && !seen[v] {
				seen[v] = true
				merged = append(merged, v)
			}
		}
		metadata["artifacts"] = merged
	}
	if sid := os.Getenv("HERMES_SESSION_ID"); sid != "" && c.id == c.owned {
		if metadata == nil {
			metadata = map[string]any{}
		}
		metadata["worker_session_id"] = sid
	}
	if review {
		reviewer := redact.Force(c.str("reviewer"))
		if reviewer != "" {
			names := kb.ListProfilesOnDisk()
			if !nameIn(reviewer, names) {
				return boardError(fmt.Sprintf("reviewer profile '%s' is not installed. Installed profiles: %s", reviewer, strings.Join(names, ", ")))
			}
		}
		ok, why, err := kb.RequestReview(c.db, c.id, kb.RequestReviewOpts{Summary: &summary, Metadata: metadata, Reviewer: optBoardText(reviewer), ExpectedRunID: c.run, AttachmentRoot: c.attachments})
		if err != nil {
			return c.handoffError(err)
		}
		if !ok {
			if why == "" {
				why = "unknown id or not in running/ready"
			}
			return boardError("could not request review for " + c.id + ": " + why)
		}
		return c.landed(nil)
	}
	cards, msg := c.values("created_cards", "task ids")
	if msg != "" {
		return msg
	}
	ok, err := kb.CompleteTask(c.db, c.id, kb.CompleteTaskOpts{Summary: optBoardText(summary), Result: optBoardText(result), Metadata: metadata, ExpectedRunID: c.run, CreatedCards: cards, AttachmentRoot: c.attachments})
	if err != nil {
		return c.handoffError(err)
	}
	if !ok {
		parents, err := kb.UnsatisfiedParents(c.db, c.id)
		if err != nil {
			return c.failed(err)
		}
		if len(parents) > 0 {
			var pieces []string
			for _, p := range parents {
				pieces = append(pieces, p[0]+" ("+p[1]+")")
			}
			return boardError("could not complete " + c.id + ": unsatisfied parent dependencies: " + strings.Join(pieces, ", ") + "; complete the parents first (done or archived)")
		}
		if t, found := kb.GetTask(c.db, c.id); found && t.LastFailureError != nil && *t.LastFailureError != "" {
			return boardError(*t.LastFailureError)
		}
		return boardError("could not complete " + c.id + " (unknown id, stale run, or already terminal)")
	}
	return c.attachmentRows(true)
}

func (c *boardCall) handoffError(err error) string {
	var live kb.LiveClaimError
	var missing kb.UnverifiedCards
	var artifact kb.ArtifactError
	var empty kb.EmptyCompletionError
	switch {
	case errors.As(err, &live):
		return boardError("kanban_complete refused: " + err.Error() + ". Nothing changed. Wait for the worker to finish, or an operator can run " + fmt.Sprintf("%chermes kanban complete --force %s%c.", 96, c.id, 96))
	case errors.As(err, &missing):
		return boardError("kanban_complete blocked: the following created_cards do not exist or were not created by this worker: " + strings.Join(missing, ", ") + ". Your task is still in-flight (no state change). Retry kanban_complete with the same summary/metadata and either drop these ids from created_cards, or pass created_cards=[] to skip the card-claim check entirely.")
	case errors.As(err, &artifact):
		state := "in-flight"
		if c.name == "kanban_request_review" {
			state += " (no state change)"
		}
		return boardError(c.name + " could not preserve the declared artifacts: " + err.Error() + ". Your task is still " + state + " and its scratch workspace was kept. Fix the artifact path or storage error, then retry " + c.name + " with the same handoff.")
	case errors.As(err, &empty):
		return boardError("kanban_complete blocked: " + err.Error() + ". Your task is still in-flight (no state change). Retry kanban_complete with a non-empty summary or result describing what was done.")
	}
	return c.failed(err)
}
