package skills

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Bundled / optional skill trees (official tools/skills_sync*.py, tools/skills_sync_bundled_ops.py).
//
// D-04-103: hermes-agent-go does not carry the official skills/ and optional-skills/ trees in the
// binary yet. Like plugins (D148, HERMES_BUNDLED_PLUGINS), the trees resolve from the official
// package-manager overrides HERMES_BUNDLED_SKILLS / HERMES_OPTIONAL_SKILLS only; unset means an
// empty layer (official behavior when the tree is missing). A relative value resolves against the
// process cwd at call time, as official Path(override) does.

const NoBundledSkillsMarker = ".no-bundled-skills"

// EssentialSkills is official ESSENTIAL_SKILLS.
var EssentialSkills = map[string]bool{essentialSkillName: true}

func BundledSkillsDir() string  { return strings.TrimSpace(os.Getenv("HERMES_BUNDLED_SKILLS")) }
func OptionalSkillsDir() string { return strings.TrimSpace(os.Getenv("HERMES_OPTIONAL_SKILLS")) }
func ManifestPath() string      { return filepath.Join(SkillsDir(), ".bundled_manifest") }

func exists(p string) bool { _, err := os.Stat(p); return p != "" && err == nil }
func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
func isDir(p string) bool  { st, err := os.Stat(p); return err == nil && st.IsDir() }
func isFile(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }

// pathPartsLess is PurePosixPath ordering (component-wise), which sorted(Path.rglob()) uses.
func pathPartsLess(a, b string) bool {
	pa, pb := strings.Split(a, "/"), strings.Split(b, "/")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return len(pa) < len(pb)
}

// rglobAll is sorted(root.rglob("*")): every entry below root (symlinked dirs are listed but not
// descended, as Python 3.13+ rglob), returned as root-relative POSIX paths.
func rglobAll(root string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return pathPartsLess(out[i], out[j]) })
	return out
}

// rglobSkillMDs is sorted(root.rglob("SKILL.md")) (absolute paths); nothing when root is missing.
func rglobSkillMDs(root string) []string {
	if !exists(root) {
		return nil
	}
	var out []string
	for _, rel := range rglobAll(root) {
		if filepath.Base(rel) == "SKILL.md" {
			out = append(out, filepath.Join(root, rel))
		}
	}
	return out
}

// readdirOrder is os.scandir order (getdents order, unsorted).
func readdirOrder(dir string) []os.DirEntry {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	ents, _ := f.ReadDir(-1)
	return ents
}

// pyRglobName is list(root.rglob(name)) for a literal file name, in CPython 3.14's order: the
// walk pops a directory from a stack, yields <child>/<name> for each child directory in scandir
// order, and pushes the children (symlinked dirs are not descended).
func pyRglobName(root, name string) []string {
	if !exists(root) {
		return nil
	}
	var out []string
	if lexists(filepath.Join(root, name)) {
		out = append(out, filepath.Join(root, name))
	}
	stack := []string{root}
	for len(stack) > 0 {
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, e := range readdirOrder(dir) {
			if !e.IsDir() {
				continue
			}
			child := filepath.Join(dir, e.Name())
			if lexists(filepath.Join(child, name)) {
				out = append(out, filepath.Join(child, name))
			}
			stack = append(stack, child)
		}
	}
	return out
}

// IsExcludedSkillPath is official is_excluded_skill_path(path, root=root).
func IsExcludedSkillPath(path, root string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	if filepath.IsAbs(path) {
		parts[0] = "/"
	}
	for _, p := range parts {
		if excludedSkillDirs[p] {
			return true
		}
	}
	base := ""
	if root != "" && !filepath.IsAbs(path) {
		base = root
	}
	for idx := 1; idx < len(parts)-1; idx++ {
		if !skillSupportDirs[parts[idx]] {
			continue
		}
		dir := filepath.Join(append([]string{base}, parts[:idx]...)...)
		if parts[0] == "/" {
			dir = filepath.Join(append([]string{"/"}, parts[1:idx]...)...)
		}
		if exists(filepath.Join(dir, "SKILL.md")) {
			return true
		}
	}
	return false
}

