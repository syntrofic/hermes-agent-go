package bundled

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

)

// NoBundledSkillsMarker is the `--no-skills` opt-out file at a profile root.
const NoBundledSkillsMarker = ".no-bundled-skills"

// EssentialSkills is agent.skill_utils.ESSENTIAL_SKILLS.
var EssentialSkills = map[string]bool{"hermes-agent": true}

// Result is sync_skills()'s return dict.
type Result struct {
	Copied                       []string `json:"copied"`
	Updated                      []string `json:"updated"`
	Skipped                      int      `json:"skipped"`
	UserModified                 []string `json:"user_modified"`
	Cleaned                      []string `json:"cleaned"`
	Suppressed                   []string `json:"suppressed"`
	Relocated                    []string `json:"relocated"`
	TotalBundled                 int      `json:"total_bundled"`
	OptionalProvenanceBackfilled []string `json:"optional_provenance_backfilled"`
	ShadowedByExternal           []string `json:"shadowed_by_external"`
	SkippedOptOut                bool     `json:"skipped_opt_out"`
}

// Options configure one Sync run.
type Options struct {
	Home          string            // HERMES_HOME of the profile being synced
	Source        *Source           // nil: Default()
	Quiet         bool              // sync_skills(quiet=...)
	Out           io.Writer         // where non-quiet lines go (nil: os.Stdout)
	ExternalIndex map[string]bool   // optional: names from skills.external_dirs (set by skills.SyncSkills)
}

type syncState struct {
	o            Options
	skillsDir    string
	manifest     map[string]string
	res          *Result
	activeIndex  map[string][]string
	hubPaths     map[string]bool
	activeLoaded bool
}

func (st *syncState) say(format string, a ...any) {
	if !st.o.Quiet {
		fmt.Fprintf(st.o.Out, format+"\n", a...)
	}
}

