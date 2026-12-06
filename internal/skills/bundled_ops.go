package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ResetResult is official reset_bundled_skill's dict.
type ResetResult struct {
	OK              bool
	Action, Message string
	Synced          *SyncResult
}

// ResetBundledSkill is official reset_bundled_skill.
func ResetBundledSkill(name string, restore bool) ResetResult {
	manifest := ReadManifest()
	bundledDir := BundledSkillsDir()
	byName := bundledByName(DiscoverBundled(bundledDir))
	_, inManifest := manifest[name]
	src, isBundled := byName[name]
	fail := func(a, m string) ResetResult { return ResetResult{Action: a, Message: m} }
	if !inManifest && !isBundled {
		return fail("not_in_manifest", fmt.Sprintf("'%s' is not a tracked bundled skill. Nothing to reset. (Hub-installed skills use `hermes skills uninstall`.)", name))
	}
	deleted := false
	if restore {
		if !isBundled {
			return fail("bundled_missing", fmt.Sprintf("'%s' has no bundled source — manifest entry preserved but cannot restore from bundled (skill was removed upstream).", name))
		}
		dest := RelativeDest(src, bundledDir)
		if deleted = exists(dest); deleted {
			if err := RmtreeWritable(dest); err != nil {
				return fail("not_reset", fmt.Sprintf("Could not delete user copy at %s: %v. Manifest entry preserved — nothing was changed.", dest, err))
			}
		}
	}
	if inManifest {
		delete(manifest, name)
		WriteManifest(manifest)
	}
	synced := SyncSkills(nil)
	r := ResetResult{OK: true, Synced: &synced}
	switch {
	case !restore:
		r.Action, r.Message = "manifest_cleared", fmt.Sprintf("Cleared manifest entry for '%s'. Future `hermes update` runs will re-baseline against your current copy and accept upstream changes.", name)
	case deleted:
		r.Action, r.Message = "restored", fmt.Sprintf("Restored '%s' from bundled source.", name)
	default:
		r.Action, r.Message = "restored", fmt.Sprintf("Restored '%s' (no prior user copy, re-copied from bundled).", name)
	}
	return r
}

// ModifiedBundled is one list_user_modified_bundled_skills row.
type ModifiedBundled struct{ Name, Dest, BundledSrc string }