// ReadSkillName is official tools.skill_usage.read_skill_name.
func ReadSkillName(skillMD, fallback string) string {
	b, err := os.ReadFile(skillMD)
	if err != nil {
		return fallback
	}
	s := strings.TrimPrefix(strings.ToValidUTF8(string(b), "\ufffd"), "\ufeff")
	if r := []rune(s); len(r) > 4000 {
		s = string(r[:4000])
	}
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		lines = append(lines, pyStrip(l))
	}
	start := -1
	for i, l := range lines {
		if l == "---" {
			start = i
			break
		}
	}
	if start < 0 {
		return fallback
	}
	block := lines[start+1:]
	for i, l := range block {
		if l == "---" {
			block = block[:i]
			break
		}
	}
	for _, l := range block {
		if strings.HasPrefix(l, "name:") {
			v := strings.Trim(pyStrip(l[5:]), "\"'")
			if v != "" {
				return v
			}
		}
	}
	return fallback
}

func pyStrip(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x1f, 0x85, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000:
			return true
		}
		return r >= 0x2000 && r <= 0x200a
	})
}

// ReadSuppressedNames is official read_suppressed_names (skills/.curator_suppressed).
func ReadSuppressedNames() map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(SkillsDir(), ".curator_suppressed"))
	if err != nil {
		return out
	}
	for _, l := range PySplitlines(strings.TrimPrefix(string(b), "\ufeff"), false) {
		if l = pyStrip(l); l != "" && !strings.HasPrefix(l, "#") {
			out[l] = true
		}
	}
	return out
}

// ---- manifest ----

