package curator

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"gopkg.in/yaml.v3"
)

// ReviewRunner is _run_llm_review: fork an agent on prompt with only the skills toolset.
// It returns llm_meta {final, summary, model, provider, tool_calls, error}. Wired by the
// caller (internal/cli) so this package stays free of provider/agent imports.
var ReviewRunner func(prompt string) *pyval.Map

func llmMeta(summary string, errv any) *pyval.Map {
	return m("final", "", "summary", summary, "model", "", "provider", "", "tool_calls", []any{}, "error", errv)
}

// LLMMeta exposes _llm_meta for ReviewRunner implementations.
func LLMMeta(summary string, errv any) *pyval.Map { return llmMeta(summary, errv) }

func reportsRoot() string {
	root := filepath.Join(home.Dir(), "logs", "curator")
	_ = os.MkdirAll(root, 0o755)
	return root
}

func byName(report []*pyval.Map) (map[string]*pyval.Map, []string) {
	out := map[string]*pyval.Map{}
	var order []string
	for _, r := range report {
		n := strOr(mget(r, "name"), "")
		if _, ok := out[n]; !ok {
			order = append(order, n)
		}
		out[n] = r
	}
	return out, order
}

func needleInPathComponent(needle, path string) bool {
	norm := strings.ReplaceAll(needle, "-", "_")
	for _, part := range strings.Split(strings.ReplaceAll(path, `\`, "/"), "/") {
		if part == "" {
			continue
		}
		stem := part
		if i := strings.LastIndex(part, "."); i >= 0 {
			stem = part[:i]
		}
		if strings.ReplaceAll(stem, "-", "_") == norm {
			return true
		}
	}
	return false
}

func skillManageArgs(tc any, rawFallback bool) *pyval.Map {
	t := getMap(tc)
	if t == nil || mget(t, "name") != "skill_manage" {
		return nil
	}
	raw := mget(t, "arguments")
	if !truthy(raw) {
		raw = ""
	}
	s, isStr := raw.(string)
	if !isStr {
		return getMap(raw)
	}
	v, err := pyval.FromJSON([]byte(s))
	if err != nil {
		if rawFallback {
			return m("_raw", s)
		}
		return nil
	}
	return getMap(v)
}

func findReference(args *pyval.Map, needles []string) (string, bool) {
	for _, key := range []string{"file_path", "file_content", "content", "new_string", "_raw"} {
		hay, ok := mget(args, key).(string)
		if !ok {
			continue
		}
		for _, n := range needles {
			if n == "" {
				continue
			}
			var hit bool
			if key == "file_path" {
				hit = needleInPathComponent(n, hay)
			} else {
				hit = regexp.MustCompile(`\b` + regexp.QuoteMeta(n) + `\b`).MatchString(hay)
			}
			if hit {
				return hay, true
			}
		}
	}
	return "", false
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func classifyRemovedSkills(removed, added []string, afterNames set, toolCalls []any) ([]*pyval.Map, []*pyval.Map) {
	var cons, pruned []*pyval.Map
	var parsed []*pyval.Map
	for _, tc := range toolCalls {
		if a := skillManageArgs(tc, true); a != nil {
			parsed = append(parsed, a)
		}
	}
	dest := set{}
	for n := range afterNames {
		dest[n] = true
	}
	for _, n := range added {
		dest[n] = true
	}
	for _, name := range removed {
		if name == "" {
			continue
		}
		needles := uniq(name, strings.ReplaceAll(name, "-", "_"), strings.ReplaceAll(name, "_", "-"))
		found := false
		for _, args := range parsed {
			target, ok := mget(args, "name").(string)
			if !ok || target == "" || target == name || !dest[target] {
				continue
			}
			if hay, ok := findReference(args, needles); ok {
				cons = append(cons, m("name", name, "into", target, "evidence",
					fmt.Sprintf("skill_manage action=%s on '%s' referenced '%s' in %s", pyval.Str(orDefault(args, "action", "?")), target, name, truncRunes(hay, 80))))
				found = true
				break
			}
		}
		if !found {
			pruned = append(pruned, m("name", name))
		}
	}
	return cons, pruned
}

func orDefault(mp *pyval.Map, k string, def any) any {
	if v, ok := mp.Get(k); ok {
		return v
	}
	return def
}

func uniq(xs ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

var yamlBlockRE = regexp.MustCompile(`(?is)` + "```ya?ml\\s*\\n(.*?)\\n```")

func yamlToPy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := pyval.NewMap()
		for _, k := range keys {
			out.Set(k, yamlToPy(x[k]))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = yamlToPy(e)
		}
		return out
	case int:
		return int64(x)
	}
	return v
}

func parseStructuredSummary(final string) (cons, prunes []*pyval.Map) {
	mm := yamlBlockRE.FindStringSubmatch(final)
	if mm == nil {
		return nil, nil
	}
	var raw any
	if yaml.Unmarshal([]byte(mm[1]), &raw) != nil {
		return nil, nil
	}
	data := getMap(yamlToPy(raw))
	if data == nil {
		return nil, nil
	}
	entries := func(key string, fields ...string) []*pyval.Map {
		lst, _ := mget(data, key).([]any)
		var out []*pyval.Map
		for _, e := range lst {
			em := getMap(e)
			if em == nil {
				continue
			}
			c := pyval.NewMap()
			okAll := true
			for _, f := range append(append([]string{}, fields...), "reason") {
				s, _ := mget(em, f).(string)
				s = strings.TrimSpace(s)
				c.Set(f, s)
			}
			for _, f := range fields {
				if mget(c, f) == "" {
					okAll = false
				}
			}
			if okAll {
				out = append(out, c)
			}
		}
		return out
	}
	return entries("consolidations", "from", "into"), entries("prunings", "name")
}

func extractAbsorbedInto(toolCalls []any) map[string]string {
	out := map[string]string{}
	for _, tc := range toolCalls {
		args := skillManageArgs(tc, false)
		if args == nil || mget(args, "action") != "delete" {
			continue
		}
		name, ok1 := mget(args, "name").(string)
		target, ok2 := mget(args, "absorbed_into").(string)
		if ok1 && strings.TrimSpace(name) != "" && ok2 {
			out[strings.TrimSpace(name)] = strings.TrimSpace(target)
		}
	}
	return out
}

func reconcile(removed []string, hCons []*pyval.Map, mCons, mPrunes []*pyval.Map, dest set, declared map[string]string) ([]*pyval.Map, []*pyval.Map) {
	idx := func(lst []*pyval.Map, k string) map[string]*pyval.Map {
		o := map[string]*pyval.Map{}
		for _, e := range lst {
			o[strOr(mget(e, k), "")] = e
		}
		return o
	}
	heur, mc, mp := idx(hCons, "name"), idx(mCons, "from"), idx(mPrunes, "name")
	var cons, pruned []*pyval.Map
	for _, name := range removed {
		c, p, h := mc[name], mp[name], heur[name]
		dec, hasDec := declared[name]
		mcReason := ""
		if c != nil {
			mcReason = strOr(mget(c, "reason"), "")
		}
		addCons := func(into, source, reason string, extra ...any) {
			e := m("name", name, "into", into, "source", source, "reason", reason)
			for i := 0; i+1 < len(extra); i += 2 {
				e.Set(extra[i].(string), extra[i+1])
			}
			cons = append(cons, e)
		}
		addPrune := func(source, reason string) {
			pruned = append(pruned, m("name", name, "source", source, "reason", reason))
		}
		var hcEvidence []any
		if h != nil && truthy(mget(h, "evidence")) {
			hcEvidence = []any{"evidence", mget(h, "evidence")}
		}
		pReason := ""
		if p != nil {
			pReason = strOr(mget(p, "reason"), "")
		}
		switch {
		case hasDec && dec != "" && dest[dec]:
			addCons(dec, "absorbed_into (model-declared at delete)", mcReason, hcEvidence...)
		case hasDec && dec == "":
			addPrune(`absorbed_into="" (model-declared prune)`, pReason)
		case c != nil && dest[strOr(mget(c, "into"), "")]:
			src := "model"
			if h != nil {
				src = "model+audit"
			}
			addCons(strOr(mget(c, "into"), ""), src, mcReason, hcEvidence...)
		case c != nil && h != nil:
			addCons(strOr(mget(h, "into"), ""), "tool-call audit (model named missing umbrella)", "",
				"evidence", strOr(mget(h, "evidence"), ""), "model_claimed_into", mget(c, "into"))
		case c != nil:
			addPrune("fallback (model named missing umbrella, no tool-call evidence)", "")
		case h != nil:
			addCons(strOr(mget(h, "into"), ""), "tool-call audit (model omitted from structured block)", "",
				"evidence", strOr(mget(h, "evidence"), ""))
		default:
			src := "no-evidence fallback"
			if p != nil {
				src = "model"
			}
			addPrune(src, pReason)
		}
	}
	return cons, pruned
}

type runDiff struct {
	afterNames           set
	removed, added       []string
	consolidated, pruned []*pyval.Map
}

func diffAndClassify(before, after set, toolCalls []any, final string) runDiff {
	var removed, added []string
	for n := range before {
		if !after[n] {
			removed = append(removed, n)
		}
	}
	for n := range after {
		if !before[n] {
			added = append(added, n)
		}
	}
	sort.Strings(removed)
	sort.Strings(added)
	hCons, _ := classifyRemovedSkills(removed, added, after, toolCalls)
	mCons, mPr := parseStructuredSummary(final)
	dest := set{}
	for n := range after {
		dest[n] = true
	}
	for _, n := range added {
		dest[n] = true
	}
	cons, pruned := reconcile(removed, hCons, mCons, mPr, dest, extractAbsorbedInto(toolCalls))
	return runDiff{after, removed, added, cons, pruned}
}

func nameSet(rep []*pyval.Map) set {
	s := set{}
	for _, r := range rep {
		s[strOr(mget(r, "name"), "")] = true
	}
	return s
}

func buildRenameSummary(before set, after []*pyval.Map, toolCalls []any, final string) string {
	an := nameSet(after)
	any_ := false
	for n := range before {
		if !an[n] {
			any_ = true
		}
	}
	if !any_ {
		return ""
	}
	d := diffAndClassify(before, an, toolCalls, final)
	const show = 10
	total := len(d.consolidated) + len(d.pruned)
	var entries []string
	for _, e := range d.consolidated {
		entries = append(entries, fmt.Sprintf("  • %s → %s", pyval.Str(orDefault(e, "name", "?")), pyval.Str(orDefault(e, "into", "?"))))
	}
	for _, e := range d.pruned {
		entries = append(entries, fmt.Sprintf("  • %s — pruned (stale)", pyval.Str(orDefault(e, "name", "?"))))
	}
	if len(entries) > show {
		entries = entries[:show]
	}
	lines := append([]string{fmt.Sprintf("archived %d skill(s):", total)}, entries...)
	if total > show {
		lines = append(lines, fmt.Sprintf("  … and %d more", total-show))
	}
	lines = append(lines, "full report: hermes curator status")
	umb := set{}
	for _, e := range d.consolidated {
		if s := strOr(mget(e, "into"), ""); s != "" {
			umb[s] = true
		}
	}
	if u := umb.sorted(); len(u) > 0 {
		lines = append(lines, "keep an umbrella stable: hermes curator pin "+u[0])
	}
	return strings.Join(lines, "\n")
}

func rewriteCronRefs(cons, pruned []*pyval.Map) *pyval.Map {
	cmap := map[string]string{}
	var order, pn []string
	for _, e := range cons {
		n, i := strOr(mget(e, "name"), ""), strOr(mget(e, "into"), "")
		if n != "" && i != "" {
			if _, ok := cmap[n]; !ok {
				order = append(order, n)
			}
			cmap[n] = i
		}
	}
	for _, e := range pruned {
		if n := strOr(mget(e, "name"), ""); n != "" {
			pn = append(pn, n)
		}
	}
	if len(cmap) == 0 && len(pn) == 0 {
		return m("rewrites", []any{}, "jobs_updated", int64(0), "jobs_scanned", int64(0))
	}
	res, err := rewriteSkillRefs(cmap, order, pn)
	if err != nil {
		return m("rewrites", []any{}, "jobs_updated", int64(0), "jobs_scanned", int64(0), "error", err.Error())
	}
	return res
}

func mapsToAny(xs []*pyval.Map) []any {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func strsToAny(xs []string) []any {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func pyRound2(x float64) float64 { return math.RoundToEven(x*100) / 100 }

func writeRunReport(started time.Time, elapsed float64, auto *pyval.Map, before []*pyval.Map, beforeNames set, after []*pyval.Map, meta *pyval.Map) string {
	root, stamp := reportsRoot(), started.UTC().Format("20060102-150405")
	dir, suffix := filepath.Join(root, stamp), 1
	for lexists(dir) {
		suffix++
		dir = filepath.Join(root, fmt.Sprintf("%s-%d", stamp, suffix))
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return ""
	}
	toolCalls, _ := mget(meta, "tool_calls").([]any)
	afterBy, _ := byName(after)
	beforeBy, _ := byName(before)
	an := set{}
	for n := range afterBy {
		an[n] = true
	}
	d := diffAndClassify(beforeNames, an, toolCalls, strOr(mget(meta, "final"), ""))
	var common []string
	for n := range d.afterNames {
		if beforeNames[n] {
			common = append(common, n)
		}
	}
	sort.Strings(common)
	var transitions []any
	for _, n := range common {
		b, a := mget(beforeBy[n], "state"), mget(afterBy[n], "state")
		if truthy(b) && truthy(a) && !jsonEq(a, b) {
			transitions = append(transitions, m("name", n, "from", b, "to", a))
		}
	}
	tc := pyval.NewMap()
	total := int64(0)
	for _, c := range toolCalls {
		n := any("unknown")
		if cm := getMap(c); cm != nil && mhas(cm, "name") {
			n = mget(cm, "name")
		}
		k := pyval.Str(n)
		tc.Set(k, intOrZero(mget(tc, k))+1)
		total++
	}
	cron := rewriteCronRefs(d.consolidated, d.pruned)
	jobsUpdated := intOrZero(mget(cron, "jobs_updated"))
	var prunedNames []any
	for _, p := range d.pruned {
		prunedNames = append(prunedNames, mget(p, "name"))
	}
	nz := func(xs []any) []any {
		if xs == nil {
			return []any{}
		}
		return xs
	}
	payload := m(
		"started_at", isoformat(started), "duration_seconds", pyRound2(elapsed),
		"model", orDefault(meta, "model", ""), "provider", orDefault(meta, "provider", ""), "auto_transitions", auto,
		"counts", m("before", int64(len(beforeNames)), "after", int64(len(d.afterNames)), "delta", int64(len(d.afterNames)-len(beforeNames)),
			"archived_this_run", int64(len(d.removed)), "added_this_run", int64(len(d.added)),
			"consolidated_this_run", int64(len(d.consolidated)), "pruned_this_run", int64(len(d.pruned)),
			"state_transitions", int64(len(transitions)), "cron_jobs_rewritten", jobsUpdated, "tool_calls_total", total),
		"tool_call_counts", tc, "archived", nz(strsToAny(d.removed)), "consolidated", nz(mapsToAny(d.consolidated)), "pruned", nz(mapsToAny(d.pruned)),
		"pruned_names", nz(prunedNames), "added", nz(strsToAny(d.added)), "state_transitions", nz(transitions), "cron_rewrites", cron,
		"llm_final", orDefault(meta, "final", ""), "llm_summary", orDefault(meta, "summary", ""),
		"llm_error", mget(meta, "error"), "tool_calls", orDefault(meta, "tool_calls", []any{}),
	)
	writeReportFile(filepath.Join(dir, "run.json"), dumpJSON(payload, 2, false, false)+"\n")
	writeReportFile(filepath.Join(dir, "REPORT.md"), renderReportMarkdown(payload))
	if jobsUpdated > 0 {
		writeReportFile(filepath.Join(dir, "cron_rewrites.json"), dumpJSON(cron, 2, false, false)+"\n")
	}
	return dir
}

func writeReportFile(p, content string) {
	if err := os.WriteFile(p, []byte(content), defaultNewFileMode()); err != nil {
		_ = os.Remove(p)
	}
}

func reasonSuffix(e *pyval.Map) string {
	r := strings.TrimSpace(strOr(orNil(mget(e, "reason")), ""))
	if r == "" {
		return ""
	}
	return " — " + r
}

func renderReportMarkdown(p *pyval.Map) string {
	dur := int64(0)
	if f, ok := mget(p, "duration_seconds").(float64); ok {
		dur = int64(f)
	}
	mins, secs := floorDiv(dur, 60), dur-floorDiv(dur, 60)*60
	durLabel := fmt.Sprintf("%ds", secs)
	if mins != 0 {
		durLabel = fmt.Sprintf("%dm %ds", mins, secs)
	}
	counts, auto, tc := getMap(mget(p, "counts")), getMap(mget(p, "auto_transitions")), getMap(mget(p, "tool_call_counts"))
	if counts == nil {
		counts = pyval.NewMap()
	}
	if auto == nil {
		auto = pyval.NewMap()
	}
	if tc == nil {
		tc = pyval.NewMap()
	}
	errv := mget(p, "llm_error")
	g := func(mp *pyval.Map, k string) int64 { return intOrZero(mget(mp, k)) }
	model := strOr(orNil(mget(p, "model")), "(not resolved)")
	prov := strOr(orNil(mget(p, "provider")), "(not resolved)")
	lines := []string{
		fmt.Sprintf("# Curator run — %s\n", strOr(orDefault(p, "started_at", ""), "")),
		fmt.Sprintf("Model: `%s` via `%s`  ·  Duration: %s  ·  Agent-created skills: %d → %d (%+d)\n", model, prov, durLabel, g(counts, "before"), g(counts, "after"), g(counts, "delta")),
	}
	if truthy(errv) {
		lines = append(lines, fmt.Sprintf("> ⚠ LLM pass error: `%s`\n", pyval.Str(errv)))
	}
	keys := append([]string(nil), tc.Keys...)
	sort.Strings(keys)
	var byNameParts []string
	for _, k := range keys {
		byNameParts = append(byNameParts, fmt.Sprintf("%s=%s", k, pyval.Str(tc.M[k])))
	}
	bn := strings.Join(byNameParts, ", ")
	if bn == "" {
		bn = "none"
	}
	lines = append(lines,
		"## Auto-transitions (pure, no LLM)\n", fmt.Sprintf("- checked: %d", g(auto, "checked")), fmt.Sprintf("- marked stale: %d", g(auto, "marked_stale")),
		fmt.Sprintf("- archived (no LLM, pure time-based staleness): %d", g(auto, "archived")), fmt.Sprintf("- reactivated: %d", g(auto, "reactivated")), "",
		"## LLM consolidation pass\n",
		fmt.Sprintf("- tool calls: **%d** (by name: %s)", g(counts, "tool_calls_total"), bn),
		fmt.Sprintf("- consolidated into umbrellas: **%d**", g(counts, "consolidated_this_run")),
		fmt.Sprintf("- pruned (archived for staleness): **%d**", g(counts, "pruned_this_run")), fmt.Sprintf("- new skills this run: **%d**", g(counts, "added_this_run")),
		fmt.Sprintf("- state transitions (active ↔ stale ↔ archived): **%d**", g(counts, "state_transitions")), "",
	)
	type section struct {
		key, title, intro string
		render            func(any) []string
		show              int
		hint              string
	}
	q := func(v any) string { return pyval.Str(v) }
	secs2 := []section{
		{"consolidated", "Consolidated into umbrella skills",
			"_These skills were **absorbed into another skill** during this run — their content still lives, just under a different name. " +
				"The original directory was moved to `~/.hermes/skills/.archive/` for safety and can be restored via " +
				"`hermes curator restore <name>` if the consolidation was wrong._\n", func(x any) []string {
				e := getMap(x)
				line := fmt.Sprintf("- `%s` → merged into `%s`", q(orDefault(e, "name", "?")), q(orDefault(e, "into", "?"))) + reasonSuffix(e)
				if src := strOr(orDefault(e, "source", ""), ""); src != "" && strings.HasPrefix(src, "tool-call audit") {
					line += fmt.Sprintf("  _(detected via %s)_", src)
				}
				out := []string{line}
				if truthy(mget(e, "model_claimed_into")) {
					out = append(out, fmt.Sprintf("  ⚠ The curator's summary named `%s` as the umbrella but that skill doesn't exist post-run; showing the tool-call audit's finding instead.", q(mget(e, "model_claimed_into"))))
				}
				return out
			}, 50, "see `run.json`"},
		{"pruned", "Pruned — archived for staleness",
			"_These skills were archived without being merged into an umbrella (e.g. stale, unused, or judged irrelevant). " +
				"Directories live under `~/.hermes/skills/.archive/`. Restore any via `hermes curator restore <name>`._\n",
			func(x any) []string {
				if e := getMap(x); e != nil {
					return []string{fmt.Sprintf("- `%s`", q(orDefault(e, "name", "?"))) + reasonSuffix(e)}
				}
				return []string{fmt.Sprintf("- `%s`", q(x))}
			}, 50, "see `run.json`"},
		{"added", "New skills this run", "_Usually these are new class-level umbrellas created via `skill_manage action=create`._\n",
			func(x any) []string { return []string{fmt.Sprintf("- `%s`", q(x))} }, -1, ""},
		{"state_transitions", "State transitions", "", func(x any) []string {
			e := getMap(x)
			return []string{fmt.Sprintf("- `%s`: %s → %s", q(mget(e, "name")), q(mget(e, "from")), q(mget(e, "to")))}
		}, -1, ""},
		{"cron_rewrites", "Cron job skill references rewritten",
			"_Cron jobs that referenced a consolidated or pruned skill were updated in-place so they keep loading the right instructions " +
				"on their next run. See `cron_rewrites.json` for the full record._\n", func(x any) []string {
				e := getMap(x)
				job := mget(e, "job_name")
				if !truthy(job) {
					job = mget(e, "job_id")
				}
				if !truthy(job) {
					job = "?"
				}
				join := func(v any) string {
					var s []string
					for _, it := range asList(v) {
						s = append(s, q(it))
					}
					return strings.Join(s, ", ")
				}
				aft := join(mget(e, "after"))
				if aft == "" {
					aft = "(none)"
				}
				out := []string{fmt.Sprintf("- `%s`: `%s` → `%s`", q(job), join(mget(e, "before")), aft)}
				if mp := getMap(mget(e, "mapped")); mp != nil {
					for _, k := range mp.Keys {
						out = append(out, fmt.Sprintf("    - `%s` → `%s` (consolidated)", k, q(mp.M[k])))
					}
				}
				for _, d := range asList(mget(e, "dropped")) {
					out = append(out, fmt.Sprintf("    - `%s` dropped (pruned)", q(d)))
				}
				return out
			}, 25, "see `cron_rewrites.json`"},
	}
	for _, s := range secs2 {
		raw := mget(p, s.key)
		if s.key == "cron_rewrites" {
			raw = mget(getMap(raw), "rewrites")
		}
		items := asList(raw)
		if len(items) == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("### %s (%d)\n", s.title, len(items)))
		if s.intro != "" {
			lines = append(lines, s.intro)
		}
		shown := items
		if s.show >= 0 && len(items) > s.show {
			shown = items[:s.show]
		}
		for _, e := range shown {
			lines = append(lines, s.render(e)...)
		}
		if s.show >= 0 && len(items) > s.show {
			lines = append(lines, fmt.Sprintf("- … and %d more (%s)", len(items)-s.show, s.hint))
		}
		lines = append(lines, "")
	}
	final := strings.TrimSpace(strOr(orNil(mget(p, "llm_final")), ""))
	if final != "" {
		lines = append(lines, "## LLM final summary\n", final, "")
	} else if !truthy(errv) && truthy(mget(p, "llm_summary")) {
		lines = append(lines, "## LLM summary\n", q(mget(p, "llm_summary")), "")
	}
	lines = append(lines, "## Recovery\n", "- Restore an archived skill: `hermes curator restore <name>`",
		"- All archives live under `~/.hermes/skills/.archive/` and are recoverable by `mv`",
		"- See `run.json` in this directory for the full machine-readable record.", "")
	return strings.Join(lines, "\n")
}

func skillDescLimit() int64 {
	v := skillsCfg("index_desc_limit", nil)
	const lo, hi = 60, 1024
	switch x := v.(type) {
	case string:
		n, ok := pyInt(strings.TrimSpace(x))
		if !ok {
			return lo
		}
		v = n
	}
	n, ok := v.(int64)
	if !ok {
		return lo
	}
	if n > hi {
		n = hi
	}
	if n < lo {
		n = lo
	}
	return n
}

func renderCandidateList() string {
	opts := scanOpts()
	var rows []*pyval.Map
	for _, r := range CuratedReport() {
		n := strOr(mget(r, "name"), "")
		if IsBundled(n) || skills.IsDisabledName(opts, n) {
			continue
		}
		rows = append(rows, r)
	}
	if len(rows) == 0 {
		return "No agent-created skills to review."
	}
	cron := cronReferencedSkills()
	yn := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	lines := []string{fmt.Sprintf("Agent-created skills (%d):\n", len(rows))}
	for _, r := range rows {
		n := strOr(mget(r, "name"), "")
		la := mget(r, "last_activity_at")
		if !truthy(la) {
			la = "never"
		}
		lines = append(lines, fmt.Sprintf("- %s  provenance=%s  state=%s  pinned=%s  cron=%s  activity=%s  use=%s  view=%s  patches=%s  last_activity=%s",
			n, pyval.Str(orDefault(r, "provenance", "agent")), pyval.Str(mget(r, "state")), yn(truthy(mget(r, "pinned"))), yn(cron[n]),
			pyval.Str(orDefault(r, "activity_count", int64(0))), pyval.Str(orDefault(r, "use_count", int64(0))), pyval.Str(orDefault(r, "view_count", int64(0))),
			pyval.Str(orDefault(r, "patch_count", int64(0))), pyval.Str(la)))
	}
	return strings.Join(lines, "\n")
}

func consolidationPass(prefix, autoSummary string, dryRun bool, beforeNames set) (string, *pyval.Map) {
	var final string
	var meta *pyval.Map
	cand := renderCandidateList()
	if strings.Contains(cand, "No agent-created skills") {
		final = prefix + autoSummary + "; llm: skipped (no candidates)"
		meta = llmMeta("skipped (no candidates)", nil)
	} else {
		prompt := strings.ReplaceAll(curatorReviewPrompt, "{desc_limit}", fmt.Sprint(skillDescLimit())) + "\n\n" + cand
		if dryRun {
			prompt = curatorDryRunBanner + "\n\n" + prompt
		}
		if ReviewRunner == nil {
			meta = llmMeta("AIAgent import failed: no review runner", nil)
			meta.Set("error", "AIAgent import failed: no review runner")
		} else {
			meta = ReviewRunner(prompt)
		}
		final = prefix + autoSummary + "; llm: " + pyval.Str(orDefault(meta, "summary", "no change"))
	}
	toolCalls, _ := mget(meta, "tool_calls").([]any)
	if rl := buildRenameSummary(beforeNames, CuratedReport(), toolCalls, strOr(orNil(mget(meta, "final")), "")); rl != "" {
		final += "\n" + rl
	}
	return final, meta
}

// RunCuratorReview is run_curator_review (synchronous LLM pass only; the CLI's
// --background thread is emulated by the caller).
func RunCuratorReview(onSummary func(string), dryRun bool, consolidate *bool, synchronous bool) *pyval.Map {
	cons := Consolidate()
	if consolidate != nil {
		cons = *consolidate
	}
	start := Now()
	var counts *pyval.Map
	if dryRun {
		counts = m("checked", int64(len(CuratedReport())), "marked_stale", int64(0), "archived", int64(0), "reactivated", int64(0))
	} else {
		if cons {
			if snap := SnapshotSkills("pre-curator-run", nil); snap != "" && onSummary != nil {
				onSummary(fmt.Sprintf("curator: snapshot created (%s)", filepath.Base(snap)))
			}
		} else {
			PruneOldSnapshots()
		}
		counts = ApplyAutomaticTransitions(start)
	}
	var parts []string
	for _, kl := range [][2]string{{"marked_stale", "marked stale"}, {"archived", "archived"}, {"reactivated", "reactivated"}} {
		if n := intOrZero(mget(counts, kl[0])); n != 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, kl[1]))
		}
	}
	autoSummary := strings.Join(parts, ", ")
	if autoSummary == "" {
		autoSummary = "no changes"
	}
	prefix := "auto: "
	if dryRun {
		prefix = "dry-run auto: "
	}
	st := LoadState()
	st.Set("last_run_summary", prefix+autoSummary)
	if !dryRun {
		st.Set("last_run_at", isoformat(start))
		st.Set("run_count", intOrZero(mget(st, "run_count"))+1)
	}
	SaveState(st)

	pass := func() { llmPass(onSummary, start, counts, prefix, autoSummary, dryRun, cons) }
	if synchronous {
		pass()
	} else {
		// Official: a daemon thread the CLI does not wait for (process exit ends it).
		go pass()
	}
	return m("started_at", isoformat(start), "auto_transitions", counts, "summary_so_far", autoSummary)
}

func llmPass(onSummary func(string), start time.Time, counts *pyval.Map, prefix, autoSummary string, dryRun, cons bool) {
	before := CuratedReport()
	beforeNames := nameSet(before)
	var final string
	var meta *pyval.Map
	if cons {
		final, meta = consolidationPass(prefix, autoSummary, dryRun, beforeNames)
	} else {
		final = prefix + autoSummary + "; llm: skipped (consolidation off)"
		meta = llmMeta("skipped (consolidation off)", nil)
	}
	elapsed := Now().Sub(start).Seconds()
	st2 := LoadState()
	st2.Set("last_run_duration_seconds", elapsed)
	st2.Set("last_run_summary", final)
	after := CuratedReport()
	if rp := writeRunReport(start, elapsed, counts, before, beforeNames, after, meta); rp != "" {
		st2.Set("last_report_path", rp)
	}
	SaveState(st2)
	if onSummary != nil {
		onSummary("curator: " + final)
	}
}
