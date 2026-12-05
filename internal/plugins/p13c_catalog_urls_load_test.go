package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLoadCatalogKeepsGitHubImageAndHTTPSDocs(t *testing.T) {
	dir := t.TempDir()
	img := "https://raw.githubusercontent.com/TESTONLY/repo/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/card.png"
	docs := "https://docs.example.test/TESTONLY"
	body := "name: testonly-media\n" +
		"repo: https://example.invalid/TESTONLY/testonly-media.git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"media fixture\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: community\n" +
		"category: tools\n" +
		"image: \"" + img + "\"\n" +
		"docs_url: \"" + docs + "\"\n" +
		"screenshots:\n" +
		"  - \"" + img + "\"\n" +
		"  - \"https://cdn.example.invalid/TESTONLY.png\"\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-media.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 {
		t.Fatalf("%#v", got)
	}
	e := got[0]
	if e.Image != img || e.DocsURL != docs || len(e.Screenshots) != 1 || e.Screenshots[0] != img {
		t.Fatalf("%#v", e)
	}
	info := plugins.FormatCatalogInfo(e)
	if !strings.Contains(info, "Image:") || !strings.Contains(info, "Docs:") {
		t.Fatalf("info missing media rows: %q", info)
	}
	// Do not require printing the full URL in assertions beyond presence of labels + host class.
	if strings.Contains(info, "cdn.example.invalid") {
		t.Fatal("rejected screenshot must not appear")
	}
}

func TestLoadCatalogDropsNonGitHubImageAndNonHTTPSDocs(t *testing.T) {
	dir := t.TempDir()
	body := "name: testonly-badmedia\n" +
		"repo: https://example.invalid/TESTONLY/testonly-badmedia.git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"bad media\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: community\n" +
		"category: tools\n" +
		"image: \"https://cdn.example.invalid/TESTONLY.png\"\n" +
		"docs_url: \"http://docs.example.test/TESTONLY\"\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-badmedia.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 {
		t.Fatalf("%#v", got)
	}
	if got[0].Image != "" || got[0].DocsURL != "" {
		t.Fatalf("want cleared: %#v", got[0])
	}
	info := plugins.FormatCatalogInfo(got[0])
	if strings.Contains(info, "Image:") || strings.Contains(info, "Docs:") {
		t.Fatalf("cleared fields must omit rows: %q", info)
	}
}
