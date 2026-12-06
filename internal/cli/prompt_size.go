// Official hermes_cli/prompt_size.py (v0.23.6): offline prompt-budget diagnostic.
package cli

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/prompt"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

//go:embed prompt_size_toolsets.json
var promptSizeToolsetJSON []byte

var (
	skillsBlockRE   = regexp.MustCompile(`(?s)<available_skills>.*?</available_skills>`)
	namesOnlyLineRE = regexp.MustCompile(`^  .+ \[names only\]: (?P<names>.+)$`)
	toolToToolset   map[string]string
)

// Official tools.toolsets._HERMES_CORE_TOOLS: never deferred behind tool_search.
var hermesCoreTools = map[string]bool{
	"web_search": true, "web_extract": true, "terminal": true, "process_manage": true,
	"read_file": true, "write_file": true, "patch": true, "search_files": true,
	"vision_analyze": true, "image_generate": true,
	"skills_list": true, "skill_view": true, "skill_manage": true,
	"browser_exec": true, "browser_cdp": true, "browser_dialog": true, "browser_vault": true,
	"text_to_speech": true, "todo_list": true, "memory": true, "session_search": true,
	"clarify": true, "execute_code": true, "delegate_task": true, "cronjob_manage": true,
	"kanban_show": true, "kanban_list": true, "kanban_complete": true, "kanban_block": true,
	"kanban_request_review": true, "kanban_request_changes": true, "kanban_heartbeat": true,
	"kanban_comment": true, "kanban_create": true, "kanban_link": true, "kanban_unblock": true,
	"kanban_attach": true, "kanban_attach_url": true, "kanban_attachments": true,
	"computer_use": true, "manage_connections": true,
}

// Tools whose official check_fn fails in an isolated home without extra
// providers/drivers (recorded from official v0.23.6 get_tool_definitions).
// Replace with the shared registry check_fn port when it lands.
var inspectCheckFnFail = map[string]bool{
	"browser_cdp": true, "browser_dialog": true, "computer_use": true,
	"cronjob_manage": true, "image_generate": true, "vision_analyze": true,
}

const (
	skillsTableLimit     = 20
	memoryEntryDelim     = "\n§\n"
	memoryCharLimit      = 2200
	userCharLimit        = 1375
	memoryBlockHeaderMem = "MEMORY (your personal notes)"
	memoryBlockHeaderUsr = "USER PROFILE (who the user is)"
)

func init() {
	Register("prompt-size", cmdPromptSize)
	if err := json.Unmarshal(promptSizeToolsetJSON, &toolToToolset); err != nil {
		panic("prompt-size toolset map: " + err.Error())
	}
}

func cmdPromptSize(c *Ctx) int {
	platform := strArg(c, "platform")
	if platform == "" {
		platform = "cli"
	}
	data, err := computePromptBreakdown(platform)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Could not compute prompt-size breakdown: %v\n", err)
		return 0
	}
	if boolArg(c, "json") {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(data); err != nil {
			fmt.Fprintf(c.Stdout, "Could not compute prompt-size breakdown: %v\n", err)
			return 0
		}
		fmt.Fprint(c.Stdout, buf.String())
		return 0
	}
	fmt.Fprintln(c.Stdout, renderBreakdown(data))
	return 0
}

type sizePair struct {
	Chars int `json:"chars"`
	Bytes int `json:"bytes"`
}

type toolsSize struct {
	Count     int `json:"count"`
	JSONBytes int `json:"json_bytes"`
}

type skillSize struct {
	Name                 string `json:"name"`
	IndexLineBytes       int    `json:"index_line_bytes"`
	IndexLineTotalBytes  int    `json:"index_line_total_bytes"`
	IndexLineSharedBytes int    `json:"index_line_shared_bytes"`
	IndexLineSkillCount  int    `json:"index_line_skill_count"`
	SkillMDBytes         *int   `json:"skill_md_bytes"`
	Path                 string `json:"path"`
}

type toolsetSize struct {
	Toolset   string `json:"toolset"`
	ToolCount int    `json:"tool_count"`
	JSONBytes int    `json:"json_bytes"`
}

