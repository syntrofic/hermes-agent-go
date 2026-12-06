package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	TierProject = iota
	TierLocal
	TierCreateDir
	TierExternal
)

const (
	distSwapDir            = ".hermes-dist"
	projectRootMaxDepth    = 64
	essentialSkillName     = "hermes-agent"
	defaultProjectDiscover = true
)

var excludedSkillDirs = map[string]bool{
	".git": true, ".github": true, ".hub": true, ".archive": true,
	".curator_backups": true, ".locks": true, distSwapDir: true,
	".venv": true, "venv": true, "node_modules": true, "site-packages": true,
	"__pycache__": true, ".tox": true, ".nox": true, ".pytest_cache": true,
	".mypy_cache": true, ".ruff_cache": true,
}

var skillSupportDirs = map[string]bool{
	"references": true, "templates": true, "assets": true, "scripts": true,
}

var projectSkillsSubdirs = []string{
	filepath.Join(".hermes", "skills"),
	filepath.Join(".agents", "skills"),
}

var platformMap = map[string]string{
	"macos": "darwin", "linux": "linux", "windows": "win32",
}

// ScanOpts pins roots, cwd, platform, and policy for a live skills scan.
type ScanOpts struct {
	HermesHome         string
	Home               string // user home; a .git checkout here is not a project (official)
	Cwd                string
	LocalDir           string // override local skills dir
	Platform           string // host OS offer gate; empty = runtime.GOOS
	SessionPlatform    string
	Disabled           []string
	PlatformDisabled   map[string][]string
	TrustedProjectDirs []string
	ExternalDirs       []string
	CreateDir          string
	// ProjectDiscovery is official skills.project_discovery (nil = default on).
	ProjectDiscovery    *bool
	DescLimit           int
	ToolNames, Toolsets []string
	Oneshot             bool
	SafeMode            bool
	// Quarantine reports whether a trusted project SKILL.md is dangerous.
	// Nil is official fail-closed: missing scanner quarantines every project skill.
	Quarantine func(skillMD string) bool
	Getenv     func(string) string
}

func (o ScanOpts) hermesHome() string {
	if o.HermesHome != "" {
		return o.HermesHome
	}
	return home.Dir()
}

func (o ScanOpts) localSkills() string {
	if o.LocalDir != "" {
		return o.LocalDir
	}
	return filepath.Join(o.hermesHome(), "skills")
}

func (o ScanOpts) getenv(k string) string {
	if o.Getenv != nil {
		return o.Getenv(k)
	}
	return os.Getenv(k)
}

func (o ScanOpts) userHome() string {
	if o.Home != "" {
		return o.Home
	}
	h, _ := os.UserHomeDir()
	return h
}

func (o ScanOpts) descLimit() int {
	if o.DescLimit > 0 {
		return clampDescLimit(o.DescLimit)
	}
	return PromptDescLimit
}

func clampDescLimit(n int) int {
	if n < PromptDescLimit {
		return PromptDescLimit
	}
	if n > promptDescLimitMax {
		return promptDescLimitMax
	}
	return n
}

// Root is one official search root: project > local > create_dir > external_dirs.
type Root struct {
	Tier int
	Dir  string
}

// SearchRoots is official get_skill_search_roots (dedup, project only if trusted).
func SearchRoots(opts ScanOpts) []Root {
	var roots []Root
	if opts.projectDiscoveryOn() {
		for _, d := range trustedProjectSkillDirs(opts) {
			roots = append(roots, Root{Tier: TierProject, Dir: d})
		}
	}
	roots = append(roots, Root{Tier: TierLocal, Dir: opts.localSkills()})
	if cd := strings.TrimSpace(opts.CreateDir); cd != "" {
		p := expandPath(cd, opts)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			roots = append(roots, Root{Tier: TierCreateDir, Dir: p})
		}
	}
	for _, e := range opts.ExternalDirs {
		p := expandPath(e, opts)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			roots = append(roots, Root{Tier: TierExternal, Dir: p})
		}
	}
	seen := map[string]bool{}
	var out []Root
	local := opts.localSkills()
	for _, r := range roots {
		key, err := filepath.Abs(r.Dir)
		if err != nil {
			key = r.Dir
		}
		if seen[key] {
			continue
		}
		// Skip external/create dirs that resolve to the local skills dir (official).
		if r.Tier != TierLocal && samePath(key, local) {
			continue
		}
		seen[key] = true
		r.Dir = key
		out = append(out, r)
	}
	return out
}

func (o ScanOpts) projectDiscoveryOn() bool {
	if o.ProjectDiscovery != nil {
		return *o.ProjectDiscovery
	}
	return defaultProjectDiscover
}

