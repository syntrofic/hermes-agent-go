package slash

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	noActiveAgent = "(._.) No active agent -- send a message first."

	usageNoAPICalls      = "(._.) No API calls made yet in this session."
	usageUnknownSub      = "Unknown /usage subcommand: {args}. Try /usage or /usage reset [--force]."
	usageHeaderSession   = "📊 Session Token Usage"
	usageLabelModel      = "Model:"
	usageLabelInput      = "Input tokens:"
	usageLabelOutput     = "Output tokens:"
	usageLabelReasoning  = "↳ Reasoning (subset):"
	usageLabelPrompt     = "Prompt tokens (total):"
	usageLabelCompletion = "Completion tokens:"
	usageLabelTotal      = "Total tokens:"
	usageLabelAPICalls   = "API calls:"
	usageLabelDuration   = "Session duration:"
	usageLabelContext    = "Current context:"
	usageLabelMessages   = "Messages:"
	usageLabelCompress   = "Compressions:"
	usageLabelCache      = "Prompt cache:"

	verboseUsage         = "Usage: /verbose [off|new|all|verbose] · /verbose focus [on|off|status]"
	verboseFocusUsage    = "Usage: /verbose focus [on|off|status]"
	verboseLabelOff      = "Tool progress: OFF"
	verboseDetailOff     = "silent mode, just the final response."
	verboseLabelNew      = "Tool progress: NEW"
	verboseDetailNew     = "show each new tool (skip repeats)."
	verboseLabelAll      = "Tool progress: ALL"
	verboseDetailAll     = "show every tool call."
	verboseLabelVerbose  = "Tool progress: VERBOSE"
	verboseDetailVerbose = "full args, results, and think blocks."

	timestampsUsage = "/timestamps [on|off|status]"
	timestampsLabel = "Message timestamps"
	footerUsage     = "/footer [on|off|status]"
	footerLabel     = "Runtime footer"
	footerFields    = "Fields: {fields}"
	toggleUsage     = "Usage: {usage}"
	stateON         = "ON"
	stateOFF        = "OFF"

	saveNothing    = "(;_;) No conversation to save."
	saveUnknownFmt = "(._.) Unknown format {token} — expected one of: json, md, html"
	saveUsage      = `/save — export the current session to a file
Usage: /save <format> [filename] [redact]

Formats:
  json    full session snapshot (canonical export shape)
  md      readable Markdown transcript
  html    standalone single-file HTML page (shareable, no dependencies)

Options:
  filename   optional output name/path (default: auto-named;
             CLI saves under ~/.hermes/sessions/saved/)
  redact     scrub API keys, tokens, and credentials before writing

Examples:
  /save json
  /save html
  /save md notes.md
  /save html session.html redact`

	retryNoMessages  = "(._.) No messages to retry."
	retryNoUser      = "(._.) No user message found to retry."
	undoNoMessages   = "(._.) No messages to undo."
	undoInvalidCount = "(._.) Invalid count {value} — use /undo or /undo N."

	stopNoneRunning    = "No running background processes."
	agentsRunning      = "Running processes: {count}"
	agentsIdle         = "Agent: idle"
	agentsRunningAgent = "Agent: running"

	queueUsage        = "Usage: /queue <prompt> | /queue list | /queue edit N <prompt> | /queue rm N | /queue move FROM TO | /queue clear"
	queueEmpty        = "Queue is empty."
	queueQueued       = "Queued: {preview}"
	queueQueuedNext   = "Queued for the next turn: {preview}"
	queuePending      = "Queue ({count} pending):"
	queueClearedOne   = "Cleared {count} queued prompt."
	queueClearedOther = "Cleared {count} queued prompts."
	queueRemoved      = "Removed queue item {index}: {preview}"
	queueItemNotFound = "Queue item {index} not found. Current size: {size}"
	queueUsageEdit    = "Usage: /queue edit <number> <new prompt>"
	queueUsageRemove  = "Usage: /queue rm <number>"
	queueUpdated      = "Updated queue item {index}: {preview}"
	queueUsageMove    = "Usage: /queue move <from> <to>"
	queueMoveOOR      = "Queue move out of range. Current size: {size}"
	queueMoved        = "Moved queue item {source} to {destination}."
	queueUsageAdd     = "Usage: /queue add <prompt>"

	steerUsage         = "Usage: /steer <prompt>"
	steerNoAgent       = "No agent running; queued as next turn: {preview}"
	steerRejectedEmpty = "Steer rejected (empty payload)."

	copyNothingYet       = "Nothing to copy yet."
	copyUsage            = "Usage: /copy [number]"
	copyInvalidNumber    = "Invalid response number. Use 1-{max}."
	copyNothingResponses = "Nothing to copy in assistant responses yet."
	copyNothingResponse  = "Nothing to copy in that assistant response."

	insightsNoData = "No session data yet."

	approvalsShow  = "Approval mode: {mode} (persistent profile setting)."
	approvalsUsage = "Usage: /approvals [manual|smart|off]"

	bgUsage  = "Usage: /bg <prompt>\nExample: /bg Summarize the top HN stories today\n(For a side question about this conversation, use /btw <question>.)\nThe task runs in a separate session and results display here when done."
	btwUsage = "Usage: /btw <question>\nExample: /btw which file was that error in?\nAnswers a quick question about this conversation without interrupting it.\n(For an independent background task, use /bg <prompt>.)"

	reasoningEffortLine   = "Reasoning effort:  {level}"
	reasoningDisplayLine  = "Reasoning display: {display} ({full})"
	reasoningUsage        = "Usage: /reasoning <none|minimal|low|medium|high|xhigh|max|ultra|show|hide|full|clamp> [--global]"
	reasoningLevelDefault = "medium (default)"
	reasoningDisplayOn    = "on ✓"
	reasoningDisplayOff   = "off"
	reasoningFullState    = "full"
	reasoningClamped      = "clamped to 10 lines"

	debugPrivacyNotice = `⚠️  This uploads a debug SUMMARY to a PUBLIC paste service (anyone with the
    link can read it). The summary is built from an allowlist and contains:
  • Hermes, Python and OS versions, and the install kind
  • Names of connected platforms and configured built-in toolsets
  • Which config.yaml keys are set (key names only, never values)
  • Counts of warnings/errors by logger, exception class and HTTP status

It contains NO log lines, message text, user names/IDs, paths or config
values. Full (secret-redacted) logs are never sent to the public paste: use
` + "`hermes debug share --nous`" + ` to send them to private Nous storage instead.

Pastes auto-delete after 6 hours. If paste.rs is unreachable the upload
falls back to dpaste.com, which keeps it for the --expire window
(default: 1 day) and CANNOT be deleted with ` + "`hermes debug delete`" + `.

Use --local to view everything on this machine without uploading.
`
)

