package slash

import (
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

const (
	goodbye          = "Goodbye! ☤"
	exitUnknownArg   = "✗ Unknown argument: {argument}. Use /exit --delete to also remove session history."
	profilePlain     = "Profile: {profile}\nHome: {home}"
	yoloOn           = "⚡ YOLO mode {state} — all commands auto-approved. Use with caution."
	yoloOff          = "⚠ YOLO mode {state} — dangerous commands will require approval."
	yoloLocked       = "⚡ YOLO is {state} for this process (started with --yolo / HERMES_YOLO_MODE). /yolo cannot disable it — restart without the flag to re-enable approvals."
	yoloLockedOn     = "locked ON"
	labelOn          = "ON"
	labelOff         = "OFF"
	compressTooShort = "(._.) Not enough conversation to compress (need at least {min} messages)."
	compressNoAgent  = "(._.) No active agent -- send a message first."
	compressMin      = 4
	titleSessionID   = "Session ID: {session_id}"
	titleCurrent     = "Title: {title}"
	titleNone        = "No title set. Usage: /title <your session title>"
	titleUsage       = "Usage: /title <your session title>"
	titleSet         = "Session title set: {title}"
	memoryNoPending  = "No pending memory writes."
	toolsNone        = "(;_;) No tools available"
	toolsHeader      = "(^_^)/ Available Tools"
	toolsTotal       = "Total: {count} tools  ヽ(^o^)ノ"
	toolsetsHeader   = "(^_^)b Available Toolsets"
	toolsetsLegend   = "(*) = currently enabled"
	toolsetsTip      = "Tip: Use 'all' or '*' to enable all toolsets"
	modelCurrent     = "Current model: {model}"
	skillsNone       = "No skill commands installed."
	whoamiYou        = "You:"
	whoamiYouVal     = "cli (local terminal)"
	whoamiUser       = "User:"
	whoamiTier       = "Tier:"
	whoamiTierVal    = "unrestricted"
	whoamiSlash      = "Slash commands:"
	whoamiSlashVal   = "all available"
)

var modelUsageRows = [][2]string{
	{"/model <name>", "switch model (this session)"},
	{"/model <name> --global", "switch model and persist as default"},
	{"/model <name> --once", "switch for the next turn only"},
	{"/model <name> --session", "switch for this session only"},
	{"/model <name> --provider <slug>", "switch provider + model"},
	{"/model <name> --reasoning <level>", "switch and set reasoning effort"},
	{"/model --provider <slug>", "switch provider"},
	{"/model --refresh", "re-fetch live model lists"},
}

const modelUsageCol = 36

func cmdHelp(args, _ string, env *Env) Result {
	return textResult(renderHelp(args, env.Skills))
}

func cmdQuit(args, _ string, env *Env) Result {
	low := strings.ToLower(strings.TrimSpace(args))
	if low == "--delete" || low == "-d" {
		return Result{Output: goodbye + "\n", Exit: true, DeleteSession: true}
	}
	if low != "" {
		return textResult("  " + strings.ReplaceAll(exitUnknownArg, "{argument}", low))
	}
	return Result{Output: goodbye + "\n", Exit: true}
}

func cmdVersion(args string, _ string, env *Env) Result {
	_ = args
	line := env.VersionText
	if line == "" {
		line = version.Line()
	}
	var b strings.Builder
	b.WriteString(line + "\n")
	dir := env.InstallDir
	if dir == "" {
		dir = version.InstallDir()
	}
	if dir != "" {
		b.WriteString("Install directory: " + dir + "\n")
	}
	method := env.InstallMethod
	if method == "" {
		method = "binary"
	}
	b.WriteString("Install method: " + method + "\n")
	if env.RuntimeLine != "" {
		b.WriteString(env.RuntimeLine + "\n")
	}
	return textResult(b.String())
}

func cmdProfile(_ string, _ string, env *Env) Result {
	profile := env.Profile
	if profile == "" {
		profile = "default"
	}
	home := env.HomeDisplay
	if home == "" {
		home = "~/.hermes"
	}
	text := strings.NewReplacer("{profile}", profile, "{home}", home).Replace(profilePlain)
	return textResult(text)
}

func cmdWhoami(_ string, _ string, env *Env) Result {
	user := env.User
	if user == "" {
		user = "?"
	}
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString("  " + padRight(whoamiYou, 15) + " " + whoamiYouVal + "\n")
	b.WriteString("  " + padRight(whoamiUser, 15) + " " + user + "\n")
	b.WriteString("  " + padRight(whoamiTier, 15) + " " + whoamiTierVal + "\n")
	b.WriteString("  " + padRight(whoamiSlash, 15) + " " + whoamiSlashVal + "\n")
	b.WriteByte('\n')
	return textResult(b.String())
}

func cmdYolo(_ string, _ string, env *Env) Result {
	if env.YOLOLocked {
		return textResult("  " + strings.ReplaceAll(yoloLocked, "{state}", yoloLockedOn))
	}
	env.YOLO = !env.YOLO
	if env.YOLO {
		return textResult("  " + strings.ReplaceAll(yoloOn, "{state}", labelOn))
	}
	return textResult("  " + strings.ReplaceAll(yoloOff, "{state}", labelOff))
}

func cmdCompress(_ string, raw string, env *Env) Result {
	if !env.HasAgent {
		return textResult(compressNoAgent)
	}
	if env.MessageCount < compressMin {
		return textResult(strings.ReplaceAll(compressTooShort, "{min}", itoa(compressMin)))
	}
	// Don't invent a compressed history. Official would call the summariser.
	_ = raw
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "compress"))
}