func trustedProjectSkillDirs(opts ScanOpts) []string {
	root := findProjectRoot(opts.Cwd, opts.userHome())
	if root == "" || !isTrustedProject(root, opts.TrustedProjectDirs, opts) {
		return nil
	}
	local, _ := filepath.Abs(opts.localSkills())
	var dirs []string
	for _, sub := range projectSkillsSubdirs {
		cand := filepath.Join(root, sub)
		st, err := os.Stat(cand)
		if err != nil || !st.IsDir() {
			continue
		}
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if samePath(abs, local) {
			continue
		}
		dirs = append(dirs, abs)
	}
	return dirs
}

// UntrustedProject reports official get_untrusted_project_skills_root: cwd is in a
// project with skills but the root is not in skills.trusted_project_dirs.
func UntrustedProject(opts ScanOpts) (root string, count int, ok bool) {
	if !opts.projectDiscoveryOn() {
		return "", 0, false
	}
	proj := findProjectRoot(opts.Cwd, opts.userHome())
	if proj == "" || isTrustedProject(proj, opts.TrustedProjectDirs, opts) {
		return "", 0, false
	}
	n := 0
	for _, sub := range projectSkillsSubdirs {
		cand := filepath.Join(proj, sub)
		for range IterSkillIndexFiles(cand) {
			n++
		}
	}
	if n == 0 {
		return "", 0, false
	}
	return proj, n, true
}

func findProjectRoot(start, userHome string) string {
	if strings.TrimSpace(start) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return ""
		}
		start = wd
	}
	cur, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	homeAbs := ""
	if userHome != "" {
		homeAbs, _ = filepath.Abs(userHome)
	}
	for i := 0; i < projectRootMaxDepth; i++ {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			if homeAbs != "" && samePath(cur, homeAbs) {
				return ""
			}
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
	return ""
}

func isTrustedProject(root string, trusted []string, opts ScanOpts) bool {
	abs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	for _, e := range trusted {
		p := expandPath(e, opts)
		t, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if samePath(abs, t) {
			return true
		}
	}
	return false
}

func expandPath(entry string, opts ScanOpts) string {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return ""
	}
	getenv := opts.getenv
	entry = os.Expand(entry, getenv)
	if entry == "~" || strings.HasPrefix(entry, "~/") {
		entry = filepath.Join(opts.userHome(), strings.TrimPrefix(entry, "~/"))
	}
	if !filepath.IsAbs(entry) {
		entry = filepath.Join(opts.hermesHome(), entry)
	}
	abs, err := filepath.Abs(entry)
	if err != nil {
		return entry
	}
	return abs
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

// IterSkillIndexFiles is official iter_skill_index_files for SKILL.md.
func IterSkillIndexFiles(skillsDir string) []string {
	var matches []string
	_ = filepath.WalkDir(skillsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != skillsDir && excludedSkillDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if name != "SKILL.md" {
			return nil
		}
		if isExcludedOrSupport(path, skillsDir) {
			return nil
		}
		matches = append(matches, path)
		return nil
	})
	sort.Strings(matches)
	return matches
}

func isExcludedOrSupport(skillMD, root string) bool {
	rel, err := filepath.Rel(root, skillMD)
	if err != nil {
		rel = skillMD
	}
	parts := splitPath(rel)
	for _, p := range parts {
		if excludedSkillDirs[p] {
			return true
		}
	}
	// Support dirs only when a SKILL.md sits in the parent (official is_skill_support_path).
	for i, p := range parts {
		if i == 0 || i == len(parts)-1 {
			continue
		}
		if !skillSupportDirs[p] {
			continue
		}
		parent := filepath.Join(append([]string{root}, parts[:i]...)...)
		if _, err := os.Stat(filepath.Join(parent, "SKILL.md")); err == nil {
			return true
		}
	}
	return false
}

func splitPath(p string) []string {
	p = filepath.ToSlash(p)
	var out []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			out = append(out, c)
		}
	}
	return out
}

// hostSysPlatform is official sys.platform for the offer-time platforms: gate.
func hostSysPlatform(platform string) string {
	if platform == "" {
		platform = runtime.GOOS
	}
	switch strings.ToLower(platform) {
	case "windows", "win32":
		return "win32"
	case "darwin", "macos":
		return "darwin"
	default:
		return platform
	}
}

// MatchesPlatform is official skill_matches_platform_list (sys.platform.startswith(mapped)).
func MatchesPlatform(platforms []string, host string) bool {
	if len(platforms) == 0 {
		return true
	}
	current := hostSysPlatform(host)
	for _, p := range platforms {
		mapped := strings.ToLower(strings.TrimSpace(p))
		if v, ok := platformMap[mapped]; ok {
			mapped = v
		}
		if strings.HasPrefix(current, mapped) {
			return true
		}
	}
	return false
}

func MatchesEnvironment(tags []string, getenv func(string) string) bool {
	if len(tags) == 0 {
		return true
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" {
			continue
		}
		if detectEnvironment(tag, getenv) {
			return true
		}
	}
	return false
}

