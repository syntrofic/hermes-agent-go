package acp

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// Official English typography from locales/en.yaml (D58). Theme/i18n switching
// is leftover.
const (
	previewShellPlusOne     = "%s + %d command"
	previewShellPlusMany    = "%s + %d commands"
	previewDelegateTasks    = "%d tasks: %s"
	previewDelegateParallel = "%d parallel tasks"
	previewTodoVerbUpdating = "updating"
	previewTodoVerbPlanning = "planning"
	previewTodoReading      = "reading task list"
	previewTodoTasks        = "%s %d task(s)"
	previewMissingOldText   = "<missing old_text>"
	previewSendMessageTo    = "to %s: \"%s\""
	previewSessionSearch    = "recall: \"%s\""
	previewNMore            = "%d more"
)

var (
	shellSilentHeads   = map[string]bool{"cd": true, "pushd": true, "popd": true, "export": true, "set": true, "unset": true, "source": true, ".": true, "true": true, "false": true, ":": true}
	shellPipeTailHeads = map[string]bool{"head": true, "tail": true, "wc": true, "sort": true, "uniq": true}
	reEnvAssign        = regexp.MustCompile(`^[A-Za-z_]\w*=`)
	reRedirect         = regexp.MustCompile(`^\d*(?:>>?|<)$`)
	reRedirectFD       = regexp.MustCompile(`^\d*(?:>&|<&)\d+$`)
	reBoundaryEcho     = regexp.MustCompile(`-{2,}|_exit=|(?:^|\s|=)\$[?{]|PIPESTATUS`)
	primaryPreviewArgs = map[string]string{
		"terminal": "command", "web_search": "query", "web_extract": "urls", "read_file": "path",
		"write_file": "path", "patch": "path", "search_files": "pattern", "browser_navigate": "url",
		"browser_click": "ref", "browser_type": "text", "image_generate": "prompt", "text_to_speech": "text",
		"vision_analyze": "question", "skill_view": "name", "skills_list": "category", "cronjob_manage": "action",
		"execute_code": "code", "browser_exec": "code", "delegate_task": "goal",
		"skill_manage": "name",
	}
	fallbackPreviewKeys = []string{"query", "text", "command", "path", "name", "prompt", "code", "goal"}
)

func oneline(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func tailTrunc(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	if limit <= 3 {
		return strings.Repeat(".", limit)
	}
	return text[:limit-3] + "..."
}

func clipText(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:n] + "..."
}

func buildToolTitle(toolName string, args map[string]any) string {
	preview := buildToolPreview(toolName, args, 80)
	if preview == "" {
		return toolName
	}
	return toolName + ": " + preview
}

func buildToolPreview(toolName string, args map[string]any, maxLen int) string {
	if !truthy(args) {
		return ""
	}
	args = redactToolArgsForDisplay(toolName, args)
	if s, ok := previewBuilder(toolName, args, maxLen); ok {
		return s
	}
	return primaryArgPreview(toolName, args, maxLen)
}

func redactToolArgsForDisplay(toolName string, args map[string]any) map[string]any {
	if args == nil {
		return args
	}
	switch toolName {
	case "browser_type":
		text, ok := args["text"].(string)
		if !ok {
			return args
		}
		cp := cloneToolArgs(args)
		cp["text"] = tools.RedactSensitiveTextForce(text)
		return cp
	case "browser_exec":
		code, ok := args["code"].(string)
		if !ok {
			return args
		}
		cp := cloneToolArgs(args)
		cp["code"] = tools.RedactSensitiveTextForce(tools.MaskTypedBrowserText(code))
		return cp
	}
	return args
}

func cloneToolArgs(args map[string]any) map[string]any {
	cp := make(map[string]any, len(args))
	for k, v := range args {
		cp[k] = v
	}
	return cp
}

func previewBuilder(toolName string, args map[string]any, maxLen int) (string, bool) {
	switch toolName {
	case "delegate_task":
		return previewDelegateTask(args, maxLen), true
	case "process_manage":
		return previewProcessManage(args), true
	case "todo_list":
		return previewTodoList(args), true
	case "terminal":
		return previewShell(args, "command", maxLen), true
	case "execute_code":
		return previewShell(args, "code", maxLen), true
	case "read_file":
		return previewReadFile(args, maxLen), true
	case "memory":
		return previewMemory(args), true
	case "send_message":
		return previewSendMessage(args, maxLen), true
	case "skill_view":
		return previewSkillView(args, maxLen), true
	case "clarify":
		return previewClarify(args, maxLen), true
	case "session_search":
		return previewSessionSearchRecall(args), true
	case "browser_exec":
		return previewBrowserExec(args, maxLen), true
	default:
		return "", false
	}
}

