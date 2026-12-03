package acp

import (
	"encoding/json"
	"fmt"
	"strings"
)

type toolCallLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

func extractLocations(args map[string]any) []toolCallLocation {
	if args == nil {
		return []toolCallLocation{}
	}
	path, has := args["path"]
	if !has || !truthy(path) {
		return []toolCallLocation{}
	}
	loc := toolCallLocation{Path: displayVal(path)}
	if line := firstTruthy(args, "offset", "line"); line != nil {
		if n, ok := asInt(line); ok {
			loc.Line = &n
		}
	}
	return []toolCallLocation{loc}
}

func startLocations(args map[string]any) *[]toolCallLocation {
	locs := extractLocations(args)
	return &locs
}

func patchShape(args map[string]any) string {
	body := args["patch"]
	v4a := false
	if s, ok := body.(string); ok && strings.TrimSpace(s) != "" {
		v4a = true
	}
	replace := truthy(args["path"]) || truthy(args["old_string"])
	if v4a != replace {
		if v4a {
			return "v4a"
		}
		return "replace"
	}
	if !v4a {
		return ""
	}
	mode, _ := args["mode"].(string)
	switch mode {
	case "replace":
		return "replace"
	case "patch":
		return "v4a"
	default:
		return ""
	}
}

func startContent(toolName string, args map[string]any) (content any, rawInput any, okContent bool) {
	switch toolName {
	case "patch":
		kind := "replace"
		if patchShape(args) == "v4a" {
			kind = "V4A"
		}
		target := "patch input"
		if truthy(args["path"]) {
			target = displayVal(args["path"])
		}
		return toolContentText(fmt.Sprintf("Preparing %s edit for %s. Approval prompt shows the diff.", kind, target)), nil, true
	case "write_file":
		if p := displayVal(args["path"]); p != "" {
			return toolContentText(fmt.Sprintf("Preparing write to %s. Approval prompt shows the diff.", p)), nil, true
		}
		return toolContentText("Preparing file write. Approval prompt shows the diff."), nil, true
	case "terminal":
		return toolContentText("$ " + displayVal(args["command"])), nil, true
	case "read_file", "web_extract":
		return nil, nil, false
	case "search_files":
		target := "content"
		if v, ok := args["target"]; ok && v != nil && displayVal(v) != "" {
			target = displayVal(v)
		}
		text := fmt.Sprintf("Searching for '%s' (%s)", displayVal(args["pattern"]), target)
		if p := displayVal(args["path"]); p != "" {
			text += " in " + p
		}
		return toolContentText(text), nil, true
	case "todo":
		return toolContentText(startTodo(args)), nil, true
	case "skill_view":
		return toolContentText(fmt.Sprintf("Loading skill '%s' (%s)", argStringDef(args, "?", "name"), argStringDef(args, "SKILL.md", "file_path"))), nil, true
	case "skill_manage":
		return startSkillManage(args), nil, true
	case "execute_code":
		return toolContentText(startExecuteCode(args)), nil, true
	case "web_search":
		if q := argString(args, "query"); q != "" {
			return toolContentText("Searching the web for: " + q), nil, true
		}
		return toolContentText("Searching the web"), nil, true
	case "process":
		text := "Process action: " + argStringDef(args, "manage", "action")
		if sid := argString(args, "session_id"); sid != "" {
			text += "\nSession: " + sid
		}
		if prev := argString(args, "data"); prev != "" {
			text += "\nInput: " + officialTruncate(prev, 500)
		}
		return toolContentText(text), nil, true
	case "delegate_task":
		return toolContentText(startDelegate(args)), nil, true
	case "session_search":
		if q := argString(args, "query"); q != "" {
			return toolContentText("Searching past sessions for: " + q), nil, true
		}
		return toolContentText("Loading recent sessions"), nil, true
	case "memory":
		text := fmt.Sprintf("Memory %s (%s)", argStringDef(args, "manage", "action"), argStringDef(args, "memory", "target"))
		if prev := argString(args, "content", "old_text"); prev != "" {
			text += "\nPreview: " + officialTruncate(prev, 500)
		}
		return toolContentText(text), nil, true
	}
	if isPolishedTool(toolName) {
		if len(args) > 0 {
			return toolContentText(officialTruncate(argsJSON(args), 1200)), nil, true
		}
		return nil, nil, false
	}
	if len(args) > 0 {
		return toolContentText(argsJSON(args)), args, true
	}
	return nil, nil, false
}

func startSkillManage(args map[string]any) any {
	action := argStringDef(args, "manage", "action")
	name := argStringDef(args, "?", "name")
	filePath := argStringDef(args, "SKILL.md", "file_path")
	path := "skills/" + name + "/" + filePath
	switch action {
	case "patch":
		old, hasOld := args["old_string"].(string)
		return []any{toolDiffContent(path, old, displayVal(args["new_string"]), hasOld && old != "")}
	case "edit", "create":
		return []any{toolDiffContent(path, "", displayVal(args["content"]), false)}
	case "write_file":
		target := "file"
		if s := displayVal(args["file_path"]); s != "" {
			target = s
		}
		return []any{toolDiffContent("skills/"+name+"/"+target, "", displayVal(args["file_content"]), false)}
	case "delete", "remove_file":
		removed := filePath
		if s := displayVal(args["file_path"]); s != "" {
			removed = s
		}
		return toolContentText(fmt.Sprintf("Removing %s from skill '%s'", removed, name))
	default:
		return toolContentText(fmt.Sprintf("Running skill_manage action '%s' on skill '%s' (%s)", action, name, filePath))
	}
}