var verboseCycle = []string{"off", "new", "all", "verbose"}

var verboseLabels = map[string][2]string{
	"off":     {verboseLabelOff, verboseDetailOff},
	"new":     {verboseLabelNew, verboseDetailNew},
	"all":     {verboseLabelAll, verboseDetailAll},
	"verbose": {verboseLabelVerbose, verboseDetailVerbose},
}

var toggleOnWords = map[string]bool{"on": true, "enable": true, "true": true, "1": true}
var toggleOffWords = map[string]bool{"off": true, "disable": true, "false": true, "0": true}

var saveFormats = map[string]string{"json": "json", "snapshot": "json", "md": "md", "markdown": "md", "html": "html"}

func cmdContext(args, _ string, env *Env) Result {
	if !env.HasAgent {
		return textResult("  " + noActiveAgent)
	}
	// Official 5×20 grid needs the context-breakdown engine; do not invent a gauge.
	_ = args
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "context"))
}

func cmdUsage(args, _ string, env *Env) Result {
	fields := strings.Fields(args)
	if len(fields) > 0 {
		if strings.EqualFold(fields[0], "reset") {
			return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "usage"))
		}
		return textResult("  " + strings.ReplaceAll(usageUnknownSub, "{args}", strings.TrimSpace(args)))
	}
	if !env.HasAgent {
		return textResult(noActiveAgent)
	}
	if env.APICalls == 0 {
		return textResult(usageNoAPICalls)
	}
	return textResult(renderUsageSession(env))
}

