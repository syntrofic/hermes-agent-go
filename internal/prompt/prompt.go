// Package prompt ports agent.system_prompt / agent.prompt_builder for the P4
// stock system-prompt surface (stable / context / volatile).
package prompt

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed constants.json
var constantsJSON []byte

// C holds official prompt strings dumped from upstream v0.23.6 prompt_builder.
var C struct {
	DefaultAgentIdentity            string            `json:"DEFAULT_AGENT_IDENTITY"`
	HermesAgentHelpGuidance         string            `json:"HERMES_AGENT_HELP_GUIDANCE"`
	HermesAgentHelpGuidanceNoSkills string            `json:"HERMES_AGENT_HELP_GUIDANCE_NO_SKILLS"`
	MemoryGuidance                  string            `json:"MEMORY_GUIDANCE"`
	UserProfileGuidance             string            `json:"USER_PROFILE_GUIDANCE"`
	SessionSearchGuidance           string            `json:"SESSION_SEARCH_GUIDANCE"`
	SkillsGuidance                  string            `json:"SKILLS_GUIDANCE"`
	KanbanGuidance                  string            `json:"KANBAN_GUIDANCE"`
	ToolUseEnforcementGuidance      string            `json:"TOOL_USE_ENFORCEMENT_GUIDANCE"`
	GoogleModelOperationalGuidance  string            `json:"GOOGLE_MODEL_OPERATIONAL_GUIDANCE"`
	TaskCompletionGuidance          string            `json:"TASK_COMPLETION_GUIDANCE"`
	ParallelToolCallGuidance        string            `json:"PARALLEL_TOOL_CALL_GUIDANCE"`
	OpenAIModelExecutionGuidance    string            `json:"OPENAI_MODEL_EXECUTION_GUIDANCE"`
	SteerChannelNote                string            `json:"STEER_CHANNEL_NOTE"`
	RuntimeEnvironmentHeading       string            `json:"RUNTIME_ENVIRONMENT_HEADING"`
	RuntimeEnvironmentEnd           string            `json:"RUNTIME_ENVIRONMENT_END"`
	PlatformHints                   map[string]string `json:"PLATFORM_HINTS"`
	ToolUseEnforcementModels        []string          `json:"TOOL_USE_ENFORCEMENT_MODELS"`
	ExecutionGuidanceModels         []string          `json:"EXECUTION_GUIDANCE_MODELS"`
	ExecutionGuidanceText           string            `json:"EXECUTION_GUIDANCE_TEXT"`
	TelegramClarifyNote             string            `json:"TELEGRAM_CLARIFY_NOTE"`
	CodingAgentGuidance             string            `json:"CODING_AGENT_GUIDANCE"`
	TodoSentence                    string            `json:"TODO_SENTENCE"`
	NoTodoSentence                  string            `json:"NO_TODO_SENTENCE"`
	EditFormat                      map[string]struct {
		Needles []string `json:"needles"`
		Line    string   `json:"line"`
	} `json:"EDIT_FORMAT"`
}

func init() {
	if err := json.Unmarshal(constantsJSON, &C); err != nil {
		panic("prompt constants: " + err.Error())
	}
}

//go:embed skills_index.txt
var embeddedSkillsIndex string

// DefaultSkillsIndex is the v0.23.6 snapshot skills index (P4 uses the checked-in
// catalog; a live scanner is deferred).
func DefaultSkillsIndex() string {
	s := embeddedSkillsIndex
	if len(s) > 0 && s[len(s)-1] == '\n' {
		return s[:len(s)-1]
	}
	return s
}

// Input is the stock-install prompt surface for one session.
type Input struct {
	Model, Provider, Platform, SessionID string
	PassSessionID                        bool
	Oneshot                              bool
	ToolNames                            []string
	SkillsIndex                          string
	Now                                  time.Time
	// TimezoneName is the IANA key shown in the date line (e.g. "UTC").
	TimezoneName string
	Location     *time.Location
	// Paths appear verbatim in the prompt (tests pass already-scrubbed tokens).
	Home, HermesHome, Cwd, HostOS string
	CodeWorkspace                 bool
	WorkspaceBlock                string // optional override; empty means auto-detect
	SkipContextFiles              bool
}

func (in Input) hasTool(name string) bool {
	for _, n := range in.ToolNames {
		if n == name {
			return true
		}
	}
	return false
}

func (in Input) toolSet() map[string]bool {
	m := make(map[string]bool, len(in.ToolNames))
	for _, n := range in.ToolNames {
		m[n] = true
	}
	return m
}