func startExecuteCode(args map[string]any) string {
	code := argString(args, "code")
	if code == "" {
		return "Running Python helper script"
	}
	preview := code
	if len(code) > 1200 {
		preview = code[:1200] + fmt.Sprintf("\n... (%d chars total, truncated)", len(code))
	}
	return "Running Python helper script:\n\n```python\n" + preview + "\n```"
}

func startDelegate(args map[string]any) string {
	tasks, ok := asList(args["tasks"])
	if !ok || len(tasks) == 0 {
		goal := officialTruncate(argString(args, "goal"), 800)
		if goal != "" {
			return "Delegating task:\n" + goal
		}
		return "Delegating task"
	}
	lines := []string{fmt.Sprintf("Delegating %d tasks", len(tasks)), ""}
	shown := 0
	for _, task := range tasks {
		if shown >= 8 {
			break
		}
		m, ok := asStringMap(task)
		if !ok {
			continue
		}
		shown++
		line := fmt.Sprintf("%d. %s", shown, officialTruncate(argString(m, "goal"), 160))
		if role := argString(m, "role"); role != "" {
			line += " (" + role + ")"
		}
		lines = append(lines, line)
	}
	lines = append(lines, moreTrailer(len(tasks), 8, "")...)
	return strings.Join(lines, "\n")
}

func toolStart(tc toolCall) sessionUpdateEvent {
	ev := sessionUpdateEvent{
		SessionUpdate: "tool_call",
		ToolCallID:    tc.id,
		Title:         buildToolTitle(tc.name, tc.args),
		Kind:          toolKind(tc.name),
		Locations:     startLocations(tc.args),
	}
	if content, raw, ok := startContent(tc.name, tc.args); ok {
		ev.Content = content
		ev.RawInput = raw
	}
	return ev
}

func toolComplete(id, name, result string, args map[string]any) sessionUpdateEvent {
	ev := sessionUpdateEvent{
		SessionUpdate: "tool_call_update",
		ToolCallID:    id,
		Kind:          toolKind(name),
		Status:        "completed",
	}
	if toolResultFailed(result, name) {
		ev.Status = "failed"
	}
	var contentText string
	has := false
	if name == "web_extract" {
		contentText, has = formatWebExtractResult(result, args)
	} else {
		contentText, has = completeContent(name, result, args)
	}
	if has {
		ev.Content = toolContentText(contentText)
	}
	if strings.TrimSpace(result) != "" && !jsonLooksStructured(result) && !isPolishedTool(name) {
		ev.RawOutput = result
	}
	return ev
}

func completeContent(name, result string, args map[string]any) (string, bool) {
	if text, ok, used := runCompletionFormatter(name, result, args); used {
		if ok {
			return text, true
		}
		if trimmed := officialTruncate(result, 5000); strings.TrimSpace(result) != "" {
			return trimmed, true
		}
		if result == "" {
			return officialTruncate("", 5000), true
		}
		return "", false
	}
	if text, ok := formatGenericStructured(name, result, isPolishedTool(name)); ok {
		return text, true
	}
	return officialTruncate(result, 5000), strings.TrimSpace(result) != "" || result == ""
}

func runCompletionFormatter(name, result string, args map[string]any) (string, bool, bool) {
	switch name {
	case "todo":
		text, ok := formatTodoResult(result)
		return text, ok, true
	case "read_file":
		text, ok := formatReadFileResult(result, args)
		return text, ok, true
	case "write_file", "patch":
		text, ok := formatEditResult(name, result, args)
		return text, ok, true
	case "search_files":
		text, ok := formatSearchFilesResult(result, args)
		return text, ok, true
	case "execute_code":
		text, ok := formatExecuteCodeResult(result, args)
		return text, ok, true
	case "process":
		text, ok := formatProcessResult(result, args)
		return text, ok, true
	case "delegate_task":
		text, ok := formatDelegateResult(result, args)
		return text, ok, true
	case "session_search":
		text, ok := formatSessionSearchResult(result, args)
		return text, ok, true
	case "memory":
		text, ok := formatMemoryResult(result, args)
		return text, ok, true
	case "skill_view":
		text, ok := formatSkillViewResult(result, args)
		return text, ok, true
	case "skill_manage":
		text, ok := formatSkillManageResult(result, args)
		return text, ok, true
	case "web_search":
		text, ok := formatWebSearchResult(result, args)
		return text, ok, true
	case "browser_navigate", "browser_snapshot", "browser_vision", "browser_get_images":
		text, ok := formatBrowserResult(name, result, args)
		return text, ok, true
	case "vision_analyze", "image_generate", "cronjob":
		text, ok := formatMediaOrCronResult(name, result, args)
		return text, ok, true
	default:
		return "", false, false
	}
}

