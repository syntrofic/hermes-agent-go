package skills

import (
	"os"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Official oneshot preamble (agent/oneshot_footprint.py ONESHOT_SKILLS_LOAD_GUIDANCE).
const OneshotGuidance = "## Skills\n" +
	"Scan the skills below and load one with skill_view(name) only when it carries domain knowledge you lack " +
	"for THIS task (an API, a tool's commands, a project's conventions). Do not load general process skills " +
	"(testing, debugging, review methodology) for work you already know how to do.\n"

const interactivePreamblePrefix = "## Skills\n" +
	"Before replying, scan the skills below. If a skill matches or is even partially relevant to your " +
	"task, you MUST load it with skill_view(name) and follow its instructions. Err on the side of " +
	"loading — it is always better to have context you don't need than to miss critical steps, pitfalls, " +
	"or established workflows. Skills contain specialized knowledge — API endpoints, tool-specific " +
	"commands, and proven workflows that outperform general-purpose approaches. Load the skill " +
	"even if you think you could handle the task with basic tools like "

const interactivePreambleSuffix = ". " +
	"Skills also encode the user's preferred approach, conventions, and quality standards for tasks like " +
	"code review, planning, and testing — load them even for tasks you already know how to do, because " +
	"the skill defines how it should be done here.\n" +
	"If a skill has issues, fix it with skill_manage(action='patch').\n" +
	"After difficult/iterative tasks, offer to save as a skill. If a skill you loaded was missing steps, " +
	"had wrong commands, or needed pitfalls you discovered, update it before finishing.\n" +
	"\n" +
	"<available_skills>\n"

const interactiveCloser = "</available_skills>\n\n" +
	"Only proceed without loading a skill if genuinely none are relevant to the task."

// CompactCategories demotes those category names (and their nested children)
// to a names-only line; official coding-posture typography. Nothing is hidden.
type RenderOpts struct {
	Oneshot           bool
	ToolNames         []string // nil = official "no filtering info"; typography uses "web_search or terminal"
	CompactCategories map[string]bool
}

// RenderIndex is official _render_skills_index typography.
func RenderIndex(byCategory map[string][][2]string, unloadable []string, ro RenderOpts) string {
	if len(byCategory) == 0 {
		return ""
	}
	demoted := map[string]bool{}
	for cat := range byCategory {
		parent := strings.SplitN(cat, "/", 2)[0]
		if ro.CompactCategories[parent] || ro.CompactCategories[cat] {
			demoted[cat] = true
		}
	}
	hidden := ""
	if len(demoted) > 0 {
		hidden = "\n(Categories marked [names only] are outside the current coding " +
			"context, so their descriptions are omitted — the skills work " +
			"normally and load with skill_view(name) as usual.)"
	}
	if len(unloadable) > 0 {
		hidden += "\n(A copy of " + strings.Join(unloadable, ", ") + " is not listed: it shares both its name and its path " +
			"with a different skill in the same skills directory tier (e.g. another external_dirs entry), " +
			"so skill_view cannot load it — rename one.)"
	}
	basic := "web_search or terminal"
	if ro.ToolNames != nil {
		has := false
		for _, n := range ro.ToolNames {
			if n == "web_search" {
				has = true
				break
			}
		}
		if !has {
			basic = "terminal"
		}
	}
	cats := make([]string, 0, len(byCategory))
	for c := range byCategory {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	var lines []string
	for _, category := range cats {
		entries := byCategory[category]
		if demoted[category] {
			names := map[string]struct{}{}
			for _, e := range entries {
				names[e[0]] = struct{}{}
			}
			sorted := make([]string, 0, len(names))
			for n := range names {
				sorted = append(sorted, n)
			}
			sort.Strings(sorted)
			lines = append(lines, "  "+category+" [names only]: "+strings.Join(sorted, ", "))
			continue
		}
		sort.SliceStable(entries, func(i, j int) bool { return entries[i][0] < entries[j][0] })
		rows := map[string]string{}
		var order []string
		for _, e := range entries {
			if _, ok := rows[e[0]]; ok {
				continue
			}
			rows[e[0]] = e[1]
			order = append(order, e[0])
		}
		indent := "    "
		if len(rows) == 1 {
			indent = "  "
		} else {
			lines = append(lines, "  "+category+":")
		}
		for _, name := range order {
			desc := rows[name]
			if desc != "" {
				lines = append(lines, indent+"- "+name+": "+desc)
			} else {
				lines = append(lines, indent+"- "+name)
			}
		}
	}
	body := strings.Join(lines, "\n")
	if ro.Oneshot {
		return OneshotGuidance + "\n<available_skills>\n" + body + "\n</available_skills>" + hidden
	}
	return interactivePreamblePrefix + basic + interactivePreambleSuffix + body + "\n" + interactiveCloser + hidden
}

func labelVisible(entries []Entry) (byCategory map[string][][2]string, unloadable []string) {
	byCategory = map[string][][2]string{}
	seenUnload := map[string]bool{}
	for _, e := range entries {
		if e.LoadName == "" {
			if !seenUnload[e.Name] {
				seenUnload[e.Name] = true
				unloadable = append(unloadable, e.Name)
			}
			continue
		}
		desc := e.Description
		if e.Tier == TierProject {
			desc = strings.TrimSpace("[project] " + desc)
		}
		cat := e.Category
		if cat == "" {
			cat = "general"
		}
		byCategory[cat] = append(byCategory[cat], [2]string{e.LoadName, desc})
	}
	sort.Strings(unloadable)
	return byCategory, unloadable
}

// BuildIndex is official build_skills_system_prompt typography for the given opts.
// Safe mode and a missing skills tree return "". Callers that want the P4a snapshot
// fallback should use IndexForPrompt.
func BuildIndex(opts ScanOpts) string {
	opts = LoadOptsFromConfig(opts)
	if opts.SafeMode {
		return ""
	}
	pluginRows := pluginEntries(opts, true)
	if !HasLiveTree(opts) && len(pluginRows) == 0 {
		return ""
	}
	disabled := disabledNames(opts)
	resolved := Scan(opts) // Scan loads config again; idempotent for already-filled opts
	var visible []Entry
	for _, e := range resolved {
		if e.Visible && e.Status != "shadowed" && !isDisabledEntry(e, disabled) {
			visible = append(visible, e)
		}
	}
	byCat, unloadable := labelVisible(append(visible, pluginRows...))
	return RenderIndex(byCat, unloadable, RenderOpts{
		Oneshot:           opts.Oneshot,
		ToolNames:         opts.ToolNames,
		CompactCategories: nil,
	})
}

// HasLiveTree is official: the local skills dir exists, or at least one extra
// search root (trusted project / create_dir / external_dirs) exists.
func HasLiveTree(opts ScanOpts) bool {
	opts = LoadOptsFromConfig(opts)
	if st, err := os.Stat(opts.localSkills()); err == nil && st.IsDir() {
		return true
	}
	for _, r := range SearchRoots(opts) {
		if r.Tier == TierLocal {
			continue
		}
		if st, err := os.Stat(r.Dir); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

// ShouldFallbackToSnapshot is D70: when official would return "" because the
// local skills dir and every extra root are missing, reuse the P4a checked-in
// index so stock oneshot tests and incomplete fixtures keep bundled typography.
// Safe mode does not fall back (official also returns "").
func ShouldFallbackToSnapshot(opts ScanOpts) bool {
	opts = LoadOptsFromConfig(opts)
	if opts.SafeMode {
		return false
	}
	return !HasLiveTree(opts)
}

// IndexForPrompt returns the live official typography, or "" when the tree is
// present but empty / fully gated, or when safe mode is on. Callers apply the
// P4a snapshot only when ShouldFallbackToSnapshot is true.
func IndexForPrompt(opts ScanOpts) string {
	return BuildIndex(opts)
}

// DefaultScanOpts builds session-pinned opts from the process home and cwd.
func DefaultScanOpts() ScanOpts {
	cwd, _ := os.Getwd()
	h, _ := os.UserHomeDir()
	return ScanOpts{
		HermesHome: home.Dir(),
		Home:       h,
		Cwd:        cwd,
	}
}
