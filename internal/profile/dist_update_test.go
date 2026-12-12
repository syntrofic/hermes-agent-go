package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

func TestUpdatePreservesConfigByDefault(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "upd_cfg", nil)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(plan.TargetDir, "config.yaml"), []byte("model:\n  model: local-override\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "config.yaml"), []byte("model:\n  model: upstream\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("newer soul\n"), 0o644)

	if _, err := UpdateDistribution(plan.Manifest.Name, false); err != nil {
		t.Fatal(err)
	}
	cfg, _ := os.ReadFile(filepath.Join(plan.TargetDir, "config.yaml"))
	if !strings.Contains(string(cfg), "local-override") {
		t.Fatalf("config not preserved: %q", cfg)
	}
	soul, _ := os.ReadFile(filepath.Join(plan.TargetDir, "SOUL.md"))
	if string(soul) != "newer soul\n" {
		t.Fatalf("soul %q", soul)
	}

	if _, err := UpdateDistribution(plan.Manifest.Name, true); err != nil {
		t.Fatal(err)
	}
	cfg, _ = os.ReadFile(filepath.Join(plan.TargetDir, "config.yaml"))
	if !strings.Contains(string(cfg), "upstream") {
		t.Fatalf("force-config failed: %q", cfg)
	}
}

func TestUpdatePreservesUserData(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "upd_user", nil)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(plan.TargetDir, "memories", "MEMORY.md"), []byte("mine\n"), 0o644)
	_ = os.WriteFile(filepath.Join(plan.TargetDir, ".env"), []byte("KEY=TESTONLY-keep\n"), 0o600)
	_ = os.WriteFile(filepath.Join(plan.TargetDir, "auth.json"), []byte(`{"t":"TESTONLY-a"}`), 0o600)
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("bump\n"), 0o644)

	if _, err := UpdateDistribution("upd_user", false); err != nil {
		t.Fatal(err)
	}
	mem, _ := os.ReadFile(filepath.Join(plan.TargetDir, "memories", "MEMORY.md"))
	if string(mem) != "mine\n" {
		t.Fatalf("mem %q", mem)
	}
	env, _ := os.ReadFile(filepath.Join(plan.TargetDir, ".env"))
	if string(env) != "KEY=TESTONLY-keep\n" {
		t.Fatalf("env %q", env)
	}
}

func TestUpdateMissingManifestErrors(t *testing.T) {
	root := withProfileEnv(t)
	hh := filepath.Join(root, ".hermes", "profiles", "plain")
	_ = os.MkdirAll(hh, 0o755)
	_ = os.WriteFile(filepath.Join(hh, "SOUL.md"), []byte("x\n"), 0o644)
	_, err := UpdateDistribution("plain", false)
	if err == nil || !strings.Contains(err.Error(), "not a distribution") {
		t.Fatalf("err %v", err)
	}
}

func TestUpdateMergesCronWithoutLosingLocalState(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "cron_update", nil)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	store := cron.NewStore(plan.TargetDir)
	mine, err := store.Create(cron.CreateOpts{Prompt: "local", Schedule: "0 8 * * *", Name: "mine", Paused: true})
	if err != nil {
		t.Fatal(err)
	}
	// Pause with custom reason via update of paused_reason
	f, _ := store.Load()
	for i := range f.Jobs {
		if f.Jobs[i].ID == mine.ID {
			f.Jobs[i].PausedReason = "my choice"
		}
	}
	_ = store.Save(f)

	// Bump shipped job prompt in staging and update
	shipped, _ := store.List()
	_ = shipped
	stagedStore := cron.NewStore(staged)
	sf, err := stagedStore.Load()
	if err != nil {
		t.Fatal(err)
	}
	for i := range sf.Jobs {
		sf.Jobs[i].Prompt = "daily task v2"
	}
	_ = stagedStore.Save(sf)

	if _, err := UpdateDistribution("cron_update", false); err != nil {
		t.Fatal(err)
	}
	jobs, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]cron.Job{}
	for _, j := range jobs {
		byID[j.ID] = j
	}
	if len(byID) < 2 {
		t.Fatalf("expected shipped+mine, got %d", len(byID))
	}
	m := byID[mine.ID]
	if m.State != "paused" || fmtSprint(m.PausedReason) != `"my choice"` {
		t.Fatalf("mine state %+v reason %v", m, m.PausedReason)
	}
}

func TestUpdateRefreshesInstalledAt(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "stamp", nil)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	mf1, _ := ReadManifest(plan.TargetDir)
	time.Sleep(1100 * time.Millisecond)
	if _, err := UpdateDistribution("stamp", false); err != nil {
		t.Fatal(err)
	}
	mf2, _ := ReadManifest(plan.TargetDir)
	if mf2.InstalledAt == "" || mf2.InstalledAt == mf1.InstalledAt {
		t.Fatalf("installed_at not refreshed: %q -> %q", mf1.InstalledAt, mf2.InstalledAt)
	}
}

func TestUpdateUnknownProfile(t *testing.T) {
	_ = withProfileEnv(t)
	_, err := UpdateDistribution("missing", false)
	if err == nil || !strings.Contains(err.Error(), "No profile named") {
		t.Fatalf("err %v", err)
	}
}