func structuredDict(result string) (map[string]any, bool) {
	v := jsonLoadsMaybe(result)
	m, ok := asDataMap(v)
	return m, ok
}

func formatReadFileResult(result string, args map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	if truthy(data["error"]) && !truthy(data["content"]) {
		return "Read failed: " + displayVal(data["error"]), true
	}
	content, ok := data["content"].(string)
	if !ok {
		return "", false
	}
	var rangeBits []string
	if args == nil {
		args = map[string]any{}
	}
	if truthy(args["offset"]) {
		rangeBits = append(rangeBits, "from line "+displayVal(args["offset"]))
	}
	if truthy(args["limit"]) {
		rangeBits = append(rangeBits, "limit "+displayVal(args["limit"]))
	}
	path := "file"
	if v := args["path"]; truthy(v) {
		path = strings.TrimSpace(displayVal(v))
	} else if v := data["path"]; truthy(v) {
		path = strings.TrimSpace(displayVal(v))
	}
	header := "Read " + path
	if len(rangeBits) > 0 {
		header += " (" + strings.Join(rangeBits, ", ") + ")"
	}
	if _, has := data["total_lines"]; has && data["total_lines"] != nil {
		header += " — " + displayVal(data["total_lines"]) + " total lines"
	}
	return officialTruncate(header+"\n\n"+fenceText(content, ""), 5000), true
}

func formatSearchFilesResult(result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	if files, ok := asList(data["files"]); ok {
		shown := len(files)
		if shown > 20 {
			shown = 20
		}
		total := len(files)
		if _, has := data["total_count"]; has && data["total_count"] != nil {
			if n, ok := asInt(data["total_count"]); ok {
				total = n
			}
		}
		lines := []string{"File search results", fmt.Sprintf("Found %s; showing %d.", plural(total, "file", ""), shown), ""}
		for _, path := range files[:shown] {
			lines = append(lines, "- "+displayVal(path))
		}
		if truthy(data["truncated"]) || len(files) > shown {
			lines = append(lines, "", "Results truncated. Narrow the search, add path/file_glob, or use offset to page.")
		}
		return officialTruncate(strings.Join(lines, "\n"), 7000), true
	}
	matches, ok := asList(data["matches"])
	if !ok {
		return "", false
	}
	shown := len(matches)
	if shown > 12 {
		shown = 12
	}
	total := len(matches)
	if _, has := data["total_count"]; has && data["total_count"] != nil {
		if n, ok := asInt(data["total_count"]); ok {
			total = n
		}
	}
	lines := []string{"Search results", fmt.Sprintf("Found %s; showing %d.", plural(total, "match", "es"), shown), ""}
	for _, match := range matches[:shown] {
		m, ok := asStringMap(match)
		if !ok {
			lines = append(lines, "- "+displayVal(match))
			continue
		}
		path := displayVal(firstTruthy(m, "path", "file", "filename"))
		if path == "" {
			path = "?"
		}
		line := firstTruthy(m, "line", "line_number")
		if truthy(line) {
			lines = append(lines, fmt.Sprintf("- %s:%s", path, displayVal(line)))
		} else {
			lines = append(lines, "- "+path)
		}
		content := strings.TrimSpace(displayVal(firstTruthy(m, "content", "text")))
		if content != "" {
			lines = append(lines, "  "+officialTruncate(strings.Join(strings.Fields(content), " "), 300))
		}
	}
	if truthy(data["truncated"]) || len(matches) > shown {
		lines = append(lines, "", "Results truncated. Narrow the search, add file_glob, or use offset to page.")
	}
	return officialTruncate(strings.Join(lines, "\n"), 7000), true
}

func formatExecuteCodeResult(result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		if s, ok := nonemptyString(result); ok {
			return officialTruncate(s, 5000), true
		}
		return "", false
	}
	var parts []string
	if data["exit_code"] != nil {
		parts = append(parts, "Exit code: "+displayVal(data["exit_code"]))
	} else {
		parts = append(parts, "Execution complete")
	}
	if truthy(data["stdout_truncated"]) {
		total, tOK := asInt(data["stdout_bytes_total"])
		captured, cOK := asInt(data["stdout_bytes_captured"])
		omitted, oOK := asInt(data["stdout_bytes_omitted"])
		if tOK && cOK && oOK {
			parts = append(parts, "", fmt.Sprintf("Output truncated: captured %s of %s bytes (%s omitted).", commaInt(int64(captured)), commaInt(int64(total)), commaInt(int64(omitted))))
		} else {
			parts = append(parts, "", "Output truncated.")
		}
	}
	for _, item := range []struct{ key, label, val string }{
		{"warning", "Warning:", strings.TrimSpace(displayVal(data["warning"]))},
		{"output", "Output:", displayVal(data["output"])},
		{"error", "Error:", displayVal(data["error"])},
	} {
		if item.val != "" {
			parts = append(parts, "", item.label, item.val)
		}
	}
	return officialTruncate(strings.Join(parts, "\n"), 5000), true
}

