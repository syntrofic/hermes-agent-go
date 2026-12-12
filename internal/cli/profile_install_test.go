package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/profile"
)

func TestProfileInstallCLI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	hh := filepath.Join(root, ".hermes")
	_ = os.MkdirAll(hh, 0o755)
	t.Setenv("HERMES_HOME", hh)

	staged := filepath.Join(root, "dist")
	_ = os.MkdirAll(filepath.Join(staged, "skills", "demo"), 0o755)
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("cli soul\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "config.yaml"), []byte("model:\n  model: gpt-4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "mcp.json"), []byte("{}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "skills", "demo", "SKILL.md"), []byte("---\nname: demo\n---\n"), 0o644)
	if _, err := profile.WriteManifest(staged, profile.DistributionManifest{Name: "cli_dist", Version: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	store := cron.NewStore(staged)
	if _, err := store.Create(cron.CreateOpts{Prompt: "ping", Schedule: "0 9 * * *", Name: "daily"}); err != nil {
		t.Fatal(err)
	}

	code, so, se := run("profile", "install", staged, "-y")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "✓ Installed 'cli_dist' v1.2.3") {
		t.Fatalf("stdout %q", so)
	}
	if !strings.Contains(so, "cron list") {
		t.Fatalf("expected cron notice: %q", so)
	}
	target := filepath.Join(hh, "profiles", "cli_dist")
	soul, _ := os.ReadFile(filepath.Join(target, "SOUL.md"))
	if string(soul) != "cli soul\n" {
		t.Fatalf("soul %q", soul)
	}

	// cancel path
	code, so, _ = run("profile", "install", staged)
	if code != 0 || !strings.Contains(so, "Install cancelled.") {
		t.Fatalf("cancel code=%d so=%q", code, so)
	}

	// existing without force
	code, so, _ = run("profile", "install", staged, "-y")
	if code != 1 || !strings.Contains(so, "already exists") {
		t.Fatalf("exists code=%d so=%q", code, so)
	}

	// force
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("forced\n"), 0o644)
	code, so, _ = run("profile", "install", staged, "-y", "--force")
	if code != 0 {
		t.Fatalf("force code=%d so=%q", code, so)
	}
	soul, _ = os.ReadFile(filepath.Join(target, "SOUL.md"))
	if string(soul) != "forced\n" {
		t.Fatalf("forced soul %q", soul)
	}
}