func renderUsageSession(env *Env) string {
	model := env.Model
	if model == "" {
		model = "(unset)"
	}
	dur := env.SessionDuration
	if dur == "" {
		dur = "0s"
	}
	var b strings.Builder
	b.WriteString("  " + usageHeaderSession + "\n")
	b.WriteString("  " + strings.Repeat("─", 40) + "\n")
	row := func(label, value string) {
		b.WriteString(fmt.Sprintf("  %-26s %s\n", label, value))
	}
	row(usageLabelModel, model)
	row(usageLabelInput, padComma(env.InputTokens))
	row(usageLabelOutput, padComma(env.OutputTokens))
	if env.ReasoningTokens > 0 {
		row(usageLabelReasoning, padComma(env.ReasoningTokens))
	}
	row(usageLabelPrompt, padComma(env.PromptTokens))
	row(usageLabelCompletion, padComma(env.CompletionTokens))
	total := env.TotalTokens
	if total == 0 {
		total = env.InputTokens + env.OutputTokens
	}
	row(usageLabelTotal, padComma(total))
	row(usageLabelAPICalls, padComma(env.APICalls))
	row(usageLabelDuration, fmt.Sprintf("%10s", dur))
	b.WriteString("  " + strings.Repeat("─", 40) + "\n")
	used, max := env.ContextUsed, env.ContextMax
	pct := 0
	if max > 0 {
		pct = used * 100 / max
		if pct > 100 {
			pct = 100
		}
	}
	ctx := fmt.Sprintf("%s / %s (%d%%)", formatIntComma(used), formatIntComma(max), pct)
	b.WriteString(fmt.Sprintf("  %-17s %s\n", usageLabelContext, ctx))
	msgs := env.MessageCount
	if msgs == 0 {
		msgs = len(env.History)
	}
	b.WriteString(fmt.Sprintf("  %-17s %d\n", usageLabelMessages, msgs))
	b.WriteString(fmt.Sprintf("  %-17s %d\n", usageLabelCompress, env.Compressions))
	return b.String()
}

func padComma(n int) string {
	return fmt.Sprintf("%10s", formatIntComma(n))
}

func cmdVerbose(args, _ string, env *Env) Result {
	word, rest, _ := strings.Cut(strings.TrimSpace(args), " ")
	word = strings.ToLower(word)
	rest = strings.TrimSpace(rest)
	if word == "" {
		mode := env.ToolProgressMode
		idx := 2 // official default "all" when the live mode is unknown
		for i, m := range verboseCycle {
			if m == mode {
				idx = i
				break
			}
		}
		next := verboseCycle[(idx+1)%len(verboseCycle)]
		env.ToolProgressMode = next
		return textResult(verboseLine(next))
	}
	if pair, ok := verboseLabels[word]; ok {
		_ = pair
		env.ToolProgressMode = word
		return textResult(verboseLine(word))
	}
	if word == "focus" {
		if rest == "" || rest == "status" {
			return textResult("  " + verboseFocusUsage)
		}
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "verbose"))
	}
	return textResult("  " + verboseUsage)
}

func verboseLine(mode string) string {
	pair := verboseLabels[mode]
	return pair[0] + " — " + pair[1]
}

func cmdTimestamps(args, _ string, env *Env) Result {
	return toggleSetting(strings.ToLower(strings.TrimSpace(args)), &env.ShowTimestamps, timestampsLabel, timestampsUsage, "")
}

func cmdFooter(args, _ string, env *Env) Result {
	fields := env.FooterFields
	if len(fields) == 0 {
		fields = []string{"model", "context_pct", "cwd"}
	}
	status := "\n  " + strings.ReplaceAll(footerFields, "{fields}", strings.Join(fields, ", "))
	return toggleSetting(strings.ToLower(strings.TrimSpace(args)), &env.FooterEnabled, footerLabel, footerUsage, status)
}

func toggleSetting(arg string, current *bool, label, usage, statusLine string) Result {
	switch {
	case arg == "status" || arg == "?":
		state := stateOFF
		if *current {
			state = stateON
		}
		out := "  " + label + ": " + state
		if statusLine != "" {
			out += statusLine
		}
		return textResult(out)
	case toggleOnWords[arg]:
		*current = true
		return textResult("  " + label + ": " + stateON)
	case toggleOffWords[arg]:
		*current = false
		return textResult("  " + label + ": " + stateOFF)
	case arg == "":
		*current = !*current
		state := stateOFF
		if *current {
			state = stateON
		}
		return textResult("  " + label + ": " + state)
	default:
		return textResult("  " + strings.ReplaceAll(toggleUsage, "{usage}", usage))
	}
}

