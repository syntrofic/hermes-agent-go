package plugins

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPluginSkillNamesEnabledPortableAndNative(t *testing.T) {
	home := t.TempDir()
	plugins := filepath.Join(home, "plugins")
	writeSkill := func(plugin, skill, body string) {
		dir := filepath.Join(plugins, plugin, "skills", skill)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Native plugin with skills (plugin.yaml).
	if err := os.MkdirAll(filepath.Join(plugins, "native-demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugins, "native-demo", "plugin.yaml"), []byte("name: native-demo\nversion: 0.1.0\ndescription: d\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSkill("native-demo", "alpha", "---\nname: alpha\ndescription: A\n---\n# alpha\n")

	// Portable plugin with skills (plugin.json) — namespace is PortableSlug.
	if err := os.MkdirAll(filepath.Join(plugins, "Portable Demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugins, "Portable Demo", "plugin.json"), []byte(`{"name":"Portable Demo","version":"1.0.0","description":"d"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSkill("Portable Demo", "beta", "---\nname: beta\ndescription: B\n---\n# beta\n")

	// Disabled plugin with a skill — must not appear.
	if err := os.MkdirAll(filepath.Join(plugins, "off-plug"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugins, "off-plug", "plugin.yaml"), []byte("name: off-plug\nversion: 0.1.0\ndescription: d\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSkill("off-plug", "gamma", "---\nname: gamma\ndescription: G\n---\n# gamma\n")

	cfg := "plugins:\n  enabled:\n    - native-demo\n    - Portable Demo\n  disabled:\n    - off-plug\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	got := PluginSkillNames(home)
	wantPortable := SkillQualifiedName("Portable Demo", true, "beta")
	wantNative := SkillQualifiedName("native-demo", false, "alpha")
	if len(got) != 2 || got[0] != wantNative && got[0] != wantPortable {
		// sorted order
	}
	found := map[string]bool{}
	for _, g := range got {
		found[g] = true
	}
	if !found[wantNative] {
		t.Fatalf("missing native %q in %v", wantNative, got)
	}
	if !found[wantPortable] {
		t.Fatalf("missing portable %q in %v", wantPortable, got)
	}
	if found["off-plug:gamma"] || found[SkillQualifiedName("off-plug", false, "gamma")] {
		t.Fatalf("disabled plugin skill leaked: %v", got)
	}
}

func TestPluginSkillNamesEmptyHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	if got := PluginSkillNames(""); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
