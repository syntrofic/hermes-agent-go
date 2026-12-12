package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

func withProfileEnv(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	hh := filepath.Join(root, ".hermes")
	if err := os.MkdirAll(hh, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", hh)
	return root
}

func makeStagingDir(t *testing.T, root, name string, mf *DistributionManifest) string {
	t.Helper()
	staged := filepath.Join(root, "staging_"+name)
	if err := os.MkdirAll(filepath.Join(staged, "skills", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("I am Source.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "config.yaml"), []byte("model:\n  model: gpt-4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "mcp.json"), []byte("{\"servers\": {}}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "skills", "demo", "SKILL.md"), []byte(
		"---\nname: demo\ndescription: test\n---\n# Demo skill\n"), 0o644)
	store := cron.NewStore(staged)
	if _, err := store.Create(cron.CreateOpts{
		Prompt:   "daily task",
		Schedule: "0 9 * * *",
		Name:     "daily",
	}); err != nil {
		t.Fatal(err)
	}
	manifest := DistributionManifest{Name: name, Version: "0.1.0"}
	if mf != nil {
		manifest = *mf
		if manifest.Name == "" {
			manifest.Name = name
		}
		if manifest.Version == "" {
			manifest.Version = "0.1.0"
		}
	}
	if _, err := WriteManifest(staged, manifest); err != nil {
		t.Fatal(err)
	}
	return staged
}

func TestInstallFromDirectory(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "src", nil)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Manifest.Name != "src" {
		t.Fatalf("name %q", plan.Manifest.Name)
	}
	target := plan.TargetDir
	for _, p := range []string{"SOUL.md", "config.yaml", "mcp.json", "distribution.yaml", "skills/demo/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(target, p)); err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
	}
	soul, _ := os.ReadFile(filepath.Join(target, "SOUL.md"))
	if string(soul) != "I am Source.\n" {
		t.Fatalf("soul %q", soul)
	}
	// user bootstrap dirs exist
	for _, d := range []string{"memories", "sessions", "plans", "workspace", "home"} {
		st, err := os.Stat(filepath.Join(target, d))
		if err != nil || !st.IsDir() {
			t.Fatalf("bootstrap %s: %v", d, err)
		}
	}
	// user-owned not imported from staging (none staged anyway)
	mf, err := ReadManifest(target)
	if err != nil || mf == nil || mf.Source == "" {
		t.Fatalf("manifest %+v %v", mf, err)
	}
	if mf.InstalledAt == "" {
		t.Fatal("installed_at empty")
	}
}

func TestInstallRejectsExistingWithoutForce(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "dup", nil)
	if _, err := InstallDistribution(staged, nil, false, false); err != nil {
		t.Fatal(err)
	}
	_, err := InstallDistribution(staged, nil, false, false)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err %v", err)
	}
}

func TestInstallForceOverwritesDistOwned(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "force", nil)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(plan.TargetDir, "SOUL.md"), []byte("edited\n"), 0o644)
	_ = os.WriteFile(filepath.Join(plan.TargetDir, "memories", "MEMORY.md"), []byte("keep me\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("new soul\n"), 0o644)
	plan2, err := InstallDistribution(staged, nil, true, false)
	if err != nil {
		t.Fatal(err)
	}
	soul, _ := os.ReadFile(filepath.Join(plan2.TargetDir, "SOUL.md"))
	if string(soul) != "new soul\n" {
		t.Fatalf("soul %q", soul)
	}
	mem, _ := os.ReadFile(filepath.Join(plan2.TargetDir, "memories", "MEMORY.md"))
	if string(mem) != "keep me\n" {
		t.Fatalf("mem %q", mem)
	}
}

func TestInstallRespectsDistributionOwnedAllowlist(t *testing.T) {
	root := withProfileEnv(t)
	mf := &DistributionManifest{
		Name: "allow", Version: "0.1.0",
		DistributionOwned: []string{"SOUL.md", "skills"},
	}
	staged := makeStagingDir(t, root, "allow", mf)
	// mcp.json and cron exist in staging but are not owned
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plan.TargetDir, "SOUL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plan.TargetDir, "skills", "demo", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plan.TargetDir, "mcp.json")); err == nil {
		t.Fatal("mcp.json should not be copied under allowlist")
	}
	// cron/ may exist as bootstrap empty dir, but jobs.json should not be merged from staging
	if _, err := os.Stat(filepath.Join(plan.TargetDir, "cron", "jobs.json")); err == nil {
		// empty bootstrap shouldn't create jobs.json; if present, fail
		raw, _ := os.ReadFile(filepath.Join(plan.TargetDir, "cron", "jobs.json"))
		var f cron.File
		_ = json.Unmarshal(raw, &f)
		if len(f.Jobs) != 0 {
			t.Fatalf("cron jobs should not be imported under allowlist: %+v", f.Jobs)
		}
	}
}

