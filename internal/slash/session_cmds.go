package slash

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	statusTitle        = "Hermes CLI Status"
	statusUnknownModel = "(unknown)"
	statusUnknownProv  = "unknown"
	statusStamp        = "2006-01-02 15:04"
	statusStampSeconds = "2006-01-02 15:04:05"
	yoloBypassSuffix   = " (YOLO bypass active)"
	labelReasoning     = "Reasoning"
	labelApprovals     = "Approvals"
	labelContext       = "Context"
	labelValue         = "{label}: {value}"

	configTitle         = "(^_^) Configuration"
	configWidth         = 50
	configLoaded        = "(loaded)"
	configNotFound      = "(not found)"
	configAPIKeyNotSet  = "Not set!"
	configSectionModel  = "Model"
	configSectionTerm   = "Terminal"
	configSectionAgent  = "Agent"
	configSectionSess   = "Session"
	configLabelModel    = "Model:"
	configLabelBaseURL  = "Base URL:"
	configLabelAPIKey   = "API Key:"
	configLabelEnv      = "Environment:"
	configLabelCwd      = "Working Dir:"
	configLabelTimeout  = "Timeout:"
	configLabelMaxTurns = "Max Turns:"
	configLabelToolsets = "Toolsets:"
	configLabelVerbose  = "Verbose:"
	configLabelStarted  = "Started:"
	configLabelFile     = "Config File:"

	historyEmpty        = "(._.) No conversation history yet."
	historyTitle        = "(^_^) Conversation History"
	historyWidth        = 50
	historyPreviewLimit = 400
	historyYou          = "[You #{index}]"
	historyAssistant    = "[{agent_name} #{index}]"
	historyNoText       = "(no text response)"
	historyToolsHeader  = "[Tools]"
	historyToolsOne     = "({count} tool message hidden)"
	historyToolsOther   = "({count} tool messages hidden)"
	historyToolCallOne  = "(requested {count} tool call)"
	historyToolCallOth  = "(requested {count} tool calls)"
	recentIntro         = "(._.) No messages in the current chat yet — here are recent sessions you can resume:"
	recentHeader        = "Recent sessions:"
	columnTitle         = "Title"
	columnPreview       = "Preview"
	columnLastActive    = "Last Active"
	columnID            = "ID"
	resumeHintUsage     = "Use /resume <number>, /resume <session id>, or /resume <session title> to continue."
	resumeHintExample   = "Example: /resume 2"

	newSession       = "(^_^)v New session started!"
	newSessionTitled = "(^_^)v New session started: {title}"
	freshStart       = "✨ (◕‿◕)✨ Fresh start! Screen cleared and conversation reset."
	cancelledNoInput = "🟡 /{command} cancelled (no input)."

	resumeUsage        = "Usage: /resume <number|session_id_or_title>"
	resumeTip          = "Tip:   Use /history or `hermes sessions list` to find sessions."
	resumeAlreadyOn    = "Already on that session."
	resumeResumedOne   = "↻ Resumed session {session_id}{title} ({count} user message, {total} total)"
	resumeResumedOther = "↻ Resumed session {session_id}{title} ({count} user messages, {total} total)"
	resumeResumedEmpty = "↻ Resumed session {session_id}{title} — no messages, starting fresh."
	resumeNotFound     = "Session not found: {target}"
	resumeNotFoundHint = "Use /resume or `hermes sessions list` to see available sessions."
	resumeOutOfRange   = "Resume index {index} is out of range.\nUse `/resume` with no arguments to see available sessions."
	dbUnavailable      = "Hermes can't open its session history right now. Sessions will not be saved until this is fixed. Run `hermes doctor` to check the storage location."
)

var destructiveSkipTokens = map[string]bool{
	"now":   true,
	"--yes": true,
	"-y":    true,
}

