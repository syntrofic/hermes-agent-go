package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestSkillsPublishGitHubPRFlowMock(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("POST", "/repos/TESTONLY/skills/forks", httpxtest.JSON(202, map[string]any{"full_name": "tester/skills"}))
	s.Handle("GET", "/repos/TESTONLY/skills", httpxtest.JSON(200, map[string]any{"default_branch": "main"}))
	s.Handle("GET", "/repos/tester/skills/git/refs/heads/main", httpxtest.JSON(200, map[string]any{"object": map[string]any{"sha": "sha1"}}))
	s.Handle("POST", "/repos/tester/skills/git/refs", httpxtest.JSON(201, map[string]any{}))
	s.Handle("PUT", "/repos/tester/skills/contents/skills/okpub/SKILL.md", httpxtest.JSON(201, map[string]any{}))
	s.Handle("POST", "/repos/TESTONLY/skills/pulls", func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"html_url": "https://github.com/TESTONLY/skills/pull/9"})
	})

	home := t.TempDir()
	hh := filepath.Join(home, ".hermes")
	skill := filepath.Join(hh, "skills", "okpub")
	os.MkdirAll(skill, 0o755)
	os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: okpub\ndescription: TESTONLY publishable\n---\n\n# Ok\n"), 0o644)
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HERMES_GITHUB_API_BASE", s.URL)
	t.Setenv("GITHUB_TOKEN", "TESTONLY-pat")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("HERMES_BUNDLED_SKILLS", filepath.Join(home, "no-bundled"))
	t.Setenv("HERMES_OPTIONAL_SKILLS", filepath.Join(home, "no-optional"))
	t.Setenv("COLUMNS", "100")
	t.Setenv("NO_COLOR", "1")
	os.MkdirAll(filepath.Join(home, "no-bundled"), 0o755)
	os.MkdirAll(filepath.Join(home, "no-optional"), 0o755)

	code, so, se := run("skills", "publish", "okpub", "--to", "github", "--repo", "TESTONLY/skills")
	if code != 0 {
		t.Fatalf("exit %d stderr %q stdout %q", code, se, so)
	}
	if !strings.Contains(so, "Publishing 'okpub' to TESTONLY/skills") {
		t.Fatalf("missing publishing line: %q", so)
	}
	if !strings.Contains(so, "PR created: https://github.com/TESTONLY/skills/pull/9") {
		t.Fatalf("missing PR line: %q", so)
	}
	if strings.Contains(so, "TESTONLY-pat") || strings.Contains(se, "TESTONLY-pat") {
		t.Fatal("token leaked to output")
	}
}