// promptBreakdown is official compute_prompt_breakdown, with field order matching
// the official JSON document.
type promptBreakdown struct {
	Platform          string        `json:"platform"`
	Model             string        `json:"model"`
	SystemPrompt      sizePair      `json:"system_prompt"`
	SkillsIndex       sizePair      `json:"skills_index"`
	Memory            sizePair      `json:"memory"`
	UserProfile       sizePair      `json:"user_profile"`
	Tools             toolsSize     `json:"tools"`
	Sections          [][]any       `json:"sections"`
	SkillsBreakdown   []skillSize   `json:"skills_breakdown"`
	ToolsetsBreakdown []toolsetSize `json:"toolsets_breakdown"`
}

func sizeOf(text string) sizePair {
	return sizePair{Chars: utf8.RuneCountInString(text), Bytes: len([]byte(text))}
}

func computePromptBreakdown(platform string) (promptBreakdown, error) {
	cfg, err := loadPromptSizeConfig()
	if err != nil {
		return promptBreakdown{}, err
	}
	model := promptSizeModel(cfg)
	toolList, toolNames, err := inspectionTools(cfg, platform)
	if err != nil {
		return promptBreakdown{}, err
	}
	cwd, _ := os.Getwd()
	userHome, _ := os.UserHomeDir()
	hh := home.Dir()
	now := time.Now()
	tzName, loc := promptSizeZone(now)
	skillOpts := skills.ScanOpts{
		HermesHome: hh, Home: userHome, Cwd: cwd, ToolNames: toolNames,
	}
	skillsIndex := skills.IndexForPrompt(skillOpts) // official prompt-size does not use the P4 snapshot fallback
	memBlock := formatMemoryForPrompt(hh, "memory")
	userBlock := formatMemoryForPrompt(hh, "user")
	in := prompt.Input{
		Model:        model,
		Platform:     platform,
		ToolNames:    toolNames,
		SkillsIndex:  skillsIndex,
		Now:          now,
		TimezoneName: tzName,
		Location:     loc,
		Home:         userHome,
		HermesHome:   hh,
		Cwd:          cwd,
		HostOS:       promptSizeHostOS(),
	}
	parts := prompt.BuildParts(in)
	if extra := prompt.JoinTier([]string{memBlock, userBlock}); extra != "" {
		parts["volatile"] = injectAfterSkills(parts["volatile"], extra)
	}
	var fullParts []string
	for _, k := range []string{"stable", "context", "volatile"} {
		if t := parts[k]; t != "" {
			fullParts = append(fullParts, t)
		}
	}
	full := strings.Join(fullParts, "\n\n")
	stable, context, volatile := parts["stable"], parts["context"], parts["volatile"]
	skillsMatch := skillsBlockRE.FindString(volatile)
	if skillsMatch == "" {
		skillsMatch = skillsBlockRE.FindString(stable)
	}
	toolsJSON, err := dumpsJSON(toolList)
	if err != nil {
		return promptBreakdown{}, err
	}
	sections := [][]any{
		{"stable (identity/guidance/skills)", utf8.RuneCountInString(stable), len([]byte(stable))},
		{"context (AGENTS.md/cwd files)", utf8.RuneCountInString(context), len([]byte(context))},
		{"volatile (memory/profile/timestamp)", utf8.RuneCountInString(volatile), len([]byte(volatile))},
	}
	return promptBreakdown{
		Platform:          platform,
		Model:             model,
		SystemPrompt:      sizeOf(full),
		SkillsIndex:       sizeOf(skillsMatch),
		Memory:            sizeOf(memBlock),
		UserProfile:       sizeOf(userBlock),
		Tools:             toolsSize{Count: len(toolList), JSONBytes: len(toolsJSON)},
		Sections:          sections,
		SkillsBreakdown:   computeSkillsBreakdown(skillsMatch, skillOpts),
		ToolsetsBreakdown: computeToolsetsBreakdown(toolList),
	}, nil
}

func injectAfterSkills(volatile, extra string) string {
	if extra == "" {
		return volatile
	}
	loc := skillsBlockRE.FindStringIndex(volatile)
	if loc == nil {
		return prompt.JoinTier([]string{extra, volatile})
	}
	head, tail := volatile[:loc[1]], strings.TrimLeft(volatile[loc[1]:], "\n")
	return prompt.JoinTier([]string{head, extra, tail})
}

func loadPromptSizeConfig() (*pyval.Map, error) {
	p := home.ConfigPath()
	if _, err := os.Stat(p); err != nil {
		if os.IsNotExist(err) {
			return pyval.NewMap(), nil
		}
		return nil, err
	}
	return config.Load(p)
}