var statusLabels = map[string]string{
	"session_id":    "Session ID",
	"path":          "Path",
	"title":         "Title",
	"model":         "Model",
	"created":       "Created",
	"last_activity": "Last Activity",
	"tokens":        "Tokens",
	"agent_running": "Agent Running",
}

func cmdStatus(_ string, _ string, env *Env) Result {
	fields := statusFields(env)
	var lines []string
	lines = append(lines, statusTitle, "")
	lines = append(lines, statusLines(fields, "session_id", "path", "title", "model")...)
	optional := [][2]string{
		{labelReasoning, env.Reasoning},
		{labelApprovals, approvalsLabel(env)},
		{labelContext, env.Context},
	}
	for _, row := range optional {
		if row[1] != "" {
			lines = append(lines, strings.NewReplacer("{label}", row[0], "{value}", row[1]).Replace(labelValue))
		}
	}
	lines = append(lines, statusLines(fields, "created", "last_activity", "tokens", "agent_running")...)
	return textResult(strings.Join(lines, "\n"))
}

func approvalsLabel(env *Env) string {
	s := env.Approvals
	if env.YOLO || env.YOLOLocked {
		if s == "" {
			return strings.TrimPrefix(yoloBypassSuffix, " ")
		}
		if !strings.Contains(s, strings.TrimSpace(yoloBypassSuffix)) {
			s += yoloBypassSuffix
		}
	}
	return s
}

func statusFields(env *Env) map[string]string {
	created := env.Created
	if created == "" && env.SessionStart != "" {
		if t, err := time.ParseInLocation(statusStampSeconds, env.SessionStart, time.Local); err == nil {
			created = t.Format(statusStamp)
		} else {
			created = env.SessionStart
		}
	}
	last := env.LastActivity
	if last == "" {
		last = created
	}
	tokens := env.Tokens
	running := "No"
	if env.AgentRunning {
		running = "Yes"
	}
	model := env.Model
	provider := env.Provider
	if model == "" {
		model = statusUnknownModel
	}
	if provider == "" {
		provider = statusUnknownProv
	}
	path := env.HomeDisplay
	if path == "" {
		path = "~/.hermes"
	}
	return map[string]string{
		"session_id":    env.SessionID,
		"path":          path,
		"title":         strings.TrimSpace(env.Title),
		"model":         fmt.Sprintf("%s (%s)", model, provider),
		"created":       created,
		"last_activity": last,
		"tokens":        formatIntComma(tokens),
		"agent_running": running,
	}
}

func statusLines(fields map[string]string, keys ...string) []string {
	var lines []string
	for _, key := range keys {
		if key == "title" && fields[key] == "" {
			continue
		}
		lines = append(lines, statusLabels[key]+": "+fields[key])
	}
	return lines
}

func formatIntComma(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		s = strconv.Itoa(-n)
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if n < 0 {
		return "-" + b.String()
	}
	return b.String()
}

