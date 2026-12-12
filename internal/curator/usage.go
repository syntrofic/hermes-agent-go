package curator

// Port of official tools/skill_usage.py (v0.23.6): the skills/.usage.json sidecar (telemetry,
// provenance, lifecycle state, pin and lock flags) plus the provenance scans the curator uses.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

const (
	StateActive   = "active"
	StateStale    = "stale"
	StateArchived = "archived"
)

var validStates = map[string]bool{StateActive: true, StateStale: true, StateArchived: true}

// protectedBuiltinSkills is PROTECTED_BUILTIN_SKILLS (empty in v0.23.6).
var protectedBuiltinSkills = map[string]bool{}

func IsProtectedBuiltin(name string) bool { return protectedBuiltinSkills[name] }

// PluginSkillNames lists the qualified names ("plugin:skill") of enabled plugins' skills for
// usage_report (official get_plugin_manager().list_plugin_skill_metadata()). The plugin
// manager owns discovery; it installs its lister here.
var PluginSkillNames func() []string

// readText is read_text(encoding="utf-8-sig", errors="replace").
func readText(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := strings.TrimPrefix(string(b), "\ufeff")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\ufffd")
	}
	return s, nil
}

// readLines is _read_lines: stripped non-empty lines ([] when missing/unreadable).
func readLines(path string) []string {
	s, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := strings.TrimPrefix(string(s), "\ufeff")
	var out []string
	for _, line := range splitlines(text) {
		if t := pyStrip(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// splitlines is str.splitlines() for the separators that matter in metadata files.
func splitlines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	parts := strings.Split(s, "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func pyStrip(s string) string { return strings.TrimSpace(s) }

// ReadSkillName is read_skill_name: the frontmatter name: of a SKILL.md (first 4000 chars).
func readSkillName(skillMD, fallback string) string {
	text, err := readText(skillMD)
	if err != nil {
		return fallback
	}
	if r := []rune(text); len(r) > 4000 {
		text = string(r[:4000])
	}
	raw := strings.Split(text, "\n")
	lines := make([]string, len(raw))
	for i, l := range raw {
		lines[i] = pyStrip(l)
	}
	idx := indexOf(lines, "---")
	if idx < 0 {
		return fallback
	}
	block := lines[idx+1:]
	if j := indexOf(block, "---"); j >= 0 {
		block = block[:j]
	}
	for _, line := range block {
		if strings.HasPrefix(line, "name:") {
			v := strings.Trim(pyStrip(line[len("name:"):]), "\"'")
			if v != "" {
				return v
			}
		}
	}
	return fallback
}

func indexOf(xs []string, s string) int {
	for i, x := range xs {
		if x == s {
			return i
		}
	}
	return -1
}

type set map[string]bool

func (s set) sorted() []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ReadSuppressedNames is read_suppressed_names (.curator_suppressed, '#' lines skipped).
func readSuppressedNames() set {
	out := set{}
	for _, l := range readLines(filepath.Join(skillsDir(), ".curator_suppressed")) {
		if !strings.HasPrefix(l, "#") {
			out[l] = true
		}
	}
	return out
}

func toggleSuppressedName(name string, add bool) {
	names := readSuppressedNames()
	if name == "" || names[name] == add {
		return
	}
	if add {
		names[name] = true
	} else {
		delete(names, name)
	}
	body := strings.Join(names.sorted(), "\n")
	if len(names) > 0 {
		body += "\n"
	}
	_ = atomicWriteText(filepath.Join(skillsDir(), ".curator_suppressed"), body, ".curator_suppressed_")
}

func readBundledNames() set {
	out := set{}
	for _, l := range readLines(filepath.Join(skillsDir(), ".bundled_manifest")) {
		if n := pyStrip(strings.SplitN(l, ":", 2)[0]); n != "" {
			out[n] = true
		}
	}
	for n := range readSuppressedNames() {
		out[n] = true
	}
	return out
}

func readHubInstalledNames() set {
	sd := skillsDir()
	lockPath := filepath.Join(sd, ".hub", "lock.json")
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return set{}
	}
	text := strings.ToValidUTF8(strings.TrimPrefix(string(raw), "\ufeff"), "\ufffd")
	v, err := pyval.FromJSON([]byte(text))
	if err != nil {
		return set{}
	}
	data, ok := v.(*pyval.Map)
	if !ok {
		return set{}
	}
	inst := mget(data, "installed")
	if !truthy(inst) {
		return set{}
	}
	installed, ok := inst.(*pyval.Map)
	if !ok {
		return set{}
	}
	names := set{}
	for _, k := range installed.Keys {
		names[k] = true
	}
	root, _ := filepath.Abs(sd)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	for _, k := range installed.Keys {
		e, ok := installed.M[k].(*pyval.Map)
		if !ok {
			continue
		}
		ip, ok := e.M["install_path"].(string)
		if !ok || pyStrip(ip) == "" {
			continue
		}
		resolved := resolvePath(filepath.Join(sd, ip))
		if !underOrEqual(resolved, root) {
			continue
		}
		if exists(filepath.Join(resolved, "SKILL.md")) {
			names[readSkillName(filepath.Join(resolved, "SKILL.md"), filepath.Base(resolved))] = true
		}
	}
	return names
}

// resolvePath is Path.resolve() (non-strict): symlinks resolved as far as they exist.
func resolvePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	dir, base := filepath.Split(abs)
	dir = filepath.Clean(dir)
	if dir == abs {
		return abs
	}
	return filepath.Join(resolvePath(dir), base)
}

func underOrEqual(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, "../"))
}

