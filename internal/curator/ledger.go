package curator

// Port of official tools/skill_ledger.py (v0.23.6): per-mutation JSONL audit ledger with
// content-addressed before/after blobs and single-entry rollback.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var (
	backupIDRE         = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z(-\d{2})?$`)
	archiveTSSuffixRE  = regexp.MustCompile(`^(.+)-\d{14}$`)
	packageRestoreActs = map[string]bool{"delete": true, "archive": true, "purge": true}
	validActors        = map[string]bool{"curator": true, "agent": true, "user": true}
	nonPackageTops     = map[string]bool{".curator_backups": true, ".hub": true, ".archive": true, ".locks": true}
	// TransientDirs never enter a ledger capture or a curator snapshot.
	TransientDirs = map[string]bool{".venv": true, "venv": true, "env": true, ".env": true, "node_modules": true,
		"__pycache__": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true, ".git": true}
)

const (
	blobGCGraceSecs = 3600
	trimLowWater    = 0.8
)

type blobItem struct{ Path, SHA string }

func (b blobItem) toMap() *pyval.Map { return m("path", b.Path, "sha256", b.SHA) }

func itemsToList(items []blobItem) []any {
	out := make([]any, len(items))
	for i, it := range items {
		out[i] = it.toMap()
	}
	return out
}

func itemsFromAny(v any) []blobItem {
	arr, _ := v.([]any)
	var out []blobItem
	for _, e := range arr {
		mp, ok := e.(*pyval.Map)
		if !ok {
			continue
		}
		out = append(out, blobItem{pyval.Str(orEmpty(mget(mp, "path"))), pyval.Str(orEmpty(mget(mp, "sha256")))})
	}
	return out
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func LedgerPath() string { return filepath.Join(skillsDir(), ".curator_ledger.jsonl") }
func blobsDir() string   { return filepath.Join(home.Dir(), ".curator_backups", "blobs") }

func ledgerLock() (func(), error) {
	return fileLock(filepath.Join(skillsDir(), ".locks", "ledger.lock"))
}

func deriveActor() string {
	if validActors[LedgerActor] {
		return LedgerActor
	}
	return "agent"
}

func randHex(n int) string {
	b := make([]byte, (n+1)/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)[:n]
}

// relPosix is _rel_posix (normalized, no symlink resolution); ok=false when outside.
func relPosix(p, root string) (string, bool) {
	np, nr := filepath.Clean(p), filepath.Clean(root)
	rel, err := filepath.Rel(nr, np)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(p) != filepath.IsAbs(root) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func isWithin(root, p string) bool { _, ok := relPosix(p, root); return ok }

func storeBlob(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	dest := filepath.Join(blobsDir(), digest)
	if !exists(dest) {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", err
		}
		tmp := filepath.Join(filepath.Dir(dest), ".tmp-"+randHex(8)+"-"+digest)
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, dest); err != nil {
			return "", err
		}
	}
	return digest, nil
}

// ReadBlob is read_blob.
func ReadBlob(sha string) ([]byte, bool) {
	if sha == "" || strings.Trim(sha, "0123456789abcdef") != "" {
		return nil, false
	}
	b, err := os.ReadFile(filepath.Join(blobsDir(), sha))
	if err != nil {
		return nil, false
	}
	return b, true
}

// snapshotPaths is snapshot_paths: {path, sha256} for every file under root.
func snapshotPaths(root string, completePackage bool) ([]blobItem, error) {
	if root == "" {
		return nil, nil
	}
	var files []string
	switch {
	case isFile(root):
		files = []string{root}
	case isDir(root):
		err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			parts := strings.Split(filepath.ToSlash(rel), "/")
			for _, part := range parts[:len(parts)-1] {
				if TransientDirs[part] {
					return nil
				}
			}
			files = append(files, p)
			return nil
		})
		if err != nil {
			return nil, err
		}
		sort.Strings(files)
	}
	var out []blobItem
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		sha, err := storeBlob(b)
		if err != nil {
			return nil, err
		}
		out = append(out, blobItem{f, sha})
	}
	if completePackage {
		return fillSnapshotFromCuratorBackup(root, out, ""), nil
	}
	return out, nil
}

func packageRel(root string) string {
	rel, ok := relPosix(root, skillsDir())
	rel = strings.Trim(rel, "/")
	if !ok || rel == "" || rel == "." || nonPackageTops[strings.SplitN(rel, "/", 2)[0]] {
		return ""
	}
	return rel
}

func stripArchiveTimestamp(name string) string {
	if mm := archiveTSSuffixRE.FindStringSubmatch(name); mm != nil {
		return mm[1]
	}
	return name
}

func skillMDParents(items []blobItem) []string {
	var out []string
	for _, i := range items {
		if filepath.Base(i.Path) == "SKILL.md" {
			out = append(out, filepath.Dir(i.Path))
		}
	}
	return out
}

func packagePrefixes(root, skill string, before []blobItem) []string {
	cands := []string{}
	if root != "" {
		cands = append(cands, packageRel(root))
	}
	for _, p := range skillMDParents(before) {
		cands = append(cands, packageRel(p))
	}
	if skill != "" {
		cands = append(cands, skill, stripArchiveTimestamp(skill))
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range cands {
		c = strings.Trim(c, "/")
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// newestBackupArchive is the newest skills/.curator_backups/<id>/skills.tar.gz.
func newestBackupArchive() string {
	backups := filepath.Join(skillsDir(), ".curator_backups")
	ents, err := os.ReadDir(backups)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range ents {
		p := filepath.Join(backups, e.Name())
		if isDir(p) && backupIDRE.MatchString(e.Name()) && isFile(filepath.Join(p, "skills.tar.gz")) && e.Name() > best {
			best = e.Name()
		}
	}
	if best == "" {
		return ""
	}
	return filepath.Join(backups, best, "skills.tar.gz")
}

func readPackageFilesFromLatestBackup(prefixes []string) ([]string, map[string][]byte) {
	if len(prefixes) == 0 {
		return nil, nil
	}
	archive := newestBackupArchive()
	if archive == "" {
		return nil, nil
	}
	exact := map[string]bool{}
	var prefixed []string
	for _, p := range prefixes {
		exact[p] = true
		if strings.HasSuffix(p, "/") {
			prefixed = append(prefixed, p)
		} else {
			prefixed = append(prefixed, p+"/")
		}
	}
	f, err := os.Open(archive)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, nil
	}
	tr := tar.NewReader(gz)
	out := map[string][]byte{}
	var order []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil
		}
		name := strings.TrimLeft(strings.ReplaceAll(hdr.Name, `\`, "/"), "./")
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if name == "" || strings.HasPrefix(name, "/") || hasDotDot(name) {
			continue
		}
		match := exact[name]
		for _, p := range prefixed {
			if strings.HasPrefix(name, p) {
				match = true
			}
		}
		if !match {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, nil
		}
		if _, dup := out[name]; !dup {
			order = append(order, name)
		}
		out[name] = b
	}
	return order, out
}

func hasDotDot(name string) bool {
	for _, p := range strings.Split(name, "/") {
		if p == ".." {
			return true
		}
	}
	return false
}

// fillSnapshotFromCuratorBackup is fill_snapshot_from_curator_backup.
func fillSnapshotFromCuratorBackup(root string, existing []blobItem, skill string) []blobItem {
	out := append([]blobItem(nil), existing...)
	prefixes := packagePrefixes(root, skill, out)
	if len(prefixes) == 0 {
		return out
	}
	order, extra := readPackageFilesFromLatestBackup(prefixes)
	if len(extra) == 0 {
		return out
	}
	sd := skillsDir()
	pkgNames := map[string]bool{}
	if root != "" {
		pkgNames[filepath.Base(root)] = true
		pkgNames[stripArchiveTimestamp(filepath.Base(root))] = true
	}
	have := map[string]bool{}
	for _, i := range out {
		if rel, ok := relPosix(i.Path, sd); ok {
			have[rel] = true
		}
	}
	for _, rel := range order {
		parts := strings.Split(rel, "/")
		if root != "" && len(parts) > 0 && pkgNames[parts[0]] {
			parts = parts[1:]
		}
		if len(parts) == 0 {
			continue
		}
		base := sd
		if root != "" {
			base = root
		}
		dest := filepath.Join(append([]string{base}, parts...)...)
		if !isWithin(sd, dest) || !isWithin(home.Dir(), dest) {
			continue
		}
		key, ok := relPosix(dest, sd)
		if !ok || have[key] {
			continue
		}
		sha, err := storeBlob(extra[rel])
		if err != nil {
			continue
		}
		out = append(out, blobItem{dest, sha})
		have[key] = true
	}
	return out
}

func delta(before, after []blobItem) ([]blobItem, []blobItem) {
	b := map[string]string{}
	for _, i := range before {
		b[i.Path] = i.SHA
	}
	a := map[string]string{}
	for _, i := range after {
		a[i.Path] = i.SHA
	}
	same := map[string]bool{}
	for p, s := range b {
		if as, ok := a[p]; ok && as == s {
			same[p] = true
		}
	}
	var nb, na []blobItem
	for _, i := range before {
		if !same[i.Path] {
			nb = append(nb, i)
		}
	}
	for _, i := range after {
		if !same[i.Path] {
			na = append(na, i)
		}
	}
	return nb, na
}

// deltaAny is _delta over raw ledger rows (keeps every item's own key order).
func deltaAny(before, after []any) ([]any, []any) {
	key := func(v any) (string, any) {
		mp := getMap(v)
		return pyval.Str(mget(mp, "path")), mget(mp, "sha256")
	}
	a := map[string]any{}
	for _, i := range after {
		p, s := key(i)
		a[p] = s
	}
	same := map[string]bool{}
	for _, i := range before {
		p, s := key(i)
		if as, ok := a[p]; ok && jsonEq(as, s) {
			same[p] = true
		}
	}
	nb, na := []any{}, []any{}
	for _, i := range before {
		if p, _ := key(i); !same[p] {
			nb = append(nb, i)
		}
	}
	for _, i := range after {
		if p, _ := key(i); !same[p] {
			na = append(na, i)
		}
	}
	return nb, na
}

func jsonEq(a, b any) bool { return pyval.JSONDumps(a) == pyval.JSONDumps(b) }

// AppendEntry is append_entry → entry id ("" when disabled/failed).
func AppendEntry(action, skill string, before, after []blobItem, actor string, evidence *pyval.Map) string {
	if !ledgerEnabled() {
		return ""
	}
	if action != "pre-rollback" {
		before, after = delta(before, after)
	}
	if !validActors[actor] {
		actor = deriveActor()
	}
	if evidence == nil {
		evidence = pyval.NewMap()
	}
	id := randHex(12)
	entry := m("id", id, "ts", nowISO(), "actor", actor, "action", action, "skill", skill,
		"evidence", evidence, "before", itemsToList(before), "after", itemsToList(after))
	p := LedgerPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return ""
	}
	unlock, err := ledgerLock()
	if err != nil {
		return ""
	}
	defer unlock()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return ""
	}
	_, werr := f.WriteString(pyval.JSONDumps(entry) + "\n")
	f.Close()
	if werr != nil {
		return ""
	}
	maintainSize()
	return id
}

func readLedger() ([]byte, bool) {
	raw, err := os.ReadFile(LedgerPath())
	if err != nil {
		return nil, false
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		return nil, false
	}
	return raw, true
}

func maintainSize() {
	max := ledgerMaxBytes()
	if max <= 0 {
		return
	}
	st, err := os.Stat(LedgerPath())
	if err != nil || st.Size() <= max {
		return
	}
	_, _, after := compactLedgerLocked()
	low := int64(float64(max) * trimLowWater)
	if after > low && trimOldestLocked(low) > 0 {
		gcBlobsLocked()
	}
}

func rewriteLedger(lines [][]byte, op string) []byte {
	var data []byte
	if len(lines) > 0 {
		data = append(bytes.Join(lines, []byte("\n")), '\n')
	}
	p := LedgerPath()
	tmp := filepath.Join(filepath.Dir(p), filepath.Base(p)+"."+op+".tmp")
	if os.WriteFile(tmp, data, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
	return data
}

func trimOldestLocked(max int64) int {
	raw, ok := readLedger()
	if !ok {
		return 0
	}
	lines := bytes.Split(raw, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	var kept [][]byte
	var size int64
	for i := len(lines) - 1; i >= 0; i-- {
		add := int64(len(lines[i]) + 1)
		if len(kept) > 0 && size+add > max {
			break
		}
		kept = append(kept, lines[i])
		size += add
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	dropped := len(lines) - len(kept)
	if dropped == 0 {
		return 0
	}
	rewriteLedger(kept, "trim")
	return dropped
}

// CompactLedger is compact_ledger → (entries, bytes_before, bytes_after).
func CompactLedger() (int, int64, int64) {
	unlock, err := ledgerLock()
	if err != nil {
		return 0, 0, 0
	}
	defer unlock()
	return compactLedgerLocked()
}

func compactLedgerLocked() (int, int64, int64) {
	raw, ok := readLedger()
	if !ok {
		return 0, 0, 0
	}
	var out []string
	kept := 0
	for _, line := range splitlines(string(raw)) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		v, err := pyval.FromJSON([]byte(line))
		if err != nil {
			out = append(out, line)
			continue
		}
		if row, ok := v.(*pyval.Map); ok && mget(row, "action") != "pre-rollback" {
			b, _ := mget(row, "before").([]any)
			a, _ := mget(row, "after").([]any)
			nb, na := deltaAny(b, a)
			row.Set("before", nb)
			row.Set("after", na)
			line = pyval.JSONDumps(row)
		}
		out = append(out, line)
		kept++
	}
	lines := make([][]byte, len(out))
	for i, l := range out {
		lines[i] = []byte(l)
	}
	var want []byte
	if len(lines) > 0 {
		want = append(bytes.Join(lines, []byte("\n")), '\n')
	}
	if bytes.Equal(want, raw) {
		return kept, int64(len(raw)), int64(len(raw))
	}
	data := rewriteLedger(lines, "compact")
	return kept, int64(len(raw)), int64(len(data))
}

// GCBlobs is gc_blobs → (deleted, bytes_freed).
func GCBlobs() (int, int64) {
	unlock, err := ledgerLock()
	if err != nil {
		return 0, 0
	}
	defer unlock()
	return gcBlobsLocked()
}

func gcBlobsLocked() (int, int64) {
	bd := blobsDir()
	if !isDir(bd) {
		return 0, 0
	}
	raw, ok := readLedger()
	if !ok {
		return 0, 0
	}
	ref := map[string]bool{}
	for _, line := range splitlines(string(raw)) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		v, err := pyval.FromJSON([]byte(line))
		row, isMap := v.(*pyval.Map)
		if err != nil || !isMap {
			return 0, 0
		}
		for _, k := range []string{"before", "after"} {
			arr, _ := mget(row, k).([]any)
			for _, it := range arr {
				ref[pyval.Str(orEmpty(mget(getMap(it), "sha256")))] = true
			}
		}
	}
	ents, _ := os.ReadDir(bd)
	freshAfter := Now().Add(-blobGCGraceSecs * time.Second)
	deleted, freed := 0, int64(0)
	for _, e := range ents {
		p := filepath.Join(bd, e.Name())
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || ref[e.Name()] {
			continue
		}
		if st.ModTime().After(freshAfter) {
			continue
		}
		if os.Remove(p) != nil {
			continue
		}
		deleted++
		freed += st.Size()
	}
	return deleted, freed
}

// RecordMutation is record_mutation (before pre-captured; after from afterRoot).
func RecordMutation(action, skill string, before []blobItem, afterRoot string) string {
	if !ledgerEnabled() {
		return ""
	}
	if packageRestoreActs[action] {
		before = fillSnapshotFromCuratorBackup("", before, skill)
	}
	after, err := snapshotPaths(afterRoot, false)
	if err != nil {
		return ""
	}
	return AppendEntry(action, skill, before, after, "", nil)
}

// CaptureBefore is capture_before (nil when disabled/failed).
func CaptureBefore(root string, completePackage bool, skill string) []blobItem {
	if !ledgerEnabled() {
		return nil
	}
	captured, err := snapshotPaths(root, false)
	if err != nil {
		return nil
	}
	if completePackage {
		return fillSnapshotFromCuratorBackup(root, captured, skill)
	}
	return captured
}

// ListEntries is list_entries: newest first, malformed lines skipped.
func ListEntries(skill string, limit int) []*pyval.Map {
	raw, ok := readLedger()
	if !ok {
		return nil
	}
	var rows []*pyval.Map
	for _, line := range splitlines(string(raw)) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		v, err := pyval.FromJSON([]byte(line))
		row, isMap := v.(*pyval.Map)
		if err != nil || !isMap {
			continue
		}
		if skill == "" || mget(row, "skill") == skill {
			rows = append(rows, row)
		}
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	if limit >= 0 && limit < len(rows) {
		rows = rows[:limit]
	}
	return rows
}

// GetEntry is get_entry.
func GetEntry(id string) *pyval.Map {
	if id == "" {
		return nil
	}
	for _, r := range ListEntries("", -1) {
		if mget(r, "id") == id {
			return r
		}
	}
	return nil
}

func validateEntryPaths(before, after []blobItem) string {
	h := home.Dir()
	for _, it := range append(append([]blobItem(nil), before...), after...) {
		if !isWithin(h, it.Path) {
			return fmt.Sprintf("entry references a path outside %s: %s", h, path.Clean(it.Path))
		}
	}
	return ""
}

// RollbackEntry is rollback_entry: fail-closed single-mutation restore.
func RollbackEntry(id string) (bool, string) {
	entry := GetEntry(id)
	if entry == nil {
		return false, fmt.Sprintf("no ledger entry with id '%s'", id)
	}
	before := itemsFromAny(mget(entry, "before"))
	after := itemsFromAny(mget(entry, "after"))
	if e := validateEntryPaths(before, after); e != "" {
		return false, "refusing rollback: " + e
	}
	skill := pyval.Str(orEmpty(mget(entry, "skill")))
	if mget(entry, "skill") == nil {
		skill = "?"
	}
	if a, _ := mget(entry, "action").(string); packageRestoreActs[a] {
		root := ""
		if ps := skillMDParents(before); len(ps) > 0 {
			root = ps[0]
		}
		sk := ""
		if v := mget(entry, "skill"); truthy(v) {
			sk = pyval.Str(v)
		}
		before = fillSnapshotFromCuratorBackup(root, before, sk)
		if e := validateEntryPaths(before, after); e != "" {
			return false, "refusing rollback: " + e
		}
	}
	for _, it := range before {
		if _, ok := ReadBlob(it.SHA); !ok {
			return false, fmt.Sprintf("missing blob %s for %s; rollback aborted, nothing was changed", it.SHA, it.Path)
		}
	}
	touched := map[string]bool{}
	for _, it := range append(append([]blobItem(nil), before...), after...) {
		if it.Path != "" {
			touched[it.Path] = true
		}
	}
	var safety []blobItem
	for _, p := range set(touched).sorted() {
		if !isFile(p) {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return false, fmt.Sprintf("pre-rollback safety capture failed (%v); rollback aborted and current skills were not changed", err)
		}
		sha, err := storeBlob(b)
		if err != nil {
			return false, fmt.Sprintf("pre-rollback safety capture failed (%v); rollback aborted and current skills were not changed", err)
		}
		safety = append(safety, blobItem{p, sha})
	}
	safetyID := AppendEntry("pre-rollback", skill, safety, safety, "", m("rollback_target", id))
	if safetyID == "" {
		return false, "pre-rollback safety capture failed (ledger disabled or unwritable); rollback aborted and current skills were not changed"
	}
	beforePaths := map[string]bool{}
	for _, it := range before {
		beforePaths[it.Path] = true
		data, _ := ReadBlob(it.SHA)
		_ = os.MkdirAll(filepath.Dir(it.Path), 0o755)
		_ = os.WriteFile(it.Path, data, 0o644)
	}
	removed := 0
	for _, it := range after {
		if it.Path != "" && !beforePaths[it.Path] && isFile(it.Path) {
			if os.Remove(it.Path) == nil {
				removed++
			}
		}
	}
	AppendEntry("rollback", skill, safety, before, "", m("rollback_target", id, "restored", int64(len(before)), "removed", int64(removed)))
	return true, fmt.Sprintf("rolled back entry %s (%s on '%s'): %d file(s) restored, %d removed. Safety entry %s captured the pre-rollback state.",
		id, pyval.Str(mget(entry, "action")), pyval.Str(mget(entry, "skill")), len(before), removed, safetyID)
}
