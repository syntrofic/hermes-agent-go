package cli

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban tail", cmdKanbanTail)
	Register("kanban watch", cmdKanbanWatch)
}

func cmdKanbanTail(c *Ctx) int {
	taskID := strArg(c, "task_id")
	interval := floatArg(c, "interval", 1.0)
	// Match official: init_db before loop (OpenRW).
	if _, _, err := kanban.OpenRW(""); err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Tailing events for %s. Ctrl-C to stop.\n", taskID)
	lastID := int64(0)
	return kanban.PollLoop(c.Stdout, interval, func() error {
		db, _, err := kanban.OpenRW("")
		if err != nil {
			return err
		}
		defer db.Close()
		events, err := kanban.ListEventsForTask(db, taskID)
		if err != nil {
			return err
		}
		for _, e := range events {
			if e.ID > lastID {
				pl := kanban.FormatEventPayload(e.Payload)
				fmt.Fprintf(c.Stdout, "[%s] %s%s\n", kanban.FmtTsInt(e.CreatedAt), e.Kind, pl)
				lastID = e.ID
			}
		}
		return nil
	})
}

func cmdKanbanWatch(c *Ctx) int {
	interval := floatArg(c, "interval", 0.5)
	assigneeFilter := strArg(c, "assignee")
	tenantFilter := strArg(c, "tenant")
	var kinds map[string]bool
	if s := strings.TrimSpace(strArg(c, "kinds")); s != "" {
		kinds = map[string]bool{}
		for _, k := range strings.Split(s, ",") {
			k = strings.TrimSpace(k)
			if k != "" {
				kinds[k] = true
			}
		}
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	board := kanban.CurrentBoard()
	cursor, err := kanban.MaxEventID(db)
	db.Close()
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Watching kanban events (initial board '%s'). Ctrl-C to stop.\n", board)
	return kanban.PollLoop(c.Stdout, interval, func() error {
		db, _, err := kanban.OpenRW("")
		if err != nil {
			return err
		}
		defer db.Close()
		rows, err := kanban.ListEventsAfter(db, cursor)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.ID > cursor {
				cursor = r.ID
			}
			if kinds != nil && !kinds[r.Kind] {
				continue
			}
			if assigneeFilter != "" {
				a := ""
				if r.Assignee != nil {
					a = *r.Assignee
				}
				if a != assigneeFilter {
					continue
				}
			}
			if tenantFilter != "" {
				t := ""
				if r.Tenant != nil {
					t = *r.Tenant
				}
				if t != tenantFilter {
					continue
				}
			}
			who := "-"
			if r.Assignee != nil && *r.Assignee != "" {
				who = *r.Assignee
			}
			pl := kanban.FormatEventPayload(r.Payload)
			fmt.Fprintf(c.Stdout, "[%s] %-10s %-18s (@%s)%s\n",
				kanban.FmtTsInt(r.CreatedAt), r.TaskID, r.Kind, who, pl)
		}
		return nil
	})
}

func floatArg(c *Ctx, key string, def float64) float64 {
	v, ok := c.Args[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		var f float64
		if _, err := fmt.Sscanf(x, "%f", &f); err == nil {
			return f
		}
	}
	return def
}
