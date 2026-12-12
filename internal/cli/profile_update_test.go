package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/profile"
)

func TestProfileUpdateCLI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	hh := filepath.Join(root, ".hermes")
	_ = os.MkdirAll(hh, 0o755)
	t.Setenv("HERMES_HOME", hh)

	staged := filepath.Join(root, "dist")
	_ = os.MkdirAll(filepath.Join(staged, "skills", "demo"), 0o755)
	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("v1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "config.yaml"), []byte("model:\n  model: gpt-4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "mcp.json"), []byte("{}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(staged, "skills", "demo", "SKILL.md"), []byte("---\nname: demo\n---\n"), 0o644)
	if _, err := profile.WriteManifest(staged, profile.DistributionManifest{Name: "upd_cli", Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}

	code, so, _ := run("profile", "install", staged, "-y")
	if code != 0 {
		t.Fatalf("install %d %q", code, so)
	}

	_ = os.WriteFile(filepath.Join(staged, "SOUL.md"), []byte("v2\n"), 0o644)
	if _, err := profile.WriteManifest(staged, profile.DistributionManifest{Name: "upd_cli", Version: "1.1.0"}); err != nil {
		t.Fatal(err)
	}

	code, so, _ = run("profile", "update", "upd_cli")
	if code != 0 || !strings.Contains(so, "Update cancelled.") {
		t.Fatalf("cancel code=%d so=%q", code, so)
	}

	code, so, _ = run("profile", "update", "upd_cli", "-y")
	if code != 0 {
		t.Fatalf("update %d %q", code, so)
	}
	if !strings.Contains(so, "✓ Updated 'upd_cli' → v") {
		t.Fatalf("stdout %q", so)
	}
	soul, _ := os.ReadFile(filepath.Join(hh, "profiles", "upd_cli", "SOUL.md"))
	if string(soul) != "v2\n" {
		t.Fatalf("soul %q", soul)
	}

	code, so, _ = run("profile", "update", "nope", "-y")
	if code != 1 || !strings.Contains(so, "Error:") {
		t.Fatalf("missing code=%d so=%q", code, so)
	}
}
