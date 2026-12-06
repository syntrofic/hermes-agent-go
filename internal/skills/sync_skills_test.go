package skills_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func TestSyncSkillsSeedsFortyFour(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	res := skills.SyncSkills(nil)
	if res.TotalBundled != 44 {
		t.Fatalf("total_bundled=%d want 44", res.TotalBundled)
	}
	if len(res.Copied) != 44 {
		t.Fatalf("copied=%d want 44", len(res.Copied))
	}
	mf := filepath.Join(home, "skills", ".bundled_manifest")
	if b, err := os.ReadFile(mf); err != nil || len(b) == 0 {
		t.Fatalf("manifest: %v len=%d", err, len(b))
	}
	res2 := skills.SyncSkills(nil)
	if len(res2.Copied) != 0 || len(res2.Updated) != 0 || res2.Skipped != 44 {
		t.Fatalf("second sync %+v", res2)
	}
}

func TestSyncSkillsNoSkillsMarker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	os.WriteFile(filepath.Join(home, skills.NoBundledSkillsMarker), []byte("x\n"), 0o644)
	res := skills.SyncSkills(nil)
	if !res.SkippedOptOut || res.TotalBundled != 1 || len(res.Copied) != 1 || res.Copied[0] != "hermes-agent" {
		t.Fatalf("got %+v", res)
	}
}

func TestBundledSkillsDirEnvOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_BUNDLED_SKILLS", dir)
	if got := skills.BundledSkillsDir(); got != dir {
		t.Fatalf("got %q want %q", got, dir)
	}
}

func TestOptionalSkillsDirEnvOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_OPTIONAL_SKILLS", dir)
	if got := skills.OptionalSkillsDir(); got != dir {
		t.Fatalf("got %q want %q", got, dir)
	}
}
