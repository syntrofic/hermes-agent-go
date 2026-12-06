package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban claim", cmdKanbanClaim)
	Register("kanban heartbeat", cmdKanbanHeartbeat)
	Register("kanban complete", cmdKanbanComplete)
	Register("kanban block", cmdKanbanBlock)
	Register("kanban unblock", cmdKanbanUnblock)
	Register("kanban schedule", cmdKanbanSchedule)
	Register("kanban promote", cmdKanbanPromote)
	Register("kanban reclaim", cmdKanbanReclaim)
	Register("kanban reassign", cmdKanbanReassign)
	Register("kanban archive", cmdKanbanArchive)
}

func cmdKanbanClaim(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	ttl := intArg(c, "ttl", kanban.DefaultClaimTTLSeconds)
	task, ok, err := kanban.ClaimTask(db, strArg(c, "task_id"), ttl, "")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		st, lock, exists := kanban.TaskStatusLock(db, strArg(c, "task_id"))
		if !exists {
			fmt.Fprintf(c.Stderr, "no such task: %s\n", strArg(c, "task_id"))
			return 1
		}
		if lock == "" {
			lock = "(none)"
		}
		fmt.Fprintf(c.Stderr, "cannot claim %s: status=%s lock=%s\n", strArg(c, "task_id"), st, lock)
		return 1
	}
	ws, err := kanban.ResolveScratchWorkspace(task)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if err := kanban.SetWorkspacePath(db, task.ID, ws); err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Claimed %s\nWorkspace: %s\n", task.ID, ws)
	return 0
}

func cmdKanbanHeartbeat(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	note := optStr(c, "note")
	ok, err := kanban.HeartbeatWorker(db, strArg(c, "task_id"), note, workerRunIDFor(strArg(c, "task_id")))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(c.Stderr, "cannot heartbeat %s (not running?)\n", strArg(c, "task_id"))
		return 1
	}
	fmt.Fprintf(c.Stdout, "Heartbeat recorded for %s\n", strArg(c, "task_id"))
	return 0
}

func cmdKanbanComplete(c *Ctx) int {
	ids := listArgStrings(c, "task_ids")
	if len(ids) == 0 {
		fmt.Fprintln(c.Stderr, "at least one task_id is required")
		return 1
	}
	summary := optStr(c, "summary")
	rawMeta := optStr(c, "metadata")
	if len(ids) > 1 && (summary != nil || rawMeta != nil) {
		fmt.Fprintln(c.Stderr, "kanban: --summary / --metadata are per-task and can't be used "+
			"with multiple ids (would apply the same handoff to every task). "+
			"Complete tasks one at a time, or drop the flags for the bulk close.")
		return 2
	}
	var metadata map[string]any
	if rawMeta != nil {
		m, err := parseJSONObject(*rawMeta)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: --metadata: %v\n", err)
			return 2
		}
		metadata = m
	}
	result := optStr(c, "result")
	force := boolArg(c, "force")
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	failed := false
	for _, tid := range ids {
		failMsg := fmt.Sprintf("cannot complete %s (unknown id or terminal state)", tid)
		done, err := kanban.CompleteTask(db, tid, kanban.CompleteTaskOpts{
			Result: result, Summary: summary, Metadata: metadata,
			ExpectedRunID: workerRunIDFor(tid), Force: force,
		})
		if err != nil {
			switch e := err.(type) {
			case kanban.LiveClaimError:
				failMsg = fmt.Sprintf("cannot complete %s: a live worker is running it. Wait for the "+
					"worker, `hermes kanban reclaim %s` to release it, or re-run with "+
					"--force to close its run and complete anyway.", tid, tid)
				_ = e
			case kanban.EmptyCompletionError:
				failMsg = fmt.Sprintf("cannot complete %s: %v. Pass --result/--summary "+
					"describing what was done (an empty completion is not evidence).", tid, err)
			default:
				fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
				return 1
			}
			fmt.Fprintln(c.Stderr, failMsg)
			failed = true
			continue
		}
		if !done {
			blockers, _ := kanban.UnsatisfiedParents(db, tid)
			if len(blockers) > 0 {
				parts := make([]string, 0, len(blockers))
				for _, b := range blockers {
					parts = append(parts, fmt.Sprintf("%s (%s)", b[0], b[1]))
				}
				failMsg = fmt.Sprintf("cannot complete %s: unsatisfied parent dependencies: %s; "+
					"complete the parents first, or `hermes kanban unlink <parent> %s`.",
					tid, strings.Join(parts, ", "), tid)
			}
			fmt.Fprintln(c.Stderr, failMsg)
			failed = true
			continue
		}
		fmt.Fprintf(c.Stdout, "Completed %s\n", tid)
	}
	if failed {
		return 1
	}
	return 0
}

