package curator

// Port of official agent/curator_backup.py (v0.23.6): tar.gz snapshots of skills/ and rollback.

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var excludeTopLevel = map[string]bool{".curator_backups": true, ".hub": true, ".locks": true, ".git": true,
	".archive": true, ".curator_ledger.jsonl": true}

const (
	cronJobsFilename = "cron-jobs.json"
	archiveName      = "skills.tar.gz"
	stagingPrefix    = ".rollback-staging-"
	unrestoredPrefix = ".rollback-unrestored-"
)

func backupsDir() string { return filepath.Join(skillsDir(), ".curator_backups") }

// BackupsDir is skills/.curator_backups.
func BackupsDir() string { return backupsDir() }

func excludedMember(name string, isDirMember bool) bool {
	parts := strings.Split(filepath.ToSlash(name), "/")
	dirParts := parts
	if !isDirMember {
		dirParts = parts[:len(parts)-1]
	}
	for _, p := range parts {
		if excludeTopLevel[p] {
			return true
		}
	}
	for _, p := range dirParts {
		if TransientDirs[p] {
			return true
		}
	}
	return false
}

func utcID() string {
	return Now().UTC().Format("2006-01-02T15-04-05") + "Z"
}

func backupCronJobsInto(dest string) *pyval.Map {
	src := filepath.Join(home.Dir(), "cron", "jobs.json")
	info := m("backed_up", false, "jobs_count", int64(0))
	if !exists(src) {
		info.Set("reason", "no cron/jobs.json present")
		return info
	}
	b, err := os.ReadFile(src)
	if err != nil {
		info.Set("reason", fmt.Sprintf("read error: %v", err))
		return info
	}
	raw := strings.TrimPrefix(string(b), "\ufeff")
	if v, err := pyval.FromJSON([]byte(raw)); err == nil {
		jobs, _ := jobsList(v)
		info.Set("jobs_count", int64(len(jobs)))
	} else {
		info.Set("parse_warning", "jobs.json was not valid JSON at snapshot time")
	}
	if err := os.WriteFile(filepath.Join(dest, cronJobsFilename), []byte(raw), 0o644); err != nil {
		info.Set("reason", fmt.Sprintf("write error: %v", err))
		return info
	}
	info.Set("backed_up", true)
	return info
}

func countSkillFiles(base string) int64 {
	return int64(len(iterIndex(base)))
}

func writeManifest(dest, reason, archive string, skillsCounted int64, cron *pyval.Map) error {
	cj := m("backed_up", truthy(mget(cron, "backed_up")), "jobs_count", intOrZero(mget(cron, "jobs_count")))
	if !truthy(mget(cron, "backed_up")) {
		r := mget(cron, "reason")
		if r == nil {
			r = "not captured"
		}
		cj.Set("reason", r)
	}
	if pw := mget(cron, "parse_warning"); truthy(pw) {
		cj.Set("parse_warning", pw)
	}
	st, err := os.Stat(archive)
	if err != nil {
		return err
	}
	man := m("id", filepath.Base(dest), "reason", reason, "created_at", nowISO(), "archive", filepath.Base(archive),
		"archive_bytes", st.Size(), "skill_files", skillsCounted, "cron_jobs", cj)
	return os.WriteFile(filepath.Join(dest, "manifest.json"), []byte(dumpJSON(man, 2, true, true)), 0o644)
}