func cmdTitle(args, _ string, env *Env) Result {
	var b strings.Builder
	if args == "" {
		if env.SessionID != "" {
			b.WriteString("  " + strings.ReplaceAll(titleSessionID, "{session_id}", env.SessionID) + "\n")
		}
		if strings.TrimSpace(env.Title) != "" {
			b.WriteString("  " + strings.ReplaceAll(titleCurrent, "{title}", env.Title) + "\n")
		} else {
			b.WriteString("  " + titleNone + "\n")
		}
		return textResult(b.String())
	}
	title := strings.TrimSpace(args)
	if title == "" {
		return textResult("  " + titleUsage)
	}
	env.Title = title
	return textResult("  " + strings.ReplaceAll(titleSet, "{title}", title))
}

func cmdTools(args, _ string, env *Env) Result {
	sub := strings.Fields(args)
	// Official also supports disable/enable; those stay explicit not-implemented
	// so this slice cannot silently change a live tool policy.
	if len(sub) > 0 && sub[0] != "list" {
		return textResult("Error: /tools " + sub[0] + " is not implemented yet in hermes-agent-go.")
	}
	names := append([]string(nil), env.ToolNames...)
	if len(names) == 0 {
		return textResult(asciiBox(toolsHeader, 78) + "\n\n  " + toolsNone + "\n")
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(asciiBox(toolsHeader, 78))
	b.WriteByte('\n')
	for _, n := range names {
		b.WriteString("  " + n + "\n")
	}
	b.WriteByte('\n')
	b.WriteString("  " + strings.ReplaceAll(toolsTotal, "{count}", itoa(len(names))) + "\n")
	return textResult(b.String())
}

func cmdToolsets(_ string, _ string, env *Env) Result {
	names := append([]string(nil), env.ToolsetNames...)
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(asciiBox(toolsetsHeader, 78))
	b.WriteByte('\n')
	b.WriteString("  " + toolsetsLegend + "\n")
	for _, n := range names {
		mark := "  "
		if env.EnabledToolsets[n] {
			mark = "* "
		}
		b.WriteString("  " + mark + n + "\n")
	}
	b.WriteString("  " + toolsetsTip + "\n")
	return textResult(b.String())
}

func cmdModel(args, _ string, env *Env) Result {
	if strings.TrimSpace(args) != "" {
		// Switching talks to providers or rewrites config; do not fake a successful switch.
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "model"))
	}
	model := env.Model
	if model == "" {
		model = "(unset)"
	}
	var b strings.Builder
	b.WriteString("  " + strings.ReplaceAll(modelCurrent, "{model}", model) + "\n")
	if env.Provider != "" {
		b.WriteString("  Provider: " + env.Provider + "\n")
	}
	b.WriteByte('\n')
	for _, row := range modelUsageRows {
		b.WriteString("  " + padRight(row[0], modelUsageCol) + " " + row[1] + "\n")
	}
	return textResult(b.String())
}

func cmdMemory(args, _ string, _ *Env) Result {
	if strings.TrimSpace(args) == "" {
		return textResult(memoryNoPending)
	}
	return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "memory"))
}

func cmdSkills(args, _ string, env *Env) Result {
	if strings.TrimSpace(args) != "" {
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "skills"))
	}
	if len(env.Skills) == 0 {
		return textResult("  " + skillsNone)
	}
	var b strings.Builder
	b.WriteString("  ⚡ " + helpSkillHeader + " (" + itoa(len(env.Skills)) + " installed):\n")
	for _, cmd := range sortedKeys(env.Skills) {
		b.WriteString("    " + padRight(cmd, 22) + " - " + env.Skills[cmd] + "\n")
	}
	return textResult(b.String())
}

func asciiBox(title string, width int) string {
	if len(title) > width {
		title = title[:width]
	}
	pad := width - len(title)
	left := pad / 2
	var b strings.Builder
	b.WriteString("+" + strings.Repeat("-", width) + "+\n")
	b.WriteString("|" + strings.Repeat(" ", left) + title + strings.Repeat(" ", pad-left) + "|\n")
	b.WriteString("+" + strings.Repeat("-", width) + "+\n")
	return b.String()
}