func promptSizeModel(cfg *pyval.Map) string {
	m, ok := cfg.M["model"]
	if !ok {
		return ""
	}
	if s, ok := m.(string); ok {
		return s
	}
	mp, ok := m.(*pyval.Map)
	if !ok {
		return ""
	}
	if v, ok := mp.M["default"].(string); ok && v != "" {
		return v
	}
	if v, ok := mp.M["model"].(string); ok {
		return v
	}
	return ""
}

func inspectionTools(cfg *pyval.Map, platform string) ([]tools.OpenAITool, []string, error) {
	v := toolsets.NewView(cfg)
	enabled := v.PlatformTools(cfg, platform, false)
	var disabled []string
	if agent, ok := cfg.M["agent"].(*pyval.Map); ok {
		disabled = toolsets.ParseConfigStringList(agent.M["disabled_toolsets"])
	}
	names := map[string]bool{}
	for ts := range enabled {
		for _, n := range v.Resolve(ts).Sorted() {
			names[n] = true
		}
	}
	for _, ts := range disabled {
		for _, n := range v.Resolve(ts).Sorted() {
			delete(names, n)
		}
	}
	var selected, known []string
	for n := range names {
		if inspectCheckFnFail[n] {
			continue
		}
		known = append(known, n)
		if hasToolSchema(n) {
			selected = append(selected, n)
		}
	}
	sort.Strings(selected)
	sort.Strings(known)
	// Official assemble_tool_defs still sees tools we may lack schemas for; they
	// are deferred and the tool_search bridge is appended.
	selected = assembleToolSearch(selected, known)
	list, err := tools.OpenAITools(selected)
	if err != nil {
		return nil, nil, err
	}
	return list, selected, nil
}

func hasToolSchema(name string) bool {
	if _, err := tools.OpenAITools([]string{name}); err != nil {
		return false
	}
	return true
}

// Official default tools.tool_search.defer (DEFAULT_CONFIG in v0.23.6).
var defaultDeferredTools = map[string]bool{
	"computer_use": true, "session_search": true, "image_generate": true, "todo_list": true,
	"process_manage": true, "cronjob_manage": true, "browser_vault": true, "text_to_speech": true,
	"manage_connections": true, "drive_preview": true, "gui_tour": true, "desktop_preview": true,
	"annotate_preview": true, "manage_catalog": true, "show_tip": true, "desktop_project": true,
	"close_terminal": true, "set_theme": true, "read_terminal": true, "read_window_below": true,
	"focus_pane": true,
}

func isDeferrableToolName(name string) bool {
	if name == "tool_search" || name == "tool_describe" || name == "tool_call" {
		return false
	}
	if defaultDeferredTools[name] {
		return true
	}
	return !hermesCoreTools[name]
}

func assembleToolSearch(names, known []string) []string {
	if known == nil {
		known = names
	}
	var visible, deferrable []string
	for _, n := range names {
		if isDeferrableToolName(n) {
			continue
		} else if n != "tool_search" && n != "tool_describe" && n != "tool_call" {
			visible = append(visible, n)
		}
	}
	for _, n := range known {
		if isDeferrableToolName(n) {
			deferrable = append(deferrable, n)
		}
	}
	if len(deferrable) == 0 {
		return names
	}
	out := append([]string{}, visible...)
	for _, n := range []string{"tool_search", "tool_describe", "tool_call"} {
		seen := false
		for _, e := range out {
			if e == n {
				seen = true
				break
			}
		}
		if !seen && hasToolSchema(n) {
			out = append(out, n)
		}
	}
	return out
}

func computeToolsetsBreakdown(toolList []tools.OpenAITool) []toolsetSize {
	groups := map[string]*toolsetSize{}
	var order []string
	for _, tool := range toolList {
		name := toolName(tool)
		ts := toolToToolset[name]
		if ts == "" {
			ts = "(unknown)"
		}
		g, ok := groups[ts]
		if !ok {
			g = &toolsetSize{Toolset: ts}
			groups[ts] = g
			order = append(order, ts)
		}
		g.ToolCount++
		b, _ := dumpsJSON(tool)
		g.JSONBytes += len(b)
	}
	out := make([]toolsetSize, 0, len(groups))
	for _, ts := range order {
		out = append(out, *groups[ts])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].JSONBytes != out[j].JSONBytes {
			return out[i].JSONBytes > out[j].JSONBytes
		}
		return out[i].Toolset < out[j].Toolset
	})
	return out
}

