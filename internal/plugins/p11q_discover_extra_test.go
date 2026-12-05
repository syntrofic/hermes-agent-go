package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeBundledPlugin(t *testing.T, bundled, name, yamlBody string) string {
	t.Helper()
	dir := filepath.Join(bundled, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDiscoverAllBundledFixture(t *testing.T) {
	home := t.TempDir()
	bundled := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", bundled)
	writeBundledPlugin(t, bundled, "testonly-bundled", "name: testonly-bundled\nversion: \"9\"\nkind: platform\n")
	// Skipped category must not appear.
	writeBundledPlugin(t, filepath.Join(bundled, "memory"), "hidden", "name: testonly-hidden-mem\nversion: \"1\"\n")

	got := plugins.DiscoverAll(home)
	if len(got) != 1 || got[0].Name != "testonly-bundled" || got[0].Source != "bundled" {
		t.Fatalf("%#v", got)
	}
	if u := plugins.DiscoverUser(home); len(u) != 0 {
		t.Fatalf("user layer must stay empty: %#v", u)
	}
}

func TestDiscoverAllBundledSkipAndUserOverride(t *testing.T) {
	home := t.TempDir()
	bundled := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", bundled)
	writeBundledPlugin(t, bundled, "testonly-shared", "name: testonly-shared\nversion: \"1\"\nkind: backend\n")
	userDir := filepath.Join(home, "plugins", "testonly-shared")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "plugin.yaml"), []byte(
		"name: testonly-shared\nversion: \"2\"\ndescription: user wins\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := plugins.DiscoverAll(home)
	if len(got) != 1 {
		t.Fatalf("%#v", got)
	}
	if got[0].Source != "user" || got[0].Version != "2" {
		t.Fatalf("user must override bundled key: %#v", got[0])
	}
}

func TestDiscoverAllEntryPointFixture(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	site := t.TempDir()
	t.Setenv("PYTHONPATH", site)
	t.Setenv("VIRTUAL_ENV", "")
	dist := filepath.Join(site, "testonly_epplug-0.4.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte(
		"Metadata-Version: 2.1\nName: testonly-epplug\nVersion: 0.4.2\nSummary: TESTONLY entrypoint plugin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "entry_points.txt"), []byte(
		"[hermes_agent.plugins]\n"+
			"testonly-epplug = testonly_epplug.mod:register\n"+
			"[hermes_agent.memory_providers]\n"+
			"testonly-other = other.mod:Provider\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := plugins.DiscoverAll(home)
	if len(got) != 1 {
		t.Fatalf("%#v", got)
	}
	e := got[0]
	if e.Source != "entrypoint" || e.Name != "testonly-epplug" || e.Key != "testonly-epplug" {
		t.Fatalf("%#v", e)
	}
	if e.Version != "0.4.2" || e.Description != "TESTONLY entrypoint plugin" {
		t.Fatalf("%#v", e)
	}
	if e.Dir != "testonly_epplug.mod:register" {
		t.Fatalf("path slot %#v", e.Dir)
	}
	if plugins.IsPluginDir(e.Dir) {
		t.Fatal("entrypoint path slot must not look like a plugin dir")
	}
}

func TestDiscoverAllEntryPointDoesNotDisplaceDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	userDir := filepath.Join(home, "plugins", "testonly-epplug")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "plugin.yaml"), []byte(
		"name: testonly-epplug\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	site := t.TempDir()
	t.Setenv("PYTHONPATH", site)
	dist := filepath.Join(site, "testonly_epplug-9.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "entry_points.txt"), []byte(
		"[hermes_agent.plugins]\ntestonly-epplug = pkg:register\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := plugins.DiscoverAll(home)
	if len(got) != 1 || got[0].Source != "user" || got[0].Version != "1" {
		t.Fatalf("directory must win: %#v", got)
	}
}

func TestDiscoverEntryPointSymlinkEscapeRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	site := t.TempDir()
	outside := t.TempDir()
	t.Setenv("PYTHONPATH", site)
	escapeDist := filepath.Join(outside, "escape-0.1.dist-info")
	if err := os.MkdirAll(escapeDist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(escapeDist, "entry_points.txt"), []byte(
		"[hermes_agent.plugins]\ntestonly-escape = escape_pkg:register\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(site, "escape-0.1.dist-info")
	if err := os.Symlink(escapeDist, link); err != nil {
		t.Fatal(err)
	}
	got := plugins.DiscoverAll(home)
	for _, e := range got {
		if e.Name == "testonly-escape" {
			t.Fatal("symlink-escaped dist-info must not invent entrypoint plugins")
		}
	}
}

func TestBundledDefaultOnKinds(t *testing.T) {
	home := t.TempDir()
	bundled := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", bundled)
	writeBundledPlugin(t, bundled, "testonly-plat", "name: testonly-plat\nversion: \"1\"\nkind: platform\n")
	writeBundledPlugin(t, bundled, "testonly-alone", "name: testonly-alone\nversion: \"1\"\nkind: standalone\n")
	got := plugins.DiscoverAll(home)
	by := map[string]plugins.Entry{}
	for _, e := range got {
		by[e.Name] = e
	}
	root := plugins.UserPluginsDir(home)
	if plugins.Status(by["testonly-plat"], nil, nil, nil, root) != "enabled" {
		t.Fatalf("bundled platform default-on: %#v", by["testonly-plat"])
	}
	if plugins.Status(by["testonly-alone"], nil, nil, nil, root) != "not enabled" {
		t.Fatalf("bundled standalone opt-in: %#v", by["testonly-alone"])
	}
}

func TestFindUserResolvesBundledAndEntryPoint(t *testing.T) {
	home := t.TempDir()
	bundled := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", bundled)
	writeBundledPlugin(t, bundled, "testonly-show-b", "name: testonly-show-b\nversion: \"1\"\nkind: backend\n")
	site := t.TempDir()
	t.Setenv("PYTHONPATH", site)
	dist := filepath.Join(site, "testonly_show_ep-1.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "entry_points.txt"), []byte(
		"[hermes_agent.plugins]\ntestonly-show-ep = pkg:register\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := plugins.FindUser(home, "testonly-show-b"); e == nil || e.Source != "bundled" {
		t.Fatalf("%#v", e)
	}
	if e := plugins.FindUser(home, "testonly-show-ep"); e == nil || e.Source != "entrypoint" {
		t.Fatalf("%#v", e)
	}
}

func TestFilterNoBundledDropsBundledOnly(t *testing.T) {
	home := t.TempDir()
	bundled := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", bundled)
	writeBundledPlugin(t, bundled, "testonly-b", "name: testonly-b\nversion: \"1\"\nkind: platform\n")
	userDir := filepath.Join(home, "plugins", "testonly-u")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "plugin.yaml"), []byte("name: testonly-u\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	all := plugins.DiscoverAll(home)
	filtered := plugins.Filter(all, plugins.ListOpts{NoBundled: true}, nil, nil, nil, plugins.UserPluginsDir(home))
	if len(filtered) != 1 || filtered[0].Name != "testonly-u" {
		t.Fatalf("%#v", filtered)
	}
	plain := plugins.Format(all, plugins.ListOpts{Plain: true, NoBundled: true}, nil, nil, nil, plugins.UserPluginsDir(home), nil)
	if strings.Contains(plain, "testonly-b") || !strings.Contains(plain, "testonly-u") {
		t.Fatalf("%q", plain)
	}
}