func primaryArgPreview(toolName string, args map[string]any, maxLen int) string {
	key, ok := primaryPreviewArgs[toolName]
	if !ok {
		for _, k := range fallbackPreviewKeys {
			if _, has := args[k]; has {
				key = k
				ok = true
				break
			}
		}
	}
	if !ok {
		return ""
	}
	value, has := args[key]
	if !has {
		return ""
	}
	var raw string
	if list, ok := asList(value); ok {
		if len(list) > 0 {
			raw = displayVal(list[0])
		}
	} else {
		raw = displayVal(value)
	}
	preview := oneline(raw)
	if preview == "" {
		return ""
	}
	return tailTrunc(preview, maxLen)
}

func previewShell(args map[string]any, key string, maxLen int) string {
	command, ok := args[key]
	if !ok || command == nil {
		return ""
	}
	sum := summarizeShellCommand(sanitizeCommandForDisplay(displayVal(command)))
	if sum == "" {
		return ""
	}
	return tailTrunc(sum, maxLen)
}

func previewReadFile(args map[string]any, maxLen int) string {
	var path any
	for _, k := range []string{"path", "file", "filepath"} {
		if v, ok := args[k]; ok && v != nil {
			path = v
			break
		}
	}
	if path == nil {
		return ""
	}
	p := strings.ReplaceAll(displayVal(path), "\\", "/")
	label := filepath.Base(p)
	if label == "." || label == "/" || label == "" {
		label = displayVal(path)
	}
	out := strings.TrimSpace(label + " " + readFileLineLabel(args))
	if out == "" {
		return ""
	}
	return tailTrunc(out, maxLen)
}

func readFileLineLabel(args map[string]any) string {
	offset, ok := asInt(args["offset"])
	if !ok || offset <= 0 {
		return ""
	}
	if limit, ok := asInt(args["limit"]); ok && limit > 1 {
		return "L" + itoa(offset) + "-" + itoa(offset+limit-1)
	}
	return "L" + itoa(offset)
}

func itoa(n int) string { return displayVal(n) }

func previewDelegateTask(args map[string]any, maxLen int) string {
	if s := delegateActionPreview(args); s != "" {
		return tailTrunc(s, maxLen)
	}
	if tasks, ok := asList(args["tasks"]); ok && len(tasks) > 0 {
		goals := delegateTaskGoals(tasks, 40)
		var preview string
		if len(goals) > 0 {
			preview = sprintf(previewDelegateTasks, len(goals), strings.Join(goals, " | "))
		} else {
			preview = sprintf(previewDelegateParallel, len(tasks))
		}
		return tailTrunc(preview, maxLen)
	}
	goal, has := args["goal"]
	if !has || goal == nil {
		return ""
	}
	preview := oneline(displayVal(goal))
	if preview == "" {
		return ""
	}
	return tailTrunc(preview, maxLen)
}

func delegateActionPreview(args map[string]any) string {
	action := strings.ToLower(strings.TrimSpace(displayVal(args["action"])))
	switch action {
	case "list", "steer", "stop":
		return strings.TrimSpace(action + " " + strings.TrimSpace(displayVal(args["subagent_id"])))
	default:
		return ""
	}
}

func delegateTaskGoals(tasks []any, perGoalLen int) []string {
	var out []string
	for _, task := range tasks {
		m, ok := asStringMap(task)
		if !ok {
			continue
		}
		g, has := m["goal"]
		label := "?"
		if has && g != nil {
			if s := oneline(displayVal(g)); s != "" {
				label = s
			}
		}
		out = append(out, tailTrunc(label, perGoalLen))
	}
	return out
}

