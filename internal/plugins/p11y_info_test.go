package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeInfoCatalog(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	return dir
}

func sampleInfoYAML(name, requires string) string {
	req := ""
	if requires != "" {
		req = "requires_hermes: \"" + requires + "\"\n"
	}
	return "name: " + name + "\n" +
		"repo: https://example.invalid/TESTONLY/" + name + ".git\n" +
		"sha: cccccccccccccccccccccccccccccccccccccccc\n" +
		"description: \"TESTONLY info fixture\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: community\n" +
		"category: tools\n" +
		"version: \"3.1.4\"\n" +
		"subdir: plugins/" + name + "\n" +
		req +
		"capabilities:\n" +
		"  provides_tools:\n" +
		"    - testonly_info_tool\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env:\n" +
		"    - TESTONLY_TOKEN\n"
}

func TestFindCatalogEntryExactAndAlias(t *testing.T) {
	writeInfoCatalog(t, map[string]string{
		"langfuse.yaml": sampleInfoYAML("langfuse", ""),
	})
	if e := plugins.FindCatalogEntry("langfuse"); e == nil || e.Name != "langfuse" {
		t.Fatalf("%#v", e)
	}
	if e := plugins.FindCatalogEntry("observability/langfuse"); e == nil || e.Name != "langfuse" {
		t.Fatalf("alias %#v", e)
	}
	if e := plugins.FindCatalogEntry("TESTONLY-missing"); e != nil {
		t.Fatalf("%#v", e)
	}
}

func TestFormatCatalogInfoTypography(t *testing.T) {
	writeInfoCatalog(t, map[string]string{
		"testonly-info.yaml": sampleInfoYAML("testonly-info", ">=0.21.0"),
	})
	e := plugins.FindCatalogEntry("testonly-info")
	if e == nil {
		t.Fatal("missing")
	}
	out := plugins.FormatCatalogInfo(*e)
	for _, want := range []string{
		"testonly-info [community]",
		"TESTONLY info fixture",
		"Repo:",
		"https://example.invalid/TESTONLY/testonly-info.git",
		"Subdir:",
		"plugins/testonly-info",
		"Version:",
		"3.1.4",
		"Pinned SHA:",
		"cccccccccccccccccccccccccccccccccccccccc",
		"Maintainer:",
		"TESTONLY",
		"Requires:",
		"hermes >=0.21.0",
		"Tools:",
		"testonly_info_tool",
		"Env vars:",
		"TESTONLY_TOKEN",
		"Hooks:",
		"(none)",
		"Install:     hermes plugins install testonly-info",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	// Satisfied requires_hermes → no held warning.
	if strings.Contains(out, "needs Hermes") || strings.Contains(out, "Update Hermes") {
		t.Fatalf("unexpected held warning: %q", out)
	}
	// Must not look like installed show.
	if strings.Contains(out, "Status:") || strings.Contains(out, "Source:") || strings.Contains(out, "Key:") {
		t.Fatalf("catalog info must not use show fields: %q", out)
	}
}

func TestFormatCatalogInfoRemovedAndHermesGate(t *testing.T) {
	writeInfoCatalog(t, map[string]string{
		"testonly-held.yaml": sampleInfoYAML("testonly-held", ">=99.0.0"),
		"removed.yaml": `removed:
- name: testonly-held
  reason: "TESTONLY removed reason"
  date: "2026-12-06"
`,
	})
	e := plugins.FindCatalogEntry("testonly-held")
	if e == nil {
		t.Fatal("missing")
	}
	out := plugins.FormatCatalogInfo(*e)
	if !strings.Contains(out, "✗ REMOVED from catalog: TESTONLY removed reason (2026-12-06)") {
		t.Fatalf("removed: %q", out)
	}
	if !strings.Contains(out, "testonly-held needs Hermes >=99.0.0; this is 0.23.6.") {
		t.Fatalf("held: %q", out)
	}
	if !strings.Contains(out, "Update Hermes (`hermes update`) to install it.") {
		t.Fatalf("update tip: %q", out)
	}
}

func TestCatalogHermesErrorVersionSatisfies(t *testing.T) {
	ok := plugins.CatalogEntry{Name: "x", RequiresHermes: ">=0.23.6"}
	if plugins.CatalogHermesError(ok) != "" {
		t.Fatal(plugins.CatalogHermesError(ok))
	}
	bad := plugins.CatalogEntry{Name: "x", RequiresHermes: ">0.23.6"}
	if got := plugins.CatalogHermesError(bad); !strings.Contains(got, "needs Hermes >0.23.6") {
		t.Fatalf("%q", got)
	}
}

func TestFindCatalogEntryNoLiveNoWrite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	if e := plugins.FindCatalogEntry("spotify"); e != nil {
		t.Fatalf("must not load live/in-tree without env: %#v", e)
	}
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Fatalf("wrote home: %v", ents)
	}
}
