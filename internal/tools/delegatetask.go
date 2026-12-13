package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/delegation"
)

const (
	delegateMaxTaskImages = 8
	delegateMinBatchGoal  = 10
	delegateNoTasks       = "No tasks provided. Pass tasks=[{goal: '...', context: '...'}, " +
		"...] — one entry per subagent (a single task is a one-entry array)."
)

var (
	delegatePlaceholderRE = regexp.MustCompile(`(?i)^(todo|task\s*\d+)$`)
	delegateTemplateRE    = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9]*(?:[ _-][A-Za-z0-9]+)+>|\{[A-Za-z][A-Za-z0-9]*(?:[ _-][A-Za-z0-9]+)+\}`)
)

func delegateErr(msg string) string {
	// Official spawn path uses tool_error(err) — {"error": "..."} only.
	return officialJSON(map[string]any{"error": msg})
}

func pyTypeName(v any) string {
	if v == nil {
		return "NoneType"
	}
	switch n := v.(type) {
	case string:
		return "str"
	case bool:
		return "bool"
	case float64:
		if n == float64(int(n)) {
			return "int"
		}
		return "float"
	case int, int32, int64:
		return "int"
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func recoverTasks(raw any) ([]any, string) {
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, "Provide either 'goal' (single task) or 'tasks' (batch)."
		}
		var parsed any
		if err := json.Unmarshal([]byte(s), &parsed); err != nil {
			return nil, "tasks must be a JSON array of task objects; received a string that could not be parsed as JSON (invalid JSON)."
		}
		list, ok := parsed.([]any)
		if !ok {
			return nil, "tasks must be a JSON array of task objects; parsed " + pyTypeName(parsed) + " instead."
		}
		return list, ""
	}
	if list, ok := raw.([]any); ok {
		return list, ""
	}
	if raw == nil {
		return nil, ""
	}
	return nil, ""
}

func normalizeTaskList(args map[string]any, maxChildren int) ([]map[string]any, string) {
	rawTasks := args["tasks"]
	list, err := recoverTasks(rawTasks)
	if err != "" {
		return nil, err
	}
	if list != nil && len(list) == 0 {
		list = nil
	}
	var tasks []map[string]any
	if list != nil {
		if len(list) > maxChildren {
			return nil, "Too many tasks: " + commaInt(len(list)) + " provided, but max_concurrent_children is " +
				commaInt(maxChildren) + ". Either reduce the task count, split into multiple delegate_task calls, or increase " +
				"delegation.max_concurrent_children in config.yaml."
		}
		for i, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, "Task " + commaInt(i) + " must be an object, got " + pyTypeName(item) + "."
			}
			goal, _ := m["goal"].(string)
			if strings.TrimSpace(goal) == "" {
				return nil, "Task " + commaInt(i) + " is missing a 'goal'."
			}
			tasks = append(tasks, m)
		}
		if err := validateBatchTasks(tasks); err != "" {
			return nil, err
		}
	} else {
		goal := strings.TrimSpace(argString(args, "goal", ""))
		if goal == "" {
			return nil, delegateNoTasks
		}
		tasks = []map[string]any{{"goal": goal, "context": args["context"]}}
	}
	for i, t := range tasks {
		if err := validateTaskImages(t, i); err != "" {
			return nil, err
		}
		if err := validateTaskImagePolicy(t, i); err != "" {
			return nil, err
		}
	}
	return tasks, ""
}

func validateBatchTasks(tasks []map[string]any) string {
	for i, t := range tasks {
		goal := strings.TrimSpace(argString(t, "goal", ""))
		folded := strings.Join(strings.Fields(strings.ToLower(goal)), " ")
		if delegatePlaceholderRE.MatchString(folded) {
			return "Task " + commaInt(i) + " has a placeholder goal (" + pyRepr(goal) + "). Replace it " +
				"with a specific, self-contained description of what the subagent should accomplish."
		}
		if m := delegateTemplateRE.FindString(goal); m != "" {
			return "Task " + commaInt(i) + " goal contains an unexpanded template marker " +
				"(" + pyRepr(m) + "). Substitute the real value before " +
				"calling delegate_task — subagents cannot resolve placeholders."
		}
		if len(goal) < delegateMinBatchGoal && len(tasks) >= 2 {
			return "Task " + commaInt(i) + " goal is too short (" + pyRepr(goal) + "). Write a specific, " +
				"self-contained goal of at least " + commaInt(delegateMinBatchGoal) + " characters so the subagent knows " +
				"exactly what to do."
		}
	}
	return ""
}

func validateTaskImages(task map[string]any, i int) string {
	raw := task["images"]
	if raw == nil {
		return ""
	}
	var items []any
	switch t := raw.(type) {
	case string:
		items = []any{t}
	case []any:
		items = t
	default:
		return "Task " + commaInt(i) + " 'images' must be an array of local file paths or http(s) URLs."
	}
	var cleaned []string
	for _, item := range items {
		s, ok := item.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return "Task " + commaInt(i) + " 'images' entries must be non-empty strings (local file paths or http(s) URLs)."
		}
		cleaned = append(cleaned, strings.TrimSpace(s))
	}
	if len(cleaned) > delegateMaxTaskImages {
		return "Task " + commaInt(i) + " has " + commaInt(len(cleaned)) + " images; the per-task limit is " +
			commaInt(delegateMaxTaskImages) + ". Trim to the images the child actually needs to see."
	}
	task["images"] = cleaned
	return ""
}

func validateTaskImagePolicy(task map[string]any, i int) string {
	raw, ok := task["images"].([]string)
	if !ok {
		return ""
	}
	for _, u := range raw {
		low := strings.ToLower(u)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			if urlCarriesSecret(u) {
				return "Task " + commaInt(i) + " image is blocked: URL contains what appears to be an API key or token. Secrets must not be sent in URLs."
			}
			if !isSafeURL(normalizeURLForRequest(u)) {
				return "Task " + commaInt(i) + " image is blocked: unsafe or private URL."
			}
		}
	}
	return ""
}

const (
	delegateDefaultMaxIter = 40
)

// DelegateTask validates spawn arguments and runs children via env.SubagentRunner
// (official agent.subagents.spawn.delegate_task sync/oneshot join path).
func DelegateTask(args map[string]any, env Env) string {
	action := strings.TrimSpace(strings.ToLower(argString(args, "action", "spawn")))
	if action == "" {
		action = "spawn"
	}
	switch action {
	case "list", "steer", "stop", "continue":
		return delegateErr("No running subagents to " + action + ". Spawn children first, or use action=spawn.")
	case "spawn":
		// ok
	default:
		return delegateErr("Unknown action '" + argString(args, "action", "") + "'. Use spawn (default), list, steer, stop, or continue.")
	}

	// Upstream validates the request before checking the live runner and
	// profile limits. Keep malformed calls deterministic even outside a turn.
	if action == "spawn" {
		tasks, taskErr := normalizeTaskList(args, delegation.DefaultMaxChildren)
		if taskErr != "" {
			return delegateErr(taskErr)
		}
		_ = tasks
	}
	profile := env.HermesHome
	if profile == "" {
		profile = env.Home
	}
	limits := delegation.Config(profile)
	if env.MaxSpawnDepth > 0 {
		limits.MaxSpawnDepth = env.MaxSpawnDepth
	}
	if delegation.IsPaused(profile) {
		return delegateErr("Delegation spawning is paused. Clear the pause via the TUI (`p` in /agents) or the `delegation.pause` RPC before retrying.")
	}
	if env.DelegateDepth >= limits.MaxSpawnDepth {
		return delegateErr(fmt.Sprintf(
			"Delegation depth limit reached (depth=%d, max_spawn_depth=%d). Raise delegation.max_spawn_depth in config.yaml if deeper nesting is required (no hard ceiling, but each level multiplies API cost).",
			env.DelegateDepth, limits.MaxSpawnDepth))
	}
	tasks, taskErr := normalizeTaskList(args, limits.MaxConcurrentChildren)
	if taskErr != "" {
		return delegateErr(taskErr)
	}
	if env.SubagentRunner == nil {
		return delegateErr("delegate_task requires a parent agent context.")
	}
	release, acquireErr := delegation.Acquire(profile, env.DelegateDepth, len(tasks))
	if acquireErr != nil {
		return delegateErr(acquireErr.Error())
	}
	defer release()
	if argBool(args, "background", false) {
		// Oneshot/CLI joins children; true background dispatch needs the session registry.
		return delegateErr("Background delegation is not available in this session; children must be joined in the tool call.")
	}

	maxIter := delegateDefaultMaxIter
	overallStart := time.Now()
	results := make([]any, len(tasks))
	var wg sync.WaitGroup
	for i, t := range tasks {
		wg.Add(1)
		go func(i int, t map[string]any) {
			defer wg.Done()
			goal := strings.TrimSpace(argString(t, "goal", ""))
			ctxStr := ""
			switch c := t["context"].(type) {
			case string:
				ctxStr = c
			}
			start := time.Now()
			res := env.SubagentRunner(delegateContext(env.Context), SubagentTask{
				Index: i, Goal: goal, Context: ctxStr, MaxIterations: maxIter,
			})
			if res.DurationSeconds <= 0 {
				res.DurationSeconds = time.Since(start).Seconds()
			}
			entry := map[string]any{
				"task_index":       i,
				"status":           firstNonEmptyStr(res.Status, "failed"),
				"summary":          res.Summary,
				"api_calls":        res.APICalls,
				"duration_seconds": res.DurationSeconds,
				"exit_reason":      firstNonEmptyStr(res.ExitReason, "error"),
				"truncated":        res.Truncated,
				"tokens":           map[string]any{"input": 0, "output": 0},
				"tool_trace":       []any{},
				"cost_usd":         0,
				"cost_status":      "unknown",
			}
			if res.Model != "" {
				entry["model"] = res.Model
			}
			if res.Status == "failed" || res.Error != "" {
				if res.Status == "" {
					entry["status"] = "failed"
				}
				entry["error"] = firstNonEmptyStr(res.Error, "Subagent did not produce a response.")
			}
			results[i] = entry
		}(i, t)
	}
	wg.Wait()
	out := map[string]any{
		"results":                results,
		"total_duration_seconds": time.Since(overallStart).Seconds(),
	}
	return officialJSON(out)
}

func delegateContext(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