func formatProcessResult(result string, args map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		if s, ok := nonemptyString(result); ok {
			return officialTruncate(s, 5000), true
		}
		return "", false
	}
	if data["success"] == false && truthy(data["error"]) {
		return "Process error: " + displayVal(data["error"]), true
	}
	action := argStringDef(args, "process", "action")
	if processes, ok := asList(data["processes"]); ok {
		lines := []string{fmt.Sprintf("Processes: %d", len(processes))}
		shown := len(processes)
		if shown > 20 {
			shown = 20
		}
		for _, proc := range processes[:shown] {
			m, ok := asStringMap(proc)
			if !ok {
				lines = append(lines, "- "+displayVal(proc))
				continue
			}
			status := displayVal(m["status"])
			if status == "" {
				if truthy(m["exited"]) {
					status = "exited"
				} else {
					status = "running"
				}
			}
			bits := []string{status}
			if m["pid"] != nil {
				bits = append(bits, "pid "+displayVal(m["pid"]))
			}
			if m["exit_code"] != nil {
				bits = append(bits, "exit "+displayVal(m["exit_code"]))
			}
			cmd := strings.TrimSpace(displayVal(m["command"]))
			sid := displayVal(firstTruthy(m, "session_id", "id"))
			if sid == "" {
				sid = "?"
			}
			line := fmt.Sprintf("- `%s` — %s", sid, strings.Join(bits, ", "))
			if cmd != "" {
				if len(cmd) > 120 {
					cmd = cmd[:120]
				}
				line += " — " + cmd
			}
			lines = append(lines, line)
		}
		lines = append(lines, moreTrailer(len(processes), 20, " process(es)")...)
		return strings.Join(lines, "\n"), true
	}
	status := strings.TrimSpace(displayVal(firstTruthy(data, "status", "state")))
	if status == "" {
		status = action
	}
	sid := strings.TrimSpace(displayVal(data["session_id"]))
	if sid == "" {
		sid = strings.TrimSpace(displayVal(args["session_id"]))
	}
	header := fmt.Sprintf("Process %s: %s", action, status)
	if sid != "" {
		header += " (`" + sid + "`)"
	}
	lines := []string{header}
	for _, item := range []struct{ key, label string }{
		{"command", "Command"}, {"pid", "PID"}, {"exit_code", "Exit code"}, {"returncode", "Exit code"}, {"lines", "Lines"},
	} {
		if data[item.key] != nil {
			lines = append(lines, fmt.Sprintf("- **%s:** %s", item.label, displayVal(data[item.key])))
		}
	}
	output := firstTruthy(data, "output", "new_output", "log", "stdout")
	errorv := firstTruthy(data, "error", "stderr")
	if truthy(output) {
		lines = append(lines, "", "Output:", officialTruncate(displayVal(output), 5000))
	}
	if truthy(errorv) {
		lines = append(lines, "", "Error:", officialTruncate(displayVal(errorv), 2000))
	}
	if truthy(data["message"]) && !truthy(output) && !truthy(errorv) {
		lines = append(lines, displayVal(data["message"]))
	}
	return officialTruncate(strings.Join(lines, "\n"), 7000), true
}

func formatDelegateResult(result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	results, ok := asList(data["results"])
	if !ok {
		if truthy(data["error"]) {
			return "Delegation failed: " + displayVal(data["error"]), true
		}
		return "", false
	}
	header := "Delegation results: " + plural(len(results), "task", "")
	if data["total_duration_seconds"] != nil {
		header += " in " + displayVal(data["total_duration_seconds"]) + "s"
	}
	lines := []string{header}
	icon := map[string]string{"completed": "✅", "failed": "✗", "error": "✗", "timeout": "⏱", "interrupted": "⚠"}
	for _, item := range results {
		m, ok := asStringMap(item)
		if !ok {
			lines = append(lines, "- "+displayVal(item))
			continue
		}
		status := displayVal(m["status"])
		if status == "" {
			status = "unknown"
		}
		idx := "?"
		if n, ok := asInt(m["task_index"]); ok {
			idx = displayVal(n + 1)
		}
		mark := "•"
		if ic, ok := icon[status]; ok {
			mark = ic
		}
		line := fmt.Sprintf("%s Task %s: %s", mark, idx, status)
		var bits []string
		if truthy(m["model"]) {
			bits = append(bits, displayVal(m["model"]))
		}
		if truthy(m["_child_role"]) {
			bits = append(bits, "role="+displayVal(m["_child_role"]))
		}
		if m["duration_seconds"] != nil {
			bits = append(bits, displayVal(m["duration_seconds"])+"s")
		}
		if len(bits) > 0 {
			line += " (" + strings.Join(bits, ", ") + ")"
		}
		lines = append(lines, "", line)
		if v := strings.TrimSpace(displayVal(m["summary"])); v != "" {
			lines = append(lines, officialTruncate(v, 1200))
		}
		if v := strings.TrimSpace(displayVal(m["error"])); v != "" {
			lines = append(lines, "Error: "+officialTruncate(v, 800))
		}
		if trace, ok := asList(m["tool_trace"]); ok {
			var names []string
			for _, t := range trace {
				tm, ok := asStringMap(t)
				if !ok {
					continue
				}
				name := displayVal(tm["tool"])
				if name == "" {
					name = "?"
				}
				names = append(names, name)
			}
			if len(names) > 0 {
				extra := ""
				shown := names
				if len(shown) > 12 {
					extra = fmt.Sprintf(" (+%d)", len(shown)-12)
					shown = shown[:12]
				}
				lines = append(lines, "Tools: "+strings.Join(shown, ", ")+extra)
			}
		}
	}
	return officialTruncate(strings.Join(lines, "\n"), 8000), true
}

