package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry is one scanned SKILL.md after official catalog resolution.
type Entry struct {
	SkillName       string
	FrontmatterName string
	Name            string
	Category        string
	Rel             string
	RelativePath    string
	Path            string
	Root            string
	Tier            int
	Description     string
	Platforms       []string
	RequiresApps    []string
	Conditions      map[string][]string
	Compatible      bool
	Visible         bool
	Status          string
	LoadName        string
}

func conditionKeys() []string {
	return []string{"fallback_for_toolsets", "requires_toolsets", "fallback_for_tools", "requires_tools", "session_platforms"}
}

func extractConditions(front map[string]any) map[string][]string {
	out := map[string][]string{}
	for _, k := range conditionKeys() {
		out[k] = nil
	}
	md, _ := front["metadata"].(map[string]any)
	if md == nil {
		return out
	}
	hermes, _ := md["hermes"].(map[string]any)
	if hermes == nil {
		return out
	}
	for _, k := range conditionKeys() {
		out[k] = stringList(hermes[k])
	}
	return out
}

func shouldShow(conditions map[string][]string, tools, toolsets []string, sessionPlatform string) bool {
	if conditions == nil {
		conditions = map[string][]string{}
	}
	wanted := conditions["session_platforms"]
	if len(wanted) > 0 && strings.TrimSpace(sessionPlatform) != "" {
		plat := strings.ToLower(strings.TrimSpace(sessionPlatform))
		ok := false
		for _, p := range wanted {
			if strings.ToLower(strings.TrimSpace(p)) == plat {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if tools == nil && toolsets == nil {
		return true
	}
	at := setOf(tools)
	ats := setOf(toolsets)
	for _, ts := range conditions["fallback_for_toolsets"] {
		if ats[ts] {
			return false
		}
	}
	for _, t := range conditions["fallback_for_tools"] {
		if at[t] {
			return false
		}
	}
	for _, ts := range conditions["requires_toolsets"] {
		if !ats[ts] {
			return false
		}
	}
	for _, t := range conditions["requires_tools"] {
		if !at[t] {
			return false
		}
	}
	return true
}

func setOf(xs []string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		if x != "" {
			m[x] = true
		}
	}
	return m
}

func parseSkillFile(path, host string, getenv func(string) string, limit int) (ok bool, front map[string]any, desc string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return true, map[string]any{}, ""
	}
	front, _ = ParseFrontmatter(string(raw))
	desc = ClipDescription(NormalizeDescription(front), limit)
	plats := stringList(front["platforms"])
	envs := stringList(front["environments"])
	apps := stringList(front["requires_apps"])
	if !MatchesPlatform(plats, host) || !MatchesEnvironment(envs, getenv) || !MatchesApps(apps) {
		return false, front, desc
	}
	return true, front, desc
}

func buildEntry(skillFile, root string, front map[string]any, desc string, compatible bool) Entry {
	rel, err := filepath.Rel(root, skillFile)
	if err != nil {
		rel = skillFile
	}
	rel = filepath.ToSlash(rel)
	parts := splitPath(rel)
	skillName := filepath.Base(filepath.Dir(skillFile))
	category := "general"
	if len(parts) == 2 {
		category = parts[0]
	} else if len(parts) > 2 {
		category = strings.Join(parts[:len(parts)-2], "/")
	}
	fmName := skillName
	if n, ok := front["name"]; ok && n != nil {
		if s := strings.TrimSpace(fmt.Sprint(n)); s != "" && s != "<nil>" {
			fmName = s
		}
	}
	return Entry{
		SkillName:       skillName,
		FrontmatterName: fmName,
		Name:            fmName,
		Category:        category,
		Rel:             rel,
		Path:            skillFile,
		Root:            root,
		Description:     desc,
		Platforms:       stringList(front["platforms"]),
		RequiresApps:    stringList(front["requires_apps"]),
		Conditions:      extractConditions(front),
		Compatible:      compatible,
	}
}

func hides(entry Entry, disabled map[string]bool, opts ScanOpts) bool {
	if disabled[entry.SkillName] {
		return true
	}
	var tools, toolsets []string
	if opts.ToolNames != nil {
		tools = opts.ToolNames
	}
	if opts.Toolsets != nil {
		toolsets = opts.Toolsets
	}
	// Official: if both available_tools and available_toolsets are None, skip tool filters.
	// Passing a non-nil ToolNames (even empty) engages requires/fallback filters.
	return !shouldShow(entry.Conditions, tools, toolsets, opts.SessionPlatform)
}

func isDisabledEntry(e Entry, disabled map[string]bool) bool {
	if disabled[e.Name] {
		return true
	}
	if e.LoadName != "" && disabled[e.LoadName] {
		return true
	}
	return false
}

func candidateRank(skillMD, root string) (legacy bool, depth int) {
	legacy = filepath.Base(skillMD) != "SKILL.md"
	rel, err := filepath.Rel(root, skillMD)
	if err != nil {
		return legacy, 0
	}
	return legacy, len(splitPath(rel))
}

func rankLess(aLegacy bool, aDepth int, bLegacy bool, bDepth int) bool {
	if aLegacy != bLegacy {
		return !aLegacy && bLegacy
	}
	return aDepth < bDepth
}

func rankEqual(aLegacy bool, aDepth int, bLegacy bool, bDepth int) bool {
	return aLegacy == bLegacy && aDepth == bDepth
}

func sameSkill(paths []string) bool {
	reals := map[string]struct{}{}
	hashes := map[string]struct{}{}
	for _, p := range paths {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			return false
		}
		reals[r] = struct{}{}
		b, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		sum := sha256.Sum256(b)
		hashes[hex.EncodeToString(sum[:])] = struct{}{}
	}
	return len(reals) == 1 || len(hashes) == 1
}