func detectEnvironment(env string, getenv func(string) string) bool {
	switch env {
	case "kanban":
		return getenv("HERMES_KANBAN_TASK") != "" || getenv("HERMES_KANBAN_BOARD") != ""
	case "docker":
		if _, err := os.Stat("/.dockerenv"); err == nil {
			return true
		}
		if _, err := os.Stat("/run/.containerenv"); err == nil {
			return true
		}
		return getenv("container") != ""
	case "s6":
		if st, err := os.Stat("/run/s6"); err == nil && st.IsDir() {
			return true
		}
		if st, err := os.Stat("/package/admin/s6-overlay"); err == nil && st.IsDir() {
			return true
		}
		return false
	default:
		return true // official: unknown tags fail open
	}
}

// MatchesApps is official skill_matches_apps: absent = all; a declared name
// hides the skill until platform declarations are ported (fail closed).
func MatchesApps(names []string) bool {
	return len(names) == 0
}

func disabledNames(opts ScanOpts) map[string]bool {
	disabled := map[string]bool{}
	for _, n := range opts.Disabled {
		if n = strings.TrimSpace(n); n != "" && n != essentialSkillName {
			disabled[n] = true
		}
	}
	// Official platform_disabled is keyed by HERMES_PLATFORM / session platform, not sys.platform.
	plat := strings.TrimSpace(opts.SessionPlatform)
	if plat == "" {
		plat = strings.TrimSpace(opts.getenv("HERMES_PLATFORM"))
	}
	if plat == "" {
		plat = strings.TrimSpace(opts.getenv("HERMES_SESSION_PLATFORM"))
	}
	if plat != "" && opts.PlatformDisabled != nil {
		for _, n := range opts.PlatformDisabled[plat] {
			if n = strings.TrimSpace(n); n != "" && n != essentialSkillName {
				disabled[n] = true
			}
		}
	}
	delete(disabled, essentialSkillName)
	return disabled
}

// LoadOptsFromConfig fills ScanOpts from the user config.yaml (skills.* keys).
// Existing fields on opts are kept when already set.
func LoadOptsFromConfig(opts ScanOpts) ScanOpts {
	if opts.HermesHome == "" {
		opts.HermesHome = home.Dir()
	}
	if opts.SafeMode || envEnabled(opts.getenv("HERMES_SAFE_MODE")) {
		opts.SafeMode = true
		return opts
	}
	cfg, err := config.LoadUser(filepath.Join(opts.hermesHome(), "config.yaml"))
	if err != nil || cfg == nil {
		return opts
	}
	raw, ok := cfg.Get("skills")
	if !ok {
		return opts
	}
	sm, ok := raw.(*pyval.Map)
	if !ok || sm == nil {
		return opts
	}
	if opts.Disabled == nil {
		if v, ok := sm.Get("disabled"); ok {
			opts.Disabled = stringList(fromPy(v))
		}
	}
	if opts.PlatformDisabled == nil {
		if v, ok := sm.Get("platform_disabled"); ok {
			if m, ok := fromPy(v).(map[string]any); ok {
				opts.PlatformDisabled = map[string][]string{}
				for k, ev := range m {
					opts.PlatformDisabled[k] = stringList(ev)
				}
			}
		}
	}
	if opts.ExternalDirs == nil {
		if v, ok := sm.Get("external_dirs"); ok {
			opts.ExternalDirs = stringList(fromPy(v))
		}
	}
	if opts.CreateDir == "" {
		if v, ok := sm.Get("create_dir"); ok && v != nil {
			opts.CreateDir = strings.TrimSpace(fmtSprint(v))
		}
	}
	if opts.TrustedProjectDirs == nil {
		if v, ok := sm.Get("trusted_project_dirs"); ok {
			opts.TrustedProjectDirs = stringList(fromPy(v))
		}
	}
	if opts.ProjectDiscovery == nil {
		if v, ok := sm.Get("project_discovery"); ok {
			b := parseBoolish(v)
			opts.ProjectDiscovery = &b
		}
	}
	if opts.DescLimit == 0 {
		if v, ok := sm.Get("index_desc_limit"); ok {
			opts.DescLimit = asInt(v)
		}
	}
	return opts
}

func envEnabled(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseBoolish(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return envEnabled(x)
	default:
		return false
	}
}

func asInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		var i int
		if _, err := fmt.Sscanf(strings.TrimSpace(n), "%d", &i); err == nil {
			return i
		}
	}
	return 0
}

func fmtSprint(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(fromPy(v)))
}

// DisabledNames is official get_disabled_skill_names() (global ∪ HERMES_PLATFORM list, essentials dropped).
func DisabledNames(opts ScanOpts) []string { return sortedKeys(disabledNames(opts)) }