// addTree is tarfile.add(path, arcname, recursive=True, filter=_excluded_member).
func addTree(tw *tar.Writer, path, arc string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if excludedMember(arc, fi.IsDir()) {
		return nil
	}
	link := ""
	if fi.Mode()&os.ModeSymlink != 0 {
		if link, err = os.Readlink(path); err != nil {
			return err
		}
	}
	hdr, err := tar.FileInfoHeader(fi, link)
	if err != nil {
		return err
	}
	hdr.Name = arc
	hdr.Mode = int64(fi.Mode().Perm())
	hdr.Format = tar.FormatPAX
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	switch {
	case fi.Mode().IsRegular():
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		f.Close()
		return err
	case fi.IsDir():
		ents, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		names := make([]string, 0, len(ents))
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, n := range names {
			if err := addTree(tw, filepath.Join(path, n), arc+"/"+n); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeSnapshotArchive(sd, archive string) error {
	f, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	gz, _ := gzip.NewWriterLevel(f, 6)
	tw := tar.NewWriter(gz)
	ents, err := os.ReadDir(sd)
	if err == nil {
		names := make([]string, 0, len(ents))
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, n := range names {
			if excludeTopLevel[n] {
				continue
			}
			if err = addTree(tw, filepath.Join(sd, n), n); err != nil {
				break
			}
		}
	}
	if cerr := tw.Close(); err == nil {
		err = cerr
	}
	if cerr := gz.Close(); err == nil {
		err = cerr
	}
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// SnapshotSkills is snapshot_skills → the snapshot dir, or "" when skipped/failed.
func SnapshotSkills(reason string, protect map[string]bool) string {
	if !BackupEnabled() {
		return ""
	}
	sd, backups := skillsDir(), backupsDir()
	if !exists(sd) {
		return ""
	}
	if err := os.MkdirAll(backups, 0o755); err != nil {
		return ""
	}
	base := utcID()
	id := base
	for n := 1; exists(filepath.Join(backups, id)); n++ {
		id = fmt.Sprintf("%s-%02d", base, n)
	}
	dest := filepath.Join(backups, id)
	if err := os.Mkdir(dest, 0o755); err != nil {
		return ""
	}
	archive := filepath.Join(dest, archiveName)
	err := writeSnapshotArchive(sd, archive)
	if err == nil {
		err = writeManifest(dest, reason, archive, countSkillFiles(sd), backupCronJobsInto(dest))
	}
	if err == nil {
		syncDir(dest)
	}
	if err != nil {
		os.RemoveAll(dest)
		return ""
	}
	p := map[string]bool{id: true}
	for k := range protect {
		p[k] = true
	}
	pruneOld(backupKeep(), p)
	return dest
}

func syncDir(dest string) {
	ents, _ := os.ReadDir(dest)
	for _, e := range ents {
		if f, err := os.OpenFile(filepath.Join(dest, e.Name()), os.O_RDWR, 0); err == nil {
			f.Sync()
			f.Close()
		}
	}
	for _, d := range []string{dest, filepath.Dir(dest), filepath.Dir(filepath.Dir(dest))} {
		if f, err := os.Open(d); err == nil {
			f.Sync()
			f.Close()
		}
	}
}

// PruneOldSnapshots is prune_old_snapshots.
func PruneOldSnapshots() []string { return pruneOld(backupKeep(), nil) }

func pruneOld(keep int, protect map[string]bool) []string {
	backups := backupsDir()
	ents, err := os.ReadDir(backups)
	if err != nil {
		return nil
	}
	var ids, staging []string
	for _, e := range ents {
		if !isDir(filepath.Join(backups, e.Name())) {
			continue
		}
		if backupIDRE.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
		if strings.HasPrefix(e.Name(), stagingPrefix) {
			staging = append(staging, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	var deleted []string
	if keep < len(ids) {
		for _, id := range ids[keep:] {
			if protect[id] {
				continue
			}
			if os.RemoveAll(filepath.Join(backups, id)) == nil {
				deleted = append(deleted, id)
			}
		}
	}
	for _, s := range staging {
		os.RemoveAll(filepath.Join(backups, s))
	}
	return deleted
}

// ReadManifest is _read_manifest ({} on failure).
func ReadManifest(snap string) *pyval.Map {
	b, err := os.ReadFile(filepath.Join(snap, "manifest.json"))
	if err != nil {
		return pyval.NewMap()
	}
	v, err := pyval.FromJSON([]byte(strings.TrimPrefix(string(b), "\ufeff")))
	if mp, ok := v.(*pyval.Map); err == nil && ok {
		return mp
	}
	return pyval.NewMap()
}

func isRestorable(p string) bool {
	return isDir(p) && backupIDRE.MatchString(filepath.Base(p)) && exists(filepath.Join(p, archiveName))
}

func restorableSnapshots() []string {
	ents, err := os.ReadDir(backupsDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	var out []string
	for _, n := range names {
		if p := filepath.Join(backupsDir(), n); isRestorable(p) {
			out = append(out, p)
		}
	}
	return out
}

// ListBackups is list_backups (manifest dicts, newest first).
func ListBackups() []*pyval.Map {
	var out []*pyval.Map
	for _, p := range restorableSnapshots() {
		mf := m("id", filepath.Base(p), "path", p)
		man := ReadManifest(p)
		for _, k := range man.Keys {
			mf.Set(k, man.M[k])
		}
		if !mhas(mf, "archive_bytes") {
			if st, err := os.Stat(filepath.Join(p, archiveName)); err == nil {
				mf.Set("archive_bytes", st.Size())
			} else {
				mf.Set("archive_bytes", int64(0))
			}
		}
		out = append(out, mf)
	}
	return out
}

// ResolveBackup is _resolve_backup ("" when no match).
func ResolveBackup(id string) string {
	if id != "" {
		t := filepath.Join(backupsDir(), id)
		if backupIDRE.MatchString(id) && isRestorable(t) {
			return t
		}
		return ""
	}
	if s := restorableSnapshots(); len(s) > 0 {
		return s[0]
	}
	return ""
}

// FormatBytes is hermes_cli.sizefmt.format_bytes.
func FormatBytes(n float64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", int64(n))
	}
	for _, u := range []string{"KB", "MB", "GB"} {
		n /= 1024
		if n < 1024 {
			return fmt.Sprintf("%s %s", pyFixed1(n), u)
		}
	}
	return fmt.Sprintf("%s TB", pyFixed1(n/1024))
}

// SummarizeBackups is summarize_backups.
func SummarizeBackups() string {
	rows := ListBackups()
	if len(rows) == 0 {
		return "No curator snapshots yet."
	}
	header := fmt.Sprintf("%-24s  %-40s  %6s  %8s", "id", "reason", "skills", "size")
	lines := []string{header, strings.Repeat("─", len([]rune(header)))}
	for _, r := range rows {
		reason := strOr(cfgGet(r, "reason", "?"), "?")
		if rr := []rune(reason); len(rr) > 40 {
			reason = string(rr[:40])
		}
		size := FormatBytes(float64(intOrZero(cfgGet(r, "archive_bytes", int64(0)))))
		lines = append(lines, fmt.Sprintf("%-24s  %s  %6s  %8s", pyval.Str(cfgGet(r, "id", "?")), padRight(reason, 40),
			pyval.Str(cfgGet(r, "skill_files", int64(0))), size))
	}
	return strings.Join(lines, "\n")
}

func padRight(s string, n int) string {
	if k := len([]rune(s)); k < n {
		return s + strings.Repeat(" ", n-k)
	}
	return s
}

func restoreCronSkillLinks(snap string) *pyval.Map {
	report := m("attempted", false, "restored", []any{}, "skipped_missing", []any{}, "unchanged", int64(0), "error", nil)
	bf := filepath.Join(snap, cronJobsFilename)
	if !exists(bf) {
		report.Set("error", "snapshot has no "+cronJobsFilename)
		return report
	}
	b, err := os.ReadFile(bf)
	if err != nil {
		report.Set("error", fmt.Sprintf("failed to load backed-up jobs: %v", err))
		return report
	}
	v, err := pyval.FromJSON([]byte(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil {
		report.Set("error", fmt.Sprintf("failed to load backed-up jobs: %v", err))
		return report
	}
	backupJobs, ok := jobsList(v)
	if !ok {
		report.Set("error", "backed-up cron-jobs.json has no jobs list")
		return report
	}
	type bk struct {
		skills, skill any
		hasSkills     bool
		hasSkill      bool
		name          string
	}
	byID := map[string]bk{}
	var order []string
	for _, j := range backupJobs {
		job, ok := j.(*pyval.Map)
		id, _ := mget(job, "id").(string)
		if !ok || id == "" {
			continue
		}
		if _, dup := byID[id]; !dup {
			order = append(order, id)
		}
		byID[id] = bk{mget(job, "skills"), mget(job, "skill"), mhas(job, "skills"), mhas(job, "skill"), strOr(mget(job, "name"), id)}
	}
	if len(byID) == 0 {
		report.Set("attempted", true)
		return report
	}
	report.Set("attempted", true)
	err = withJobsLock(func() error {
		live, err := loadJobsRaw()
		if err != nil {
			return err
		}
		changed := false
		liveIDs := map[string]bool{}
		restored := []any{}
		unchanged := int64(0)
		for _, j := range live {
			job, ok := j.(*pyval.Map)
			id, _ := mget(job, "id").(string)
			if !ok || id == "" {
				continue
			}
			liveIDs[id] = true
			b, ok := byID[id]
			if !ok {
				continue
			}
			cur := m("skills", mget(job, "skills"), "skill", mget(job, "skill"))
			bkp := m("skills", b.skills, "skill", b.skill)
			if pyval.JSONDumps(cur) == pyval.JSONDumps(bkp) {
				unchanged++
				continue
			}
			for _, k := range []string{"skills", "skill"} {
				if bkp.M[k] == nil {
					job.Delete(k)
				} else {
					job.Set(k, bkp.M[k])
				}
			}
			restored = append(restored, m("job_id", id, "job_name", b.name, "from", cur, "to", bkp))
			changed = true
		}
		missing := []any{}
		for _, id := range order {
			if !liveIDs[id] {
				missing = append(missing, m("job_id", id, "job_name", byID[id].name))
			}
		}
		report.Set("restored", restored)
		report.Set("skipped_missing", missing)
		report.Set("unchanged", unchanged)
		if changed {
			return saveJobsRaw(live)
		}
		return nil
	})
	if err != nil {
		report.Set("error", fmt.Sprintf("restore failed mid-flight: %v", err))
	}
	return report
}

func cronSummary(r *pyval.Map) string {
	if !truthy(mget(r, "attempted")) {
		return ""
	}
	if e := mget(r, "error"); truthy(e) {
		return fmt.Sprintf("cron links: error — %s", pyval.Str(e))
	}
	var parts []string
	for _, x := range []struct {
		n     int64
		label string
	}{
		{int64(len(asList(mget(r, "restored")))), "job(s) had skill links restored"},
		{int64(len(asList(mget(r, "skipped_missing")))), "backed-up job(s) no longer exist (skipped)"},
		{intOrZero(mget(r, "unchanged")), "already matched"},
	} {
		if x.n != 0 {
			parts = append(parts, fmt.Sprintf("%d %s", x.n, x.label))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "cron links: " + strings.Join(parts, ", ")
}

func asList(v any) []any { a, _ := v.([]any); return a }

func removeEntry(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil
	}
	if fi.IsDir() {
		return os.RemoveAll(p)
	}
	return os.Remove(p)
}

func moveEntry(src, dest string) error {
	if err := os.Rename(src, dest); err == nil {
		return nil
	}
	return moveAcrossDevices(src, dest)
}

type movedPair struct{ orig, staged string }

func unstage(moved []movedPair) []string {
	var failed []string
	for _, mv := range moved {
		_ = removeEntry(mv.orig)
		if moveEntry(mv.staged, mv.orig) != nil {
			failed = append(failed, filepath.Base(mv.orig))
		}
	}
	return failed
}

func retainStaging(staged string, unrestored []string, reason string) (bool, string, string) {
	base := unrestoredPrefix + filepath.Base(staged)[len(stagingPrefix):]
	kept := filepath.Join(filepath.Dir(staged), base)
	for n := 1; exists(kept); n++ {
		kept = filepath.Join(filepath.Dir(staged), fmt.Sprintf("%s-%d", base, n))
	}
	note := ""
	if err := os.Rename(staged, kept); err != nil {
		kept, note = staged, fmt.Sprintf(" (rename failed: %v; move it before the next curator run or it will be pruned)", err)
	}
	sort.Strings(unrestored)
	return false, fmt.Sprintf("%s - could not restore %s; staged copies kept at %s%s", reason, strings.Join(unrestored, ", "), kept, note), ""
}

func restoreExcludedSubtrees(staged, sd string) []string {
	var failed []string
	var walk func(dir string)
	walk = func(dir string) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var carried []string
		var recurse []string
		for _, e := range ents {
			p := filepath.Join(dir, e.Name())
			isD := e.IsDir()
			if e.Type()&os.ModeSymlink != 0 {
				isD = isDir(p)
			}
			if isD {
				if excludeTopLevel[e.Name()] || TransientDirs[e.Name()] {
					carried = append(carried, p)
				} else {
					recurse = append(recurse, p)
				}
			} else if excludeTopLevel[e.Name()] {
				carried = append(carried, p)
			}
		}
		for _, src := range carried {
			rel, _ := filepath.Rel(staged, src)
			dest := filepath.Join(sd, rel)
			if isDir(filepath.Dir(dest)) && !lexists(dest) {
				if moveEntry(src, dest) != nil {
					failed = append(failed, rel)
				}
			}
		}
		for _, d := range recurse {
			walk(d)
		}
	}
	walk(staged)
	return failed
}

var errUnsafe = errors.New("unsafe")

// extractDataFilter is tarfile.extractall(path, filter="data").
func extractDataFilter(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	type hdrData struct {
		hdr  *tar.Header
		data []byte
	}
	var members []hdrData
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		var data []byte
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			if data, err = io.ReadAll(tr); err != nil {
				return err
			}
		}
		members = append(members, hdrData{hdr, data})
	}
	for _, mb := range members {
		if strings.HasPrefix(mb.hdr.Name, "/") || hasDotDot(mb.hdr.Name) {
			return fmt.Errorf("refusing to extract unsafe path: %s", pyval.Repr(mb.hdr.Name))
		}
	}
	type dirAttr struct {
		path string
		hdr  *tar.Header
	}
	var dirs []dirAttr
	for _, mb := range members {
		h := mb.hdr
		name := strings.TrimSuffix(h.Name, "/")
		target := filepath.Join(dest, filepath.FromSlash(name))
		if !underOrEqual(target, dest) {
			return fmt.Errorf("%w: %s", errUnsafe, h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o777); err != nil {
				return err
			}
			dirs = append(dirs, dirAttr{target, h})
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
				return err
			}
			mode := os.FileMode(h.Mode) & 0o777
			mode &^= 0o022
			mode |= 0o600
			if mode&0o100 == 0 {
				mode &^= 0o011
			}
			_ = removeEntry(target)
			if err := os.WriteFile(target, mb.data, mode); err != nil {
				return err
			}
			_ = os.Chmod(target, mode)
			_ = os.Chtimes(target, h.ModTime, h.ModTime)
		case tar.TypeSymlink:
			if filepath.IsAbs(h.Linkname) {
				return fmt.Errorf("%s is a link to an absolute path", pyval.Repr(h.Name))
			}
			resolved := filepath.Join(filepath.Dir(target), h.Linkname)
			if !underOrEqual(resolved, dest) {
				return fmt.Errorf("%s would link to %s, which is outside the destination", pyval.Repr(h.Name), pyval.Repr(resolved))
			}
			_ = os.MkdirAll(filepath.Dir(target), 0o777)
			_ = removeEntry(target)
			if err := os.Symlink(h.Linkname, target); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is a special file", pyval.Repr(h.Name))
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Chtimes(dirs[i].path, dirs[i].hdr.ModTime, dirs[i].hdr.ModTime)
	}
	return nil
}

// Rollback is curator_backup.rollback → (ok, message, snapshot path).
func Rollback(id string) (bool, string, string) {
	target := ResolveBackup(id)
	if target == "" {
		msg := "no matching backup found"
		if id != "" {
			msg += fmt.Sprintf(" for id '%s'", id)
		}
		return false, msg + " (use `hermes curator rollback --list` to see available snapshots)", ""
	}
	archive := filepath.Join(target, archiveName)
	if !exists(archive) {
		return false, fmt.Sprintf("snapshot %s has no skills.tar.gz — corrupted?", filepath.Base(target)), ""
	}
	sd, backups := skillsDir(), backupsDir()
	_ = os.MkdirAll(backups, 0o755)
	if SnapshotSkills("pre-rollback to "+filepath.Base(target), map[string]bool{filepath.Base(target): true}) == "" {
		return false, "pre-rollback safety snapshot failed; backups may be disabled or unavailable, and current skills were not changed", ""
	}
	staged := filepath.Join(backups, stagingPrefix+utcID())
	if err := os.Mkdir(staged, 0o755); err != nil {
		return false, fmt.Sprintf("failed to create staging dir: %v", err), ""
	}
	var moved []movedPair
	ents, err := os.ReadDir(sd)
	if err == nil {
		for _, e := range ents {
			if excludeTopLevel[e.Name()] {
				continue
			}
			src, dst := filepath.Join(sd, e.Name()), filepath.Join(staged, e.Name())
			if err = moveEntry(src, dst); err != nil {
				break
			}
			moved = append(moved, movedPair{src, dst})
		}
	}
	if err != nil {
		if un := unstage(moved); len(un) > 0 {
			return retainStaging(staged, un, fmt.Sprintf("failed to stage current skills: %v", err))
		}
		os.RemoveAll(staged)
		return false, fmt.Sprintf("failed to stage current skills: %v", err), ""
	}
	if err := extractDataFilter(archive, sd); err != nil {
		keep := map[string]bool{}
		for k := range excludeTopLevel {
			keep[k] = true
		}
		for _, mv := range moved {
			keep[filepath.Base(mv.orig)] = true
		}
		if es, e2 := os.ReadDir(sd); e2 == nil {
			for _, e := range es {
				if !keep[e.Name()] {
					_ = removeEntry(filepath.Join(sd, e.Name()))
				}
			}
		}
		if un := unstage(moved); len(un) > 0 {
			return retainStaging(staged, un, fmt.Sprintf("snapshot extract failed: %v", err))
		}
		os.RemoveAll(staged)
		return false, fmt.Sprintf("snapshot extract failed (state restored): %v", err), ""
	}
	if un := restoreExcludedSubtrees(staged, sd); len(un) > 0 {
		return retainStaging(staged, un, "snapshot extracted but excluded entries were not carried over")
	}
	os.RemoveAll(staged)
	parts := []string{"restored from snapshot " + filepath.Base(target)}
	if s := cronSummary(restoreCronSkillLinks(target)); s != "" {
		parts = append(parts, s)
	}
	return true, strings.Join(parts, "; "), target
}