type cand struct {
	tier  int
	root  string
	leg   bool
	depth int
	path  string
	idx   int
}

func pickCandidate(cands []cand) (won *int, contenders []int) {
	if len(cands) == 0 {
		return nil, nil
	}
	top := cands[0].tier
	for _, c := range cands {
		if c.tier < top {
			top = c.tier
		}
	}
	for i, c := range cands {
		if c.tier == top {
			contenders = append(contenders, i)
		}
	}
	if len(contenders) > 1 {
		roots := map[string]struct{}{}
		var paths []string
		for _, i := range contenders {
			roots[cands[i].root] = struct{}{}
			paths = append(paths, cands[i].path)
		}
		if len(roots) == 1 && sameSkill(paths) {
			sort.SliceStable(contenders, func(i, j int) bool {
				a, b := cands[contenders[i]], cands[contenders[j]]
				return rankLess(a.leg, a.depth, b.leg, b.depth)
			})
			if !rankEqual(cands[contenders[0]].leg, cands[contenders[0]].depth, cands[contenders[1]].leg, cands[contenders[1]].depth) {
				w := contenders[0]
				return &w, contenders
			}
		}
	}
	if len(contenders) == 1 {
		w := contenders[0]
		return &w, contenders
	}
	return nil, contenders
}

func resolveCatalog(entries []Entry) []Entry {
	out := append([]Entry(nil), entries...)
	owners := map[string][]int{}
	for i := range out {
		skillDir := filepath.Dir(out[i].Path)
		rel, err := filepath.Rel(out[i].Root, skillDir)
		if err != nil {
			rel = skillDir
		}
		out[i].RelativePath = filepath.ToSlash(rel)
		aliases := map[string]struct{}{
			out[i].Name:             {},
			filepath.Base(skillDir): {},
			out[i].RelativePath:     {},
		}
		for a := range aliases {
			if a == "" {
				continue
			}
			owners[a] = append(owners[a], i)
		}
	}
	winner := map[string]*int{}
	for alias, idxs := range owners {
		var cands []cand
		for _, j := range idxs {
			leg, depth := candidateRank(out[j].Path, out[j].Root)
			cands = append(cands, cand{tier: out[j].Tier, root: out[j].Root, leg: leg, depth: depth, path: out[j].Path, idx: j})
		}
		won, _ := pickCandidate(cands)
		if won == nil {
			winner[alias] = nil
		} else {
			idx := idxs[*won]
			winner[alias] = &idx
		}
	}
	for i := range out {
		name, rel := out[i].Name, out[i].RelativePath
		var higher []int
		for _, j := range owners[name] {
			if out[j].Tier < out[i].Tier {
				higher = append(higher, j)
			}
		}
		w := winner[name]
		if len(higher) > 0 || (w != nil && *w != i) {
			out[i].Status = "shadowed"
			out[i].LoadName = ""
			continue
		}
		if w != nil && *w == i {
			out[i].Status = "unique"
			out[i].LoadName = name
			continue
		}
		out[i].Status = "ambiguous"
		if wr := winner[rel]; wr != nil && *wr == i {
			out[i].LoadName = rel
		} else {
			out[i].LoadName = ""
		}
	}
	return out
}

func iterProjectSkillFiles(root string, quarantine func(string) bool) []string {
	var out []string
	for _, p := range IterSkillIndexFiles(root) {
		// Official fail-closed: missing scanner quarantines the skill.
		if quarantine == nil || quarantine(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Scan walks official search roots and returns the resolved catalog (including
// hidden / incompatible / shadowed copies, matching skill_view resolution).
func Scan(opts ScanOpts) []Entry {
	opts = LoadOptsFromConfig(opts)
	limit := opts.descLimit()
	host := opts.Platform
	getenv := opts.getenv
	roots := SearchRoots(opts)
	var rows []Entry
	for _, r := range roots {
		var files []string
		if r.Tier == TierProject {
			files = iterProjectSkillFiles(r.Dir, opts.Quarantine)
		} else {
			files = IterSkillIndexFiles(r.Dir)
		}
		for _, f := range files {
			ok, front, desc := parseSkillFile(f, host, getenv, limit)
			e := buildEntry(f, r.Dir, front, desc, ok)
			e.Tier = r.Tier
			e.Root = r.Dir
			disabled := disabledNames(opts)
			e.Visible = ok && !hides(e, disabled, opts)
			rows = append(rows, e)
		}
	}
	return resolveCatalog(rows)
}
