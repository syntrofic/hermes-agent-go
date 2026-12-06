package cli

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban request-review", cmdKanbanRequestReview)
	Register("kanban request-changes", cmdKanbanRequestChanges)
	Register("kanban reopen-review", cmdKanbanReopenReview)
}

func cmdKanbanRequestReview(c *Ctx) int {
	tid := strArg(c, "task_id")
	summary := optStr(c, "summary")
	reviewer := optStr(c, "reviewer")
	rawMeta := optStr(c, "metadata")
	force := boolArg(c, "force")
	var metadata map[string]any
	if rawMeta != nil {
		m, err := parseJSONObject(*rawMeta)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: --metadata: %v\n", err)
			return 2
		}
		metadata = m
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	ok, reason, err := kanban.RequestReview(db, tid, kanban.RequestReviewOpts{
		Summary: summary, Metadata: metadata, Reviewer: reviewer,
		ExpectedRunID: workerRunIDFor(tid), Force: force,
	})
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		if reason == "" {
			reason = "not running/ready?"
		}
		fmt.Fprintf(c.Stderr, "cannot request review for %s: %s\n", tid, reason)
		return 1
	}
	display := kanban.LatestRunSummary(db, tid)
	if display != nil && *display != "" {
		fmt.Fprintf(c.Stdout, "Requested review for %s: %s\n", tid, *display)
	} else {
		fmt.Fprintf(c.Stdout, "Requested review for %s\n", tid)
	}
	return 0
}

func cmdKanbanRequestChanges(c *Ctx) int {
	tid := strArg(c, "task_id")
	reason := strings.TrimSpace(strings.Join(listArgStrings(c, "reason"), " "))
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	ok, detail, err := kanban.RequestChanges(db, tid, reason, workerRunIDFor(tid))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		if detail == "" {
			detail = "invalid review state"
		}
		fmt.Fprintf(c.Stderr, "cannot request changes for %s: %s\n", tid, detail)
		return 1
	}
	if detail != "" {
		fmt.Fprintf(c.Stdout, "Requested changes for %s; routed to %s\n", tid, detail)
	} else {
		fmt.Fprintf(c.Stdout, "Requested changes for %s\n", tid)
	}
	return 0
}

func cmdKanbanReopenReview(c *Ctx) int {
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
		ok, err := kanban.ReopenReviewTask(db, tid)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintf(c.Stderr, "cannot reopen %s (not in review?)\n", tid)
			failed = true
			continue
		}
		if reason != nil {
			a := author
			if a == "" {
				a = "operator"
			}
			_, _ = kanban.AddComment(db, tid, a, "CHANGES REQUESTED: "+*reason)
		}
		fmt.Fprintf(c.Stdout, "Reopened %s%s\n", tid, suffix)
	}
	if failed {
		return 1
	}
	return 0
}
