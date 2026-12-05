package server

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestSchemaMemoryASTFallbackTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	altHome := seedFixtureProfile(t, fixtureProfileName)
	writeFixtureSchemaConfig(t, altHome) // keeps existing tts/memory fixtures

	// Official long-docstring provider: first 8KB has no contract tokens; AST
	// fallback on the full module must still discover it.
	longdoc := filepath.Join(altHome, "plugins", "testonly-longdoc")
	if !withinRoot(altHome, longdoc) {
		t.Fatal("fixture path escaped the profile home")
	}
	if err := os.MkdirAll(longdoc, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := `"""` + strings.Repeat("Plain prose about storage.\n", 400) + `"""
from agent.memory_provider import MemoryProvider

class Provider(MemoryProvider):
    pass
`
	if err := os.WriteFile(filepath.Join(longdoc, "__init__.py"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	// After an 8KB miss, AST fallback ignores comment/docstring mentions.
	fake := filepath.Join(altHome, "plugins", "testonly-comment")
	if err := os.MkdirAll(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	fakeSrc := `"""` + strings.Repeat("Plain prose about storage.\n", 400) + `"""
# class Provider(MemoryProvider):
# register_memory_provider(x)
pass
`
	if err := os.WriteFile(filepath.Join(fake, "__init__.py"), []byte(fakeSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != 200 {
		t.Fatalf("schema typography %d", code)
	}
	root, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := root.(*pyval.Map).Get("fields")
	mem := fieldOptions(t, fields.(*pyval.Map), "memory.provider")
	if !containsString(mem, "testonly-longdoc") {
		t.Fatalf("AST fallback typography missing longdoc: %v", mem)
	}
	if containsString(mem, "testonly-comment") {
		t.Fatalf("comment-only mention must not invent a provider: %v", mem)
	}
	// Prior P10z fixtures still overlay.
	if !containsString(mem, "testonly-diskmem") || !containsString(mem, "testonly-mem") {
		t.Fatalf("P10z memory overlay typography drifted: %v", mem)
	}
}

func TestSchemaProjectMemoryPluginTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	altHome := seedFixtureProfile(t, fixtureProfileName)
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), []byte("memory:\n  provider: \"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	proj := t.TempDir()
	plugin := filepath.Join(proj, ".hermes", "plugins", "testonly-projectmem")
	if err := os.MkdirAll(plugin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "__init__.py"), []byte(
		"class Provider(MemoryProvider):\n    pass\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)

	// Without opt-in, a cwd project plugin must not appear (official).
	t.Setenv("HERMES_ENABLE_PROJECT_PLUGINS", "")
	code, body := get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != 200 {
		t.Fatalf("schema typography %d", code)
	}
	mem := schemaMemoryOptions(t, body)
	if containsString(mem, "testonly-projectmem") {
		t.Fatal("project plugin without opt-in must stay hidden")
	}

	// Falsy values stay off (GHSA / official TRUTHY_STRINGS).
	for _, v := range []string{"0", "false", "no", "off"} {
		t.Setenv("HERMES_ENABLE_PROJECT_PLUGINS", v)
		code, body = get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
		if code != 200 {
			t.Fatalf("schema typography %d", code)
		}
		mem = schemaMemoryOptions(t, body)
		if containsString(mem, "testonly-projectmem") {
			t.Fatalf("falsy %q must not enable project plugins", v)
		}
	}

	t.Setenv("HERMES_ENABLE_PROJECT_PLUGINS", "1")
	code, body = get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != 200 {
		t.Fatalf("schema typography %d", code)
	}
	mem = schemaMemoryOptions(t, body)
	if !containsString(mem, "testonly-projectmem") {
		t.Fatalf("opted-in project plugin typography: %v", mem)
	}

	// With project plugins disabled again, process-home schema stays the frozen snapshot.
	t.Setenv("HERMES_ENABLE_PROJECT_PLUGINS", "")
	code, body = get(t, base+"/api/config/schema", nil)
	if code != 200 {
		t.Fatalf("process schema %d", code)
	}
	if !bytes.Equal(body, officialConfigSchemaJSON) {
		t.Fatal("P10o frozen schema typography drifted")
	}
}

func TestSchemaTerminalBackendSkipsUnsafeDiscover(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	altHome := seedFixtureProfile(t, fixtureProfileName)
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A fake plugin dir must NOT change terminal.backend without a safe registry.
	plugin := filepath.Join(altHome, "plugins", "testonly-tbenv")
	if err := os.MkdirAll(plugin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "__init__.py"), []byte(
		"def register(ctx):\n    ctx.register_terminal_environment_provider(X())\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != 200 {
		t.Fatalf("schema typography %d", code)
	}
	root, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := root.(*pyval.Map).Get("fields")
	officialFields, _, err := loadOfficialSchemaFields()
	if err != nil {
		t.Fatal(err)
	}
	tb := fieldOptions(t, fields.(*pyval.Map), "terminal.backend")
	if !stringListEqual(tb, schemaSelectOptions(officialFields, "terminal.backend")) {
		t.Fatalf("terminal.backend must stay frozen without safe discover: %v", tb)
	}
}

func schemaMemoryOptions(t *testing.T, body []byte) []string {
	t.Helper()
	root, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := root.(*pyval.Map).Get("fields")
	return fieldOptions(t, fields.(*pyval.Map), "memory.provider")
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
