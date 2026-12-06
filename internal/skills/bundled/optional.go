package bundled

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func jsonIndent(v any) string {
	b, err := json.MarshalIndent(toJSON(v), "", "  ")
	if err != nil {
		return pyval.JSONDumps(v)
	}
	return string(b)
}

func toJSON(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		m := map[string]any{}
		for _, k := range x.Keys {
			v,_ := x.Get(k)
			m[k] = toJSON(v)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i,e := range x { out[i]=toJSON(e) }
		return out
	default:
		return x
	}
}

// OptionalSkill is one official optional skill (repo optional-skills/) as the embedded index
// records it: what provenance backfill compares against. The sources themselves are not embedded.
type OptionalSkill struct {
	InstallPath string `json:"install_path"`
	Folder      string `json:"folder"`
	Name        string `json:"name"`
	DirHash     string `json:"dir_hash"`
}

// OptionalSkills is the official optional-skills index in _iter_optional_skills order.
func OptionalSkills() []OptionalSkill {
	var out []OptionalSkill
	_ = json.Unmarshal(optionalJSON, &out)
	return out
}

// loadHubLock is _load_hub_lock: nil when missing or unreadable.
func loadHubLock(skillsDir string) *pyval.Map {
	b, err := os.ReadFile(filepath.Join(skillsDir, ".hub", "lock.json"))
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
	inst, _ := data.Get("installed")
	im, ok := inst.(*pyval.Map)
	if !ok {
		return nil
	}
	var out []*pyval.Map
	for _, k := range im.Keys {
		v, _ := im.Get(k)
		if e, ok := v.(*pyval.Map); ok {
			out = append(out, e)
		}
	}
	return out
}

// readHubInstallPaths is _read_hub_install_paths.
func readHubInstallPaths(skillsDir string) map[string]bool {
	out := map[string]bool{}
	for _, e := range hubLockEntries(loadHubLock(skillsDir)) {
		if v, ok := e.Get("install_path"); ok && pyval.Str(v) != "" && v != nil {
			out[strings.Trim(pyval.Str(v), "/")] = true
		}
	}
	return out
}

// backfillOptionalProvenance is _backfill_optional_provenance against the embedded index.
func backfillOptionalProvenance(skillsDir string, quiet bool, w io.Writer) []string {
	backfilled := []string{}
	opt := OptionalSkills()
	if len(opt) == 0 {
		return backfilled
	}
	data := loadHubLock(skillsDir)
	if data == nil {
		data = pyval.NewMap()
		data.Set("version", int64(1))
		data.Set("installed", pyval.NewMap())
	}
	instV, ok := data.Get("installed")
	installed, isMap := instV.(*pyval.Map)
	if !ok || !isMap {
		installed = pyval.NewMap()
		data.Set("installed", installed)
	}
	existing := map[string]bool{}
	for _, e := range hubLockEntries(data) {
		if v, ok := e.Get("install_path"); ok {
			existing[pyval.Str(v)] = true
		}
	}
	var dirIndex map[string][]string
	for _, o := range opt {
		if _, ok := installed.Get(o.Folder); ok || existing[o.InstallPath] {
			continue
		}
		installPath := o.InstallPath
		dest := filepath.Join(skillsDir, filepath.FromSlash(installPath))
		if !isDirFollow(dest) {
			if dirIndex == nil {
				dirIndex = indexInstalledByName(skillsDir)
			}
			c := dirIndex[o.Folder]
			if len(c) != 1 {
				continue
			}
			rel, err := filepath.Rel(skillsDir, c[0])
			if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
				continue
			}
			dest, installPath = c[0], filepath.ToSlash(rel)
		}
		if existing[installPath] || DirHash(dest, false) != o.DirHash {
			continue
		}
		ts := pyIsoNow()
		e := pyval.NewMap()
		e.Set("source", "official")
		e.Set("identifier", "official/"+installPath)
		e.Set("trust_level", "builtin")
		e.Set("scan_verdict", "backfilled")
		e.Set("content_hash", ContentHash(dest))
		e.Set("install_path", installPath)
		files := []any{}
		for _, f := range skillFileList(dest) {
			files = append(files, f)
		}
		e.Set("files", files)
		md := pyval.NewMap()
		md.Set("backfilled_from", "optional-skills")
		e.Set("metadata", md)
		e.Set("installed_at", ts)
		e.Set("updated_at", ts)
		installed.Set(o.Folder, e)
		existing[installPath] = true
		backfilled = append(backfilled, o.Folder)
		if !quiet {
			fmt.Fprintf(w, "  = %s (official optional provenance backfilled)\n", o.Folder)
		}
	}
	if len(backfilled) > 0 {
		_ = atomicWrite(filepath.Join(skillsDir, ".hub", "lock.json"), []byte(jsonIndent(data)+"\n"), ".lock_", false)
	}
	return backfilled
}

// indexInstalledByName is _index_installed_skill_dirs_by_name (inside the skills tree only).
func indexInstalledByName(skillsDir string) map[string][]string {
	out := map[string][]string{}
	root, _ := filepath.EvalSymlinks(skillsDir)
	for _, md := range activeSkillMDs(skillsDir) {
		d := filepath.Dir(md)
		r, err := filepath.EvalSymlinks(d)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(root, r); err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		out[filepath.Base(d)] = append(out[filepath.Base(d)], d)
	}
	return out
}

// pyIsoNow is datetime.now(UTC).isoformat().
func pyIsoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00") }