func formatSessionSearchResult(result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	if data["success"] == false {
		err := "unknown error"
		if truthy(data["error"]) {
			err = displayVal(data["error"])
		}
		return "Session search failed: " + err, true
	}
	results, ok := asList(data["results"])
	if !ok {
		return "", false
	}
	recent := displayVal(data["mode"]) == "recent" || (data["mode"] == nil && true && false)
	if data["mode"] == nil {
		recent = false // official (data.get("mode") or "search") == "recent"
	} else {
		recent = displayVal(data["mode"]) == "recent"
	}
	var lines []string
	if recent {
		lines = []string{"Recent sessions"}
	} else {
		head := "Session search results"
		if q := data["query"]; truthy(q) {
			head += " for `" + displayVal(q) + "`"
		}
		lines = []string{head}
	}
	if len(results) == 0 {
		msg := "No matching sessions found."
		if truthy(data["message"]) {
			msg = displayVal(data["message"])
		}
		lines = append(lines, msg)
		return strings.Join(lines, "\n"), true
	}
	for _, item := range results {
		m, ok := asStringMap(item)
		if !ok {
			continue
		}
		title := strings.TrimSpace(displayVal(firstTruthy(m, "title", "when")))
		if title == "" {
			title = "Untitled session"
		}
		when := strings.TrimSpace(displayVal(firstTruthy(m, "last_active", "started_at", "when")))
		count := m["message_count"]
		var metaParts []string
		if when != "" {
			metaParts = append(metaParts, when)
		}
		if src := strings.TrimSpace(displayVal(m["source"])); src != "" {
			metaParts = append(metaParts, src)
		}
		if count != nil {
			metaParts = append(metaParts, displayVal(count)+" msgs")
		}
		sid := displayVal(m["session_id"])
		if sid == "" {
			sid = "?"
		}
		line := fmt.Sprintf("- **%s** (`%s`)", title, sid)
		if len(metaParts) > 0 {
			line += " — " + strings.Join(metaParts, ", ")
		}
		lines = append(lines, line)
		summary := strings.TrimSpace(displayVal(firstTruthy(m, "summary", "preview")))
		if summary != "" {
			lines = append(lines, "  "+officialTruncate(strings.Join(strings.Fields(summary), " "), 500))
		}
	}
	return officialTruncate(strings.Join(lines, "\n"), 7000), true
}

func formatMemoryResult(result string, args map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	action := argStringDef(args, "memory", "action")
	target := displayVal(data["target"])
	if target == "" {
		target = displayVal(args["target"])
	}
	if target == "" {
		target = "memory"
	}
	if data["success"] == false {
		lines := []string{fmt.Sprintf("✗ Memory %s failed (%s)", action, target), displayVal(data["error"])}
		if !truthy(data["error"]) {
			lines[1] = "unknown error"
		}
		if matches, ok := asList(data["matches"]); ok && len(matches) > 0 {
			lines = append(lines, "Matches:")
			shown := len(matches)
			if shown > 5 {
				shown = 5
			}
			for _, m := range matches[:shown] {
				lines = append(lines, "- "+officialTruncate(displayVal(m), 160))
			}
		}
		return strings.Join(lines, "\n"), true
	}
	lines := []string{fmt.Sprintf("✅ Memory %s saved (%s)", action, target)}
	if truthy(data["message"]) {
		lines = append(lines, displayVal(data["message"]))
	}
	if data["entry_count"] != nil {
		lines = append(lines, "Entries: "+displayVal(data["entry_count"]))
	}
	if truthy(data["usage"]) {
		lines = append(lines, "Usage: "+displayVal(data["usage"]))
	}
	if prev := argString(args, "content", "old_text"); prev != "" {
		lines = append(lines, "Preview: "+officialTruncate(prev, 300))
	}
	return strings.Join(lines, "\n"), true
}

func formatEditResult(name, result string, args map[string]any) (string, bool) {
	path := "file"
	if args != nil && truthy(args["path"]) {
		path = strings.TrimSpace(displayVal(args["path"]))
	}
	done := "✅ " + name + " completed"
	if path != "" {
		done += " for `" + path + "`"
	}
	data, ok := structuredDict(result)
	if !ok {
		if s, ok := nonemptyString(result); ok {
			return officialTruncate(s, 3000), true
		}
		return done, true
	}
	if text := failureText(data, name+" failed for "+path); text != "" {
		return text, true
	}
	lines := []string{done}
	if msg := strings.TrimSpace(displayVal(data["message"])); msg != "" {
		lines = append(lines, msg)
	}
	repl := data["replacements"]
	if !truthy(repl) {
		repl = data["replacement_count"]
	}
	if repl != nil && (truthy(data["replacements"]) || truthy(data["replacement_count"])) {
		lines = append(lines, "Replacements: "+displayVal(repl))
	}
	if files, ok := asList(data["files_modified"]); ok && len(files) > 0 {
		shown := files
		if len(shown) > 8 {
			shown = shown[:8]
		}
		var parts []string
		for _, f := range shown {
			parts = append(parts, "`"+displayVal(f)+"`")
		}
		lines = append(lines, "Files: "+strings.Join(parts, ", "))
	}
	return strings.Join(lines, "\n"), true
}