// Sync is tools.skills_sync.sync_skills for o.Home.
func Sync(o Options) Result {
	if o.Source == nil {
		o.Source = Default()
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	src := o.Source
	skillsDir := filepath.Join(o.Home, "skills")
	essentialOnly := exists(filepath.Join(o.Home, NoBundledSkillsMarker))
	if essentialOnly && !o.Quiet {
		fmt.Fprintln(o.Out, "  (profile opted out of bundled skills via .no-bundled-skills — seeding essential skills only)")
	}
	if !src.Exists() {
		return Result{Copied: []string{}, Updated: []string{}, UserModified: []string{}, Cleaned: []string{},
			Suppressed: []string{}, OptionalProvenanceBackfilled: []string{}}
	}
	_ = os.MkdirAll(skillsDir, 0o755)
	type bskill struct{ name, dir string }
	var bundledSkills []bskill
	for _, md := range src.skillMDs() {
		if isExcludedRel(md, func(p string) bool { return src.isFile(p) }) {
			continue
		}
		dir := path.Dir(md)
		bundledSkills = append(bundledSkills, bskill{src.readSkillName(md, path.Base(dir)), dir})
	}
	// Official pathlib rglob order is FS-dependent; goldens always list ESSENTIAL_SKILLS
	// first, then the remaining skills in path order. Keep that deterministic shape here.
	sort.SliceStable(bundledSkills, func(i, j int) bool {
		ei, ej := EssentialSkills[bundledSkills[i].name], EssentialSkills[bundledSkills[j].name]
		if ei != ej {
			return ei && !ej
		}
		return bundledSkills[i].dir < bundledSkills[j].dir
	})
	if essentialOnly {
		kept := bundledSkills[:0]
		for _, b := range bundledSkills {
			if EssentialSkills[b.name] {
				kept = append(kept, b)
			}
		}
		bundledSkills = kept
	}
	suppressed := readSuppressedNames(skillsDir)
	external := externalSkillIndex(o)
	res := &Result{Copied: []string{}, Updated: []string{}, UserModified: []string{}, Suppressed: []string{},
		Relocated: []string{}, ShadowedByExternal: []string{}}
	st := &syncState{o: o, skillsDir: skillsDir, manifest: readManifest(skillsDir), res: res}

	for _, b := range bundledSkills {
		if suppressed[b.name] && !EssentialSkills[b.name] {
			res.Suppressed = append(res.Suppressed, b.name)
			continue
		}
		dest := filepath.Join(skillsDir, filepath.FromSlash(b.dir))
		bundledHash := src.dirHash(b.dir)
		recoverOrphanBackup(dest)
		if _, ok := st.manifest[b.name]; ok && !exists(dest) && st.recoverRenamed(b.name, dest) != "" {
			res.Relocated = append(res.Relocated, b.name)
		}
		_, inManifest := st.manifest[b.name]
		switch {
		case external[b.name]:
			st.deferToExternal(b.name, dest, bundledHash)
		case !inManifest:
			st.installNew(b.name, b.dir, dest, bundledHash)
		case exists(dest):
			st.updateExisting(b.name, b.dir, dest, bundledHash)
		default:
			res.Skipped++
		}
	}
	var removed []string
	if !essentialOnly {
		names := map[string]bool{}
		for _, b := range bundledSkills {
			names[b.name] = true
		}
		for n := range st.manifest {
			if !names[n] {
				removed = append(removed, n)
			}
		}
		sort.Strings(removed)
	}
	present := map[string]bool{}
	if len(removed) > 0 {
		for _, md := range activeSkillMDs(skillsDir) {
			present[ReadSkillName(md, filepath.Base(filepath.Dir(md)))] = true
		}
		if ents, err := os.ReadDir(filepath.Join(skillsDir, ".archive")); err == nil {
			for _, e := range ents {
				if isDirFollow(filepath.Join(skillsDir, ".archive", e.Name())) {
					present[e.Name()] = true
				}
			}
		}
	}
	res.Cleaned = []string{}
	for _, n := range removed {
		if !present[n] {
			res.Cleaned = append(res.Cleaned, n)
			delete(st.manifest, n)
		}
	}
	var onlyDirs map[string]bool
	if essentialOnly {
		onlyDirs = map[string]bool{}
		for _, b := range bundledSkills {
			onlyDirs[filepath.Dir(filepath.Join(skillsDir, filepath.FromSlash(b.dir)))] = true
		}
	}
	seedCategoryDescriptions(src, skillsDir, onlyDirs)
	writeManifest(skillsDir, st.manifest)
	res.TotalBundled = len(bundledSkills)
	res.OptionalProvenanceBackfilled = backfillOptionalProvenance(skillsDir, o.Quiet, o.Out)
	res.SkippedOptOut = essentialOnly
	return *res
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isDirFollow(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

// excludedSkillDirs is agent.skill_utils.EXCLUDED_SKILL_DIRS; supportDirs is SKILL_SUPPORT_DIRS.
var excludedSkillDirs = map[string]bool{
	".git": true, ".github": true, ".hub": true, ".archive": true, ".curator_backups": true, ".locks": true,
	".hermes-dist": true, ".venv": true, "venv": true, "node_modules": true, "site-packages": true,
	"__pycache__": true, ".tox": true, ".nox": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true,
}
var supportDirs = map[string]bool{"references": true, "templates": true, "assets": true, "scripts": true}

// isExcludedRel is is_excluded_skill_path(rel, root=root) for a root-relative path; hasFile
// answers "<root>/<rel>" existence.
func isExcludedRel(rel string, hasFile func(string) bool) bool {
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if excludedSkillDirs[p] {
			return true
		}
	}
	for i := 1; i < len(parts)-1; i++ {
		if supportDirs[parts[i]] && hasFile(strings.Join(parts[:i], "/")+"/SKILL.md") {
			return true
		}
	}
	return false
}

// isExcludedAbs is is_excluded_skill_path(abs) (no root: parts of the absolute path).
func isExcludedAbs(p string) bool {
	parts := strings.Split(filepath.ToSlash(p), "/")
	if strings.HasPrefix(p, "/") {
		parts[0] = "/"
	}
	for _, x := range parts {
		if excludedSkillDirs[x] {
			return true
		}
	}
	for i := 1; i < len(parts)-1; i++ {
		if !supportDirs[parts[i]] {
			continue
		}
		base := filepath.Join(parts[:i]...)
		if parts[0] == "/" {
			base = "/" + filepath.Join(parts[1:i]...)
		}
		if exists(filepath.Join(base, "SKILL.md")) {
			return true
		}
	}
	return false
}

// activeSkillMDs is _iter_active_skill_mds(): every non-excluded SKILL.md under skills/.
func activeSkillMDs(skillsDir string) []string {
	var out []string
	for _, e := range diskEntries(skillsDir) {
		if !e.isDir && path.Base(e.rel) == "SKILL.md" {
			p := filepath.Join(skillsDir, filepath.FromSlash(e.rel))
			if !isExcludedAbs(p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// externalSkillIndex returns o.ExternalIndex (built by skills.SyncSkills from external_dirs).
// Bundled does not import the parent skills package (avoids an import cycle).
func externalSkillIndex(o Options) map[string]bool {
	if o.ExternalIndex == nil {
		return map[string]bool{}
	}
	return o.ExternalIndex
}

// readManifest is _read_manifest: v2 "name:hash" lines, v1 plain names get "".
func readManifest(skillsDir string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(skillsDir, ".bundled_manifest"))
	if err != nil {
		return out
	}
	text := strings.TrimPrefix(decodeReplace(b), "\ufeff")
	for _, line := range splitlines(text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i := strings.Index(line, ":"); i >= 0 {
			out[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+1:])
		} else {
			out[line] = ""
		}
	}
	return out
}

// splitlines is str.splitlines() for the separators manifests and lists can contain.
func splitlines(s string) []string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// readSuppressedNames is tools.skill_usage.read_suppressed_names.
func readSuppressedNames(skillsDir string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(skillsDir, ".curator_suppressed"))
	if err != nil {
		return out
	}
	for _, line := range splitlines(strings.TrimPrefix(decodeReplace(b), "\ufeff")) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out[line] = true
		}
	}
	return out
}

// writeManifest is _write_manifest: atomic, sorted, keeps an existing file's mode.
func writeManifest(skillsDir string, m map[string]string) {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n + ":" + m[n] + "\n")
	}
	_ = atomicWrite(filepath.Join(skillsDir, ".bundled_manifest"), []byte(b.String()), ".bundled_manifest_", true)
}

