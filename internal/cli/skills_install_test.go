package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func skillUpdateHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	hh := filepath.Join(dir, ".hermes")
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HERMES_BUNDLED_SKILLS", filepath.Join(dir, "no-bundled"))
	t.Setenv("HERMES_OPTIONAL_SKILLS", filepath.Join(dir, "no-optional"))
	t.Setenv("HERMES_ALLOW_PRIVATE_URLS", "1")
	t.Setenv("HERMES_GITHUB_API_BASE", "http://127.0.0.1:1")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("COLUMNS", "160")
	t.Setenv("NO_COLOR", "1")
	return hh
}

func TestSkillsUpdateAppliesChangesAndKeepsEdits(t *testing.T) {
	hh := skillUpdateHome(t)
	var content atomic.Value
	content.Store("Version one")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/demo/SKILL.md" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, content.Load().(string))
	}))
	defer server.Close()
	raw := server.URL + "/demo/SKILL.md"
	check := func(exit int, needle string, args ...string) {
		t.Helper()
		code, out, stderr := run(append([]string{"skills"}, args...)...)
		if code != exit || !strings.Contains(out, needle) {
			t.Fatalf("%v exit %d: %s\\n%s", args, code, out, stderr)
		}
	}
	check(0, "Installed: stories/demo", "install", raw, "--category", "stories", "--yes")
	check(0, "Scan provenance: cached", "install", raw, "--category", "stories", "--yes", "--force")
	file := filepath.Join(hh, "skills", "stories", "demo", "SKILL.md")
	verify := func(want string) {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil || string(b) != want {
			t.Fatalf("got %q want %q, %v", b, want, err)
		}
	}
	verify("Version one")
	content.Store("Version two")
	check(0, "Updated 1 skill(s).", "update", "demo")
	verify("Version two")
	check(0, "No updates available.", "update", "demo")
	if err := os.WriteFile(file, []byte("local edits"), 0600); err != nil {
		t.Fatal(err)
	}
	content.Store("Version three")
	check(0, "kept your local edits", "update", "demo")
	verify("local edits")
	check(0, "Updated 1 skill(s).", "update", "demo", "--force")
	verify("Version three")
	content.Store("!`echo review`")
	check(1, "Not updated: demo", "update", "demo", "--force")
	verify("Version three")
	content.Store("---\nname: different\n---\nNot the same package")
	check(1, "does not match", "update", "demo", "--force")
	verify("Version three")
	if _, ok := skills.NewLockFile().Get("different"); ok {
		t.Fatal("renamed update installed a second skill")
	}
	if q, err := os.ReadDir(skills.QuarantineDir()); err != nil || len(q) > 0 {
		t.Fatal(q, err)
	}
	if b, err := os.ReadFile(skills.AuditLogPath()); err != nil || !strings.Contains(string(b), "BLOCKED") {
		t.Fatal(string(b), err)
	}
}

func TestSkillsURLNameAndConfirmation(t *testing.T) {
	skillUpdateHome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "plain")
	}))
	defer server.Close()
	raw := server.URL + "/SKILL.md"
	if code, out, _ := run("skills", "install", raw, "--yes"); code != 1 || !strings.Contains(out, "Retry with an explicit name") {
		t.Fatal(code, out)
	}
	if code, out, _ := run("skills", "install", raw, "--yes", "--name", "../bad"); code != 1 || !strings.Contains(out, "Invalid --name") {
		t.Fatal(code, out)
	}
	var output bytes.Buffer
	ctx := &Ctx{Stdin: strings.NewReader("custom\ncategory\nn\n"), Stdout: &output, Stderr: &output}
	if code := installSkill(ctx, raw, "", false, false, ""); code != 0 || !strings.Contains(output.String(), "Installation cancelled") {
		t.Fatal(code, output.String())
	}
	if _, ok := skills.NewLockFile().Get("custom"); ok {
		t.Fatal("installed after declining confirmation")
	}
	ctx.Stdin = strings.NewReader("custom\ncategory\ny\n")
	if code := installSkill(ctx, raw, "", false, false, ""); code != 0 {
		t.Fatal(code, output.String())
	}
	if e, ok := skills.NewLockFile().Get("custom"); !ok || e.Str("install_path") != "category/custom" {
		t.Fatal(output.String())
	}
}
