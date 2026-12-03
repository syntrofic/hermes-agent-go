package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// Official typography (tools/skills_tool.py).
	MissingSkillsDir     = "Skills directory does not exist yet. It will be created on first install."
	AmbiguousSkillPrefix = "Ambiguous skill name "
	NotFoundHint         = "Use skills_list to see all available skills"
	LookupHint           = "Use a skill name or relative path within the skills directory."
	PlatformUnsupported  = "unsupported"
	QuarantineHint       = "Inspect the skill in the repo checkout, or untrust the repo with `hermes skills untrust`."
	AmbiguousHint        = "Pass the exact relative path instead of the bare name, or rename one of the colliding skills so each name is unique."
)

// Located is one on-disk skill resolved like official locate_skill.
type Located struct {
	Dir, MD, Root string
	Tier          int
	DeclaredName  string
	RelativePath  string
}

// LocateError is official skill_view / skill_manage lookup typography.
type LocateError struct {
	Message string
	Extra   map[string]any
}

func (e *LocateError) Error() string { return e.Message }

// ViewRoots is official skill_search_dirs: shared search-root order, with a
// missing local dir dropped. Extra roots are only present when they exist.
func ViewRoots(opts ScanOpts) []Root {
	opts = LoadOptsFromConfig(opts)
	var out []Root
	for _, r := range SearchRoots(opts) {
		if r.Tier == TierLocal {
			if st, err := os.Stat(r.Dir); err == nil && st.IsDir() {
				out = append(out, r)
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// ManageRoots is official get_all_skills_dirs: local, create_dir, external.
// Trusted project dirs are intentionally omitted so skill_manage cannot
// mutate project skills (user-directed writes still reach external_dirs).
func ManageRoots(opts ScanOpts) []Root {
	var out []Root
	for _, r := range ViewRoots(opts) {
		if r.Tier != TierProject {
			out = append(out, r)
		}
	}
	return out
}

// CreateBase is official _resolve_skill_dir's parent: skills.create_dir when
// set and not equal to the local skills dir, otherwise the local dir. The
// path need not exist yet (create will mkdir).
func CreateBase(opts ScanOpts) string {
	opts = LoadOptsFromConfig(opts)
	local := opts.localSkills()
	if cd := strings.TrimSpace(opts.CreateDir); cd != "" {
		p := expandPath(cd, opts)
		if p != "" && !samePath(p, local) {
			return p
		}
	}
	return local
}

// UnderRoot reports whether path is inside root (lexical, after abs).
func UnderRoot(path, root string) bool {
	if root == "" || path == "" {
		return false
	}
	absP, err1 := filepath.Abs(path)
	absR, err2 := filepath.Abs(root)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absR, absP)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || strings.HasPrefix(rel, "../") {
		return false
	}
	return true
}

// ViewRelPath is official skill_view "path": relative to the local skills dir
// when the file lives there, otherwise relative to the skill's grandparent.
func ViewRelPath(skillMD, localSkills string) string {
	if localSkills != "" {
		if rel, err := filepath.Rel(localSkills, skillMD); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !strings.HasPrefix(rel, "../") {
			return filepath.ToSlash(rel)
		}
	}
	parent2 := filepath.Dir(filepath.Dir(skillMD))
	if rel, err := filepath.Rel(parent2, skillMD); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(skillMD)
}

// AvailableNames is official not-found available_skills (up to capN names).
func AvailableNames(opts ScanOpts, capN int) []string {
	seen := map[string]struct{}{}
	var names []string
	for _, r := range ViewRoots(opts) {
		for _, md := range IterSkillIndexFiles(r.Dir) {
			n := filepath.Base(filepath.Dir(md))
			raw, err := os.ReadFile(md)
			if err == nil {
				front, _ := ParseFrontmatter(string(raw))
				if v, ok := front["name"]; ok && v != nil {
					if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
						n = s
					}
				}
			}
			if _, ok := seen[n]; ok {
				continue
			}
			seen[n] = struct{}{}
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if capN > 0 && len(names) > capN {
		names = names[:capN]
	}
	return names
}

func collectCandidates(roots []Root, name string) []cand {
	var out []cand
	seen := map[string]bool{}
	record := func(r Root, md string) {
		key, err := filepath.EvalSymlinks(md)
		if err != nil {
			key = md
		}
		if seen[key] {
			return
		}
		seen[key] = true
		leg, depth := candidateRank(md, r.Dir)
		out = append(out, cand{tier: r.Tier, root: r.Dir, leg: leg, depth: depth, path: md, idx: len(out)})
	}
	for _, r := range roots {
		direct := filepath.Join(r.Dir, filepath.FromSlash(name))
		if st, err := os.Stat(direct); err == nil && st.IsDir() {
			md := filepath.Join(direct, "SKILL.md")
			if st, err := os.Stat(md); err == nil && st.Mode().IsRegular() {
				record(r, md)
			}
		}
		for _, md := range IterSkillIndexFiles(r.Dir) {
			parent := filepath.Dir(md)
			if filepath.Base(parent) == name {
				record(r, md)
				continue
			}
			raw, err := os.ReadFile(md)
			if err != nil {
				continue
			}
			front, _ := ParseFrontmatter(string(raw))
			if v, ok := front["name"]; ok && v != nil && strings.TrimSpace(fmt.Sprint(v)) == name {
				record(r, md)
			}
		}
	}
	return out
}

func QuarantinedMessage(name string) string {
	return "Project skill '" + name + "' is quarantined: the security scan flagged its content as " +
		"dangerous. It will not load until the repo's skill content changes and passes a re-scan."
}

func DisabledMessage(resolvedName string) string {
	return "Skill '" + resolvedName + "' is disabled. Enable it with `hermes skills` or inspect the files directly on disk."
}

func PlatformMessage(name string) string {
	return "Skill '" + name + "' is not supported on this platform."
}

func NotFoundMessage(name string) string {
	return "Skill '" + name + "' not found."
}

func AmbiguousMessage(name string, n int, loadNames []string) string {
	msg := AmbiguousSkillPrefix + "'" + name + "': "
	if len(loadNames) > 0 {
		msg += "use one of " + strings.Join(loadNames, ", ") + ". "
	}
	msg += fmt.Sprintf("%d different skills share this name in the same skills directory tier; refusing to guess.", n)
	return msg
}

// Locate is official locate_skill over view roots (includeProject) or manage
// roots. Project skills are fail-closed quarantined after resolution.
func Locate(opts ScanOpts, name string, includeProject bool) (*Located, *LocateError) {
	opts = LoadOptsFromConfig(opts)
	var roots []Root
	if includeProject {
		roots = ViewRoots(opts)
	} else {
		roots = ManageRoots(opts)
	}
	if len(roots) == 0 {
		return nil, &LocateError{Message: MissingSkillsDir}
	}
	cands := collectCandidates(roots, name)
	if len(cands) == 0 {
		return nil, notFoundErr(opts, name)
	}
	won, contenders := pickCandidate(cands)
	if won == nil {
		var loadNames []string
		var paths []string
		seenLoad := map[string]bool{}
		for _, i := range contenders {
			c := cands[i]
			paths = append(paths, c.path)
			rel, err := filepath.Rel(c.root, filepath.Dir(c.path))
			if err != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			if rel != "" && rel != name && !seenLoad[rel] {
				seenLoad[rel] = true
				loadNames = append(loadNames, rel)
			}
		}
		sort.Strings(loadNames)
		extra := map[string]any{"hint": AmbiguousHint}
		if len(paths) > 0 {
			extra["matches"] = paths
		}
		if len(loadNames) > 0 {
			extra["load_names"] = loadNames
		}
		return nil, &LocateError{Message: AmbiguousMessage(name, len(contenders), loadNames), Extra: extra}
	}
	c := cands[*won]
	if c.tier == TierProject {
		// Official fail-closed: nil / missing scanner quarantines.
		if opts.Quarantine == nil || opts.Quarantine(c.path) {
			return nil, &LocateError{
				Message: QuarantinedMessage(name),
				Extra:   map[string]any{"hint": QuarantineHint},
			}
		}
	}
	rel, err := filepath.Rel(c.root, filepath.Dir(c.path))
	if err != nil {
		rel = filepath.Base(filepath.Dir(c.path))
	}
	declared := filepath.Base(filepath.Dir(c.path))
	if raw, rerr := os.ReadFile(c.path); rerr == nil {
		front, _ := ParseFrontmatter(string(raw))
		if v, ok := front["name"]; ok && v != nil {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
				declared = s
			}
		}
	}
	return &Located{
		Dir:          filepath.Dir(c.path),
		MD:           c.path,
		Root:         c.root,
		Tier:         c.tier,
		DeclaredName: declared,
		RelativePath: filepath.ToSlash(rel),
	}, nil
}

func notFoundErr(opts ScanOpts, name string) *LocateError {
	avail := AvailableNames(opts, 20)
	extra := map[string]any{"hint": NotFoundHint}
	if len(avail) > 0 {
		anyNames := make([]any, len(avail))
		for i, n := range avail {
			anyNames[i] = n
		}
		extra["available_skills"] = anyNames
	} else {
		extra["available_skills"] = []any{}
	}
	return &LocateError{Message: NotFoundMessage(name), Extra: extra}
}

// IsDisabledName reports official is_disabled_entry for a declared name or load path.
func IsDisabledName(opts ScanOpts, names ...string) bool {
	opts = LoadOptsFromConfig(opts)
	disabled := disabledNames(opts)
	for _, n := range names {
		if n != "" && disabled[n] {
			return true
		}
	}
	return false
}

// SkillPlatforms extracts frontmatter platforms: from a SKILL.md body.
func SkillPlatforms(front map[string]any) []string {
	return stringList(front["platforms"])
}