// ReadManifest is official _read_manifest ({name: origin_hash}).
func ReadManifest() map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(ManifestPath())
	if err != nil {
		return out
	}
	for _, line := range PySplitlines(strings.TrimPrefix(string(b), "\ufeff"), false) {
		line = pyStrip(line)
		if line == "" {
			continue
		}
		if name, h, ok := strings.Cut(line, ":"); ok {
			out[pyStrip(name)] = pyStrip(h)
		} else {
			out[line] = ""
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// WriteManifest is official _write_manifest (sorted v2 lines, mode preserved).
func WriteManifest(m map[string]string) {
	os.MkdirAll(SkillsDir(), 0o777)
	var b strings.Builder
	for _, k := range sortedKeys(m) {
		b.WriteString(k + ":" + m[k] + "\n")
	}
	AtomicWritePreserve(ManifestPath(), []byte(b.String()))
}

// ---- hashing ----

var runtimeCacheDirs = map[string]bool{"__pycache__": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true}

// isRuntimeCache is official _is_runtime_cache(path, skill_dir) for a skill-relative POSIX path.
func isRuntimeCache(rel, skillDir string) bool {
	parts := strings.Split(rel, "/")
	for _, p := range parts[:len(parts)-1] {
		if runtimeCacheDirs[p] {
			return true
		}
	}
	full := filepath.Join(skillDir, rel)
	if runtimeCacheDirs[parts[len(parts)-1]] && isDir(full) {
		return true
	}
	ext := filepath.Ext(full)
	return (ext == ".pyc" || ext == ".pyo") && isFile(strings.TrimSuffix(full, ext)+".py")
}

// DirHash is official skills_sync.dir_hash (MD5 over sorted rel paths + bytes).
func DirHash(dir string, includeRuntimeCache bool) string {
	h := md5.New()
	for _, rel := range rglobAll(dir) {
		full := filepath.Join(dir, rel)
		if (includeRuntimeCache || !isRuntimeCache(rel, dir)) && isFile(full) {
			b, err := os.ReadFile(full)
			if err != nil {
				break // official: suppress(OSError) around the whole loop
			}
			h.Write([]byte(rel))
			h.Write(b)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// MatchesOriginHash is official _matches_origin_hash.
func MatchesOriginHash(dir, origin, userHash string) bool {
	if origin == "" {
		return false
	}
	cur := userHash
	if cur == "" {
		cur = DirHash(dir, false)
	}
	return cur == origin || DirHash(dir, true) == origin
}

// ContentDigest is official skills_guard._content_digest.
func ContentDigest(path string) string {
	if !isDir(path) {
		b, _ := os.ReadFile(path)
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	var rels []string
	for _, rel := range rglobAll(path) {
		if isFile(filepath.Join(path, rel)) {
			rels = append(rels, rel)
		}
	}
	sort.Strings(rels)
	h := sha256.New()
	for _, rel := range rels {
		b, _ := os.ReadFile(filepath.Join(path, rel))
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ContentHash is official skills_guard.content_hash.
func ContentHash(path string) string { return "sha256:" + ContentDigest(path)[:16] }

// SkillFileList is official _skill_file_list.
func SkillFileList(dir string) []string {
	out := []string{}
	for _, rel := range rglobAll(dir) {
		if !isRuntimeCache(rel, dir) && isFile(filepath.Join(dir, rel)) {
			out = append(out, rel)
		}
	}
	return out
}

// ---- filesystem ops ----

// CopyTree is shutil.copytree(src, dest, ignore=_ignore_runtime_cache) (copy2, symlinks followed).
func CopyTree(src, dest string) error { return copyTree(src, dest, src, false) }

func copyTree(src, dest, top string, dirsExistOK bool) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return err
	}
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range ents {
		s, d := filepath.Join(src, e.Name()), filepath.Join(dest, e.Name())
		rel, _ := filepath.Rel(src, s)
		if isRuntimeCache(rel, src) {
			continue
		}
		if isDir(s) {
			if err := copyTree(s, d, top, dirsExistOK); err != nil {
				return err
			}
			continue
		}
		if dirsExistOK && lexists(d) {
			continue
		}
		if err := copyFile2(s, d); err != nil {
			return err
		}
	}
	os.Chmod(dest, st.Mode().Perm())
	os.Chtimes(dest, time.Now(), st.ModTime())
	return nil
}

func copyFile2(s, d string) error {
	in, err := os.Open(s)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(d, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	out.Close()
	os.Chmod(d, st.Mode().Perm())
	return os.Chtimes(d, time.Now(), st.ModTime())
}

// RmtreeWritable is official _rmtree_writable (scope-guarded to strictly under skills/).
func RmtreeWritable(path string) error {
	target := PyResolve(path)
	root := PyResolve(SkillsDir())
	if !strings.HasPrefix(target, root+"/") {
		return fmt.Errorf("refusing to rmtree %s: not strictly under %s (scope guard — see #48200)", pyval.Repr(target), pyval.Repr(root))
	}
	filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(path)
}

func moveDir(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
		return err
	}
	return os.Rename(src, dest)
}

// ---- discovery ----

// BundledSkill is one (skill_name, skill_dir) from _discover_bundled_skills.
type BundledSkill struct{ Name, Dir string }

// DiscoverBundled is official _discover_bundled_skills.
func DiscoverBundled(bundledDir string) []BundledSkill {
	if !exists(bundledDir) {
		return nil
	}
	var out []BundledSkill
	for _, md := range pyRglobName(bundledDir, "SKILL.md") {
		rel, _ := filepath.Rel(bundledDir, md)
		if IsExcludedSkillPath(rel, bundledDir) {
			continue
		}
		out = append(out, BundledSkill{ReadSkillName(md, filepath.Base(filepath.Dir(md))), filepath.Dir(md)})
	}
	return out
}

func bundledByName(list []BundledSkill) map[string]string {
	m := map[string]string{}
	for _, b := range list {
		m[b.Name] = b.Dir
	}
	return m
}

// RelativeDest is official _compute_relative_dest.
func RelativeDest(skillDir, bundledDir string) string {
	rel, _ := filepath.Rel(bundledDir, skillDir)
	return filepath.Join(SkillsDir(), rel)
}

// ActiveSkillMDs is official _iter_active_skill_mds (sorted).
func ActiveSkillMDs() []string {
	var out []string
	for _, md := range rglobSkillMDs(SkillsDir()) {
		if !IsExcludedSkillPath(md, "") {
			out = append(out, md)
		}
	}
	return out
}

func externalSkillDirs() []string {
	var out []string
	for _, r := range SearchRoots(LoadOptsFromConfig(ScanOpts{})) {
		if r.Tier == TierExternal {
			out = append(out, r.Dir)
		}
	}
	return out
}

func externalSkillIndex() map[string]bool {
	out := map[string]bool{}
	for _, d := range externalSkillDirs() {
		for _, md := range rglobSkillMDs(d) {
			if IsExcludedSkillPath(md, "") {
				continue
			}
			out[filepath.Base(filepath.Dir(md))] = true
			out[ReadSkillName(md, "")] = true
		}
	}
	delete(out, "")
	return out
}

// ---- sync_skills ----

// SyncResult is official sync_skills' result dict.
type SyncResult struct {
	Copied, Updated, UserModified, Cleaned, Suppressed, Relocated, ShadowedByExternal []string
	Skipped, TotalBundled                                                             int
	OptionalBackfilled                                                                []string
	SkippedOptOut                                                                     bool
}

type syncState struct {
	manifest    map[string]string
	say         func(string)
	res         *SyncResult
	activeIndex map[string][]string
	hubPaths    map[string]bool
}

// SyncSkills is official sync_skills(quiet). say receives each progress line (nil = quiet).
func SyncSkills(say func(string)) SyncResult {
	if say == nil {
		say = func(string) {}
	}
	res := SyncResult{}
	essentialOnly := exists(filepath.Join(home.Dir(), NoBundledSkillsMarker))
	if essentialOnly {
		say("  (profile opted out of bundled skills via .no-bundled-skills — seeding essential skills only)")
	}
	bundledDir := BundledSkillsDir()
	if !exists(bundledDir) {
		return SyncResult{}
	}
	os.MkdirAll(SkillsDir(), 0o777)
	skillsList := DiscoverBundled(bundledDir)
	if essentialOnly {
		var keep []BundledSkill
		for _, b := range skillsList {
			if EssentialSkills[b.Name] {
				keep = append(keep, b)
			}
		}
		skillsList = keep
	}
	suppressed := ReadSuppressedNames()
	external := externalSkillIndex()
	st := &syncState{manifest: ReadManifest(), say: say, res: &res}
	for _, b := range skillsList {
		if suppressed[b.Name] && !EssentialSkills[b.Name] {
			res.Suppressed = append(res.Suppressed, b.Name)
			continue
		}
		dest := RelativeDest(b.Dir, bundledDir)
		bh := DirHash(b.Dir, false)
		recoverOrphanBackup(dest)
		if _, in := st.manifest[b.Name]; !exists(dest) && in && st.recoverRenamed(b.Name, dest) {
			res.Relocated = append(res.Relocated, b.Name)
		}
		_, inManifest := st.manifest[b.Name]
		switch {
		case external[b.Name]:
			st.deferToExternal(b.Name, dest, bh)
		case !inManifest:
			st.installNew(b.Name, b.Dir, dest, bh)
		case exists(dest):
			st.updateExisting(b.Name, b.Dir, dest, bh)
		default:
			res.Skipped++
		}
	}
	var removed []string
	if !essentialOnly {
		names := map[string]bool{}
		for _, b := range skillsList {
			names[b.Name] = true
		}
		for _, k := range sortedKeys(st.manifest) {
			if !names[k] {
				removed = append(removed, k)
			}
		}
	}
	present := map[string]bool{}
	if len(removed) > 0 {
		for _, md := range ActiveSkillMDs() {
			present[ReadSkillName(md, filepath.Base(filepath.Dir(md)))] = true
		}
		archive := filepath.Join(SkillsDir(), ".archive")
		if ents, err := os.ReadDir(archive); err == nil {
			for _, e := range ents {
				if isDir(filepath.Join(archive, e.Name())) {
					present[e.Name()] = true
				}
			}
		}
	}
	for _, n := range removed {
		if !present[n] {
			res.Cleaned = append(res.Cleaned, n)
			delete(st.manifest, n)
		}
	}
	var only map[string]bool
	if essentialOnly {
		only = map[string]bool{}
		for _, b := range skillsList {
			only[filepath.Dir(RelativeDest(b.Dir, bundledDir))] = true
		}
	}
	seedCategoryDescriptions(bundledDir, only)
	WriteManifest(st.manifest)
	res.TotalBundled = len(skillsList)
	res.OptionalBackfilled = BackfillOptionalProvenance(say)
	res.SkippedOptOut = essentialOnly
	return res
}

func recoverOrphanBackup(dest string) {
	orphan := strings.TrimSuffix(dest, filepath.Ext(dest)) + ".bak"
	if exists(orphan) && !exists(dest) {
		moveDir(orphan, dest)
	}
}

func relSkillsPosix(p string) (string, bool) {
	rel, err := filepath.Rel(SkillsDir(), p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func (st *syncState) recoverRenamed(name, dest string) bool {
	origin := st.manifest[name]
	if origin == "" {
		return false
	}
	if st.activeIndex == nil {
		st.activeIndex = map[string][]string{}
		for _, md := range ActiveSkillMDs() {
			n := ReadSkillName(md, filepath.Base(filepath.Dir(md)))
			st.activeIndex[n] = append(st.activeIndex[n], filepath.Dir(md))
		}
		st.hubPaths = readHubInstallPaths()
	}
	for _, cand := range st.activeIndex[name] {
		if cand == dest || !isDir(cand) {
			continue
		}
		rel, ok := relSkillsPosix(cand)
		if !ok || st.hubPaths[rel] {
			continue
		}
		drel, _ := relSkillsPosix(dest)
		if !MatchesOriginHash(cand, origin, "") {
			st.say(fmt.Sprintf("  ⚠ %s: upstream moved this skill to %s, but your modified copy at %s was kept — it will not receive updates. Run `hermes skills reset %s --restore` to move to the new location.", name, drel, rel, name))
			continue
		}
		if moveDir(cand, dest) != nil {
			return false
		}
		st.say(fmt.Sprintf("  → %s (moved %s → %s)", name, rel, drel))
		return true
	}
	return false
}

func (st *syncState) deferToExternal(name, dest, bh string) {
	st.res.ShadowedByExternal = append(st.res.ShadowedByExternal, name)
	st.res.Skipped++
	st.say(fmt.Sprintf("  ⇢ %s (deferred to external_dirs, not written to local tree)", name))
	if exists(dest) && DirHash(dest, false) == bh {
		RmtreeWritable(dest)
		st.say(fmt.Sprintf("  ✓ removed stale shadow of %s", name))
		delete(st.manifest, name)
	}
}

func (st *syncState) installNew(name, src, dest, bh string) {
	if exists(dest) {
		st.res.Skipped++
		if DirHash(dest, false) == bh {
			st.manifest[name] = bh
		} else {
			st.say(fmt.Sprintf("  ⚠ %s: bundled version shipped but you already have a local skill by this name — yours was kept. Run `hermes skills reset %s` to replace it with the bundled version.", name, name))
		}
		return
	}
	os.MkdirAll(filepath.Dir(dest), 0o777)
	if err := CopyTree(src, dest); err != nil {
		st.say(fmt.Sprintf("  ! Failed to copy %s: %v", name, err))
		return
	}
	st.res.Copied = append(st.res.Copied, name)
	st.manifest[name] = bh
	st.say("  + " + name)
}

func (st *syncState) updateExisting(name, src, dest, bh string) {
	origin := st.manifest[name]
	if origin != "" && bh == origin {
		st.res.Skipped++
		return
	}
	uh := DirHash(dest, false)
	if origin == "" {
		st.manifest[name] = uh
		st.res.Skipped++
		return
	}
	if !MatchesOriginHash(dest, origin, uh) {
		st.res.UserModified = append(st.res.UserModified, name)
		st.say(fmt.Sprintf("  ~ %s (user-modified, skipping)", name))
		return
	}
	if err := replaceSkillDir(src, dest); err != nil {
		st.say(fmt.Sprintf("  ! Failed to update %s: %v", name, err))
		return
	}
	st.manifest[name] = bh
	st.res.Updated = append(st.res.Updated, name)
	st.say(fmt.Sprintf("  ↑ %s (updated)", name))
}

func replaceSkillDir(src, dest string) error {
	backup := strings.TrimSuffix(dest, filepath.Ext(dest)) + ".bak"
	if exists(backup) {
		RmtreeWritable(backup)
	}
	if err := os.Rename(dest, backup); err != nil {
		return err
	}
	if err := CopyTree(src, dest); err != nil {
		if exists(backup) {
			if exists(dest) {
				RmtreeWritable(dest)
			}
			if !exists(dest) {
				os.Rename(backup, dest)
			}
		}
		return err
	}
	RmtreeWritable(backup)
	return nil
}

func seedCategoryDescriptions(bundledDir string, only map[string]bool) {
	for _, md := range pyRglobName(bundledDir, "DESCRIPTION.md") {
		rel, _ := filepath.Rel(bundledDir, md)
		dest := filepath.Join(SkillsDir(), rel)
		if (only != nil && !only[filepath.Dir(dest)]) || exists(dest) {
			continue
		}
		os.MkdirAll(filepath.Dir(dest), 0o777)
		copyFile2(filepath.Join(bundledDir, rel), dest)
	}
}

// ---- hub lock helpers used by sync ----

func loadHubLockRaw() *pyval.Map {
	b, err := os.ReadFile(LockFilePath())
	if err != nil {
		return nil
	}
	v, err := pyval.FromJSON([]byte(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil {
		return nil
	}
	m, _ := v.(*pyval.Map)
	return m
}

func hubLockEntries(data *pyval.Map) []*pyval.Map {
	if data == nil {
		return nil
	}
	ins, _ := data.M["installed"].(*pyval.Map)
	if ins == nil {
		return nil
	}
	var out []*pyval.Map
	for _, k := range ins.Keys {
		if m, ok := ins.M[k].(*pyval.Map); ok {
			out = append(out, m)
		}
	}
	return out
}

func readHubInstallPaths() map[string]bool {
	out := map[string]bool{}
	for _, e := range hubLockEntries(loadHubLockRaw()) {
		if v, ok := e.M["install_path"]; ok && pyTruthyVal(v) {
			out[strings.Trim(pyval.Str(v), "/")] = true
		}
	}
	return out
}

func pyTruthyVal(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	}
	return true
}