func formatSkillViewResult(result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	if data["success"] == false {
		err := "unknown error"
		if truthy(data["error"]) {
			err = displayVal(data["error"])
		}
		return "Skill view failed: " + err, true
	}
	content := displayVal(data["content"])
	name := displayVal(data["name"])
	if name == "" {
		name = "skill"
	}
	file := displayVal(data["file"])
	if file == "" {
		file = displayVal(data["path"])
	}
	if file == "" {
		file = "SKILL.md"
	}
	lines := []string{"**Skill loaded**", "", "- **Name:** `" + name + "`", "- **File:** `" + file + "`"}
	if desc := strings.TrimSpace(displayVal(data["description"])); desc != "" {
		lines = append(lines, "- **Description:** "+desc)
	}
	if content != "" {
		lines = append(lines, fmt.Sprintf("- **Content:** %s chars loaded into agent context", commaInt(int64(len(content)))))
	}
	if linked, ok := asStringMap(data["linked_files"]); ok && len(linked) > 0 {
		sum := 0
		for _, v := range linked {
			if list, ok := asList(v); ok {
				sum += len(list)
			}
		}
		lines = append(lines, fmt.Sprintf("- **Linked files:** %d", sum))
	}
	var headings []string
	for _, line := range strings.Split(content, "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "#") {
			h := strings.TrimSpace(strings.TrimLeft(s, "#"))
			if h != "" {
				headings = append(headings, h)
				if len(headings) == 8 {
					break
				}
			}
		}
	}
	if len(headings) > 0 {
		lines = append(lines, "", "**Sections**")
		for _, h := range headings {
			lines = append(lines, "- "+h)
		}
	}
	lines = append(lines, "", "_Full skill content is available to the agent but hidden here to keep ACP readable._")
	return strings.Join(lines, "\n"), true
}

func formatSkillManageResult(result string, args map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	action := argStringDef(args, "manage", "action")
	name := strings.TrimSpace(displayVal(args["name"]))
	if name == "" {
		name = strings.TrimSpace(displayVal(data["name"]))
	}
	if name == "" {
		name = "skill"
	}
	filePath := strings.TrimSpace(displayVal(args["file_path"]))
	if filePath == "" {
		filePath = strings.TrimSpace(displayVal(data["file_path"]))
	}
	if filePath == "" {
		filePath = "SKILL.md"
	}
	status := "✅ Skill updated"
	if data["success"] == false {
		status = "✗ Skill update failed"
	}
	lines := []string{"**" + status + "**", "", "- **Action:** `" + action + "`", "- **Skill:** `" + name + "`"}
	if action != "delete" {
		lines = append(lines, "- **File:** `"+filePath+"`")
	}
	msg := strings.TrimSpace(displayVal(data["message"]))
	if msg == "" {
		msg = strings.TrimSpace(displayVal(data["error"]))
	}
	if msg != "" {
		lines = append(lines, "- **Result:** "+msg)
	}
	repl := data["replacements"]
	if repl == nil {
		repl = data["replacement_count"]
	}
	if repl != nil {
		lines = append(lines, "- **Replacements:** "+displayVal(repl))
	}
	if path := strings.TrimSpace(displayVal(data["path"])); path != "" {
		lines = append(lines, "- **Path:** `"+path+"`")
	}
	return strings.Join(lines, "\n"), true
}

func formatWebSearchResult(result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	var web []any
	if inner, ok := asStringMap(data["data"]); ok {
		web, _ = asList(inner["web"])
	}
	if web == nil {
		web, _ = asList(data["web"])
	}
	if web == nil {
		return "", false
	}
	lines := []string{fmt.Sprintf("Web results: %d", len(web))}
	shown := len(web)
	if shown > 10 {
		shown = 10
	}
	for _, item := range web[:shown] {
		m, ok := asStringMap(item)
		if !ok {
			continue
		}
		url := strings.TrimSpace(displayVal(m["url"]))
		title := strings.TrimSpace(displayVal(firstTruthy(m, "title", "url")))
		if title == "" {
			title = "result"
		}
		line := "• " + title
		if url != "" {
			line += " — " + url
		}
		lines = append(lines, line)
		if desc := strings.TrimSpace(displayVal(m["description"])); desc != "" {
			lines = append(lines, "  "+desc)
		}
	}
	return officialTruncate(strings.Join(lines, "\n"), 5000), true
}