func cmdKanbanBlock(c *Ctx) int {
	reason := joinedWords(c, "reason")
	kind := optStr(c, "kind")
	author := kanban.ProfileAuthor()
	ids := bulkIDs(c)
	suffix := ""
	if reason != nil {
		suffix = ": " + *reason
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	failed := false
	for _, tid := range ids {
		if reason != nil {
			_, _ = kanban.AddComment(db, tid, author, "BLOCKED: "+*reason)
		}
		ok, err := kanban.BlockTask(db, tid, reason, kind, workerRunIDFor(tid))
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintf(c.Stderr, "cannot block %s\n", tid)
			failed = true
			continue
		}
		t, _ := kanban.GetTask(db, tid)
		where := t.Status
		if where == "" {
			where = "blocked"
		}
		switch {
		case where == "todo":
			fmt.Fprintf(c.Stdout, "%s → todo (dependency wait)%s\n", tid, suffix)
		case kind != nil && *kind == "dependency" && where == "blocked":
			fmt.Fprintf(c.Stdout, "Blocked %s as needs_input (no open parent to wait on)%s\n", tid, suffix)
		case where == "triage":
			fmt.Fprintf(c.Stdout, "%s → triage (unblock loop detected — orchestration attention needed)%s\n", tid, suffix)
		default:
			fmt.Fprintf(c.Stdout, "Blocked %s%s\n", tid, suffix)
		}
	}
	if failed {
		return 1
	}
	return 0
}

func cmdKanbanSchedule(c *Ctx) int {
	reason := joinedWords(c, "reason")
	author := kanban.ProfileAuthor()
	ids := bulkIDs(c)
	suffix := ""
	if reason != nil {
		suffix = ": " + *reason
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	failed := false
	for _, tid := range ids {
		if reason != nil {
			_, _ = kanban.AddComment(db, tid, author, "SCHEDULED: "+*reason)
		}
		ok, err := kanban.ScheduleTask(db, tid, reason, workerRunIDFor(tid))
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintf(c.Stderr, "cannot schedule %s\n", tid)
			failed = true
			continue
		}
		fmt.Fprintf(c.Stdout, "Scheduled %s%s\n", tid, suffix)
	}
	if failed {
		return 1
	}
	return 0
}

func cmdKanbanUnblock(c *Ctx) int {
	if os.Getenv("HERMES_KANBAN_TASK") != "" {
		fmt.Fprintln(c.Stderr, "kanban unblock is orchestrator-only; workers must hand off their assigned task")
		return 1
	}
	ids := listArgStrings(c, "task_ids")
	if len(ids) == 0 {
		fmt.Fprintln(c.Stderr, "at least one task_id is required")
		return 1
	}
	reason := optStr(c, "reason")
	if reason != nil {
		s := strings.TrimSpace(*reason)
		if s == "" {
			reason = nil
		} else {
			reason = &s
		}
	}
	author := ""
	if reason != nil {
		author = kanban.ProfileAuthor()
	}
	suffix := ""
	if reason != nil {
		suffix = ": " + *reason
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	failed := false
	for _, tid := range ids {
		if reason != nil {
			_, _ = kanban.AddComment(db, tid, author, "UNBLOCK: "+*reason)
		}
		ok, err := kanban.UnblockTask(db, tid)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintf(c.Stderr, "cannot unblock %s (not blocked/scheduled?)\n", tid)
			failed = true
			continue
		}
		fmt.Fprintf(c.Stdout, "Unblocked %s%s\n", tid, suffix)
	}
	if failed {
		return 1
	}
	return 0
}

func cmdKanbanPromote(c *Ctx) int {
	reason := joinedWords(c, "reason")
	author := kanban.ProfileAuthor()
	ids := uniquePreserve(bulkIDs(c))
	dry := boolArg(c, "dry_run")
	asJSON := boolArg(c, "json")
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	type result struct {
		TaskID   string  `json:"task_id"`
		Promoted bool    `json:"promoted"`
		DryRun   bool    `json:"dry_run"`
		Reason   *string `json:"reason"`
		Error    *string `json:"error"`
	}
	var results []result
	failed := false
	for _, tid := range ids {
		ok, errMsg, err := kanban.PromoteTask(db, tid, author, reason, dry)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
		r := result{TaskID: tid, Promoted: ok, DryRun: dry, Reason: reason}
		if !ok {
			r.Error = &errMsg
			failed = true
		}
		results = append(results, r)
	}
	if asJSON {
		enc := jsonEncoder(c.Stdout)
		if len(results) == 1 {
			_ = enc.Encode(results[0])
		} else {
			_ = enc.Encode(results)
		}
		if failed {
			return 1
		}
		return 0
	}
	tag := ""
	if dry {
		tag = " (dry)"
	}
	label := "Promoted"
	if dry {
		label = "Would promote"
	}
	suffix := ""
	if reason != nil {
		suffix = ": " + *reason
	}
	for _, r := range results {
		if r.Promoted {
			fmt.Fprintf(c.Stdout, "%s %s -> ready%s%s\n", label, r.TaskID, tag, suffix)
		} else {
			fmt.Fprintf(c.Stderr, "cannot promote %s: %s\n", r.TaskID, *r.Error)
		}
	}
	if failed {
		return 1
	}
	return 0
}

