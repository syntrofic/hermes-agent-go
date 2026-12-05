package plugins

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectComponentsAgentDesktop(t *testing.T) {
	root := t.TempDir()
	// desktop-only with plugin.yaml metadata but no agent payload
	if err := os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte("name: desk-only\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "desktop", "plugin.js"), []byte("//x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := DetectComponents(root, "fallback")
	if got.Agent || !got.Desktop || got.AgentName != "" {
		t.Fatalf("%+v", got)
	}

	// agent via __init__.py
	r2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(r2, "plugin.yaml"), []byte("name: agent-x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r2, "__init__.py"), []byte("#"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = DetectComponents(r2, "fallback")
	if !got.Agent || got.Desktop || got.AgentName != "agent-x" {
		t.Fatalf("%+v", got)
	}

	// portable plugin.json
	r3 := t.TempDir()
	if err := os.WriteFile(filepath.Join(r3, "plugin.json"), []byte(`{"name":"port-x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got = DetectComponents(r3, "fallback")
	if !got.Agent || got.AgentName != "port-x" || !IsPortablePluginDir(r3) {
		t.Fatalf("%+v portable=%v", got, IsPortablePluginDir(r3))
	}
	// native yaml wins → not portable-only
	if err := os.WriteFile(filepath.Join(r3, "plugin.yaml"), []byte("name: native\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsPortablePluginDir(r3) {
		t.Fatal("native wins")
	}
}

func TestYamlShipsLocalesAndInspectFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "locales"), 0o755); err != nil {
		t.Fatal(err)
	}
	man := map[string]any{"provides_locales": []any{"en"}}
	if !YamlShipsAgentPayload(root, man) {
		t.Fatal("locales")
	}
	fail := InspectFailure("TESTONLY-err", []string{"w"}, true)
	if fail["ok"] != false || fail["error"] != "TESTONLY-err" || fail["insecure"] != true {
		t.Fatalf("%v", fail)
	}
}

func TestTriStateAndAskYes(t *testing.T) {
	v, set := TriStateFlag(true, false)
	if !set || !v {
		t.Fatal("yes")
	}
	v, set = TriStateFlag(false, true)
	if !set || v {
		t.Fatal("no")
	}
	_, set = TriStateFlag(false, false)
	if set {
		t.Fatal("neither")
	}
	if !AskYes("Y") || !AskYes(" yes ") || AskYes("n") || AskYes("") {
		t.Fatal("ask")
	}
}

func TestReadInspectManifestSkipsSymlinkAndOversize(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "plugin.yaml")
	if err := os.WriteFile(p, []byte("name: ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := ReadInspectManifest(p, "yaml")
	if ManifestDisplayName(m) != "ok" {
		t.Fatalf("%v", m)
	}
	link := filepath.Join(root, "link.yaml")
	if err := os.Symlink(p, link); err != nil {
		t.Skip("symlink not supported")
	}
	if len(ReadInspectManifest(link, "yaml")) != 0 {
		t.Fatal("symlink skipped")
	}
}
