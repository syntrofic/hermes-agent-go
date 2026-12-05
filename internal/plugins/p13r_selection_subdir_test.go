package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscardKeyAndApplyActivation(t *testing.T) {
	enabled := map[string]struct{}{"web/exa": {}, "exa": {}, "other": {}}
	disabled := map[string]struct{}{"web/firecrawl": {}}
	aliases := PluginAliases("web/exa", "web-exa")
	ApplyActivation(enabled, disabled, "web/exa", aliases, false)
	if _, ok := disabled["web/exa"]; !ok {
		t.Fatal("disabled add")
	}
	if _, ok := enabled["web/exa"]; ok {
		t.Fatal("enabled purged key")
	}
	if _, ok := enabled["exa"]; ok {
		t.Fatal("enabled purged leaf")
	}
	if _, ok := enabled["web-exa"]; ok {
		t.Fatal("enabled purged alias")
	}
	if _, ok := enabled["other"]; !ok {
		t.Fatal("other kept")
	}
	ApplyActivation(enabled, disabled, "web/exa", aliases, true)
	if _, ok := enabled["web/exa"]; !ok {
		t.Fatal("re-enable")
	}
	if _, ok := disabled["web/exa"]; ok {
		t.Fatal("disabled purged")
	}
}

func TestPluginAliasesIncludesIdentity(t *testing.T) {
	a := PluginAliases("observability/langfuse", "langfuse")
	for _, want := range []string{"observability/langfuse", "langfuse"} {
		if _, ok := a[want]; !ok {
			t.Fatalf("missing %q in %v", want, SortedNameSet(a))
		}
	}
}

func TestResolveSubdirWithinTypography(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "plugins", "foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveSubdirWithin(root, "plugins/foo")
	if err != nil || !strings.HasSuffix(got, filepath.Join("plugins", "foo")) {
		t.Fatalf("%q %v", got, err)
	}
	_, err = ResolveSubdirWithin(root, "../outside")
	if err == nil || !strings.Contains(err.Error(), "escapes the repository") {
		t.Fatalf("%v", err)
	}
	_, err = ResolveSubdirWithin(root, "missing")
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("%v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = ResolveSubdirWithin(root, "file.txt")
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("%v", err)
	}
}

func TestLooksLikePluginDirAndEnvSpecs(t *testing.T) {
	root := t.TempDir()
	if LooksLikePluginDir(root) {
		t.Fatal("empty")
	}
	if err := os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte("name: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !LooksLikePluginDir(root) {
		t.Fatal("yaml")
	}
	p2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(p2, "plugin.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasPortableManifest(p2) || !LooksLikePluginDir(p2) {
		t.Fatal("json")
	}
	man := map[string]any{"requires_env": []any{"A", map[string]any{"name": "B", "secret": true}, map[string]any{}, ""}}
	specs := NormalizeRequiresEnvSpecs(man)
	if len(specs) != 2 {
		t.Fatalf("%v", specs)
	}
	missing := MissingEnvSpecs(man, map[string]string{"A": "set"})
	if len(missing) != 1 || missing[0]["name"] != "B" {
		t.Fatalf("%v", missing)
	}
}

func TestCatalogRemovedAndPreservedNotes(t *testing.T) {
	msg := CatalogRemovedRefuseMessage("demo", "TESTONLY-reason")
	if !strings.Contains(msg, "removed from the Hermes plugin catalog") || !strings.Contains(msg, "TESTONLY-reason") {
		t.Fatalf("%q", msg)
	}
	if !strings.Contains(msg, "--allow-removed") {
		t.Fatalf("%q", msg)
	}
	note := PreservedFilesNote("blocked", []string{"TESTONLY-user.yaml", "other.py"}, []string{"TESTONLY-user.yaml"})
	if !strings.Contains(note, "TESTONLY-user.yaml") || !strings.Contains(note, "preserved from the installed copy") {
		t.Fatalf("%q", note)
	}
	note = PreservedFilesNote("blocked", []string{"x"}, []string{"y"})
	if !strings.Contains(note, "included user files preserved") {
		t.Fatalf("%q", note)
	}
}
