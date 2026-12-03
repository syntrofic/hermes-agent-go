package tools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const (
	delegateMaxChildren   = 10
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

func normalizeTaskList(args map[string]any) ([]map[string]any, string) {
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
		if len(list) > delegateMaxChildren {
			return nil, "Too many tasks: " + commaInt(len(list)) + " provided, but max_concurrent_children is " +
				commaInt(delegateMaxChildren) + ". Either reduce the task count, split into multiple delegate_task calls, or increase " +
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

// DelegateTask validates official spawn arguments and subagent constraints.
// It never starts a child agent; a valid payload returns an explicit
// not-implemented result so this slice cannot fake a subagent summary.
func DelegateTask(args map[string]any, env Env) string {
	_ = env
	if _, err := normalizeTaskList(args); err != "" {
		return delegateErr(err)
	}
	return NotImplementedResult("delegate_task")
}