func previewProcessManage(args map[string]any) string {
	action, sid, data, timeout := args["action"], args["session_id"], args["data"], args["timeout"]
	var parts []string
	if truthy(action) {
		parts = append(parts, displayVal(action))
	}
	if truthy(sid) {
		s := displayVal(sid)
		if len(s) > 16 {
			s = s[:16]
		}
		parts = append(parts, s)
	}
	if truthy(data) {
		parts = append(parts, `"`+oneline(clipText(displayVal(data), 20))+`"`)
	}
	if truthy(timeout) && displayVal(action) == "wait" {
		parts = append(parts, displayVal(timeout)+"s")
	}
	return strings.Join(parts, " ")
}

func previewTodoList(args map[string]any) string {
	_, has := args["todos"]
	if !has {
		return previewTodoReading
	}
	verb := previewTodoVerbPlanning
	if truthy(args["merge"]) {
		verb = previewTodoVerbUpdating
	}
	n := 0
	if list, ok := asList(args["todos"]); ok {
		n = len(list)
	} else if args["todos"] == nil {
		return previewTodoReading
	}
	return sprintf(previewTodoTasks, verb, n)
}

func previewMemory(args map[string]any) string {
	op, more := memoryFirstOp(args)
	action := displayVal(op["action"])
	target := displayVal(args["target"])
	switch action {
	case "add":
		content := op["content"]
		if !truthy(content) {
			content = op["new_text"]
		}
		return "+" + target + `: "` + clipText(oneline(displayVal(content)), 25) + `"` + more
	case "replace", "patch", "remove":
		old := oneline(displayVal(op["old_text"]))
		if old == "" {
			old = previewMissingOldText
		}
		if len(old) > 20 {
			old = old[:20]
		}
		mark := "~"
		if action == "remove" {
			mark = "-"
		}
		return mark + target + `: "` + old + `"` + more
	default:
		return action
	}
}

func memoryFirstOp(args map[string]any) (map[string]any, string) {
	ops, ok := asList(args["operations"])
	if !ok || len(ops) == 0 {
		return args, ""
	}
	first, _ := asStringMap(ops[0])
	if first == nil {
		first = map[string]any{}
	}
	more := ""
	if len(ops) > 1 {
		more = " (" + sprintf(previewNMore, len(ops)-1) + ")"
	}
	return first, more
}

func previewSendMessage(args map[string]any, maxLen int) string {
	return sprintf(previewSendMessageTo, coalesce(displayVal(args["target"]), "?"), tailTrunc(oneline(displayVal(args["message"])), 20))
}

func previewSkillView(args map[string]any, maxLen int) string {
	name := oneline(displayVal(args["name"]))
	filePath, hasFile := args["file_path"]
	var label string
	if hasFile && filePath != nil && displayVal(filePath) != "" {
		fp := oneline(displayVal(filePath))
		if name != "" {
			label = name + " → " + fp
		} else {
			label = fp
		}
	} else {
		label = name
	}
	if label == "" {
		return ""
	}
	return tailTrunc(label, maxLen)
}

func previewClarify(args map[string]any, maxLen int) string {
	questions, ok := asList(args["questions"])
	if !ok || len(questions) == 0 {
		return ""
	}
	first, ok := asStringMap(questions[0])
	if !ok {
		return ""
	}
	q := oneline(displayVal(first["question"]))
	if q == "" {
		return ""
	}
	return tailTrunc(q, maxLen)
}

func previewSessionSearchRecall(args map[string]any) string {
	return sprintf(previewSessionSearch, clipText(oneline(displayVal(args["query"])), 25))
}

func previewBrowserExec(args map[string]any, maxLen int) string {
	if label := browserExecStepLabel(args, 80); label != "" {
		return tailTrunc(label, maxLen)
	}
	code := oneline(displayVal(args["code"]))
	if code == "" {
		return ""
	}
	return tailTrunc(code, maxLen)
}

func browserExecStepLabel(args map[string]any, maxChars int) string {
	first := strings.TrimSpace(strings.SplitN(strings.TrimSpace(displayVal(args["code"])), "\n", 2)[0])
	if !strings.HasPrefix(first, "#") {
		return ""
	}
	label := strings.TrimSpace(strings.TrimLeft(first, "#"))
	if label == "" {
		return ""
	}
	if len(label) > maxChars {
		return label[:maxChars-1] + "…"
	}
	return label
}

func sprintf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}

