package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableSSEDiagnostic(t *testing.T) {
	dir := writePortableMCP(t, "sse", map[string]any{
		"bad": map[string]any{"type": "sse", "url": "http://127.0.0.1:9"},
	}, map[string]any{})
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, w := range rep.Warnings {
		if w == "mcp:bad: portable sse transport is not supported" {
			found = true
		}
	}
	if !found {
		t.Fatalf("SSE diagnostic missing: %v", rep.Warnings)
	}
}

func TestPortableStdioBadCommandDiagnostic(t *testing.T) {
	dir := writePortableMCP(t, "stdio-bad", map[string]any{
		"space": map[string]any{"type": "stdio", "command": "python with space"},
		"ok":    map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{})
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, w := range rep.Warnings {
		if w == "mcp:space: command must contain one executable token" {
			found = true
		}
	}
	if !found {
		t.Fatalf("stdio diagnostic missing: %v", rep.Warnings)
	}
}

func TestPortableStdioBadCommandOrphansDeclaredServer(t *testing.T) {
	dir := writePortableMCP(t, "stdio-orphan", map[string]any{
		"space": map[string]any{"type": "stdio", "command": "python with space"},
	}, map[string]any{
		"space": map[string]any{"requires": map[string]any{"app": false}},
	})
	rep := plugins.ValidatePluginDir(dir)
	if rep.OK() {
		t.Fatal("declared server with failed stdio translate must fail orphan")
	}
	out := plugins.FormatValidate(rep)
	if !strings.Contains(out, "no matching mcp.json server") {
		t.Fatalf("want orphan after stdio reject: %q", out)
	}
}

func writeSkill(t *testing.T, root, dirName, body string) {
	t.Helper()
	d := filepath.Join(root, "skills", dirName)
	_ = os.MkdirAll(d, 0o755)
	if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPortableSkillNameMismatchDiagnostic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills-pkg")
	_ = os.MkdirAll(dir, 0o755)
	plugin, _ := json.Marshal(map[string]any{
		"$schema": pluginSchema,
		"name":    "example-plugin",
	})
	_ = os.WriteFile(filepath.Join(dir, "plugin.json"), plugin, 0o644)
	writeSkill(t, dir, "valid-skill", "---\nname: valid-skill\ndescription: TESTONLY skill\n---\nbody\n")
	writeSkill(t, dir, "wrong-dir", "---\nname: different\ndescription: TESTONLY\n---\nbody\n")
	rep := plugins.ValidatePluginDir(dir)
	want := "skill:wrong-dir: name must match the directory and satisfy Agent Skills constraints"
	found := false
	for _, w := range rep.Warnings {
		if w == want {
			found = true
		}
		if strings.Contains(w, "skill:valid-skill") {
			t.Fatalf("valid skill must not warn: %q", w)
		}
	}
	if !found {
		t.Fatalf("skill diagnostic missing: %v", rep.Warnings)
	}
}

func TestPortableValidSkillNoDiagnostic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills-ok")
	_ = os.MkdirAll(dir, 0o755)
	plugin, _ := json.Marshal(map[string]any{
		"$schema": pluginSchema,
		"name":    "example-plugin",
	})
	_ = os.WriteFile(filepath.Join(dir, "plugin.json"), plugin, 0o644)
	writeSkill(t, dir, "valid-skill", "---\nname: valid-skill\ndescription: TESTONLY skill\n---\nbody\n")
	rep := plugins.ValidatePluginDir(dir)
	for _, w := range rep.Warnings {
		if strings.HasPrefix(w, "skill:") {
			t.Fatalf("unexpected skill warn: %q", w)
		}
	}
}

func TestPortableSkillsNoSecretEcho(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills-sec")
	_ = os.MkdirAll(dir, 0o755)
	plugin, _ := json.Marshal(map[string]any{
		"$schema": pluginSchema,
		"name":    "example-plugin",
	})
	_ = os.WriteFile(filepath.Join(dir, "plugin.json"), plugin, 0o644)
	writeSkill(t, dir, "bad-skill", "---\nname: other\ndescription: TESTONLY-not-a-real-secret\n---\n")
	out := plugins.FormatValidate(plugins.ValidatePluginDir(dir))
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatal("must not echo skill description in warnings")
	}
}
