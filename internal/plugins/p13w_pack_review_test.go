package plugins

import (
	"strings"
	"testing"
)

func TestSourceToRepoSubdirParity(t *testing.T) {
	repo, sub := SourceToRepoSubdir("https://github.com/org/my-plugin.git#plugins/foo")
	if repo != "org/my-plugin" || sub != "plugins/foo" {
		t.Fatalf("%q %q", repo, sub)
	}
	repo, sub = SourceToRepoSubdir("https://github.com/org/my-plugin")
	if repo != "org/my-plugin" || sub != "" {
		t.Fatalf("%q %q", repo, sub)
	}
	repo, sub = SourceToRepoSubdir("git@host:path/repo.git#x")
	if repo != "git@host:path/repo.git" || sub != "x" {
		t.Fatalf("%q %q", repo, sub)
	}
	repo, sub = SourceToRepoSubdir("")
	if repo != "" || sub != "" {
		t.Fatal("empty")
	}
}

func TestResolvePackPluginsFixtureCatalog(t *testing.T) {
	sha := "cccccccccccccccccccccccccccccccccccccccc"
	pack, err := ParsePack("name: p\nplugins:\n  - repo: o/r\n    ref: "+sha+"\n  - name: cat-plug\n    ref: "+sha+"\n  - name: missing\n    ref: "+sha+"\n", "t")
	if err != nil {
		t.Fatal(err)
	}
	resolved := ResolvePackPlugins(pack, map[string]CatalogPackMatch{
		"cat-plug": {Name: "cat-plug", InstallIdentifier: "owner/cat", Capabilities: []string{"tool_a"}},
	})
	if len(resolved) != 3 {
		t.Fatalf("%d", len(resolved))
	}
	if resolved[0].Identifier != "o/r" || resolved[0].ResolveError != "" {
		t.Fatalf("%+v", resolved[0])
	}
	if resolved[1].Identifier != "owner/cat" || resolved[1].IndexCapabilities[0] != "tool_a" {
		t.Fatalf("%+v", resolved[1])
	}
	if resolved[2].ResolveError != "not found in the plugin catalog" {
		t.Fatalf("%+v", resolved[2])
	}
	noCat := ResolvePackPlugins(pack, nil)
	if !strings.Contains(noCat[1].ResolveError, "plugin catalog unavailable") {
		t.Fatalf("%+v", noCat[1])
	}
}

func TestPackReviewLinesTypography(t *testing.T) {
	sha := "dddddddddddddddddddddddddddddddddddddddd"
	pack, err := ParsePack("name: DemoPack\nversion: \"1.2\"\nauthor: Ada\ndescription: hello\n"+
		"plugins:\n  - name: demo\n    ref: "+sha+"\n"+
		"config:\n  demo:\n    endpoint: https://example.invalid\n"+
		"skills: [sk1]\n", "t")
	if err != nil {
		t.Fatal(err)
	}
	resolved := ResolvePackPlugins(pack, map[string]CatalogPackMatch{
		"demo": {InstallIdentifier: "o/demo", Capabilities: []string{"hook_x"}},
	})
	lines := PackReviewLines(pack, resolved)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"DemoPack v1.2 — by Ada",
		"hello",
		"demo | o/demo | dddddddddddd | hook_x",
		"Config seeds (plugins.entries.<id>, non-secret):",
		`  demo.endpoint = "https://example.invalid"`,
		"Pack lists skills (NOT auto-installed yet): sk1",
		"hermes skills install",
		"a pack never bulk-grants",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in:\n%s", want, joined)
		}
	}
}

func TestPackProvenanceExportEntry(t *testing.T) {
	sha := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	entry, warn := PackProvenanceExportEntry("p1", "https://github.com/o/r.git#sub", sha)
	if warn != "" || entry["repo"] != "o/r" || entry["subdir"] != "sub" || entry["ref"] != sha {
		t.Fatalf("%v %q", entry, warn)
	}
	_, warn = PackProvenanceExportEntry("local", "", "")
	if !strings.Contains(warn, "no Git provenance") {
		t.Fatalf("%q", warn)
	}
	pre := FormatPackExportWarnings([]string{warn})
	if !strings.HasPrefix(pre, "# WARNING (not exported): ") {
		t.Fatalf("%q", pre)
	}
}
