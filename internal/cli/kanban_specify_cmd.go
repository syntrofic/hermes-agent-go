package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("kanban specify", cmdKanbanSpecify)
	kanban.SpecifyAuxCall = func(ctx context.Context, task, system, user string, maxTokens int, timeout time.Duration) (string, error) {
		temperature := 0.3
		res, err := auxclient.Call(ctx, auxclient.CallOpts{Temperature: &temperature, MaxTokens: &maxTokens,
			ResolveOpts: auxclient.ResolveOpts{Task: task},
			System:      system,
			User:        user,
			Timeout:     timeout,
		})
		if err != nil {
			return "", err
		}
		return res.Content, nil
	}
}

func cmdKanbanSpecify(c *Ctx) int {
	allFlag := boolArg(c, "all_triage")
	taskID := strArg(c, "task_id")
	wantJSON := boolArg(c, "json")
	author := strArg(c, "author")
	tenant := optStr(c, "tenant")

	if taskID != "" && allFlag {
		fmt.Fprintln(c.Stderr, "kanban: pass either a task id OR --all, not both")
		return 2
	}

	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()

	var ids []string
	if allFlag {
		ids, err = kanban.ListTriageIDs(db, tenant)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
		if len(ids) == 0 {
			if wantJSON {
				fmt.Fprintln(c.Stdout, `{"specified": 0, "total": 0}`)
			} else if tenant != nil && *tenant != "" {
				fmt.Fprintf(c.Stdout, "No triage tasks for tenant %s.\n", kanban.PyRepr(*tenant))
			} else {
				fmt.Fprintln(c.Stdout, "No triage tasks.")
			}
			return 0
		}
	} else if taskID != "" {
		ids = []string{taskID}
	} else {
		fmt.Fprintln(c.Stderr, "kanban: specify requires a task id or --all")
		return 2
	}

	okCount := 0
	for _, tid := range ids {
		out := kanban.SpecifyTask(db, tid, author, nil, 0)
		if out.OK {
			okCount++
		}
		if wantJSON {
			fmt.Fprintln(c.Stdout, specifyOutcomeJSON(out))
		} else if out.OK {
			suffix := ""
			if out.NewTitle != nil {
				suffix = fmt.Sprintf(" — retitled: %s", kanban.PyRepr(*out.NewTitle))
			}
			fmt.Fprintf(c.Stdout, "Specified %s → todo%s\n", out.TaskID, suffix)
		} else {
			fmt.Fprintf(c.Stderr, "kanban: specify %s: %s\n", out.TaskID, out.Reason)
		}
	}
	if !allFlag {
		if okCount == 1 {
			return 0
		}
		return 1
	}
	if okCount > 0 || len(ids) == 0 {
		return 0
	}
	return 1
}

func specifyOutcomeJSON(out kanban.SpecifyOutcome) string {
	m := pyval.NewMap()
	m.Set("task_id", out.TaskID)
	m.Set("ok", out.OK)
	m.Set("reason", out.Reason)
	if out.NewTitle != nil {
		m.Set("new_title", *out.NewTitle)
	} else {
		m.Set("new_title", nil)
	}
	return pyval.JSONDumps(m)
}
