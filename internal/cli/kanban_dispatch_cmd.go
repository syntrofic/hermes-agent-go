package cli

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("kanban dispatch", cmdKanbanDispatch)
}

func cmdKanbanDispatch(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()

	var defaultAssignee *string
	var maxInProgressPerProfile *int
	var maxInProgress *int
	var maxSpawn *int
	disableReview := false

	cfg, err := config.Load(home.ConfigPath())
	if err == nil && cfg != nil {
		if raw, ok := cfg.Get("kanban"); ok {
			if km, ok := raw.(*pyval.Map); ok {
				if v, ok := km.Get("default_assignee"); ok {
					if s, ok := v.(string); ok {
						s = strings.TrimSpace(s)
						if s != "" {
							defaultAssignee = &s
						}
					}
				}
				maxInProgressPerProfile = kanban.PositiveInt(dispatchMapGet(km, "max_in_progress_per_profile"), nil)
				maxInProgress = kanban.ResolveMaxInProgress(kanban.PositiveInt(dispatchMapGet(km, "max_in_progress"), nil))
				maxSpawn = kanban.PositiveInt(dispatchMapGet(km, "max_spawn"), nil)
				if v, ok := km.Get("review_dispatch"); ok {
					if b, ok := v.(bool); ok && !b {
						disableReview = true
					}
				}
			}
		}
	} else {
		maxInProgress = kanban.ResolveMaxInProgress(nil)
	}

	// CLI --max is the more explicit signal (official: used as-is when present).
	if v, ok := c.Args["max"]; ok && v != nil {
		switch x := v.(type) {
		case int:
			maxSpawn = &x
		case int64:
			i := int(x)
			maxSpawn = &i
		case float64:
			i := int(x)
			maxSpawn = &i
		}
	}

	failureLimit := intArg(c, "failure_limit", kanban.DefaultFailureLimit)
	dryRun := boolArg(c, "dry_run")

	if defaultAssignee != nil && !kanban.ProfileExistsForDispatch(*defaultAssignee) {
		defaultAssignee = nil
	}

	res, err := kanban.DispatchOnce(db, kanban.DispatchOnceOpts{
		DryRun:                  dryRun,
		MaxSpawn:                maxSpawn,
		MaxInProgress:           maxInProgress,
		FailureLimit:            failureLimit,
		DefaultAssignee:         defaultAssignee,
		MaxInProgressPerProfile: maxInProgressPerProfile,
		DisableReviewDispatch:   disableReview,
		ReconcileOrphans:        true,
	})
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		fmt.Fprint(c.Stdout, kanban.FormatDispatchJSON(res))
		return 0
	}
	fmt.Fprint(c.Stdout, kanban.FormatDispatchText(res, dryRun, defaultAssignee))
	return 0
}

func dispatchMapGet(m *pyval.Map, key string) any {
	v, _ := m.Get(key)
	return v
}