type skillMD struct{ name, md string }

// iterSkillMDs is _iter_skill_mds.
func iterSkillMDs(base string, localOnly bool) []skillMD {
	var out []skillMD
	for _, md := range skills.IterSkillIndexFiles(base) {
		if localOnly && isExternalSkillPath(md) {
			continue
		}
		out = append(out, skillMD{readSkillName(md, filepath.Base(filepath.Dir(md))), md})
	}
	return out
}

// externalOwnedRoots is get_external_skills_dirs() + get_project_skills_dirs(), resolved.
func externalOwnedRoots() []string {
	var out []string
	for _, r := range skills.SearchRoots(scanOpts()) {
		if r.Tier == skills.TierExternal || r.Tier == skills.TierProject {
			out = append(out, resolvePath(r.Dir))
		}
	}
	return out
}

// isExternalSkillPath is agent.skill_utils.is_external_skill_path.
func isExternalSkillPath(p string) bool {
	if p == "" {
		return false
	}
	cand := resolvePath(p)
	for _, r := range externalOwnedRoots() {
		if underOrEqual(cand, r) {
			return true
		}
	}
	return false
}

// allSkillsDirs is get_all_skills_dirs(): local, create_dir, external_dirs (no project).
func allSkillsDirs() []string {
	opts := scanOpts()
	off := false
	opts.ProjectDiscovery = &off
	var out []string
	for _, r := range skills.SearchRoots(opts) {
		out = append(out, r.Dir)
	}
	return out
}

func matchSkillDir(mds []string, name string) string {
	for _, p := range mds {
		if readSkillName(p, filepath.Base(filepath.Dir(p))) == name {
			return filepath.Dir(p)
		}
	}
	return ""
}

// findSkillDir is _find_skill_dir: local skill dir by frontmatter name.
func findSkillDir(name string) string {
	base := skillsDir()
	if !exists(base) {
		return ""
	}
	var mds []string
	for _, p := range skills.IterSkillIndexFiles(base) {
		if !isExternalSkillPath(p) {
			mds = append(mds, p)
		}
	}
	return matchSkillDir(mds, name)
}

func findExternalSkillDir(name string) string {
	dirs := allSkillsDirs()
	if len(dirs) <= 1 {
		return ""
	}
	for _, base := range dirs[1:] {
		if !exists(base) {
			continue
		}
		if d := matchSkillDir(skills.IterSkillIndexFiles(base), name); d != "" {
			return d
		}
	}
	return ""
}