func cmdSave(args, _ string, env *Env) Result {
	parts := strings.Fields(args)
	if len(parts) > 0 {
		last := strings.ToLower(parts[len(parts)-1])
		if last == "redact" || last == "--redact" {
			parts = parts[:len(parts)-1]
		}
	}
	if len(parts) == 0 {
		return textResult(saveUsage)
	}
	if _, ok := saveFormats[strings.ToLower(parts[0])]; !ok {
		tok := strconv.Quote(strings.ToLower(parts[0]))
		// Official Python uses single-quoted repr.
		tok = "'" + strings.ToLower(parts[0]) + "'"
		return textResult(strings.ReplaceAll(saveUnknownFmt, "{token}", tok) + "\n" + saveUsage)
	}
	if len(env.History) == 0 && env.MessageCount == 0 {
		return textResult(saveNothing)
	}
	// json/md/html writers stay explicit not-implemented (no invented export shape).
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "save"))
}

func cmdRetry(_ string, _ string, env *Env) Result {
	if len(env.History) == 0 && env.MessageCount == 0 {
		return textResult(retryNoMessages)
	}
	hasUser := false
	for _, m := range env.History {
		if m.Role == "user" {
			hasUser = true
			break
		}
	}
	if len(env.History) > 0 && !hasUser {
		return textResult(retryNoUser)
	}
	// Actually re-sending the last turn would call a provider. Do not fake it.
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "retry"))
}

func cmdUndo(args, raw string, env *Env) Result {
	n := 1
	fields := strings.Fields(args)
	if len(fields) > 0 {
		v, err := strconv.Atoi(fields[0])
		if err != nil {
			return textResult(strings.ReplaceAll(undoInvalidCount, "{value}", "'"+fields[0]+"'"))
		}
		if v < 1 {
			n = 1
		} else {
			n = v
		}
	}
	if len(env.History) == 0 && env.MessageCount == 0 {
		return textResult(undoNoMessages)
	}
	if ok, cancelled := confirmDestructive("undo", env, raw); !ok {
		return cancelled
	}
	_ = n
	// Official success typography names a backup path; do not invent one.
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "undo"))
}

func cmdStop(_ string, _ string, env *Env) Result {
	if env.AgentRunning {
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "stop"))
	}
	return textResult("  " + stopNoneRunning)
}

func cmdAgents(_ string, _ string, env *Env) Result {
	var b strings.Builder
	b.WriteString("  " + strings.ReplaceAll(agentsRunning, "{count}", "0") + "\n")
	if env.AgentRunning {
		b.WriteString("  " + agentsRunningAgent + "\n")
	} else {
		b.WriteString("  " + agentsIdle + "\n")
	}
	return textResult(b.String())
}

func cmdQueue(args, _ string, env *Env) Result {
	payload := strings.TrimSpace(args)
	if payload == "" {
		return queueList(env, true)
	}
	verb, rest, _ := strings.Cut(payload, " ")
	verb, rest = strings.ToLower(verb), strings.TrimSpace(rest)
	switch verb {
	case "add":
		if rest == "" {
			return textResult("  " + queueUsageAdd)
		}
		return queueEnqueue(env, rest)
	case "list":
		return queueList(env, rest == "")
	case "clear":
		if rest != "" {
			return queueEnqueue(env, payload)
		}
		n := len(env.Queue)
		env.Queue = nil
		key := queueClearedOther
		if n == 1 {
			key = queueClearedOne
		}
		return textResult("  " + strings.ReplaceAll(key, "{count}", itoa(n)))
	case "rm":
		return queueRemove(env, rest)
	case "edit":
		return queueEdit(env, rest)
	case "move":
		return queueMove(env, rest)
	default:
		return queueEnqueue(env, payload)
	}
}