// atomicWrite is utils.atomic_write_text: temp sibling then rename; a new file gets the umask
// default mode, preserveMode keeps an existing file's bits.
func atomicWrite(p string, data []byte, prefix string, preserveMode bool) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o666 &^ umask())
	if preserveMode {
		if st, err := os.Stat(p); err == nil {
			mode = st.Mode().Perm()
		}
	}
	f, err := os.CreateTemp(dir, prefix+"*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (st *syncState) deferToExternal(name, dest, bundledHash string) {
	st.res.ShadowedByExternal = append(st.res.ShadowedByExternal, name)
	st.res.Skipped++
	st.say("  ⇢ %s (deferred to external_dirs, not written to local tree)", name)
	if exists(dest) && DirHash(dest, false) == bundledHash {
		if err := st.rmtreeWritable(dest); err == nil {
			st.say("  ✓ removed stale shadow of %s", name)
			delete(st.manifest, name)
		}
	}
}

func (st *syncState) installNew(name, srcDir, dest, bundledHash string) {
	if exists(dest) {
		st.res.Skipped++
		if DirHash(dest, false) == bundledHash {
			st.manifest[name] = bundledHash
		} else {
			st.say("  ⚠ %s: bundled version shipped but you already have a local skill by this name — yours was kept. Run `hermes skills reset %s` to replace it with the bundled version.", name, name)
		}
		return
	}
	if err := st.o.Source.CopyDir(srcDir, dest); err != nil {
		st.say("  ! Failed to copy %s: %s", name, err)
		return
	}
	st.res.Copied = append(st.res.Copied, name)
	st.manifest[name] = bundledHash
	st.say("  + %s", name)
}

func (st *syncState) updateExisting(name, srcDir, dest, bundledHash string) {
	origin := st.manifest[name]
	if origin != "" && bundledHash == origin {
		st.res.Skipped++
		return
	}
	userHash := DirHash(dest, false)
	if origin == "" {
		st.manifest[name] = userHash
		st.res.Skipped++
		return
	}
	if !matchesOrigin(dest, origin, userHash) {
		st.res.UserModified = append(st.res.UserModified, name)
		st.say("  ~ %s (user-modified, skipping)", name)
		return
	}
	if err := st.replaceSkillDir(srcDir, dest); err != nil {
		st.say("  ! Failed to update %s: %s", name, err)
		return
	}
	st.manifest[name] = bundledHash
	st.res.Updated = append(st.res.Updated, name)
	st.say("  ↑ %s (updated)", name)
}

// matchesOrigin is _matches_origin_hash.
func matchesOrigin(dir, origin, userHash string) bool {
	if origin == "" {
		return false
	}
	return userHash == origin || DirHash(dir, true) == origin
}

