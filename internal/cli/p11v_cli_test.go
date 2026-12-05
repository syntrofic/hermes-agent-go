package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsListProvenanceSubrowCLI(t *testing.T) {
	home := p11fHome(t)
	dir := filepath.Join(home, "plugins", "TESTONLY-manual")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: TESTONLY-manual\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("plugins", "list", "--no-bundled")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, "provenance: manual") {
		t.Fatalf("subrow missing: %q", out)
	}
	if !strings.Contains(out, "Compact view:") {
		t.Fatalf("tips missing: %q", out)
	}
}

func TestPluginsListProvenancePlainOmitsCLI(t *testing.T) {
	home := p11fHome(t)
	dir := filepath.Join(home, "plugins", "TESTONLY-manual")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: TESTONLY-manual\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("plugins", "list", "--plain", "--no-bundled")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	if strings.Contains(out, "provenance:") {
		t.Fatalf("plain must omit: %q", out)
	}
}