func cmdConfig(_ string, _ string, env *Env) Result {
	api := env.APIKeyDisplay
	if api == "" {
		api = configAPIKeyNotSet
	}
	termEnv := env.TerminalEnv
	if termEnv == "" {
		termEnv = "local"
	}
	cwd := env.WorkingDir
	if cwd == "" {
		cwd = "."
	}
	timeout := env.TimeoutSec
	if timeout == "" {
		timeout = "180s"
	}
	maxTurns := env.MaxTurns
	if maxTurns == "" {
		maxTurns = "unlimited"
	}
	toolsets := "all"
	if len(env.EnabledToolsets) > 0 {
		var names []string
		for n, on := range env.EnabledToolsets {
			if on {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			// stable join: sort like official ", ".join of enabled_toolsets order is insertion;
			// tests pass ToolsetNames for order.
			if len(env.ToolsetNames) > 0 {
				var ordered []string
				on := env.EnabledToolsets
				for _, n := range env.ToolsetNames {
					if on[n] {
						ordered = append(ordered, n)
					}
				}
				if len(ordered) > 0 {
					names = ordered
				}
			}
			toolsets = strings.Join(names, ", ")
		}
	}
	verbose := "False"
	if env.Verbose {
		verbose = "True"
	}
	started := env.SessionStart
	cfgPath := env.ConfigFile
	cfgStatus := env.ConfigStatus
	if cfgPath == "" {
		cfgPath = "~/.hermes/config.yaml"
	}
	if cfgStatus == "" {
		cfgStatus = configNotFound
	}
	model := env.Model
	base := env.BaseURL
	sections := []struct {
		name string
		rows [][2]string
	}{
		{configSectionModel, [][2]string{
			{configLabelModel, model},
			{configLabelBaseURL, base},
			{configLabelAPIKey, api},
		}},
		{configSectionTerm, [][2]string{
			{configLabelEnv, termEnv},
			{configLabelCwd, cwd},
			{configLabelTimeout, timeout},
		}},
		{configSectionAgent, [][2]string{
			{configLabelMaxTurns, maxTurns},
			{configLabelToolsets, toolsets},
			{configLabelVerbose, verbose},
		}},
		{configSectionSess, [][2]string{
			{configLabelStarted, started},
			{configLabelFile, strings.TrimSpace(cfgPath + " " + cfgStatus)},
		}},
	}
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(asciiBox(configTitle, configWidth))
	for _, sec := range sections {
		b.WriteByte('\n')
		b.WriteString("  -- " + sec.name + " --\n")
		lw := 0
		for _, row := range sec.rows {
			if len(row[0]) > lw {
				lw = len(row[0])
			}
		}
		for _, row := range sec.rows {
			b.WriteString("  " + padRight(row[0], lw) + " " + row[1] + "\n")
		}
	}
	b.WriteByte('\n')
	return textResult(b.String())
}

func cmdHistory(_ string, _ string, env *Env) Result {
	if len(env.History) == 0 {
		if len(env.Recent) > 0 {
			return textResult(renderRecentSessions(env, "history"))
		}
		return textResult(historyEmpty)
	}
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(asciiBox(historyTitle, historyWidth))
	hidden := 0
	flushTools := func() {
		if hidden == 0 {
			return
		}
		b.WriteString("\n  " + historyToolsHeader + "\n")
		key := historyToolsOther
		if hidden == 1 {
			key = historyToolsOne
		}
		b.WriteString("    " + strings.ReplaceAll(key, "{count}", itoa(hidden)) + "\n")
		hidden = 0
	}
	visible := 0
	for _, msg := range env.History {
		role := msg.Role
		if role == "tool" {
			hidden++
			continue
		}
		if role != "user" && role != "assistant" {
			continue
		}
		flushTools()
		visible++
		content := msg.Content
		preview := content
		suffix := ""
		if len(content) > historyPreviewLimit {
			preview = content[:historyPreviewLimit]
			suffix = "..."
		}
		if role == "user" {
			b.WriteString("\n  " + strings.ReplaceAll(historyYou, "{index}", itoa(visible)) + "\n")
			b.WriteString("    " + preview + suffix + "\n")
			continue
		}
		header := strings.NewReplacer("{agent_name}", "Hermes", "{index}", itoa(visible)).Replace(historyAssistant)
		b.WriteString("\n  " + header + "\n")
		if content == "" {
			suffix = ""
			preview = historyNoText
			if msg.ToolCalls > 0 {
				key := historyToolCallOth
				if msg.ToolCalls == 1 {
					key = historyToolCallOne
				}
				preview = strings.ReplaceAll(key, "{count}", itoa(msg.ToolCalls))
			}
		}
		b.WriteString("    " + preview + suffix + "\n")
	}
	flushTools()
	b.WriteByte('\n')
	return textResult(b.String())
}

func renderRecentSessions(env *Env, reason string) string {
	var b strings.Builder
	b.WriteByte('\n')
	if reason == "history" {
		b.WriteString(recentIntro + "\n")
	} else {
		b.WriteString("  " + recentHeader + "\n")
	}
	b.WriteByte('\n')
	b.WriteString(fmt.Sprintf("  %-3s %-32s %-40s %-13s %s\n", "#", columnTitle, columnPreview, columnLastActive, columnID))
	rule := strings.Repeat("─", 3) + " " + strings.Repeat("─", 32) + " " + strings.Repeat("─", 40) + " " + strings.Repeat("─", 13) + " " + strings.Repeat("─", 24)
	b.WriteString("  " + rule + "\n")
	now := env.NowUnix
	for i, s := range env.Recent {
		title := s.Title
		if title == "" {
			title = "—"
		}
		preview := s.Preview
		if len(preview) > 38 {
			preview = preview[:38]
		}
		last := relativeTime(s.LastActive, now)
		b.WriteString(fmt.Sprintf("  %-3d %-32s %-40s %-13s %s\n", i+1, clipRunes(title, 32), preview, last, s.ID))
	}
	b.WriteByte('\n')
	b.WriteString("  " + resumeHintUsage + "\n")
	b.WriteString("  " + resumeHintExample + "\n")
	b.WriteByte('\n')
	return b.String()
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func relativeTime(ts, now float64) string {
	if ts <= 0 {
		return "?"
	}
	if now <= 0 {
		now = float64(time.Now().Unix())
	}
	delta := now - ts
	switch {
	case delta < 60:
		return "just now"
	case delta < 3600:
		return itoa(int(delta/60)) + "m ago"
	case delta < 86400:
		return itoa(int(delta/3600)) + "h ago"
	case delta < 172800:
		return "yesterday"
	case delta < 604800:
		return itoa(int(delta/86400)) + "d ago"
	default:
		return time.Unix(int64(ts), 0).Local().Format("2006-01-02")
	}
}

func splitDestructiveSkip(cmd string) (remainder string, skip bool) {
	tokens := strings.Fields(strings.TrimSpace(cmd))
	if len(tokens) == 0 {
		return "", false
	}
	if strings.HasPrefix(tokens[0], "/") {
		tokens = tokens[1:]
	}
	var kept []string
	for _, tok := range tokens {
		if destructiveSkipTokens[strings.ToLower(tok)] {
			skip = true
			continue
		}
		kept = append(kept, tok)
	}
	return strings.Join(kept, " "), skip
}

func confirmDestructive(command string, env *Env, raw string) (ok bool, out Result) {
	_, skip := splitDestructiveSkip(raw)
	if skip || env.SkipDestructiveConfirm {
		return true, Result{}
	}
	if env.ConfirmDestructive != nil {
		if env.ConfirmDestructive(command) {
			return true, Result{}
		}
		return false, textResult("  Cancelled.\n")
	}
	// Non-TTY / scriptable path cannot marshal the official modal.
	return false, textResult(strings.ReplaceAll(cancelledNoInput, "{command}", command))
}

func cmdNew(args, raw string, env *Env) Result {
	remainder, _ := splitDestructiveSkip(raw)
	if ok, cancelled := confirmDestructive("new", env, raw); !ok {
		return cancelled
	}
	title := strings.TrimSpace(remainder)
	resetSession(env, title)
	if title != "" {
		return textResult(strings.ReplaceAll(newSessionTitled, "{title}", title))
	}
	return textResult(newSession)
}

func cmdClear(_, raw string, env *Env) Result {
	if ok, cancelled := confirmDestructive("clear", env, raw); !ok {
		return cancelled
	}
	resetSession(env, "")
	return textResult("  " + freshStart + "\n")
}

func resetSession(env *Env, title string) {
	id := ""
	if env.MintSessionID != nil {
		id = env.MintSessionID()
	}
	if id == "" {
		id = mintSessionID(time.Now())
	}
	env.SessionID = id
	env.Title = title
	env.History = nil
	env.MessageCount = 0
	env.HasAgent = false
	env.Tokens = 0
	env.AgentRunning = false
	now := time.Now()
	env.SessionStart = now.Format(statusStampSeconds)
	env.Created = now.Format(statusStamp)
	env.LastActivity = env.Created
}

func mintSessionID(now time.Time) string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return now.Format("20060102_150405_") + "000000"
	}
	return now.Format("20060102_150405_") + hex.EncodeToString(b[:])
}

