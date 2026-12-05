package kanban

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoadKanbanFailureLimit reads official _kanban_config().get("failure_limit")
// from fixture $HERMES_HOME/config.yaml. Missing/unreadable/non-int → nil
// (show uses DEFAULT_FAILURE_LIMIT). Never reads real ~/.hermes unless
// HERMES_HOME points there; never writes config.
func LoadKanbanFailureLimit() *int {
	raw, err := config.Load(home.ConfigPath())
	if err != nil || raw == nil {
		return nil
	}
	return failureLimitFromMap(raw)
}

func failureLimitFromMap(raw *pyval.Map) *int {
	if raw == nil {
		return nil
	}
	kAny, ok := raw.Get("kanban")
	if !ok || kAny == nil {
		return nil
	}
	km, ok := kAny.(*pyval.Map)
	if !ok {
		return nil
	}
	v, ok := km.Get("failure_limit")
	if !ok || v == nil {
		return nil
	}
	n, ok := asConfigInt(v)
	if !ok {
		return nil
	}
	return &n
}

func asConfigInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		if x != float64(int(x)) {
			return 0, false
		}
		return int(x), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// MaxRetriesShowLine is official kanban show max-retries typography:
// task.max_retries → "(task)"; else config failure_limit when set and not equal
// to DEFAULT_FAILURE_LIMIT → "(config kanban.failure_limit)"; else "(default)".
func MaxRetriesShowLine(taskMaxRetries *int, cfgFailureLimit *int) string {
	if taskMaxRetries != nil {
		return fmt.Sprintf("  max-retries: %d (task)\n", *taskMaxRetries)
	}
	if cfgFailureLimit != nil && *cfgFailureLimit != DefaultFailureLimit {
		return fmt.Sprintf("  max-retries: %d (config kanban.failure_limit)\n", *cfgFailureLimit)
	}
	return fmt.Sprintf("  max-retries: %d (default)\n", DefaultFailureLimit)
}