func scanLocalSkills(keep func(name, md string, bundled set, usage *pyval.Map) bool) []string {
	base := skillsDir()
	if !exists(base) {
		return nil
	}
	hub, bundled, usage := readHubInstalledNames(), readBundledNames(), LoadUsage()
	names := set{}
	for _, s := range iterSkillMDs(base, true) {
		if !hub[s.name] && !IsProtectedBuiltin(s.name) && keep(s.name, s.md, bundled, usage) {
			names[s.name] = true
		}
	}
	return names.sorted()
}

// ListAgentCreatedSkillNames is list_agent_created_skill_names.
func ListAgentCreatedSkillNames() []string {
	prune := pruneBuiltinsEnabled()
	return scanLocalSkills(func(name, _ string, bundled set, usage *pyval.Map) bool {
		if bundled[name] {
			return prune
		}
		return isCuratorManagedRecord(mget(usage, name))
	})
}

// ListArchivedSkillNames is list_archived_skill_names.
func ListArchivedSkillNames() []string {
	ents, err := os.ReadDir(archiveDir())
	if err != nil {
		return nil
	}
	names := set{}
	for _, e := range ents {
		if isDir(filepath.Join(archiveDir(), e.Name())) {
			names[e.Name()] = true
		}
	}
	return names.sorted()
}

func IsHubInstalled(name string) bool { return readHubInstalledNames()[name] }
func IsBundled(name string) bool      { return readBundledNames()[name] }

// IsAgentCreated is is_agent_created: neither bundled nor hub (and not external-only).
func IsAgentCreated(name string) bool {
	if IsBundled(name) || IsHubInstalled(name) {
		return false
	}
	return findSkillDir(name) != "" || findExternalSkillDir(name) == ""
}

func externalReadOnlyMessage(name string) string {
	return fmt.Sprintf("skill '%s' lives in skills.external_dirs; external skills are read-only to the curator", name)
}

// IsCurationEligible is is_curation_eligible(name, path).
func IsCurationEligible(name, skillPath string) bool {
	if (skillPath != "" && isExternalSkillPath(skillPath)) || IsProtectedBuiltin(name) || IsHubInstalled(name) {
		return false
	}
	if IsBundled(name) {
		return pruneBuiltinsEnabled()
	}
	if local := findSkillDir(name); local != "" {
		return !isExternalSkillPath(local)
	}
	return findExternalSkillDir(name) == ""
}

func isCuratorManagedRecord(rec any) bool {
	r, ok := rec.(*pyval.Map)
	if !ok || r == nil {
		return false
	}
	cb, _ := r.M["created_by"].(string)
	ac, isBool := r.M["agent_created"].(bool)
	return cb == "agent" || (isBool && ac)
}

func IsCuratorManaged(name string) bool { return isCuratorManagedRecord(mget(LoadUsage(), name)) }

// ListUnmanagedSkillNames is list_unmanaged_skill_names.
func ListUnmanagedSkillNames() []string {
	return scanLocalSkills(func(name, md string, bundled set, usage *pyval.Map) bool {
		return !bundled[name] && !isCuratorManagedRecord(mget(usage, name)) && IsCurationEligible(name, md)
	})
}

// UnmanagedReport is unmanaged_report.
func UnmanagedReport() []*pyval.Map {
	usage := LoadUsage()
	var out []*pyval.Map
	for _, n := range ListUnmanagedSkillNames() {
		rec := getMap(mget(usage, n))
		out = append(out, reportRow(n, mget(usage, n), "has_provenance_key", mhas(rec, "created_by"), "has_record", mhas(usage, n)))
	}
	return out
}

