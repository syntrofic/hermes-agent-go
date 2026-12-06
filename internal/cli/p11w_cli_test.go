package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsShowLegacyAliasCLI(t *testing.T) {
	home := p11fHome(t)
	dir := filepath.Join(home, "plugins", "langfuse")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: langfuse\nversion: \"2\"\ndescription: TESTONLY left-core alias fixture\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("plugins", "show", "observability/langfuse")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, "langfuse v2") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "Key: langfuse") {
		t.Fatalf("%q", out)
	}
}

func TestPluginsShowCatalogInstallNameCLI(t *testing.T) {
	home := p11fHome(t)
	dir := filepath.Join(home, "plugins", "memory-wiki")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: memory-wiki\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := `{
  "memory-wiki": {
    "catalog": {
      "name": "hermes-memory-wiki",
      "tier": "community",
      "sha": "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
      "repo": "https://example.invalid/TESTONLY/memory-wiki.git"
    }
  }
}`
	if err := os.WriteFile(filepath.Join(home, "plugins", ".install-metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("plugins", "show", "hermes-memory-wiki")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, "memory-wiki v1") {
		t.Fatalf("%q", out)
	}
}

func TestPluginsMutatorsStillExit70(t *testing.T) {
	p11fHome(t)
	for _, args := range [][]string{
		{"plugins", "install", "TESTONLY/owner-repo"},
		{"plugins", "update", "testonly-x"},
		{"plugins", "adopt", "testonly-x"},
	} {
		code, so, se := run(args...)
		if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
	t.Skip("install/update/adopt now implemented; covered by plugins_install oracle")
}