func TestInstallPausesShippedCronJobs(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "cron_src", nil)
	_ = os.WriteFile(filepath.Join(staged, "cron", "future-runtime.bin"), []byte("runtime"), 0o644)
	name := "cron_paused"
	plan, err := InstallDistribution(staged, &name, false, false)
	if err != nil {
		t.Fatal(err)
	}
	store := cron.NewStore(plan.TargetDir)
	jobs, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("jobs %d", len(jobs))
	}
	j := jobs[0]
	if j.State != "paused" || j.Enabled {
		t.Fatalf("job %+v", j)
	}
	if j.PausedReason == nil || !strings.Contains(fmtSprint(j.PausedReason), "distribution") {
		t.Fatalf("reason %v", j.PausedReason)
	}
	if _, err := os.Stat(filepath.Join(plan.TargetDir, "cron", "future-runtime.bin")); err == nil {
		t.Fatal("runtime file under cron/ should not copy")
	}
}

func fmtSprint(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestInstallRejectsSymlinksInDistribution(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "sym", nil)
	if err := os.Symlink("SOUL.md", filepath.Join(staged, "link.md")); err != nil {
		t.Fatal(err)
	}
	_, err := InstallDistribution(staged, nil, false, false)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err %v", err)
	}
}

func TestInstallDoesNotImportCredentials(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "creds", nil)
	_ = os.WriteFile(filepath.Join(staged, "auth.json"), []byte(`{"token":"TESTONLY-secret"}`), 0o600)
	_ = os.WriteFile(filepath.Join(staged, ".env"), []byte("KEY=TESTONLY-x\n"), 0o600)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plan.TargetDir, "auth.json")); err == nil {
		t.Fatal("auth.json must not install")
	}
	if _, err := os.Stat(filepath.Join(plan.TargetDir, ".env")); err == nil {
		t.Fatal(".env must not install")
	}
}

func TestInstallEnforcesHermesRequires(t *testing.T) {
	root := withProfileEnv(t)
	mf := &DistributionManifest{Name: "req", Version: "0.1.0", HermesRequires: ">=99.0.0"}
	staged := makeStagingDir(t, root, "req", mf)
	_, err := InstallDistribution(staged, nil, false, false)
	if err == nil || !strings.Contains(err.Error(), "requires Hermes") {
		t.Fatalf("err %v", err)
	}
}

func TestInstallRejectsDefaultName(t *testing.T) {
	root := withProfileEnv(t)
	mf := &DistributionManifest{Name: "default", Version: "0.1.0"}
	staged := makeStagingDir(t, root, "default", mf)
	_, err := InstallDistribution(staged, nil, false, false)
	if err == nil || !strings.Contains(err.Error(), "default") {
		t.Fatalf("err %v", err)
	}
}

func TestInstallEnvExampleFromManifest(t *testing.T) {
	root := withProfileEnv(t)
	def := "x"
	mf := &DistributionManifest{
		Name: "envy", Version: "0.1.0",
		EnvRequires: []EnvRequirement{{Name: "FOO", Description: "foo key", Required: true, Default: &def}},
	}
	staged := makeStagingDir(t, root, "envy", mf)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(plan.TargetDir, EnvExampleFilename))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, "# foo key") || !strings.Contains(s, "FOO=x") || strings.Contains(s, "# FOO=") {
		t.Fatalf("body %q", s)
	}
}

func TestCheckHermesRequiresOps(t *testing.T) {
	if err := CheckHermesRequires(">=0.23.0", "0.23.6"); err != nil {
		t.Fatal(err)
	}
	if err := CheckHermesRequires("==0.23.6", "0.23.6"); err != nil {
		t.Fatal(err)
	}
	if err := CheckHermesRequires(">0.23.6", "0.23.6"); err == nil {
		t.Fatal("expected fail")
	}
}

func TestInstallMergeOwnedDirsKeepsUserSkills(t *testing.T) {
	root := withProfileEnv(t)
	staged := makeStagingDir(t, root, "merge", nil)
	plan, err := InstallDistribution(staged, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	userSkill := filepath.Join(plan.TargetDir, "skills", "mine")
	_ = os.MkdirAll(userSkill, 0o755)
	_ = os.WriteFile(filepath.Join(userSkill, "SKILL.md"), []byte("# mine\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("updated\n"), 0o644)
	if _, err := InstallDistribution(staged, nil, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(userSkill, "SKILL.md")); err != nil {
		t.Fatal("user skill lost")
	}
	soul, _ := os.ReadFile(filepath.Join(plan.TargetDir, "SOUL.md"))
	if string(soul) != "updated\n" {
		t.Fatalf("soul %q", soul)
	}
}