// ListUserModifiedBundled is official list_user_modified_bundled_skills.
func ListUserModifiedBundled() []ModifiedBundled {
	manifest := ReadManifest()
	if len(manifest) == 0 {
		return nil
	}
	bundledDir := BundledSkillsDir()
	var out []ModifiedBundled
	for _, b := range DiscoverBundled(bundledDir) {
		origin := manifest[b.Name]
		dest := RelativeDest(b.Dir, bundledDir)
		if origin != "" && exists(dest) && !MatchesOriginHash(dest, origin, "") {
			out = append(out, ModifiedBundled{b.Name, dest, b.Dir})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// FileDiff is one diff_bundled_skill row.
type FileDiff struct{ Path, Status, Diff string }

// DiffResult is official diff_bundled_skill's dict.
type DiffResult struct {
	OK, Found, Modified bool
	Message             string
	Diffs               []FileDiff
}

func readForDiff(p string) (data []byte, text *string, ok bool) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, nil, false
	}
	if strings.IndexByte(string(b), 0) >= 0 || !utf8.Valid(b) {
		return b, nil, true
	}
	s := string(b)
	return b, &s, true
}

// DiffBundledSkill is official diff_bundled_skill.
func DiffBundledSkill(name string) DiffResult {
	bundledDir := BundledSkillsDir()
	src, ok := bundledByName(DiscoverBundled(bundledDir))[name]
	if !ok {
		return DiffResult{Message: fmt.Sprintf("'%s' is not a tracked bundled skill (no stock version to diff against). Hub-installed skills use `hermes skills inspect`.", name)}
	}
	dest := RelativeDest(src, bundledDir)
	if !exists(dest) {
		return DiffResult{Found: true, Message: fmt.Sprintf("No local copy of '%s' found at %s.", name, dest)}
	}
	user, stock := map[string]bool{}, map[string]bool{}
	all := map[string]bool{}
	for _, f := range SkillFileList(dest) {
		user[f], all[f] = true, true
	}
	for _, f := range SkillFileList(src) {
		stock[f], all[f] = true, true
	}
	var diffs []FileDiff
	for _, rel := range sortedKeys(all) {
		switch {
		case !stock[rel]:
			diffs = append(diffs, FileDiff{rel, "added", "+ only in your copy: " + rel})
			continue
		case !user[rel]:
			diffs = append(diffs, FileDiff{rel, "removed", "- only in stock: " + rel})
			continue
		}
		ub, ut, _ := readForDiff(filepath.Join(dest, rel))
		sb, stt, _ := readForDiff(filepath.Join(src, rel))
		if ut == nil || stt == nil {
			if string(ub) != string(sb) || (ub == nil) != (sb == nil) {
				diffs = append(diffs, FileDiff{rel, "binary", "<binary file differs>"})
			}
		} else if *ut != *stt {
			diffs = append(diffs, FileDiff{rel, "modified", UnifiedDiff(PySplitlines(*stt, true), PySplitlines(*ut, true), "stock/"+rel, "yours/"+rel)})
		}
	}
	msg := fmt.Sprintf("'%s' matches the stock version.", name)
	if len(diffs) > 0 {
		msg = fmt.Sprintf("'%s' differs from the stock version in %d file(s).", name, len(diffs))
	}
	return DiffResult{OK: true, Found: true, Modified: len(diffs) > 0, Diffs: diffs, Message: msg}
}

// OptOutResult is official set_bundled_skills_opt_out's dict.
type OptOutResult struct {
	OK, Changed     bool
	Marker, Message string
}

// SetBundledSkillsOptOut is official set_bundled_skills_opt_out.
func SetBundledSkillsOptOut(enabled bool) OptOutResult {
	marker := filepath.Join(home.Dir(), NoBundledSkillsMarker)
	existed := exists(marker)
	var err error
	if enabled {
		os.MkdirAll(home.Dir(), 0o777)
		err = os.WriteFile(marker, []byte("This profile opted out of bundled-skill seeding (`hermes skills opt-out`).\nDelete this file to re-enable sync on the next `hermes update`.\n"), 0o644)
	} else if existed {
		err = os.Remove(marker)
	}
	if err != nil {
		return OptOutResult{Marker: marker, Message: fmt.Sprintf("Could not update opt-out marker at %s: %v", marker, err)}
	}
	changed := enabled != existed
	msgs := map[[2]bool]string{
		{true, true}:   "Opted out of bundled skills. Future install / update / sync runs will not seed bundled skills into this profile.",
		{true, false}:  "Already opted out — marker was already present.",
		{false, true}:  "Opted back in. The next `hermes update` (or `hermes skills opt-in --sync`) will re-seed bundled skills.",
		{false, false}: "Not opted out — no marker to remove.",
	}
	return OptOutResult{OK: true, Changed: changed, Marker: marker, Message: msgs[[2]bool{enabled, changed}]}
}

// RemovePristineResult is official remove_pristine_bundled_skills' dict.
type RemovePristineResult struct {
	Removed []string
	Skipped [][2]string // name, reason
	Message string
}

// RemovePristineBundled is official remove_pristine_bundled_skills.
func RemovePristineBundled(dryRun bool) RemovePristineResult {
	manifest := ReadManifest()
	bundledDir := BundledSkillsDir()
	byName := bundledByName(DiscoverBundled(bundledDir))
	var r RemovePristineResult
	for _, name := range sortedKeys(manifest) {
		origin := manifest[name]
		src, ok := byName[name]
		if !ok {
			r.Skipped = append(r.Skipped, [2]string{name, "no bundled source (removed upstream)"})
			continue
		}
		dest := RelativeDest(src, bundledDir)
		if !exists(dest) {
			if !dryRun {
				delete(manifest, name)
			}
			continue
		}
		if !MatchesOriginHash(dest, origin, "") {
			r.Skipped = append(r.Skipped, [2]string{name, "user-modified (kept)"})
			continue
		}
		if !dryRun {
			if err := RmtreeWritable(dest); err != nil {
				r.Skipped = append(r.Skipped, [2]string{name, fmt.Sprintf("delete failed: %v", err)})
				continue
			}
			delete(manifest, name)
		}
		r.Removed = append(r.Removed, name)
	}
	if !dryRun && len(r.Removed) > 0 {
		WriteManifest(manifest)
	}
	verb := "Removed"
	if dryRun {
		verb = "Would remove"
	}
	r.Message = fmt.Sprintf("%s %d pristine bundled skill(s); kept %d.", verb, len(r.Removed), len(r.Skipped))
	return r
}

// ---- official optional skills ----

type optionalSkill struct{ folder, installPath, src, skillMD string }

func safeRelInstallPath(p, base string) (string, error) {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return "", err
	}
	posix := filepath.ToSlash(rel)
	var parts []string
	for _, x := range strings.Split(posix, "/") {
		if x != "" && x != "." {
			parts = append(parts, x)
		}
	}
	bad := strings.HasPrefix(posix, "/") || len(parts) == 0
	for _, x := range parts {
		if x == ".." {
			bad = true
		}
	}
	if bad {
		return "", fmt.Errorf("Unsafe optional skill path: %s", posix)
	}
	return strings.Join(parts, "/"), nil
}