// AdoptSkill is adopt_skill: (ok, message).
func AdoptSkill(name string) (bool, string) {
	switch {
	case name == "":
		return false, "no skill name given"
	case IsProtectedBuiltin(name):
		return false, fmt.Sprintf("'%s' is a protected built-in; the curator never manages it", name)
	case IsHubInstalled(name):
		return false, fmt.Sprintf("'%s' is hub-installed; its upstream owns it", name)
	case IsBundled(name):
		return false, fmt.Sprintf("'%s' is a bundled built-in — it is governed by curator.prune_builtins, not by adoption", name)
	}
	dir := findSkillDir(name)
	if dir == "" {
		if findExternalSkillDir(name) != "" {
			return false, fmt.Sprintf("'%s' lives in skills.external_dirs and is read-only to the curator", name)
		}
		return false, fmt.Sprintf("skill '%s' not found", name)
	}
	if isExternalSkillPath(dir) {
		return false, externalReadOnlyMessage(name)
	}
	if IsCuratorManaged(name) {
		return true, fmt.Sprintf("'%s' is already curator-managed", name)
	}
	MarkAgentCreated(name)
	if IsCuratorManaged(name) {
		return true, fmt.Sprintf("adopted '%s' into curator management", name)
	}
	return false, fmt.Sprintf("could not mark '%s' as curator-managed", name)
}

// --- sidecar I/O ---

func emptyRecord() *pyval.Map {
	return m("created_by", nil, "use_count", int64(0), "view_count", int64(0), "last_used_at", nil,
		"last_viewed_at", nil, "patch_count", int64(0), "patch_generation", int64(0),
		"last_reused_patch_generation", int64(0), "last_patched_at", nil, "created_at", nowISO(),
		"state", StateActive, "pinned", false, "archived_at", nil, "first_seen_at", nil)
}

func backfilled(rec any) *pyval.Map {
	r, ok := rec.(*pyval.Map)
	if !ok || r == nil {
		return emptyRecord()
	}
	out := copyMap(r)
	def := emptyRecord()
	for _, k := range def.Keys {
		if !mhas(r, k) {
			out.Set(k, def.M[k])
		}
	}
	return out
}

// LatestActivityAt is latest_activity_at (created_at excluded).
func LatestActivityAt(rec *pyval.Map) any {
	var best time.Time
	var raw any
	for _, k := range []string{"last_used_at", "last_viewed_at", "last_patched_at"} {
		v := mget(rec, k)
		if !truthy(v) {
			continue
		}
		t, ok := parseISO(v)
		if !ok {
			continue
		}
		if raw == nil || t.After(best) {
			best, raw = t, pyval.Str(v)
		}
	}
	return raw
}

func activityCount(rec *pyval.Map) int64 {
	return intOrZero(mget(rec, "use_count")) + intOrZero(mget(rec, "view_count")) + intOrZero(mget(rec, "patch_count"))
}

func reportRow(name string, raw any, extra ...any) *pyval.Map {
	row := m("name", name)
	b := backfilled(raw)
	for _, k := range b.Keys {
		row.Set(k, b.M[k])
	}
	for i := 0; i+1 < len(extra); i += 2 {
		row.Set(extra[i].(string), extra[i+1])
	}
	row.Set("last_activity_at", LatestActivityAt(row))
	row.Set("activity_count", activityCount(row))
	return row
}

var errDamagedUsage = errors.New("usage sidecar is not a JSON object")

func loadUsageStrict() (*pyval.Map, error) {
	return readUsageFile(usageFile())
}

func readUsageFile(path string) (*pyval.Map, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return pyval.NewMap(), nil
	}
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(b), "\ufeff")
	if !utf8.ValidString(text) {
		return nil, errors.New("usage sidecar is not UTF-8")
	}
	v, err := pyval.FromJSON([]byte(text))
	if err != nil {
		return nil, err
	}
	data, ok := v.(*pyval.Map)
	if !ok {
		return nil, errDamagedUsage
	}
	out := pyval.NewMap()
	for _, k := range data.Keys {
		if r, ok := data.M[k].(*pyval.Map); ok {
			out.Set(k, r)
		}
	}
	return out, nil
}

// LoadUsage is load_usage: {} on missing/corrupt.
func LoadUsage() *pyval.Map {
	d, err := loadUsageStrict()
	if err != nil {
		return pyval.NewMap()
	}
	return d
}

func saveUsage(data *pyval.Map) bool {
	return atomicWriteText(usageFile(), dumpJSON(data, 2, true, false), ".usage_") == nil
}