func formatWebExtractResult(result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		return "", false
	}
	if data["success"] == false && truthy(data["error"]) {
		return "Web extract failed: " + displayVal(data["error"]), true
	}
	results, ok := asList(data["results"])
	if !ok {
		return "", false
	}
	var failures []string
	shown := len(results)
	if shown > 10 {
		shown = 10
	}
	for _, item := range results[:shown] {
		m, ok := asStringMap(item)
		if !ok {
			continue
		}
		err := strings.TrimSpace(displayVal(m["error"]))
		if err == "" || err == "None" || err == "null" {
			continue
		}
		url := strings.TrimSpace(displayVal(m["url"]))
		title := strings.TrimSpace(displayVal(m["title"]))
		if title == "" {
			title = url
		}
		if title == "" {
			title = "Untitled"
		}
		where := ""
		if url != "" && url != title {
			where = " — " + url
		}
		failures = append(failures, fmt.Sprintf("- %s%s\n  Error: %s", title, where, officialTruncate(err, 500)))
	}
	if len(failures) == 0 {
		return "", false
	}
	return strings.Join(append([]string{"Web extract failed for " + plural(len(failures), "URL", "")}, failures...), "\n"), true
}

func formatBrowserResult(name, result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		if s, ok := nonemptyString(result); ok {
			return officialTruncate(s, 5000), true
		}
		return "", false
	}
	if text := failureText(data, name+" failed"); text != "" {
		return text, true
	}
	var images any
	if name == "browser_get_images" {
		images = data["images"]
		if images == nil {
			images = data["data"]
		}
	}
	if list, ok := asList(images); ok {
		lines := []string{fmt.Sprintf("Images found: %d", len(list))}
		shown := len(list)
		if shown > 12 {
			shown = 12
		}
		for _, img := range list[:shown] {
			m, ok := asStringMap(img)
			if !ok {
				continue
			}
			url := strings.TrimSpace(displayVal(firstTruthy(m, "url", "src")))
			alt := strings.TrimSpace(displayVal(m["alt"]))
			if alt == "" {
				alt = "image"
			}
			line := "- " + alt
			if url != "" {
				line += " — " + url
			}
			lines = append(lines, line)
		}
		return officialTruncate(strings.Join(lines, "\n"), 5000), true
	}
	title := displayVal(firstTruthy(data, "title", "url", "status"))
	if title == "" {
		title = name
	}
	lines := []string{title}
	if u := data["url"]; truthy(u) && displayVal(u) != title {
		lines = append(lines, displayVal(u))
	}
	if text := strings.TrimSpace(displayVal(firstTruthy(data, "text", "content", "snapshot", "analysis", "message"))); text != "" {
		lines = append(lines, "", officialTruncate(text, 5000))
	}
	return officialTruncate(strings.Join(lines, "\n"), 7000), true
}

func formatMediaOrCronResult(name, result string, _ map[string]any) (string, bool) {
	data, ok := structuredDict(result)
	if !ok {
		if s, ok := nonemptyString(result); ok {
			return officialTruncate(s, 5000), true
		}
		return "", false
	}
	if text := failureText(data, name+" failed"); text != "" {
		return text, true
	}
	lines := []string{"✅ " + name + " completed"}
	for _, k := range []string{"file_path", "path", "url", "image_url", "job_id", "id", "status", "message", "next_run"} {
		if truthy(data[k]) {
			lines = append(lines, fmt.Sprintf("- **%s:** %s", k, displayVal(data[k])))
		}
	}
	return strings.Join(lines, "\n"), true
}

var priorityKeys = []string{
	"message", "status", "id", "task_id", "issue_id", "title", "name", "entity_id",
	"state", "service", "url", "path", "file_path", "count", "total", "next_run",
}

func formatGenericStructured(toolName, result string, fallbackToText bool) (string, bool) {
	v := jsonLoadsMaybe(result)
	if list, ok := asList(v); ok {
		lines := []string{fmt.Sprintf("%s: %s", toolName, plural(len(list), "item", ""))}
		shown := list
		if len(shown) > 12 {
			shown = shown[:12]
		}
		for _, item := range shown {
			if _, isObj := asStringMap(item); isObj || asListOk(item) {
				lines = append(lines, formatStructuredValue("", item, 0, 2, 6)...)
			} else {
				lines = append(lines, "- "+officialTruncate(displayVal(item), 240))
			}
		}
		lines = append(lines, moreTrailer(len(list), 12, " items")...)
		return officialTruncate(strings.Join(lines, "\n"), 5000), true
	}
	data, ok := asDataMap(v)
	if !ok {
		if fallbackToText {
			if s, ok := nonemptyString(result); ok {
				return s, true
			}
		}
		return "", false
	}
	if text := failureText(data, toolName+" failed"); text != "" {
		return text, true
	}
	head := toolName + " result"
	if data["success"] == true {
		head = "✅ " + toolName + " completed"
	}
	lines := []string{head}
	seen := map[string]bool{}
	for _, key := range priorityKeys {
		if !emptyish(data[key]) {
			seen[key] = true
			lines = append(lines, fmt.Sprintf("- **%s:** %s", key, officialTruncate(displayVal(data[key]), 500)))
		}
	}
	skip := map[string]bool{"success": true, "raw": true, "content": true, "entries": true}
	keys := objectKeys(v)
	for _, key := range keys {
		if seen[key] || skip[key] || emptyish(data[key]) {
			continue
		}
		lines = append(lines, formatStructuredValue(key, data[key], 0, 3, 8)...)
		if len(lines) >= 40 {
			lines = append(lines, "- ... more fields truncated")
			break
		}
	}
	if content, ok := data["content"].(string); ok && strings.TrimSpace(content) != "" {
		lines = append(lines, "", officialTruncate(strings.TrimSpace(content), 1500))
	}
	return officialTruncate(strings.Join(lines, "\n"), 7000), true
}