func queueEnqueue(env *Env, text string) Result {
	env.Queue = append(env.Queue, text)
	key := queueQueued
	if env.AgentRunning {
		key = queueQueuedNext
	}
	return textResult("  " + strings.ReplaceAll(key, "{preview}", preview80(text)))
}

func queueList(env *Env, withUsage bool) Result {
	if len(env.Queue) == 0 {
		out := "  " + queueEmpty
		if withUsage {
			out += "  " + queueUsage
		}
		return textResult(out)
	}
	var b strings.Builder
	b.WriteString("  " + strings.ReplaceAll(queuePending, "{count}", itoa(len(env.Queue))) + "\n")
	for i, item := range env.Queue {
		b.WriteString("    " + itoa(i+1) + ". " + preview80(strings.ReplaceAll(item, "\n", " ")) + "\n")
	}
	return textResult(b.String())
}

func queueRemove(env *Env, rest string) Result {
	idx, ok := parseQueueIndex(rest)
	if !ok || rest != strings.TrimSpace(rest) || len(strings.Fields(rest)) != 1 {
		return textResult("  " + queueUsageRemove)
	}
	if idx < 1 || idx > len(env.Queue) {
		return textResult("  " + strings.NewReplacer("{index}", itoa(idx), "{size}", itoa(len(env.Queue))).Replace(queueItemNotFound))
	}
	preview := preview80(env.Queue[idx-1])
	env.Queue = append(env.Queue[:idx-1], env.Queue[idx:]...)
	return textResult("  " + strings.NewReplacer("{index}", itoa(idx), "{preview}", preview).Replace(queueRemoved))
}

func queueEdit(env *Env, rest string) Result {
	num, prompt, _ := strings.Cut(strings.TrimSpace(rest), " ")
	prompt = strings.TrimSpace(prompt)
	idx, ok := parseQueueIndex(num)
	if !ok || prompt == "" {
		return textResult("  " + queueUsageEdit)
	}
	if idx < 1 || idx > len(env.Queue) {
		return textResult("  " + strings.NewReplacer("{index}", itoa(idx), "{size}", itoa(len(env.Queue))).Replace(queueItemNotFound))
	}
	env.Queue[idx-1] = prompt
	return textResult("  " + strings.NewReplacer("{index}", itoa(idx), "{preview}", preview80(prompt)).Replace(queueUpdated))
}

func queueMove(env *Env, rest string) Result {
	parts := strings.Fields(rest)
	if len(parts) != 2 {
		return textResult("  " + queueUsageMove)
	}
	from, ok1 := parseQueueIndex(parts[0])
	to, ok2 := parseQueueIndex(parts[1])
	if !ok1 || !ok2 {
		return textResult("  " + queueUsageMove)
	}
	n := len(env.Queue)
	if from < 1 || from > n || to < 1 || to > n {
		return textResult("  " + strings.ReplaceAll(queueMoveOOR, "{size}", itoa(n)))
	}
	item := env.Queue[from-1]
	// Official move: remove then insert at destination (1-based).
	tmp := append([]string{}, env.Queue[:from-1]...)
	tmp = append(tmp, env.Queue[from:]...)
	if to > len(tmp)+1 {
		to = len(tmp) + 1
	}
	// After removal, destination index in the shortened slice:
	dest := to - 1
	if from < to {
		dest = to - 1
	}
	if dest < 0 {
		dest = 0
	}
	if dest > len(tmp) {
		dest = len(tmp)
	}
	env.Queue = append(tmp[:dest], append([]string{item}, tmp[dest:]...)...)
	return textResult("  " + strings.NewReplacer("{source}", itoa(from), "{destination}", itoa(to)).Replace(queueMoved))
}