// GetRecord is get_record (backfilled).
func GetRecord(name string) *pyval.Map { return backfilled(mget(LoadUsage(), name)) }

func lockedUpdate(op func(data *pyval.Map) (any, bool), guard func() bool) any {
	if guard != nil && !guard() {
		return nil
	}
	unlock, err := fileLock(strings.TrimSuffix(usageFile(), ".json") + ".json.lock")
	if err != nil {
		return nil
	}
	defer unlock()
	data, err := loadUsageStrict()
	if err != nil {
		return nil
	}
	res, dirty := op(data)
	if dirty && !saveUsage(data) {
		return nil
	}
	return res
}

// SeedRecordIfMissing is seed_record_if_missing.
func SeedRecordIfMissing(name string) {
	if name == "" || !IsCurationEligible(name, "") {
		return
	}
	lockedUpdate(func(data *pyval.Map) (any, bool) {
		if mhas(data, name) {
			return nil, false
		}
		rec := emptyRecord()
		rec.Set("first_seen_at", nowISO())
		data.Set(name, rec)
		return nil, true
	}, nil)
}

// ReanchorClock is reanchor_clock.
func ReanchorClock(name string) {
	mutate(name, func(rec *pyval.Map) any {
		now := nowISO()
		rec.Set("created_at", now)
		rec.Set("first_seen_at", now)
		if mget(rec, "state") == StateStale {
			rec.Set("state", StateActive)
		}
		return nil
	}, false)
}

func mutate(name string, mutator func(rec *pyval.Map) any, requireEligible bool) any {
	if name == "" {
		return nil
	}
	var guard func() bool
	if requireEligible {
		guard = func() bool { return IsCurationEligible(name, "") }
	}
	return lockedUpdate(func(data *pyval.Map) (any, bool) {
		rec, ok := data.M[name].(*pyval.Map)
		if !ok {
			rec = emptyRecord()
			data.Set(name, rec)
		}
		return mutator(rec), true
	}, guard)
}

func setField(name, key string, value any) bool {
	return mutate(name, func(rec *pyval.Map) any { rec.Set(key, value); return true }, true) != nil
}

func bump(rec *pyval.Map, countKey, tsKey string) {
	rec.Set(countKey, nonNegInt(mget(rec, countKey))+1)
	rec.Set(tsKey, nowISO())
}

// BumpView is bump_view (telemetry for any skill).
func BumpView(name string) {
	mutate(name, func(rec *pyval.Map) any { bump(rec, "view_count", "last_viewed_at"); return nil }, false)
}

// BumpUse is bump_use.
func BumpUse(name string) {
	mutate(name, func(rec *pyval.Map) any {
		uses := nonNegInt(mget(rec, "use_count"))
		gen := nonNegInt(mget(rec, "patch_generation"))
		last := nonNegInt(mget(rec, "last_reused_patch_generation"))
		if gen < last {
			last = gen
		}
		reuse := uses > 0 && gen > last
		rec.Set("use_count", uses+1)
		rec.Set("last_used_at", nowISO())
		rec.Set("patch_generation", gen)
		if reuse {
			last = gen
		}
		rec.Set("last_reused_patch_generation", last)
		return true
	}, false)
}

// BumpPatch is bump_patch.
func BumpPatch(name string) {
	mutate(name, func(rec *pyval.Map) any {
		bump(rec, "patch_count", "last_patched_at")
		rec.Set("patch_generation", nonNegInt(mget(rec, "patch_generation"))+1)
		return true
	}, false)
}

// RecordCreated is record_created: the record is reset with created_by agent|learn.
func RecordCreated(name string, agentCreated bool) {
	mutate(name, func(rec *pyval.Map) any {
		by := "learn"
		if agentCreated {
			by = "agent"
		}
		fresh := emptyRecord()
		rec.Keys, rec.M = nil, map[string]any{}
		for _, k := range fresh.Keys {
			rec.Set(k, fresh.M[k])
		}
		rec.Set("created_by", by)
		return true
	}, false)
}