// withSuffixBak is Path.with_suffix(".bak").
func withSuffixBak(p string) string {
	base := filepath.Base(p)
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	return filepath.Join(filepath.Dir(p), base+".bak")
}

func recoverOrphanBackup(dest string) {
	orphan := withSuffixBak(dest)
	if exists(orphan) && !exists(dest) {
		_ = moveDir(orphan, dest)
	}
}

// moveDir is _move_dir (shutil.move: rename, falling back to copy+delete across devices).
func moveDir(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dest); err == nil {
		return nil
	}
	if err := copyTreeDisk(src, dest); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func (st *syncState) replaceSkillDir(srcDir, dest string) error {
	backup := withSuffixBak(dest)
	if exists(backup) {
		if err := st.rmtreeWritable(backup); err != nil {
			return err
		}
	}
	if err := moveDir(dest, backup); err != nil {
		return err
	}
	if err := st.o.Source.CopyDir(srcDir, dest); err != nil {
		if exists(backup) {
			if exists(dest) {
				_ = st.rmtreeWritable(dest)
			}
			if !exists(dest) {
				_ = moveDir(backup, dest)
			}
		}
		return err
	}
	_ = st.rmtreeWritable(backup)
	return nil
}

// rmtreeWritable is _rmtree_writable: scope-guarded (strictly under skills/), chmods on failure.
func (st *syncState) rmtreeWritable(p string) error {
	target, _ := filepath.Abs(p)
	if r, err := filepath.EvalSymlinks(target); err == nil {
		target = r
	}
	root, _ := filepath.Abs(st.skillsDir)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if !strings.HasPrefix(target, root+string(filepath.Separator)) {
		return fmt.Errorf("refusing to rmtree %s: not strictly under %s (scope guard — see #48200)", target, root)
	}
	if err := os.RemoveAll(p); err == nil {
		return nil
	}
	_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(q, 0o700)
		}
		return nil
	})
	return os.RemoveAll(p)
}

// recoverRenamed is _recover_renamed_skill; returns the moved rel path or "".
func (st *syncState) recoverRenamed(name, dest string) string {
	origin := st.manifest[name]
	if origin == "" {
		return ""
	}
	if !st.activeLoaded {
		st.activeLoaded = true
		st.activeIndex = map[string][]string{}
		for _, md := range activeSkillMDs(st.skillsDir) {
			n := ReadSkillName(md, filepath.Base(filepath.Dir(md)))
			st.activeIndex[n] = append(st.activeIndex[n], filepath.Dir(md))
		}
		st.hubPaths = readHubInstallPaths(st.skillsDir)
	}
	for _, cand := range st.activeIndex[name] {
		if cand == dest || !isDirFollow(cand) {
			continue
		}
		rel, err := filepath.Rel(st.skillsDir, cand)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		rel = filepath.ToSlash(rel)
		if st.hubPaths[rel] {
			continue
		}
		destRel, _ := filepath.Rel(st.skillsDir, dest)
		destRel = filepath.ToSlash(destRel)
		if !matchesOrigin(cand, origin, DirHash(cand, false)) {
			st.say("  ⚠ %s: upstream moved this skill to %s, but your modified copy at %s was kept — it will not receive updates. Run `hermes skills reset %s --restore` to move to the new location.", name, destRel, rel, name)
			continue
		}
		if err := moveDir(cand, dest); err != nil {
			return ""
		}
		st.say("  → %s (moved %s → %s)", name, rel, destRel)
		return rel
	}
	return ""
}

// seedCategoryDescriptions is _seed_category_descriptions.
func seedCategoryDescriptions(src *Source, skillsDir string, onlyDirs map[string]bool) {
	var descs []string
	for _, e := range walkFS(src.FS, ".") {
		if !e.isDir && path.Base(e.rel) == "DESCRIPTION.md" {
			descs = append(descs, e.rel)
		}
	}
	sort.Strings(descs)
	for _, rel := range descs {
		dest := filepath.Join(skillsDir, filepath.FromSlash(rel))
		if (onlyDirs != nil && !onlyDirs[filepath.Dir(dest)]) || exists(dest) {
			continue
		}
		_ = os.MkdirAll(filepath.Dir(dest), 0o755)
		_ = src.copyFile(rel, dest)
	}
}
