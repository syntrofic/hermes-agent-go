package skills

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/skills/bundled"
)

// SyncResult is tools.skills_sync.sync_skills()'s return dict.
// Shared entry for profile create (lane 00), hermes skills (lane 04), and hermes update (lane 10).
type SyncResult struct {
	Copied                       []string
	Updated                      []string
	Skipped                      int
	UserModified                 []string
	Cleaned                      []string
	Suppressed                   []string
	Relocated                    []string
	TotalBundled                 int
	OptionalProvenanceBackfilled []string
	ShadowedByExternal           []string
	SkippedOptOut                bool
}

// SyncSkills is tools.skills_sync.sync_skills for the current HERMES_HOME.
// say receives each progress line (no trailing newline); nil means quiet=True.
func SyncSkills(say func(string)) SyncResult {
	return SyncSkillsAt(home.Dir(), say)
}

// SyncSkillsAt seeds a profile without mutating the gateway's process home.
func SyncSkillsAt(h string, say func(string)) SyncResult {
	var out io.Writer
	quiet := true
	if say != nil {
		quiet = false
		out = sayWriter{say: say}
	}
	r := bundled.Sync(bundled.Options{
		Home:          h,
		Source:        bundledSource(),
		Quiet:         quiet,
		Out:           out,
		ExternalIndex: buildExternalSkillIndex(h),
	})
	return SyncResult{
		Copied:                       r.Copied,
		Updated:                      r.Updated,
		Skipped:                      r.Skipped,
		UserModified:                 r.UserModified,
		Cleaned:                      r.Cleaned,
		Suppressed:                   r.Suppressed,
		Relocated:                    r.Relocated,
		TotalBundled:                 r.TotalBundled,
		OptionalProvenanceBackfilled: r.OptionalProvenanceBackfilled,
		ShadowedByExternal:           r.ShadowedByExternal,
		SkippedOptOut:                r.SkippedOptOut,
	}
}

type sayWriter struct{ say func(string) }

func (w sayWriter) Write(p []byte) (int, error) {
	s := strings.TrimSuffix(string(p), "\n")
	for _, line := range strings.Split(s, "\n") {
		w.say(line)
	}
	return len(p), nil
}

func bundledSource() *bundled.Source {
	if v := strings.TrimSpace(os.Getenv("HERMES_BUNDLED_SKILLS")); v != "" {
		return bundled.OnDisk(v)
	}
	return bundled.Embedded()
}

// BundledSkillsDir is hermes_constants.get_bundled_skills_dir:
// HERMES_BUNDLED_SKILLS when set, else the embedded skills tree materialized on disk.
func BundledSkillsDir() string {
	if v := strings.TrimSpace(os.Getenv("HERMES_BUNDLED_SKILLS")); v != "" {
		return v
	}
	return materializeEmbedded("bundled-skills", bundled.Embedded().FS)
}

// OptionalSkillsDir is hermes_constants.get_optional_skills_dir:
// HERMES_OPTIONAL_SKILLS when set, else the embedded optional-skills tree when present.
// The binary ships optional_index.json for provenance (not the full optional tree); without an
// env override this returns <cache>/optional-skills (created empty) so callers always get a path.
func OptionalSkillsDir() string {
	if v := strings.TrimSpace(os.Getenv("HERMES_OPTIONAL_SKILLS")); v != "" {
		return v
	}
	dir := filepath.Join(skillsCacheRoot(), "optional-skills")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

var (
	extractOnce sync.Map // name -> path
)

func skillsCacheRoot() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "hermes-agent-go", "skills-embed")
}

func materializeEmbedded(name string, fsys fs.FS) string {
	if v, ok := extractOnce.Load(name); ok {
		return v.(string)
	}
	dest := filepath.Join(skillsCacheRoot(), name)
	stamp := filepath.Join(dest, ".embed-ok")
	if st, err := os.Stat(stamp); err == nil && st.Mode().IsRegular() {
		extractOnce.Store(name, dest)
		return dest
	}
	_ = os.RemoveAll(dest)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		panic(fmt.Sprintf("skills embed extract: %v", err))
	}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		target := filepath.Join(dest, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if src := bundled.Embedded(); src != nil {
			mode = src.Mode(p)
		}
		return os.WriteFile(target, b, mode)
	})
	if err != nil {
		panic(fmt.Sprintf("skills embed extract: %v", err))
	}
	if err := os.WriteFile(stamp, []byte("ok\n"), 0o644); err != nil {
		panic(fmt.Sprintf("skills embed stamp: %v", err))
	}
	extractOnce.Store(name, dest)
	return dest
}

// NoBundledSkillsMarker re-exports the profile opt-out marker for callers outside bundled.
const NoBundledSkillsMarker = bundled.NoBundledSkillsMarker

func buildExternalSkillIndex(hermesHome string) map[string]bool {
	opts := LoadOptsFromConfig(ScanOpts{HermesHome: hermesHome})
	out := map[string]bool{}
	for _, r := range SearchRoots(opts) {
		if r.Tier != TierExternal {
			continue
		}
		_ = filepath.WalkDir(r.Dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if d.Name() != "SKILL.md" {
				return nil
			}
			dir := filepath.Dir(p)
			out[filepath.Base(dir)] = true
			out[bundled.ReadSkillName(p, "")] = true
			return nil
		})
	}
	delete(out, "")
	return out
}
