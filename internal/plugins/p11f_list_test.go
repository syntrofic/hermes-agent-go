package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func writePlugin(t *testing.T, home, dirName, yamlBody string) string {
	t.Helper()
	dir := filepath.Join(home, "plugins", dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDiscoverUserEmpty(t *testing.T) {
	home := t.TempDir()
	if got := plugins.DiscoverUser(home); len(got) != 0 {
		t.Fatalf("want empty, got %#v", got)
	}
}

func TestDiscoverUserYAMLAndJSON(t *testing.T) {
	home := t.TempDir()
	writePlugin(t, home, "testonly-alpha", "name: testonly-alpha\nversion: \"1.2.3\"\ndescription: Alpha fixture\n")
	jdir := filepath.Join(home, "plugins", "testonly-json")
	if err := os.MkdirAll(jdir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"testonly-json","version":"0.1.0","description":"JSON fixture"}`
	if err := os.WriteFile(filepath.Join(jdir, "plugin.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := plugins.DiscoverUser(home)
	if len(got) != 2 {
		t.Fatalf("want 2, got %#v", got)
	}
	by := map[string]plugins.Entry{}
	for _, e := range got {
		by[e.Name] = e
	}
	if by["testonly-alpha"].Version != "1.2.3" || by["testonly-alpha"].Source != "user" {
		t.Fatalf("alpha %#v", by["testonly-alpha"])
	}
	if by["testonly-json"].Description != "JSON fixture" {
		t.Fatalf("json %#v", by["testonly-json"])
	}
}

func TestDiscoverUserSymlinkEscapeRefused(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "plugin.yaml"), []byte("name: evil\nversion: \"9\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginsDir := filepath.Join(home, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(pluginsDir, "testonly-escape")); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, home, "testonly-ok", "name: testonly-ok\nversion: \"1\"\n")
	got := plugins.DiscoverUser(home)
	if len(got) != 1 || got[0].Name != "testonly-ok" {
		t.Fatalf("escape should be refused, got %#v", got)
	}
}

func TestDiscoverUserNestedCategory(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "plugins", "web", "testonly-nested")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: nested-name\nversion: \"2\"\ndescription: Nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := plugins.DiscoverUser(home)
	if len(got) != 1 || got[0].Key != "web/testonly-nested" || got[0].Name != "nested-name" {
		t.Fatalf("nested %#v", got)
	}
}

func TestFormatEmptyInstalled(t *testing.T) {
	out := plugins.Format(nil, plugins.ListOpts{JSON: true}, nil, nil, nil, "", nil)
	if out != plugins.FormatEmptyInstalled {
		t.Fatalf("%q", out)
	}
}

func TestFormatJSONPlainAndEnabled(t *testing.T) {
	home := t.TempDir()
	writePlugin(t, home, "testonly-on", "name: testonly-on\nversion: \"1.0.0\"\ndescription: On\n")
	writePlugin(t, home, "testonly-off", "name: testonly-off\nversion: \"2.0.0\"\ndescription: Off\n")
	root := plugins.UserPluginsDir(home)
	all := plugins.DiscoverUser(home)
	enabled := map[string]struct{}{"testonly-on": {}}
	disabled := map[string]struct{}{}
	active := map[string]struct{}{}

	jsonOut := plugins.Format(all, plugins.ListOpts{JSON: true, NoBundled: true}, enabled, disabled, active, root, nil)
	var rows []plugins.Row
	if err := json.Unmarshal([]byte(jsonOut), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows %#v\n%s", rows, jsonOut)
	}
	by := map[string]plugins.Row{}
	for _, r := range rows {
		by[r.Name] = r
	}
	if by["testonly-on"].Status != "enabled" || by["testonly-off"].Status != "not enabled" {
		t.Fatalf("status %#v", by)
	}
	if by["testonly-on"].Removed != "" {
		t.Fatalf("removed should be empty string")
	}

	plain := plugins.Format(all, plugins.ListOpts{Plain: true, Enabled: true, NoBundled: true}, enabled, disabled, active, root, nil)
	if !strings.Contains(plain, "testonly-on") || strings.Contains(plain, "testonly-off") {
		t.Fatalf("plain enabled filter %q", plain)
	}
	if strings.Contains(plain, "On") { // description must not appear in plain
		t.Fatalf("plain leaked description %q", plain)
	}
}

func TestStatusDisabledWins(t *testing.T) {
	home := t.TempDir()
	writePlugin(t, home, "testonly-x", "name: testonly-x\nversion: \"1\"\n")
	e := plugins.DiscoverUser(home)[0]
	st := plugins.Status(e,
		map[string]struct{}{"testonly-x": {}},
		map[string]struct{}{"testonly-x": {}},
		nil,
		plugins.UserPluginsDir(home),
	)
	if st != "disabled" {
		t.Fatalf("got %q", st)
	}
}

func TestDefaultOnModelProvider(t *testing.T) {
	home := t.TempDir()
	writePlugin(t, home, "testonly-mp", "name: testonly-mp\nversion: \"1\"\nkind: model-provider\n")
	e := plugins.DiscoverUser(home)[0]
	st := plugins.Status(e, nil, nil, nil, plugins.UserPluginsDir(home))
	if st != "enabled" {
		t.Fatalf("model-provider default-on got %q", st)
	}
}

func TestNameSetAndActiveFromConfig(t *testing.T) {
	cfg := pyval.NewMap()
	pl := pyval.NewMap()
	pl.Set("enabled", []any{"a", "b"})
	pl.Set("disabled", []any{"c"})
	cfg.Set("plugins", pl)
	mem := pyval.NewMap()
	mem.Set("provider", "testonly-mem")
	cfg.Set("memory", mem)
	en := plugins.NameSet(cfg, "plugins", "enabled")
	if _, ok := en["a"]; !ok {
		t.Fatalf("%v", en)
	}
	act := plugins.ActiveNames(cfg)
	if _, ok := act["testonly-mem"]; !ok {
		t.Fatalf("%v", act)
	}
}

func TestSkippedForeignHarnessDir(t *testing.T) {
	home := t.TempDir()
	bad := filepath.Join(home, "plugins", ".cursor-plugin")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "plugin.yaml"), []byte("name: foreign\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePlugin(t, home, "testonly-ok", "name: testonly-ok\nversion: \"1\"\n")
	got := plugins.DiscoverUser(home)
	if len(got) != 1 || got[0].Name != "testonly-ok" {
		t.Fatalf("%#v", got)
	}
}