func iterOptionalSkills(optDir string, rootRelative bool) []optionalSkill {
	var out []optionalSkill
	for _, md := range rglobSkillMDs(optDir) {
		var excluded bool
		if rootRelative {
			rel, _ := filepath.Rel(optDir, md)
			excluded = IsExcludedSkillPath(rel, optDir)
		} else {
			excluded = IsExcludedSkillPath(md, "")
		}
		if excluded {
			continue
		}
		src := filepath.Dir(md)
		ip, err := safeRelInstallPath(src, optDir)
		if err != nil {
			continue
		}
		out = append(out, optionalSkill{filepath.Base(src), ip, src, md})
	}
	return out
}

// RepairResult is official restore_official_optional_skill's dict.
type RepairResult struct {
	OK                           bool
	Message                      string
	Restored, Backfilled, BackedUp []string
	BackupDir                    string
}

func moveToRestoreBackup(path, backupRoot string) string {
	rel, _ := filepath.Rel(SkillsDir(), path)
	target := filepath.Join(backupRoot, rel)
	for n := 1; exists(target); n++ {
		target = filepath.Join(backupRoot, filepath.Dir(rel), fmt.Sprintf("%s-%d", filepath.Base(rel), n))
	}
	moveDir(path, target)
	return filepath.ToSlash(rel)
}

// RestoreOfficialOptionalSkill is official restore_official_optional_skill.
func RestoreOfficialOptionalSkill(name string, restore bool) RepairResult {
	optDir := OptionalSkillsDir()
	index := map[string]optionalSkill{}
	if exists(optDir) {
		for _, o := range iterOptionalSkills(optDir, true) {
			index[o.folder] = o
			index[ReadSkillName(o.skillMD, o.folder)] = o
		}
	}
	var targets []optionalSkill
	switch {
	case len(index) > 0 && (name == "all" || name == "*"):
		seen := map[string]bool{}
		for _, o := range index {
			if !seen[o.src] {
				seen[o.src] = true
				targets = append(targets, o)
			}
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i].installPath < targets[j].installPath })
	default:
		o, ok := index[name]
		if !ok {
			msg := "No official optional skills directory found."
			if len(index) > 0 {
				msg = "Official optional skill not found: " + name
			}
			return RepairResult{Message: msg}
		}
		targets = []optionalSkill{o}
	}
	r := RepairResult{OK: true, Message: "Official optional skill repair complete."}
	backupRoot := filepath.Join(SkillsDir(), ".restore-backups", "official-optional-"+time.Now().UTC().Format("20060102-150405"))
	if restore {
		for _, o := range targets {
			dest := filepath.Join(SkillsDir(), filepath.FromSlash(o.installPath))
			canonicalOK := exists(dest) && DirHash(dest, false) == DirHash(o.src, false)
			names := map[string]bool{o.folder: true, ReadSkillName(filepath.Join(o.src, "SKILL.md"), o.folder): true}
			for _, md := range ActiveSkillMDs() {
				match := filepath.Dir(md)
				if match != dest && exists(match) && (filepath.Base(match) == o.folder || names[ReadSkillName(md, filepath.Base(match))]) {
					r.BackedUp = append(r.BackedUp, moveToRestoreBackup(match, backupRoot))
				}
			}
			if exists(dest) && !canonicalOK {
				r.BackedUp = append(r.BackedUp, moveToRestoreBackup(dest, backupRoot))
			}
			if !exists(dest) {
				os.MkdirAll(filepath.Dir(dest), 0o777)
				CopyTree(o.src, dest)
				r.Restored = append(r.Restored, o.folder)
			}
		}
	}
	r.Backfilled = BackfillOptionalProvenance(nil)
	if len(r.BackedUp) > 0 {
		r.BackupDir = backupRoot
	}
	return r
}