func cmdResume(args, raw string, env *Env) Result {
	target := strings.TrimSpace(args)
	if len(target) >= 2 {
		pair := string(target[0]) + string(target[len(target)-1])
		switch pair {
		case "<>", "[]", `""`, "''":
			target = strings.TrimSpace(target[1 : len(target)-1])
		}
	}
	if target == "" {
		var b strings.Builder
		b.WriteString("  " + resumeUsage + "\n")
		if len(env.Recent) > 0 {
			b.WriteString(renderRecentSessions(env, "resume"))
		} else {
			b.WriteString("  " + resumeTip + "\n")
		}
		return textResult(b.String())
	}
	if isBareIndex(target) {
		idx, _ := strconv.Atoi(target)
		if idx < 1 || idx > len(env.Recent) {
			text := strings.ReplaceAll(resumeOutOfRange, "{index}", target)
			var b strings.Builder
			for _, line := range strings.Split(text, "\n") {
				if line == "" {
					b.WriteByte('\n')
					continue
				}
				b.WriteString("  " + line + "\n")
			}
			return textResult(b.String())
		}
		return applyResume(env, env.Recent[idx-1])
	}
	found, ok := findRecent(env, target)
	if !ok && env.FindSession != nil {
		found, ok = env.FindSession(target)
	}
	if !ok {
		if !env.HasSessionDB && len(env.Recent) == 0 && env.FindSession == nil {
			return textResult("  " + dbUnavailable)
		}
		return textResult("  " + strings.ReplaceAll(resumeNotFound, "{target}", target) + "\n  " + resumeNotFoundHint)
	}
	return applyResume(env, found)
}