func parseQueueIndex(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

func preview80(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

func cmdSteer(args, _ string, env *Env) Result {
	payload := strings.TrimSpace(args)
	if payload == "" {
		return textResult("  " + steerUsage)
	}
	if env.AgentRunning && env.HasAgent {
		if env.SlashCommand == nil {
			return textResult("Error: /steer is not available in this execution context.")
		}
		return env.SlashCommand("steer", payload)
	}
	env.Queue = append(env.Queue, payload)
	return textResult("  " + strings.ReplaceAll(steerNoAgent, "{preview}", preview80(payload)))
}

func cmdCopy(args, _ string, env *Env) Result {
	arg := strings.TrimSpace(args)
	var assistant []HistoryMessage
	for _, m := range env.History {
		if m.Role == "assistant" {
			assistant = append(assistant, m)
		}
	}
	if len(assistant) == 0 {
		return textResult("  " + copyNothingYet)
	}
	if arg != "" {
		if _, err := strconv.Atoi(arg); err != nil {
			return textResult("  " + copyUsage)
		}
		idx, _ := strconv.Atoi(arg)
		if idx < 1 || idx > len(assistant) {
			return textResult("  " + strings.ReplaceAll(copyInvalidNumber, "{max}", itoa(len(assistant))))
		}
	}
	// Actual clipboard / OSC-52 write is not ported on the scriptable path.
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "copy"))
}

func cmdInsights(args string, _ string, env *Env) Result {
	parts := strings.Fields(args)
	days, source := 30, ""
	for i := 0; i < len(parts); i++ {
		switch {
		case parts[i] == "--days" && i+1 < len(parts):
			i++
			n, err := strconv.Atoi(parts[i])
			if err != nil {
				return textResult("  Invalid --days value: " + parts[i])
			}
			days = n
		case parts[i] == "--source" && i+1 < len(parts):
			i++
			source = parts[i]
		default:
			if n, err := strconv.Atoi(parts[i]); err == nil && parts[i][0] >= '0' && parts[i][0] <= '9' {
				days = n
			}
		}
	}
	if env.Insights == nil {
		return textResult("  " + insightsNoData)
	}
	return Result{Output: env.Insights(days, source) + "\n"}
}

func cmdDebug(args, _ string, env *Env) Result {
	sub := strings.ToLower(strings.TrimSpace(args))
	if sub != "" && env != nil && env.Debug != nil {
		return textResult(env.Debug(args))
	}
	if sub == "" || sub == "nous" {
		// Official bare /debug prints the privacy notice and uploads nothing.
		return textResult(debugPrivacyNotice)
	}
	// upload / local would assemble or send a report; do not invent one or upload.
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "debug"))
}

func cmdApprovals(args, _ string, env *Env) Result {
	requested := strings.ToLower(strings.TrimSpace(args))
	mode := env.ApprovalMode
	if mode == "" {
		mode = "smart"
	}
	if requested == "" {
		return textResult("  " + strings.ReplaceAll(approvalsShow, "{mode}", mode))
	}
	if requested != "manual" && requested != "smart" && requested != "off" {
		return textResult("  " + approvalsUsage)
	}
	if env.SetApprovalMode == nil {
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "approvals"))
	}
	effective, err := env.SetApprovalMode(requested)
	if err != nil {
		return textResult("  Failed to save approval mode: " + err.Error())
	}
	if effective != requested {
		return textResult("  Approval mode remains " + effective + "; the requested value did not become effective.")
	}
	env.ApprovalMode = effective
	return textResult("  " + strings.ReplaceAll(approvalsShow, "{mode}", effective))
}

func cmdBg(args, _ string, _ *Env) Result {
	if strings.TrimSpace(args) == "" {
		return textResult("  " + bgUsage)
	}
	// Spawning a background session would start a child agent.
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "bg"))
}

func cmdBtw(args, _ string, _ *Env) Result {
	if strings.TrimSpace(args) == "" {
		return textResult("  " + btwUsage)
	}
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "btw"))
}

func cmdReasoning(args, _ string, env *Env) Result {
	if strings.TrimSpace(args) == "" {
		level := env.ReasoningLevel
		if level == "" {
			level = reasoningLevelDefault
		}
		display := env.ReasoningDisplay
		if display == "" {
			display = reasoningDisplayOn
		}
		full := env.ReasoningFull
		if full == "" {
			full = reasoningClamped
		}
		var b strings.Builder
		b.WriteString("  " + strings.ReplaceAll(reasoningEffortLine, "{level}", level) + "\n")
		b.WriteString("  " + strings.NewReplacer("{display}", display, "{full}", full).Replace(reasoningDisplayLine) + "\n")
		b.WriteString("  " + reasoningUsage + "\n")
		return textResult(b.String())
	}
	// Effort / display switches can retarget a provider runtime; keep them explicit.
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "reasoning"))
}
