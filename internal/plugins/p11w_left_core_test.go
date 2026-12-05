package plugins_test

import (
	"os"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLegacyPluginAliasAndKeys(t *testing.T) {
	if got := plugins.LegacyPluginAlias("observability/langfuse"); got != "langfuse" {
		t.Fatalf("alias %q", got)
	}
	if got := plugins.LegacyPluginAlias("yuanbao-platform"); got != "yuanbao" {
		t.Fatalf("platform name alias %q", got)
	}
	if got := plugins.LegacyPluginAlias("TESTONLY-unknown"); got != "" {
		t.Fatalf("want empty, got %q", got)
	}
	keys := plugins.LegacyPluginKeys("langfuse")
	if len(keys) != 1 || keys[0] != "observability/langfuse" {
		t.Fatalf("%v", keys)
	}
	keys = plugins.LegacyPluginKeys("wecom")
	want := map[string]bool{"platforms/wecom": true, "wecom-platform": true}
	if len(keys) != 2 {
		t.Fatalf("%v", keys)
	}
	for _, k := range keys {
		if !want[k] {
			t.Fatalf("unexpected %q in %v", k, keys)
		}
	}
}

func TestFindUserLegacyAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	writeUserPlugin(t, home, "langfuse", "name: langfuse\nversion: \"1\"\ndescription: TESTONLY langfuse fixture\n")
	got := plugins.FindUser(home, "observability/langfuse")
	if got == nil || got.Name != "langfuse" {
		t.Fatalf("%#v", got)
	}
	// Direct catalog name still works.
	got = plugins.FindUser(home, "langfuse")
	if got == nil || got.Name != "langfuse" {
		t.Fatalf("%#v", got)
	}
}

func TestFindUserCatalogInstallName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	writeUserPlugin(t, home, "memory-wiki", "name: memory-wiki\nversion: \"1\"\n")
	writeInstallMetadata(t, home, `{
  "memory-wiki": {
    "catalog": {
      "name": "hermes-memory-wiki",
      "repo": "https://example.invalid/TESTONLY/memory-wiki.git",
      "tier": "community",
      "sha": "dddddddddddddddddddddddddddddddddddddddd"
    }
  }
}`)
	got := plugins.FindUser(home, "hermes-memory-wiki")
	if got == nil || got.Name != "memory-wiki" || got.Key != "memory-wiki" {
		t.Fatalf("%#v", got)
	}
}

func TestFindUserCatalogNameAmbiguousRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	writeUserPlugin(t, home, "a", "name: a\nversion: \"1\"\n")
	writeUserPlugin(t, home, "b", "name: b\nversion: \"1\"\n")
	writeInstallMetadata(t, home, `{
  "a": {"catalog": {"name": "TESTONLY-shared", "tier": "community", "sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
  "b": {"catalog": {"name": "TESTONLY-shared", "tier": "community", "sha": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}
}`)
	if got := plugins.FindUser(home, "TESTONLY-shared"); got != nil {
		t.Fatalf("ambiguous must be nil, got %#v", got)
	}
}

func TestIdentityIncludesLegacyKeys(t *testing.T) {
	id := plugins.Identity("langfuse", "langfuse")
	if _, ok := id["observability/langfuse"]; !ok {
		t.Fatalf("%v", id)
	}
	if _, ok := id["langfuse"]; !ok {
		t.Fatalf("%v", id)
	}
}

func TestStatusHonorsLegacyEnabledAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	dir := writeUserPlugin(t, home, "langfuse", "name: langfuse\nversion: \"1\"\n")
	e := plugins.Entry{Name: "langfuse", Key: "langfuse", Source: "user", Dir: dir, Version: "1"}
	enabled := map[string]struct{}{"observability/langfuse": {}}
	root := plugins.UserPluginsDir(home)
	if got := plugins.Status(e, enabled, nil, nil, root); got != "enabled" {
		t.Fatalf("status %q", got)
	}
}

func TestFindUserDoesNotWriteMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	writeUserPlugin(t, home, "TESTONLY-nowrite", "name: TESTONLY-nowrite\nversion: \"1\"\n")
	_ = plugins.FindUser(home, "TESTONLY-nowrite")
	_ = plugins.FindUser(home, "hermes-missing-catalog")
	if _, err := os.Stat(plugins.InstallMetadataPath(home)); !os.IsNotExist(err) {
		t.Fatalf("must not create metadata: %v", err)
	}
}

func TestFindUserNoRealHermesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	if got := plugins.FindUser(home, "observability/langfuse"); got != nil {
		t.Fatalf("empty home must miss: %#v", got)
	}
}