func asListOk(v any) bool {
	_, ok := asList(v)
	return ok
}

func objectKeys(v any) []string {
	if o, ok := v.(*orderedObj); ok && o != nil {
		return o.keys
	}
	if m, ok := v.(map[string]any); ok {
		var keys []string
		for k := range m {
			keys = append(keys, k)
		}
		return keys
	}
	return nil
}

func formatStructuredValue(key string, value any, indent, maxDepth, maxItems int) []string {
	pad := strings.Repeat("  ", indent)
	bullet := pad + "- "
	label := ""
	if key != "" {
		label = "**" + key + ":**"
	}
	line := func(text string) string {
		if label != "" {
			return bullet + label + " " + text
		}
		return bullet + text
	}
	if emptyish(value) {
		return nil
	}
	if maxDepth <= 0 {
		preview := displayVal(value)
		if _, ok := asStringMap(value); ok || asListOk(value) {
			b, err := json.Marshal(toPlain(value))
			if err == nil {
				preview = string(b)
			}
		}
		return []string{line(officialTruncate(preview, 240))}
	}
	if m, ok := asStringMap(value); ok {
		var lines []string
		if label != "" {
			lines = []string{bullet + label}
		} else {
			lines = []string{fmt.Sprintf("%s%d fields", bullet, mapLen(value))}
		}
		shown := 0
		for _, childKey := range objectKeys(value) {
			child := m[childKey]
			if emptyish(child) {
				continue
			}
			lines = append(lines, formatStructuredValue(childKey, child, indent+1, maxDepth-1, maxItems)...)
			shown++
			if shown >= maxItems {
				n := mapLen(value)
				if n > shown {
					lines = append(lines, fmt.Sprintf("%s  - ... %d more fields", pad, n-shown))
				}
				break
			}
		}
		return lines
	}
	if list, ok := asList(value); ok {
		lines := []string{line(plural(len(list), "item", ""))}
		for i, item := range list {
			if i >= maxItems {
				break
			}
			idx := i + 1
			if im, ok := asStringMap(item); ok {
				headline := strings.TrimSpace(displayVal(firstTruthy(im, "content", "message", "title", "name", "id")))
				if headline != "" {
					lines = append(lines, fmt.Sprintf("%s  %d. %s", pad, idx, officialTruncate(headline, 220)))
					for _, childKey := range []string{"id", "status", "type", "scope", "quality_score", "score", "path", "url"} {
						if !emptyish(im[childKey]) {
							lines = append(lines, fmt.Sprintf("%s    - **%s:** %s", pad, childKey, officialTruncate(displayVal(im[childKey]), 180)))
						}
					}
				} else {
					lines = append(lines, fmt.Sprintf("%s  %d.", pad, idx))
					shown := 0
					for _, childKey := range objectKeys(item) {
						if shown >= maxItems {
							break
						}
						lines = append(lines, formatStructuredValue(childKey, im[childKey], indent+2, maxDepth-1, maxItems)...)
						shown++
					}
				}
			} else if nested, ok := asList(item); ok {
				lines = append(lines, fmt.Sprintf("%s  %d. %d items", pad, idx, len(nested)))
				shown := nested
				if len(shown) > maxItems {
					shown = shown[:maxItems]
				}
				for _, n := range shown {
					lines = append(lines, formatStructuredValue("", n, indent+2, maxDepth-1, maxItems)...)
				}
			} else {
				lines = append(lines, fmt.Sprintf("%s  %d. %s", pad, idx, officialTruncate(displayVal(item), 240)))
			}
		}
		if len(list) > maxItems {
			lines = append(lines, fmt.Sprintf("%s  ... %d more items", pad, len(list)-maxItems))
		}
		return lines
	}
	return []string{line(officialTruncate(displayVal(value), 500))}
}

func mapLen(v any) int {
	if o, ok := v.(*orderedObj); ok && o != nil {
		return len(o.keys)
	}
	if m, ok := v.(map[string]any); ok {
		return len(m)
	}
	return 0
}

func toPlain(v any) any {
	switch t := v.(type) {
	case *orderedObj:
		m := map[string]any{}
		for _, k := range t.keys {
			m[k] = toPlain(t.vals[k])
		}
		return m
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = toPlain(x)
		}
		return out
	default:
		return v
	}
}

func toolResultFailed(result, toolName string) bool {
	if strings.HasPrefix(result, "Error executing tool '") {
		return true
	}
	v := jsonLoadsMaybe(result)
	data, ok := asDataMap(v)
	if !ok {
		return false
	}
	if data["success"] == false || data["ok"] == false {
		return true
	}
	exit := data["exit_code"]
	if exit == nil {
		exit = data["returncode"]
	}
	if n, ok := asInt(exit); ok && n != 0 {
		return true
	}
	return isPolishedTool(toolName) && truthy(data["error"]) && !truthy(data["content"])
}