func toolName(tool tools.OpenAITool) string {
	if tool.Function != nil {
		if n, ok := tool.Function["name"].(string); ok {
			return n
		}
	}
	return ""
}

func computeSkillsBreakdown(skillsBlock string, opts skills.ScanOpts) []skillSize {
	nameToPath := skillMDPaths(opts)
	var entries []skillSize
	appendEntry := func(name string, indexBytes, total, shared, count int) {
		var md *int
		path := nameToPath[name]
		if path != "" {
			if st, err := os.Stat(path); err == nil {
				n := int(st.Size())
				md = &n
			}
		}
		entries = append(entries, skillSize{
			Name: name, IndexLineBytes: indexBytes, IndexLineTotalBytes: total,
			IndexLineSharedBytes: shared, IndexLineSkillCount: count,
			SkillMDBytes: md, Path: path,
		})
	}
	for _, line := range strings.Split(skillsBlock, "\n") {
		lineBytes := len([]byte(line))
		if m := namesOnlyLineRE.FindStringSubmatch(line); m != nil {
			var names []string
			for _, n := range strings.Split(m[1], ",") {
				n = strings.TrimSpace(n)
				if n != "" {
					names = append(names, n)
				}
			}
			sumNames := 0
			nameBytes := make([]int, len(names))
			for i, n := range names {
				nameBytes[i] = len([]byte(n))
				sumNames += nameBytes[i]
			}
			sharedBase, sharedRem := 0, 0
			if len(names) > 0 {
				sharedBase, sharedRem = (lineBytes-sumNames)/len(names), (lineBytes-sumNames)%len(names)
			}
			for i, n := range names {
				shared := sharedBase
				if i < sharedRem {
					shared++
				}
				appendEntry(n, nameBytes[i]+shared, lineBytes, shared, len(names))
			}
			continue
		}
		row := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(row, "- ") {
			name := strings.TrimSpace(strings.SplitN(row[2:], ": ", 2)[0])
			if name != "" {
				appendEntry(name, lineBytes, lineBytes, 0, 1)
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		ai, aj := 0, 0
		if entries[i].SkillMDBytes != nil {
			ai = *entries[i].SkillMDBytes
		}
		if entries[j].SkillMDBytes != nil {
			aj = *entries[j].SkillMDBytes
		}
		if ai != aj {
			return ai > aj
		}
		return entries[i].Name < entries[j].Name
	})
	if entries == nil {
		entries = []skillSize{}
	}
	return entries
}

func skillMDPaths(opts skills.ScanOpts) map[string]string {
	mapping := map[string]string{}
	for _, e := range skills.Scan(opts) {
		path := e.Path
		if path == "" {
			continue
		}
		fm := e.FrontmatterName
		if fm == "" {
			fm = filepath.Base(filepath.Dir(path))
		}
		if _, ok := mapping[fm]; !ok {
			mapping[fm] = path
		}
		dir := filepath.Base(filepath.Dir(path))
		if _, ok := mapping[dir]; !ok {
			mapping[dir] = path
		}
	}
	return mapping
}

func formatMemoryForPrompt(hermesHome, target string) string {
	name := "MEMORY.md"
	title := memoryBlockHeaderMem
	limit := memoryCharLimit
	if target == "user" {
		name = "USER.md"
		title = memoryBlockHeaderUsr
		limit = userCharLimit
	}
	p := filepath.Join(hermesHome, "memories", name)
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	raw := string(b)
	var entries []string
	for _, e := range strings.Split(raw, memoryEntryDelim) {
		e = strings.TrimSpace(e)
		if e != "" {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return ""
	}
	content := strings.Join(entries, memoryEntryDelim)
	pct := memoryUsagePct(len(content), limit)
	sep := strings.Repeat("═", 46)
	return sep + "\n" + title + " [" + pct + "]\n" + sep + "\n" + content
}

func memoryUsagePct(current, limit int) string {
	pct := 0
	if limit > 0 {
		pct = current * 100 / limit
		if pct > 100 {
			pct = 100
		}
	}
	return fmt.Sprintf("%d%% — %s/%s chars", pct, commaSep(current), commaSep(limit))
}

func renderBreakdown(data promptBreakdown) string {
	sp := data.SystemPrompt
	tools := data.Tools
	model := data.Model
	if model == "" {
		model = "unset"
	}
	lines := []string{
		fmt.Sprintf("Prompt-size breakdown (platform=%s, model=%s)", data.Platform, model),
		"",
		fmt.Sprintf("  System prompt total : %s B  (%s, %s chars)", padComma(sp.Bytes, 8), fmtKB(sp.Bytes), commaSep(sp.Chars)),
		"",
		"  Major blocks:",
	}
	for _, row := range []struct{ label, key string }{
		{"skills index", "skills"}, {"memory", "memory"}, {"user profile", "user"},
	} {
		var byts int
		switch row.key {
		case "skills":
			byts = data.SkillsIndex.Bytes
		case "memory":
			byts = data.Memory.Bytes
		case "user":
			byts = data.UserProfile.Bytes
		}
		lines = append(lines, fmt.Sprintf("    %-19s: %s B  (%s)", row.label, padComma(byts, 8), fmtKB(byts)))
	}
	lines = append(lines, "", "  Prompt tiers:")
	for _, sec := range data.Sections {
		label, _ := sec[0].(string)
		byts, _ := asInt(sec[2])
		lines = append(lines, fmt.Sprintf("    %-36s: %s B  (%s)", label, padComma(byts, 8), fmtKB(byts)))
	}
	lines = append(lines, "",
		fmt.Sprintf("  Tool schemas         : %s B  (%s, %d tools)", padComma(tools.JSONBytes, 8), fmtKB(tools.JSONBytes), tools.Count))
	if len(data.ToolsetsBreakdown) > 0 {
		lines = append(lines, "",
			"  Toolsets by size (tool-schema JSON, largest first):",
			fmt.Sprintf("    %-22s %5s  %10s", "toolset", "tools", "schema"))
		for _, ts := range data.ToolsetsBreakdown {
			lines = append(lines, fmt.Sprintf("    %-22s %5d  %s B  (%s)", ts.Toolset, ts.ToolCount, padComma(ts.JSONBytes, 8), fmtKB(ts.JSONBytes)))
		}
	}
	if len(data.SkillsBreakdown) > 0 {
		lines = append(lines, "",
			"  Skills by size (SKILL.md on-disk = read cost; index cost = attributed always-on bytes, largest first):",
			fmt.Sprintf("    %-28s %10s  %10s", "skill", "SKILL.md", "index cost"))
		shown := data.SkillsBreakdown
		if len(shown) > skillsTableLimit {
			shown = shown[:skillsTableLimit]
		}
		for _, sk := range shown {
			mdStr := fmt.Sprintf("%10s", "n/a")
			if sk.SkillMDBytes != nil {
				mdStr = padComma(*sk.SkillMDBytes, 8) + " B"
			}
			name := sk.Name
			if len([]rune(name)) > 28 {
				name = string([]rune(name)[:27]) + "…"
			}
			lines = append(lines, fmt.Sprintf("    %-28s %s  %s B", name, mdStr, padComma(sk.IndexLineBytes, 8)))
		}
		if rem := len(data.SkillsBreakdown) - len(shown); rem > 0 {
			lines = append(lines, fmt.Sprintf("    … and %d more (use --json for the full list)", rem))
		}
	}
	return strings.Join(lines, "\n")
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func fmtKB(n int) string {
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}

func commaSep(n int) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return "-" + commaSep(-n)
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre == 0 {
		pre = 3
	}
	b.WriteString(s[:pre])
	for i := pre; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func padComma(n, width int) string {
	s := commaSep(n)
	if len(s) >= width {
		return s
	}
	return strings.Repeat(" ", width-len(s)) + s
}

func dumpsJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	// Encoder.Encode appends a newline; official json.dumps does not.
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func promptSizeHostOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "Darwin"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	default:
		return runtime.GOOS
	}
}

func promptSizeZone(now time.Time) (string, *time.Location) {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	if tz := os.Getenv("TZ"); tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			return tz, l
		}
	}
	if loc.String() != "" && loc.String() != "Local" {
		return loc.String(), loc
	}
	name, _ := now.Zone()
	return name, loc
}
