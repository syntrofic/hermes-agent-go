// Package bundled holds the embedded v0.23.6 skills tree and the sync implementation.
// Callers use skills.SyncSkills / skills.BundledSkillsDir / skills.OptionalSkillsDir — do not
// call Sync from outside this module's skills package. Refresh with scripts/gen_bundled_skills.py.
package bundled

import (
	"embed"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

//go:embed all:data
var payload embed.FS

//go:embed data_modes.json
var modesJSON []byte

//go:embed optional_index.json
var optionalJSON []byte

// Source is a bundled-skills tree: the embedded payload, or a directory on disk
// (HERMES_BUNDLED_SKILLS, the Nix/package-manager override).
type Source struct {
	FS   fs.FS
	Dir  string // on-disk root ("" for the embedded payload)
	exec map[string]bool
}

// Embedded is the payload compiled into the binary (official repo skills/ at v0.23.6).
func Embedded() *Source {
	sub, err := fs.Sub(payload, "data")
	if err != nil {
		panic(err)
	}
	var m struct {
		Executable []string `json:"executable"`
	}
	_ = json.Unmarshal(modesJSON, &m)
	ex := map[string]bool{}
	for _, p := range m.Executable {
		ex[p] = true
	}
	return &Source{FS: sub, exec: ex}
}

// OnDisk is a bundled tree at dir.
func OnDisk(dir string) *Source { return &Source{FS: os.DirFS(dir), Dir: dir} }

// Default is official _get_bundled_dir(): HERMES_BUNDLED_SKILLS when set, else the payload.
func Default() *Source {
	if v := strings.TrimSpace(os.Getenv("HERMES_BUNDLED_SKILLS")); v != "" {
		return OnDisk(v)
	}
	return Embedded()
}

// Exists reports whether the tree exists (an override may name a missing dir).
func (s *Source) Exists() bool {
	if s.Dir == "" {
		return true
	}
	st, err := os.Stat(s.Dir)
	return err == nil && st.IsDir()
}

// Mode is the file mode a copy gets (copy2 keeps the source bits).
func (s *Source) Mode(rel string) fs.FileMode {
	if s.Dir != "" {
		if st, err := os.Stat(s.Dir + "/" + rel); err == nil {
			return st.Mode().Perm()
		}
		return 0o644
	}
	if s.exec[rel] {
		return 0o755
	}
	return 0o644
}

// entry is one walked path, relative to a walk root, split into parts.
type entry struct {
	rel   string
	parts []string
	isDir bool
}

// walkFS lists every entry under dir (rglob("*") order is applied by the caller).
func walkFS(fsys fs.FS, dir string) []entry {
	var out []entry
	_ = fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		rel := strings.TrimPrefix(p, dir+"/")
		if dir == "." {
			rel = p
		}
		out = append(out, entry{rel: rel, parts: strings.Split(rel, "/"), isDir: d.IsDir()})
		return nil
	})
	return out
}

// sortByParts orders entries like sorted(Path...) on POSIX: component-wise string comparison.
func sortByParts(es []entry) {
	sort.SliceStable(es, func(i, j int) bool { return partsLess(es[i].parts, es[j].parts) })
}

func partsLess(a, b []string) bool {
	for k := 0; k < len(a) && k < len(b); k++ {
		if a[k] != b[k] {
			return a[k] < b[k]
		}
	}
	return len(a) < len(b)
}

// skillMDs is every SKILL.md under the tree (rglob order unspecified upstream; sorted here).
func (s *Source) skillMDs() []string {
	var out []string
	for _, e := range walkFS(s.FS, ".") {
		if !e.isDir && path.Base(e.rel) == "SKILL.md" {
			out = append(out, e.rel)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Source) isFile(rel string) bool {
	st, err := fs.Stat(s.FS, rel)
	return err == nil && !st.IsDir()
}
