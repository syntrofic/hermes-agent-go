package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p11fHome(t *testing.T) string {
	t.Helper()
	home := oneshotHome(t)
	t.Setenv("OPENAI_API_KEY", "")
	os.Unsetenv("OPENAI_API_KEY")
	return home
}

func TestPluginsListEmptyTypography(t *testing.T) {
	p11fHome(t)
	code, so, se := run("plugins", "list")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	want := "No plugins installed.\nInstall with: hermes plugins install owner/repo\n"
	if so != want {
		t.Fatalf("stdout %q", so)
	}
	// Official early-return: --json with zero discovery still prints empty message.
	code, so, se = run("plugins", "list", "--json")
	if code != 0 || se != "" || so != want {
		t.Fatalf("--json empty exit %d stderr=%q stdout=%q", code, se, so)
	}
}

func TestPluginsListJSONAndPlain(t *testing.T) {
	home := p11fHome(t)
	dir := filepath.Join(home, "plugins", "testonly-list")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-list\nversion: \"3.1.4\"\ndescription: List fixture\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "plugins:\n  enabled:\n    - testonly-list\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	code, so, se := run("plugins", "list", "--json", "--no-bundled")
	if code != 0 || se != "" {
		t.Fatalf("json exit %d stderr=%q stdout=%q", code, se, so)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(so), &rows); err != nil {
		t.Fatalf("json parse %v\n%s", err, so)
	}
	if len(rows) != 1 {
		t.Fatalf("rows %#v", rows)
	}
	if rows[0]["name"] != "testonly-list" || rows[0]["status"] != "enabled" || rows[0]["version"] != "3.1.4" {
		t.Fatalf("%#v", rows[0])
	}
	if rows[0]["source"] != "user" || rows[0]["description"] != "List fixture" {
		t.Fatalf("%#v", rows[0])
	}

	code, so, se = run("plugins", "ls", "--plain", "--enabled")
	if code != 0 || se != "" {
		t.Fatalf("plain exit %d stderr=%q", code, se)
	}
	if !strings.Contains(so, "enabled") || !strings.Contains(so, "testonly-list") {
		t.Fatalf("plain %q", so)
	}
	if strings.Contains(so, "List fixture") {
		t.Fatalf("plain must omit description: %q", so)
	}
}

func TestPluginsOtherVerbsStayUnimplemented(t *testing.T) {
	p11fHome(t)
	for _, args := range [][]string{
		{"plugins"},
		{"plugins", "install", "TESTONLY/owner-repo"},
		{"plugins", "enable", "testonly-x"},
		{"plugins", "show", "testonly-x"},
	} {
		code, so, se := run(args...)
		if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}
