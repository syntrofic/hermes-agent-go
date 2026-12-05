package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func collisionCheck(rep *plugins.ValidationReport) (ok bool, detail string, found bool) {
	for _, c := range rep.Checks {
		if c.Name == "built-in tool collisions" {
			return c.OK, c.Detail, true
		}
	}
	return false, "", false
}

func writeManifestPlugin(t *testing.T, name, yamlBody, initPy string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if initPy != "" {
		if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(initPy), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestBuiltinCollisionNoTools(t *testing.T) {
	dir := writeManifestPlugin(t, "testonly-nocollide",
		"name: testonly-nocollide\nversion: \"1.0.0\"\ndescription: TESTONLY\n",
		"def register(ctx):\n    pass\n")
	ok, detail, found := collisionCheck(plugins.ValidatePluginDir(dir))
	if !found || !ok || detail != "no tools to check" {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestBuiltinCollisionTerminalFails(t *testing.T) {
	dir := writeManifestPlugin(t, "testonly-term-collide",
		"name: testonly-term-collide\nversion: \"1.0.0\"\ndescription: TESTONLY\nprovides_tools:\n  - terminal\n",
		"def register(ctx):\n    pass\n")
	ok, detail, found := collisionCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "terminal") || !strings.Contains(detail, "built-in") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestBuiltinCollisionCustomToolClean(t *testing.T) {
	dir := writeManifestPlugin(t, "testonly-custom-tool",
		"name: testonly-custom-tool\nversion: \"1.0.0\"\ndescription: TESTONLY\nprovides_tools:\n  - testonly_unique_tool\n",
		"def register(ctx):\n    pass\n")
	ok, detail, found := collisionCheck(plugins.ValidatePluginDir(dir))
	if !found || !ok || detail != "no collisions" {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestPlatformHandoverDiscordExtrasOK(t *testing.T) {
	dir := writeManifestPlugin(t, "discord",
		"name: discord\nversion: \"1.0.0\"\ndescription: TESTONLY\nkind: platform\nprovides_tools:\n  - discord\n  - discord_admin\n",
		"def register(ctx):\n    pass\n")
	ok, detail, found := collisionCheck(plugins.ValidatePluginDir(dir))
	if !found || !ok || !strings.Contains(detail, "discord") || !strings.Contains(detail, "bundled platform") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestPlatformHandoverForeignTerminalFails(t *testing.T) {
	dir := writeManifestPlugin(t, "discord",
		"name: discord\nversion: \"1.0.0\"\ndescription: TESTONLY\nkind: platform\nprovides_tools:\n  - discord\n  - discord_admin\n  - terminal\n",
		"def register(ctx):\n    pass\n")
	ok, detail, found := collisionCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "terminal") || strings.Contains(detail, "discord_admin") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestNonPlatformDeclaringDiscordAdminCollides(t *testing.T) {
	dir := writeManifestPlugin(t, "testonly-not-platform",
		"name: discord\nversion: \"1.0.0\"\ndescription: TESTONLY\nprovides_tools:\n  - discord_admin\n",
		"def register(ctx):\n    pass\n")
	ok, detail, found := collisionCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "discord_admin") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestOtherPlatformDeclaringDiscordAdminCollides(t *testing.T) {
	dir := writeManifestPlugin(t, "telegram",
		"name: telegram\nversion: \"1.0.0\"\ndescription: TESTONLY\nkind: platform\nprovides_tools:\n  - discord_admin\n",
		"def register(ctx):\n    pass\n")
	ok, detail, found := collisionCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "discord_admin") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestPortableValidateRunsSecurityScan(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-portable")
	_ = os.MkdirAll(dir, 0o755)
	body, _ := json.Marshal(map[string]any{
		"name":        "testonly-portable",
		"version":     "1.0.0",
		"description": "TESTONLY",
	})
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.ValidatePluginDir(dir)
	var hasPortable, hasSecurity bool
	for _, c := range rep.Checks {
		if c.Name == "portable manifest" && c.OK {
			hasPortable = true
		}
		if c.Name == "security scan" {
			hasSecurity = true
		}
	}
	if !hasPortable || !hasSecurity {
		t.Fatalf("portable+security missing: %+v", rep.Checks)
	}
}

func TestBuiltinCollisionNoSecretEcho(t *testing.T) {
	dir := writeManifestPlugin(t, "testonly-collide-sec",
		"name: testonly-collide-sec\nversion: \"1.0.0\"\ndescription: TESTONLY\nprovides_tools:\n  - terminal\n",
		"def register(ctx):\n    secret = 'TESTONLY-not-a-real-secret'\n")
	out := plugins.FormatValidate(plugins.ValidatePluginDir(dir))
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatalf("must not echo fixture secret")
	}
}
