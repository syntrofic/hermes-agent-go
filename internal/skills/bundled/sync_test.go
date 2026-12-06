package bundled_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/skills/bundled"
)

func TestSyncSeedsFortyFourSkills(t *testing.T) {
	home := t.TempDir()
	res := bundled.Sync(bundled.Options{Home: home, Quiet: true})
	if res.TotalBundled != 44 {
		t.Fatalf("total_bundled=%d want 44", res.TotalBundled)
	}
	if len(res.Copied) != 44 {
		t.Fatalf("copied=%d want 44", len(res.Copied))
	}
	mf := filepath.Join(home, "skills", ".bundled_manifest")
	b, err := os.ReadFile(mf)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 {
		t.Fatal("empty manifest")
	}
	// second sync: all skipped, hashes stable
	res2 := bundled.Sync(bundled.Options{Home: home, Quiet: true})
	if len(res2.Copied) != 0 || len(res2.Updated) != 0 {
		t.Fatalf("second sync copied=%v updated=%v", res2.Copied, res2.Updated)
	}
	if res2.Skipped != 44 {
		t.Fatalf("skipped=%d want 44", res2.Skipped)
	}
}

func TestSyncNoSkillsMarkerEssentialsOnly(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, bundled.NoBundledSkillsMarker), []byte("x\n"), 0o644)
	res := bundled.Sync(bundled.Options{Home: home, Quiet: true})
	if !res.SkippedOptOut {
		t.Fatal("expected skipped_opt_out")
	}
	if res.TotalBundled != 1 || len(res.Copied) != 1 || res.Copied[0] != "hermes-agent" {
		t.Fatalf("got %+v", res)
	}
}
