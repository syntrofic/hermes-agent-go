package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeValidatePlugin(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestValidateMissingDir(t *testing.T) {
	rep := plugins.ValidatePluginDir(filepath.Join(t.TempDir(), "nope"))
	if rep.OK() || rep.ExitCode() != 1 {
		t.Fatalf("want fail: %#v", rep)
	}
	if !strings.Contains(rep.Checks[0].Detail, "is not a directory") {
		t.Fatalf("%#v", rep.Checks[0])
	}
}

func TestValidateManifestFieldsAndLoadable(t *testing.T) {
	dir := writeValidatePlugin(t, filepath.Join(t.TempDir(), "testonly-ok"),
		"name: testonly-ok\nversion: \"1.0.0\"\ndescription: TESTONLY fixture\n")
	// no __init__.py → loadable fail
	rep := plugins.ValidatePluginDir(dir)
	if rep.OK() {
		t.Fatalf("loadable should fail without entry: %s", plugins.FormatValidate(rep))
	}
	var sawFields, sawLoadable bool
	for _, c := range rep.Checks {
		if c.Name == "manifest fields" && c.OK {
			sawFields = true
		}
		if c.Name == "loadable" && !c.OK {
			sawLoadable = true
		}
	}
	if !sawFields || !sawLoadable {
		t.Fatalf("fields/loadable: %s", plugins.FormatValidate(rep))
	}

	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("# TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep = plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("want pass: %s", plugins.FormatValidate(rep))
	}
	out := plugins.FormatValidate(rep)
	if !strings.Contains(out, "✓ manifest") || !strings.Contains(out, "Validation passed.") {
		t.Fatalf("typography: %q", out)
	}
	if !strings.Contains(out, "Isolation —") {
		t.Fatalf("isolation line: %q", out)
	}
	if strings.Contains(strings.ToLower(out), "password") || strings.Contains(out, "sk-") {
		t.Fatalf("must not leak secrets")
	}
}

func TestValidateMissingFields(t *testing.T) {
	dir := writeValidatePlugin(t, filepath.Join(t.TempDir(), "testonly-bad"), "name: testonly-bad\n")
	rep := plugins.ValidatePluginDir(dir)
	if rep.OK() {
		t.Fatal("want fail")
	}
	found := false
	for _, c := range rep.Checks {
		if c.Name == "manifest fields" && !c.OK && strings.Contains(c.Detail, "version") {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s", plugins.FormatValidate(rep))
	}
}

func TestValidateRequiresHermesStrict(t *testing.T) {
	dir := writeValidatePlugin(t, filepath.Join(t.TempDir(), "testonly-req"),
		"name: testonly-req\nversion: \"1\"\ndescription: x\nrequires_hermes: \">=not-a-version\"\n")
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(""), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, c := range rep.Checks {
		if c.Name == "requires_hermes" && !c.OK {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s", plugins.FormatValidate(rep))
	}
}

func TestValidateConfigSchemaAndEnv(t *testing.T) {
	dir := writeValidatePlugin(t, filepath.Join(t.TempDir(), "testonly-cfg"),
		"name: testonly-cfg\nversion: \"1\"\ndescription: x\n"+
			"config_schema:\n  key:\n    type: notatype\n"+
			"requires_env:\n  - bad-name\n")
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(""), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	var cfg, env bool
	for _, c := range rep.Checks {
		if c.Name == "config schema" && !c.OK {
			cfg = true
		}
		if c.Name == "requires_env" && !c.OK {
			env = true
		}
	}
	if !cfg || !env {
		t.Fatalf("%s", plugins.FormatValidate(rep))
	}
}

func TestValidateJSONEnvelope(t *testing.T) {
	dir := writeValidatePlugin(t, filepath.Join(t.TempDir(), "testonly-json"),
		"name: testonly-json\nversion: \"1\"\ndescription: x\n")
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(""), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	raw := plugins.FormatValidateJSON(rep)
	var env map[string]any
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatal(err)
	}
	if env["ok"] != true {
		t.Fatalf("%v", env)
	}
	if _, ok := env["checks"].([]any); !ok {
		t.Fatalf("checks: %T", env["checks"])
	}
	iso, _ := env["isolation"].(map[string]any)
	if iso == nil || iso["verdict"] == nil {
		t.Fatalf("isolation: %v", env["isolation"])
	}
}

func TestValidateSymlinkDirRefused(t *testing.T) {
	real := t.TempDir()
	_ = os.WriteFile(filepath.Join(real, "plugin.yaml"), []byte("name: x\nversion: \"1\"\ndescription: y\n"), 0o644)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	rep := plugins.ValidatePluginDir(link)
	if rep.OK() {
		t.Fatalf("symlink dir must be refused")
	}
}

func TestValidateDoesNotWrite(t *testing.T) {
	dir := writeValidatePlugin(t, filepath.Join(t.TempDir(), "testonly-ro"),
		"name: testonly-ro\nversion: \"1\"\ndescription: x\n")
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(""), 0o644)
	before, _ := os.ReadDir(dir)
	_ = plugins.ValidatePluginDir(dir)
	after, _ := os.ReadDir(dir)
	if len(after) != len(before) {
		t.Fatalf("validate must not create files")
	}
}