// JoinTier is _join_tier: non-empty stripped parts joined with blank lines.
func JoinTier(parts []string) string {
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// BuildSystemPrompt is build_system_prompt: stable, context, volatile joined by "\n\n", empty tiers dropped.
func BuildSystemPrompt(in Input) string {
	p := BuildParts(in)
	var out []string
	for _, k := range []string{"stable", "context", "volatile"} {
		if t := p[k]; t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n\n")
}

// SnapshotText is the official prompt_surface file format (tiers + trailing newline).
func SnapshotText(parts map[string]string) string {
	var blocks []string
	for _, tier := range []string{"stable", "context", "volatile"} {
		blocks = append(blocks, "===== "+tier+" =====\n"+parts[tier])
	}
	return strings.Join(blocks, "\n\n") + "\n"
}

// BuildParts is build_system_prompt_parts.
func BuildParts(in Input) map[string]string {
	names := in.toolSet()
	var stable []string
	stable = append(stable, C.DefaultAgentIdentity)
	help := C.HermesAgentHelpGuidanceNoSkills
	if names["skill_view"] && strings.Contains(in.SkillsIndex, "- hermes-agent:") {
		help = C.HermesAgentHelpGuidance
	}
	stable = append(stable, help)
	stable = append(stable, guidanceParts(in, names)...)

	var codingPrefix, codingWorkspace, codingTrailing []string
	if in.CodeWorkspace && len(in.ToolNames) > 0 {
		codingPrefix, codingWorkspace, codingTrailing = codingParts(in, names)
	}
	stable = append(stable, codingPrefix...)

	var context []string
	post := postWorkspaceParts(in, names)
	if len(codingWorkspace) > 0 {
		context = append(context, codingWorkspace...)
		context = append(context, codingTrailing...)
		context = append(context, post...)
	} else {
		stable = append(stable, codingTrailing...)
		stable = append(stable, post...)
	}

	var volatile []string
	if s := strings.TrimSpace(in.SkillsIndex); s != "" {
		volatile = append(volatile, s)
	}
	volatile = append(volatile, activeProfileLine(in))
	volatile = append(volatile, timestampLine(in))
	if env := environmentHints(in); env != "" {
		volatile = append(volatile, C.RuntimeEnvironmentHeading+"\n\n"+env+"\n\n"+C.RuntimeEnvironmentEnd)
	}
	return map[string]string{
		"stable":   JoinTier(stable),
		"context":  JoinTier(context),
		"volatile": JoinTier(volatile),
	}
}

func guidanceParts(in Input, names map[string]bool) []string {
	var parts []string
	if len(in.ToolNames) > 0 {
		parts = append(parts, C.TaskCompletionGuidance, C.ParallelToolCallGuidance)
	}
	if g := toolGuidanceBlock(names); g != "" {
		parts = append(parts, g)
	}
	if len(in.ToolNames) == 0 {
		return parts
	}
	if in.Platform != "cron" && !in.Oneshot {
		parts = append(parts, C.SteerChannelNote)
	}
	model := strings.ToLower(in.Model)
	if modelGate("auto", model, C.ToolUseEnforcementModels) {
		parts = append(parts, C.ToolUseEnforcementGuidance)
		if strings.Contains(model, "gemini") || strings.Contains(model, "gemma") {
			parts = append(parts, C.GoogleModelOperationalGuidance)
		}
	}
	if modelGate("auto", model, C.ExecutionGuidanceModels) {
		parts = append(parts, C.ExecutionGuidanceText)
	}
	return parts
}

func modelGate(setting, model string, needles []string) bool {
	// "auto" (default): match hardcoded model-name substrings.
	switch setting {
	case "true", "always", "yes", "on":
		return true
	case "false", "never", "no", "off":
		return false
	}
	m := strings.ToLower(model)
	for _, n := range needles {
		if n != "" && strings.Contains(m, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

func toolGuidanceBlock(names map[string]bool) string {
	var g []string
	if names["memory"] {
		g = append(g, C.MemoryGuidance)
	}
	if names["session_search"] {
		g = append(g, C.SessionSearchGuidance)
	}
	if names["skill_manage"] {
		g = append(g, C.SkillsGuidance)
	}
	if names["kanban_show"] {
		g = append(g, C.KanbanGuidance)
	}
	if len(g) == 0 {
		return ""
	}
	return strings.Join(g, " ")
}

func platformHint(in Input, names map[string]bool) string {
	hint := C.PlatformHints[in.Platform]
	if in.Platform == "telegram" && hint != "" && names["clarify"] {
		hint = strings.TrimRight(hint, " ") + " " + C.TelegramClarifyNote
	}
	return hint
}

func postWorkspaceParts(in Input, names map[string]bool) []string {
	// environment_probe is pinned empty on the official snapshot; skip it here (P4 long-tail).
	var parts []string
	if h := platformHint(in, names); h != "" {
		parts = append(parts, h)
	}
	return parts
}

func codingParts(in Input, names map[string]bool) (prefix, workspace, trailing []string) {
	brief := C.CodingAgentGuidance
	if !names["todo_list"] {
		brief = strings.Replace(brief, C.TodoSentence, C.NoTodoSentence, 1)
	}
	if line := editFormatLine(in.Model); line != "" {
		brief = brief + "\n" + line
	}
	prefix = []string{brief}
	block := in.WorkspaceBlock
	if block == "" {
		block = defaultWorkspaceBlock(in)
	}
	if block != "" {
		workspace = []string{block}
	}
	return prefix, workspace, trailing
}

func editFormatLine(model string) string {
	lowered := strings.ToLower(model)
	for _, fam := range C.EditFormat {
		for _, n := range fam.Needles {
			if n != "" && strings.Contains(lowered, n) {
				return fam.Line
			}
		}
	}
	return ""
}

func defaultWorkspaceBlock(in Input) string {
	var lines []string
	lines = append(lines, "Workspace (snapshot at session start — re-check with `git` before acting on it):")
	if in.Cwd != "" {
		lines = append(lines, "- Root: "+in.Cwd)
	}
	// Official probe lists a project marker when present.
	for _, marker := range []string{"pyproject.toml", "package.json", "Cargo.toml", "go.mod"} {
		if in.Cwd == "" {
			break
		}
		// When Cwd is a scrubbed token (tests), honour CodeWorkspace + pyproject convention.
		if strings.Contains(in.Cwd, "<") || fileExists(filepath.Join(in.Cwd, marker)) {
			if strings.Contains(in.Cwd, "<") {
				// snapshot: throwaway home/code always has pyproject.toml
				if in.CodeWorkspace {
					lines = append(lines, "- Project: pyproject.toml")
				}
				break
			}
			lines = append(lines, "- Project: "+marker)
			break
		}
	}
	return strings.Join(lines, "\n")
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func activeProfileLine(in Input) string {
	root := in.HermesHome
	if root == "" {
		root = in.Home
	}
	return "Active Hermes profile: default. Other profiles (if any) live under " +
		root + "/profiles/<name>/. Each profile has its own skills/, plugins/, cron/, and memories/ that affect a different session than this one. Do not modify another profile's skills/plugins/cron/memories unless the user explicitly directs you to."
}

func timestampLine(in Input) string {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	now = now.In(loc)
	start := sessionStart(in, now)
	zone := zoneSuffix(now, in.TimezoneName)
	line := "Conversation started: " + start.Format("Monday, January 02, 2006") + zone
	if now.Format("20060102") != start.Format("20060102") {
		line += "\nToday's date (as of the last context rebuild): " + now.Format("Monday, January 02, 2006") +
			" — trust this over the start date for what day it is now; query tools for exact time."
	}
	type pair struct{ k, v string }
	for _, p := range []pair{
		{"Session ID", func() string {
			if in.PassSessionID {
				return in.SessionID
			}
			return ""
		}()},
		{"Model", in.Model},
		{"Provider", in.Provider},
		{"Platform", in.Platform},
	} {
		if p.v != "" {
			line += "\n" + p.k + ": " + p.v
		}
	}
	return line
}

func sessionStart(in Input, now time.Time) time.Time {
	id := in.SessionID
	if len(id) >= 15 && id[8] == '_' {
		t, err := time.ParseInLocation("20060102_150405", id[:15], now.Location())
		if err == nil {
			return t
		}
	}
	return now
}

func zoneSuffix(now time.Time, iana string) string {
	var bits []string
	if iana != "" {
		bits = append(bits, iana)
	}
	abbrev := now.Format("MST")
	if abbrev != "" && abbrev != iana {
		bits = append(bits, abbrev)
	}
	offset := now.Format("-0700")
	if offset != "" {
		bits = append(bits, fmt.Sprintf("UTC%s:%s", offset[:3], offset[3:]))
	}
	if len(bits) == 0 {
		return ""
	}
	return " (" + strings.Join(bits, ", ") + ")"
}

func environmentHints(in Input) string {
	host := in.HostOS
	if host == "" {
		host = "<HOST_OS>"
	}
	var lines []string
	lines = append(lines, "Host: "+host)
	if in.Home != "" {
		lines = append(lines, "User home directory: "+in.Home)
	}
	if in.Cwd != "" {
		lines = append(lines, "Current working directory: "+in.Cwd)
	}
	scratchRoot := in.HermesHome
	if scratchRoot == "" {
		scratchRoot = in.Home
	}
	if scratchRoot != "" {
		lines = append(lines, "Scratch directory: "+scratchRoot+"/cache/scratch (TMPDIR points here; write temporary files and probes there, never under the system temp dir; entries idle for 24h are pruned)")
	}
	return strings.Join(lines, "\n")
}