// RecordInstalled is record_installed.
func RecordInstalled(name string) {
	mutate(name, func(rec *pyval.Map) any {
		rec.Set("created_by", "installed")
		rec.Set("state", StateActive)
		rec.Set("archived_at", nil)
		return true
	}, false)
}

// MarkAgentCreated is mark_agent_created (curation-gated).
func MarkAgentCreated(name string) { setField(name, "created_by", "agent") }

// SetState is set_state (no-op when invalid or not curation-eligible).
func SetState(name, state string) {
	if !validStates[state] {
		return
	}
	mutate(name, func(rec *pyval.Map) any {
		if mget(rec, "state") != state {
			rec.Set("state", state)
			if state != StateStale {
				if state == StateArchived {
					rec.Set("archived_at", nowISO())
				} else {
					rec.Set("archived_at", nil)
				}
			}
		}
		return true
	}, true)
}

// SetPinned is set_pinned: false when the write did not land.
func SetPinned(name string, pinned bool) bool { return setField(name, "pinned", pinned) }

// SetLocked is set_locked (not curation-gated).
func SetLocked(name string, locked bool) bool {
	return mutate(name, func(rec *pyval.Map) any { rec.Set("locked", locked); return true }, false) != nil
}

// IsLocked is is_locked (strict: a damaged sidecar is an error).
func IsLocked(name string) (bool, error) {
	d, err := loadUsageStrict()
	if err != nil {
		return false, err
	}
	return truthy(mget(getMap(mget(d, name)), "locked")), nil
}

// LockedSkillNames is locked_skill_names (best-effort unless strict).
func LockedSkillNames(strict bool) ([]string, error) {
	var d *pyval.Map
	if strict {
		var err error
		if d, err = loadUsageStrict(); err != nil {
			return nil, err
		}
	} else {
		d = LoadUsage()
	}
	var out []string
	for _, k := range d.Keys {
		if truthy(mget(getMap(d.M[k]), "locked")) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Forget is forget.
func Forget(name string) {
	if name == "" {
		return
	}
	lockedUpdate(func(data *pyval.Map) (any, bool) {
		if !mhas(data, name) {
			return nil, false
		}
		data.Delete(name)
		return nil, true
	}, nil)
}

// --- reporting ---

// CuratedReport is curated_report.
func CuratedReport() []*pyval.Map {
	data := LoadUsage()
	names := set{}
	for _, n := range ListAgentCreatedSkillNames() {
		names[n] = true
	}
	for _, k := range data.Keys {
		if truthy(mget(getMap(data.M[k]), "pinned")) && IsCurationEligible(k, "") && findSkillDir(k) != "" {
			names[k] = true
		}
	}
	var out []*pyval.Map
	for _, n := range names.sorted() {
		out = append(out, reportRow(n, mget(data, n), "_persisted", mhas(data, n), "provenance", Provenance(n)))
	}
	return out
}

// IsExternalOnly is is_external_only.
func IsExternalOnly(name string) bool {
	return findSkillDir(name) == "" && findExternalSkillDir(name) != ""
}

// Provenance is provenance: hub | bundled | external | agent.
func Provenance(name string) string {
	switch {
	case IsHubInstalled(name):
		return "hub"
	case IsBundled(name):
		return "bundled"
	case IsExternalOnly(name):
		return "external"
	}
	return "agent"
}

// UsageReport is usage_report: every skill on disk plus enabled plugins' skills.
func UsageReport() []*pyval.Map {
	data := LoadUsage()
	names := set{}
	if base := skillsDir(); exists(base) {
		for _, s := range iterSkillMDs(base, false) {
			names[s.name] = true
		}
	}
	var rows []*pyval.Map
	for _, n := range names.sorted() {
		rows = append(rows, reportRow(n, mget(data, n), "provenance", Provenance(n), "_persisted", mhas(data, n)))
	}
	if PluginSkillNames != nil {
		for _, n := range PluginSkillNames() {
			if !names[n] {
				rows = append(rows, reportRow(n, mget(data, n), "provenance", "plugin", "_persisted", mhas(data, n)))
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].M["name"].(string) < rows[j].M["name"].(string) })
	return rows
}