// BackfillOptionalProvenance is official _backfill_optional_provenance (say nil = quiet).
func BackfillOptionalProvenance(say func(string)) []string {
	optDir := OptionalSkillsDir()
	if !exists(optDir) {
		return nil
	}
	data := loadHubLockRaw()
	if data == nil {
		data = pyval.NewMap()
		data.Set("version", int64(1))
		data.Set("installed", pyval.NewMap())
	}
	installed, ok := data.M["installed"].(*pyval.Map)
	if !ok {
		if _, has := data.M["installed"]; has {
			return nil // official setdefault on a non-dict raises; sync swallows nothing here but the lock is unusable
		}
		installed = pyval.NewMap()
		data.Set("installed", installed)
	}
	existing := map[string]bool{}
	for _, e := range hubLockEntries(data) {
		if v, ok := e.M["install_path"]; ok {
			existing[pyval.Str(v)] = true
		}
	}
	var backfilled []string
	var dirIndex map[string][]string
	for _, o := range iterOptionalSkills(optDir, false) {
		lockName := o.folder
		if _, has := installed.M[lockName]; has || existing[o.installPath] {
			continue
		}
		ip := o.installPath
		dest := filepath.Join(SkillsDir(), filepath.FromSlash(ip))
		if !isDir(dest) {
			if dirIndex == nil {
				dirIndex = map[string][]string{}
				root := PyResolve(SkillsDir())
				for _, md := range ActiveSkillMDs() {
					d := filepath.Dir(md)
					if r := PyResolve(d); r == root || strings.HasPrefix(r, root+"/") {
						dirIndex[filepath.Base(d)] = append(dirIndex[filepath.Base(d)], d)
					}
				}
			}
			c := dirIndex[o.folder]
			if len(c) != 1 {
				continue
			}
			nip, err := safeRelInstallPath(c[0], SkillsDir())
			if err != nil {
				continue
			}
			dest, ip = c[0], nip
		}
		if existing[ip] || DirHash(dest, false) != DirHash(o.src, false) {
			continue
		}
		ts := pyIsoNow()
		e := pyval.NewMap()
		e.Set("source", "official")
		e.Set("identifier", "official/"+ip)
		e.Set("trust_level", "builtin")
		e.Set("scan_verdict", "backfilled")
		e.Set("content_hash", ContentHash(dest))
		e.Set("install_path", ip)
		files := []any{}
		for _, f := range SkillFileList(dest) {
			files = append(files, f)
		}
		e.Set("files", files)
		md := pyval.NewMap()
		md.Set("backfilled_from", "optional-skills")
		e.Set("metadata", md)
		e.Set("installed_at", ts)
		e.Set("updated_at", ts)
		installed.Set(lockName, e)
		existing[ip] = true
		backfilled = append(backfilled, lockName)
		if say != nil {
			say(fmt.Sprintf("  = %s (official optional provenance backfilled)", lockName))
		}
	}
	if len(backfilled) > 0 {
		os.MkdirAll(HubDir(), 0o777)
		AtomicWrite(LockFilePath(), []byte(PyJSONIndent(data, 2, false)+"\n"), false)
	}
	return backfilled
}

func pyIsoNow() string { return PyIsoNow() }

// PyIsoNow is datetime.now(UTC).isoformat() (no fraction when microseconds are 0).
func PyIsoNow() string {
	t := time.Now().UTC()
	if t.Nanosecond()/1000 == 0 {
		return t.Format("2006-01-02T15:04:05+00:00")
	}
	return t.Format("2006-01-02T15:04:05.000000+00:00")
}