func coalesce(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func scanQuoted(text string) [][3]any {
	// unused helper placeholder; see forEachQuoted
	return nil
}

func forEachQuoted(text string, fn func(i int, ch byte, quoted bool)) {
	var quote byte
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if quote != 0 {
			fn(i, ch, true)
			if ch == quote && (i == 0 || text[i-1] != '\\') {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			fn(i, ch, true)
			continue
		}
		fn(i, ch, false)
	}
}

func splitShellWords(segment string) []string {
	var parts [][]byte
	parts = append(parts, []byte{})
	forEachQuoted(segment, func(_ int, ch byte, quoted bool) {
		if !quoted && (ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\v' || ch == '\f') {
			parts = append(parts, []byte{})
			return
		}
		parts[len(parts)-1] = append(parts[len(parts)-1], ch)
	})
	var out []string
	for _, p := range parts {
		if len(p) > 0 {
			out = append(out, string(p))
		}
	}
	return out
}

func shellBasename(head string) string {
	if i := strings.LastIndex(head, "/"); i >= 0 {
		return head[i+1:]
	}
	return head
}

func stripShellPipeTail(segment string) string {
	words := splitShellWords(segment)
	for i, word := range words {
		if word == "|" {
			next := ""
			if i+1 < len(words) {
				next = words[i+1]
			}
			if shellPipeTailHeads[shellBasename(next)] {
				words = words[:i]
				break
			}
		}
	}
	return strings.TrimSpace(strings.Join(words, " "))
}

func splitShellCompound(command string) []string {
	var raw [][]byte
	raw = append(raw, []byte{})
	skip := false
	forEachQuoted(command, func(i int, ch byte, quoted bool) {
		if skip {
			skip = false
			return
		}
		if !quoted && (strings.HasPrefix(command[i:], "&&") || strings.HasPrefix(command[i:], "||")) {
			raw = append(raw, []byte{})
			skip = true
			return
		}
		if !quoted && (ch == ';' || ch == '\n') {
			raw = append(raw, []byte{})
			return
		}
		raw[len(raw)-1] = append(raw[len(raw)-1], ch)
	})
	var out []string
	for _, buf := range raw {
		s := stripShellPipeTail(strings.TrimSpace(string(buf)))
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func shellHeadWord(segment string) string {
	words := splitShellWords(segment)
	for len(words) > 0 && reEnvAssign.MatchString(words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	return shellBasename(words[0])
}

func cleanShellSegment(segment string) string {
	words := splitShellWords(segment)
	var out []string
	for i := 0; i < len(words); i++ {
		word := words[i]
		if reRedirect.MatchString(word) {
			i++ // operator + target
			continue
		}
		if reRedirectFD.MatchString(word) {
			continue
		}
		out = append(out, word)
	}
	return strings.TrimSpace(strings.Join(out, " "))
}

func isShellBoundaryEcho(segment string) bool {
	words := splitShellWords(segment)
	if shellBasename(firstWord(words)) != "echo" {
		return false
	}
	return reBoundaryEcho.MatchString(strings.Join(words[1:], " "))
}

func firstWord(words []string) string {
	if len(words) == 0 {
		return ""
	}
	return words[0]
}

func summarizeShellCommand(command string) string {
	original := oneline(command)
	if original == "" {
		return ""
	}
	segments := splitShellCompound(original)
	if len(segments) <= 1 {
		if len(segments) == 0 {
			return original
		}
		if s := cleanShellSegment(segments[0]); s != "" {
			return s
		}
		return original
	}
	var core []string
	for _, segment := range segments {
		cleaned := cleanShellSegment(segment)
		if cleaned != "" && !shellSilentHeads[shellHeadWord(cleaned)] && !isShellBoundaryEcho(cleaned) {
			core = append(core, cleaned)
		}
	}
	if len(core) == 0 {
		return original
	}
	count := len(core) - 1
	if count == 0 {
		return core[0]
	}
	if count == 1 {
		return sprintf(previewShellPlusOne, core[0], count)
	}
	return sprintf(previewShellPlusMany, core[0], count)
}

func sanitizeCommandForDisplay(text string) string {
	if text == "" {
		return ""
	}
	// Official approval-prompt sanitizer. Ordinary ASCII is unchanged; hidden
	// controls, blank-line runs and long padding become visible markers.
	out := escapeNonASCIIRuns(text, false)
	out = approvalBlankRE.ReplaceAllStringFunc(out, func(m string) string {
		n := strings.Count(m, "\n") - 1
		return fmt.Sprintf("\n⟨+%d blank lines⟩\n", n)
	})
	return applyApprovalPad(out)
}

var (
	approvalNonASCII = regexp.MustCompile(`[^\x20-\x7e\t\n]+`)
	approvalBlankRE  = regexp.MustCompile(`\n(?:[ \t\x{00a0}\x{1680}\x{2000}-\x{200a}\x{202f}\x{205f}\x{3000}]*\n){3,}`)
)

func escapeNonASCIIRuns(text string, prose bool) string {
	return approvalNonASCII.ReplaceAllStringFunc(text, func(run string) string {
		return escapeApprovalRun(run, prose)
	})
}

func escapeApprovalRun(run string, prose bool) string {
	var b strings.Builder
	for i := 0; i < len(run); {
		r, size := utf8.DecodeRuneInString(run[i:])
		j := i + size
		n := 1
		for j < len(run) {
			r2, s2 := utf8.DecodeRuneInString(run[j:])
			if r2 != r {
				break
			}
			n++
			j += s2
		}
		if approvalHidden(r, prose) {
			esc := unicodeEscape(r)
			if n >= 4 {
				fmt.Fprintf(&b, "⟨%s ×%d⟩", esc, n)
			} else {
				b.WriteString(strings.Repeat(esc, n))
			}
		} else {
			b.WriteString(run[i:j])
		}
		i = j
	}
	return b.String()
}

func approvalHidden(r rune, prose bool) bool {
	if prose {
		return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) || proseBidi[r]
	}
	return approvalBlankGlyphs[r] || unicode.Is(unicode.C, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

var proseBidi = map[rune]bool{
	'\u202a': true, '\u202b': true, '\u202c': true, '\u202d': true, '\u202e': true,
	'\u2066': true, '\u2067': true, '\u2068': true, '\u2069': true,
}

var approvalBlankGlyphs = func() map[rune]bool {
	m := map[rune]bool{}
	for _, r := range []rune("\u034f\u115f\u1160\u17b4\u17b5\u180b\u180c\u180d\u180f\u2800\u3164\uffa0") {
		m[r] = true
	}
	for r := rune(0xFE00); r <= 0xFE0F; r++ {
		m[r] = true
	}
	for r := rune(0xE0100); r <= 0xE01EF; r++ {
		m[r] = true
	}
	return m
}()

func unicodeEscape(r rune) string {
	// Official str.encode("unicode_escape"): ASCII-incompatible runes as \uXXXX / \UXXXXXXXX / \xHH.
	if r < 0x100 {
		return fmt.Sprintf("\\x%02x", r)
	}
	if r < 0x10000 {
		return fmt.Sprintf("\\u%04x", r)
	}
	return fmt.Sprintf("\\U%08x", r)
}

func applyApprovalPad(text string) string {
	var b strings.Builder
	i := 0
	for i < len(text) {
		if i == 0 || text[i-1] == '\n' {
			if loc := leadingSpaceRun(text[i:]); loc >= 65 {
				fmt.Fprintf(&b, " ⟨+%d whitespace chars⟩ ", loc)
				i += loc
				continue
			}
		}
		if i > 0 && !isSpaceish(text[i-1]) && text[i-1] != '\n' {
			if loc := spaceRun(text[i:]); loc >= 21 {
				fmt.Fprintf(&b, " ⟨+%d whitespace chars⟩ ", loc)
				i += loc
				continue
			}
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

func isSpaceish(ch byte) bool {
	return ch == ' ' || ch == '\t'
}

func spaceRun(s string) int {
	n := 0
	for _, r := range s {
		if !approvalSpaceRune(r) {
			break
		}
		n += utf8.RuneLen(r)
	}
	return n
}

func leadingSpaceRun(s string) int { return spaceRun(s) }

func approvalSpaceRune(r rune) bool {
	switch r {
	case ' ', '\t', '\u00a0', '\u1680', '\u202f', '\u205f', '\u3000':
		return true
	}
	return r >= '\u2000' && r <= '\u200a'
}