func isBareIndex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func findRecent(env *Env, target string) (RecentSession, bool) {
	for _, s := range env.Recent {
		if s.ID == target {
			return s, true
		}
	}
	var titleHit *RecentSession
	for i := range env.Recent {
		if env.Recent[i].Title == target {
			if titleHit != nil {
				return RecentSession{}, false
			}
			titleHit = &env.Recent[i]
		}
	}
	if titleHit != nil {
		return *titleHit, true
	}
	return RecentSession{}, false
}

func applyResume(env *Env, sess RecentSession) Result {
	if sess.ID == env.SessionID {
		return textResult("  " + resumeAlreadyOn)
	}
	env.SessionID = sess.ID
	env.Title = sess.Title
	if hist, ok := env.resumeHistory(sess.ID); ok {
		env.History = hist
	} else {
		env.History = nil
	}
	env.MessageCount = len(env.History)
	env.HasAgent = len(env.History) > 0
	titlePart := ""
	if strings.TrimSpace(sess.Title) != "" {
		titlePart = " \"" + sess.Title + "\""
	}
	users := 0
	for _, m := range env.History {
		if m.Role == "user" {
			users++
		}
	}
	total := len(env.History)
	if total == 0 {
		return textResult("  " + strings.NewReplacer(
			"{session_id}", sess.ID, "{title}", titlePart,
		).Replace(resumeResumedEmpty))
	}
	key := resumeResumedOther
	if users == 1 {
		key = resumeResumedOne
	}
	return textResult("  " + strings.NewReplacer(
		"{session_id}", sess.ID,
		"{title}", titlePart,
		"{count}", itoa(users),
		"{total}", itoa(total),
	).Replace(key))
}

func (env *Env) resumeHistory(id string) ([]HistoryMessage, bool) {
	if env.Histories == nil {
		return nil, false
	}
	h, ok := env.Histories[id]
	return h, ok
}