func cmdKanbanReclaim(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	ok, err := kanban.ReclaimTask(db, strArg(c, "task_id"), optStr(c, "reason"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(c.Stderr, "cannot reclaim %s (not running or unknown id)\n", strArg(c, "task_id"))
		return 1
	}
	fmt.Fprintf(c.Stdout, "Reclaimed %s\n", strArg(c, "task_id"))
	return 0
}

func cmdKanbanReassign(c *Ctx) int {
	raw := strArg(c, "profile")
	profile := noneProfile(raw)
	reclaim := boolArg(c, "reclaim")
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	ok, err := kanban.ReassignTask(db, strArg(c, "task_id"), profile, reclaim, optStr(c, "reason"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(c.Stderr, "cannot reassign %s (unknown id, or still running — pass --reclaim to release first)\n", strArg(c, "task_id"))
		return 1
	}
	label := "(unassigned)"
	if profile != nil {
		label = *profile
	}
	extra := ""
	if reclaim {
		extra = " (claim reclaimed)"
	}
	fmt.Fprintf(c.Stdout, "Reassigned %s to %s%s\n", strArg(c, "task_id"), label, extra)
	return 0
}

func cmdKanbanArchive(c *Ctx) int {
	ids := listArgStrings(c, "task_ids")
	purge := listArgStrings(c, "purge_ids")
	if len(ids) > 0 && len(purge) > 0 {
		fmt.Fprintln(c.Stderr, "choose either task_ids to archive or --rm archived task_ids")
		return 1
	}
	if len(ids) == 0 && len(purge) == 0 {
		fmt.Fprintln(c.Stderr, "at least one task_id is required")
		return 1
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	failed := false
	if len(purge) > 0 {
		for _, tid := range purge {
			ok, err := kanban.DeleteArchivedTask(db, tid)
			if err != nil {
				fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
				return 1
			}
			if !ok {
				fmt.Fprintf(c.Stderr, "cannot delete %s (must already be archived)\n", tid)
				failed = true
				continue
			}
			fmt.Fprintf(c.Stdout, "Deleted %s\n", tid)
		}
	} else {
		for _, tid := range ids {
			ok, err := kanban.ArchiveTask(db, tid)
			if err != nil {
				fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
				return 1
			}
			if !ok {
				fmt.Fprintf(c.Stderr, "cannot archive %s\n", tid)
				failed = true
				continue
			}
			fmt.Fprintf(c.Stdout, "Archived %s\n", tid)
		}
	}
	if failed {
		return 1
	}
	return 0
}

func joinedWords(c *Ctx, key string) *string {
	parts := listArgStrings(c, key)
	if len(parts) == 0 {
		return nil
	}
	s := strings.TrimSpace(strings.Join(parts, " "))
	if s == "" {
		return nil
	}
	return &s
}

func bulkIDs(c *Ctx) []string {
	ids := []string{}
	if tid := strArg(c, "task_id"); tid != "" {
		ids = append(ids, tid)
	}
	ids = append(ids, listArgStrings(c, "ids")...)
	return ids
}

func uniquePreserve(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func noneProfile(raw string) *string {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "none" || low == "-" || low == "null" {
		return nil
	}
	if raw == "" {
		return nil
	}
	s := raw
	return &s
}

func workerRunIDFor(taskID string) *int64 {
	// Official reads HERMES_KANBAN_TASK / HERMES_KANBAN_RUN_ID; suite leaves unset.
	if os.Getenv("HERMES_KANBAN_TASK") != taskID {
		return nil
	}
	v := strings.TrimSpace(os.Getenv("HERMES_KANBAN_RUN_ID"))
	if v == "" {
		return nil
	}
	n, err := parseInt64(v)
	if err != nil {
		return nil
	}
	return &n
}

func parseInt64(s string) (int64, error) {
	var n int64
	_, err := fmt.Sscan(s, &n)
	return n, err
}

func parseJSONObject(raw string) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, fmt.Errorf("must be a JSON object")
	}
	return m, nil
}

func jsonEncoder(w io.Writer) *json.Encoder {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc
}
