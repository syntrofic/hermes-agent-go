package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type dashboardGitFixture struct{ fsFixture }

func (f dashboardGitFixture) run(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("%q: %s (%v)", args, out, err)
	}
	return strings.TrimSpace(string(out))
}
func newDashboardGit(t *testing.T) dashboardGitFixture {
	t.Helper()
	f := dashboardGitFixture{newFSFixture(t)}
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_OBJECT_DIRECTORY", "GIT_CONFIG_COUNT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+role+"_DATE", "2025-01-01T00:00:00Z")
	}
	f.run("init", "-q", "-b", "main")
	f.run("config", "user.name", "Fixture")
	f.run("config", "user.email", "fixture@example.invalid")
	f.file("tracked.txt", "before\n")
	f.file("staged.txt", "before\n")
	f.run("add", "-A")
	f.run("commit", "-qm", "Initial")
	f.run("switch", "-qc", "topic")
	f.file("tracked.txt", "after\n")
	f.file("staged.txt", "staged\nsecond\n")
	f.run("add", "staged.txt")
	f.file("new file.txt", "one\ntwo")
	return f
}
func (f dashboardGitFixture) request(op string, body map[string]any, want int) string {
	f.t.Helper()
	method := "GET"
	var data bytes.Buffer
	if body != nil {
		method = "POST"
		body["path"] = f.root
		if e := json.NewEncoder(&data).Encode(body); e != nil {
			f.t.Fatal(e)
		}
	} else {
		if strings.Contains(op, "?") {
			op += "&"
		} else {
			op += "?"
		}
		op += "path=" + url.QueryEscape(f.root)
	}
	r := httptest.NewRequest(method, "/api/git/"+op, &data)
	if want != 401 {
		r.Header.Set(SessionHeaderName, "fs-test-only")
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s got %d want %d %.180s", op, w.Code, want, w.Body.String())
	}
	return strings.TrimSpace(w.Body.String())
}
func TestDashboardGitMatchOfficial(t *testing.T) {
	f := newDashboardGit(t)
	b, e := os.ReadFile("testdata/git_dashboard.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases map[string]any
	if e = json.Unmarshal(b, &cases); e != nil || len(cases) != 12 {
		t.Fatalf("bad fixture %v", e)
	}
	for op, want := range cases {
		raw := strings.ReplaceAll(f.request(op, nil, 200), f.root, "<cwd>")
		var got any
		if e = json.Unmarshal([]byte(raw), &got); e != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s got %s want %v", op, raw, want)
		}
	}
}
func TestDashboardGitBoundaries(t *testing.T) {
	f := newDashboardGit(t)
	f.request("status", nil, 401)
	f.file(".env", "dummy\n")
	if err := os.Symlink(filepath.Join(f.root, ".env"), filepath.Join(f.root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".env", "link", "../other", "."} {
		f.request("review/diff?file="+url.QueryEscape(p), nil, 400)
	}
	for _, op := range []string{"review/list", "review/commit-context", "status"} {
		if raw := f.request(op, nil, 200); strings.Contains(raw, ".env") || strings.Contains(raw, "link") {
			t.Fatal(raw)
		}
	}
	if out := f.request("file-diff?file=*", nil, 200); strings.Contains(out, "tracked.txt") {
		t.Fatal(out)
	}
	if out := f.request("review/rev-parse?ref=--git-dir", nil, 200); out != `{"sha":null}` {
		t.Fatal(out)
	}
}

func TestDashboardGitLocalEdits(t *testing.T) {
	f := newDashboardGit(t)
	file := func(s string) map[string]any { return map[string]any{"file": s} }
	f.request("review/unstage", file("staged.txt"), 401)
	f.request("review/commit", map[string]any{"message": "Only staged"}, 200)
	if names := f.run("diff", "--name-only", "HEAD~", "HEAD"); names != "staged.txt" {
		t.Fatal(names)
	}
	if got := f.run("log", "-1", "--format=%s %an"); got != "Only staged Fixture" {
		t.Fatal(got)
	}
	f.request("review/stage", file("tracked.txt"), 200)
	if got := f.run("diff", "--cached", "--name-only"); got != "tracked.txt" {
		t.Fatal(got)
	}
	f.request("review/unstage", file("tracked.txt"), 200)
	if got := f.run("diff", "--cached", "--name-only"); got != "" {
		t.Fatal(got)
	}
	f.request("review/revert", file("tracked.txt"), 200)
	if b, e := os.ReadFile(filepath.Join(f.root, "tracked.txt")); e != nil || string(b) != "before\n" {
		t.Fatal(string(b), e)
	}
	f.request("review/revert", file("new file.txt"), 200)
	if got := f.run("status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
	f.request("branch/switch", map[string]any{"branch": "main"}, 200)
	if got := f.run("branch", "--show-current"); got != "main" {
		t.Fatal(got)
	}
	f.file("new.txt", "new")
	f.request("review/commit", map[string]any{"message": "Implicit stage"}, 200)
	if got := f.run("show", "HEAD:new.txt"); got != "new" {
		t.Fatal(got)
	}
	f.run("rm", "-q", "tracked.txt")
	f.request("review/revert", file("tracked.txt"), 200)
	if got := f.run("status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
	f.file("private/.env", "dummy")
	f.file("normal.txt", "new")
	f.request("review/revert", file(""), 400)
	f.request("review/stage", file(""), 400)
	f.request("review/stage", file("private/.env"), 400)
	f.request("review/stage", file("../bad"), 400)
	f.request("review/revert", file("."), 400)
	if got := f.run("diff", "--cached", "--name-only"); got != "" {
		t.Fatal(got)
	}
	if _, e := os.Stat(filepath.Join(f.root, "normal.txt")); e != nil {
		t.Fatal(e)
	}
}

func installFakeGitHub(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	add := func(name, script string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nset -e\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	add("git", `
case "$1" in
  push|fetch) echo "$*" >> "$HOME/fake-network";exit 0;;
  worktree)
    if [ "$2" != list ]; then echo "$*" >> "$HOME/fake-network";exit 0;fi
    printf 'worktree %s\000branch refs/heads/topic\000\000worktree %s/.worktrees/linked\000branch refs/heads/linked\000\000' "$HOME" "$HOME"
    exit 0;;
esac
exec "`+real+`" "$@"
`)
	add("gh", `
[ "$GH_PROMPT_DISABLED" = 1 ] || exit 3
case "$1 $2" in
  'auth status') echo called >> "$HOME/fake-auth"; exit 0;;
  'repo view') echo fixture/project;;
  'pr view') echo '{"state":"OPEN","url":"https://example.invalid/7","number":7}';;
  'pr create') echo 'creating';echo 'https://example.invalid/42';;
  'api graphql')
    case "$4" in
       *"b0: pullRequests"*)echo '{"data":{"repository":{"b0":{"nodes":[{"number":2,"isCrossRepository":true,"headRefName":"topic"},{"number":7,"headRefName":"topic","state":"OPEN","title":"Fixture"}]}}}}';;
       *"n0: pullRequest(number: 9)"*)echo '{"data":{"repository":{"n0":{"number":9,"isCrossRepository":true,"headRefName":"feature","state":"MERGED"}}}}';;
       *)exit 3;;
    esac;;
  *)exit 4;;
esac
`)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	return bin
}
func TestDashboardGitHubMock(t *testing.T) {
	f := newDashboardGit(t)
	installFakeGitHub(t)
	f.request("gh-auth", nil, 401)
	for _, key := range []string{"gh-auth", "gh-auth", "gh-auth?refresh=true"} {
		got := f.request(key, nil, 200)
		if !strings.Contains(got, `"authenticated":true`) {
			t.Fatal(got)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(f.root, "fake-auth"))
	if string(calls) != "called\ncalled\n" {
		t.Fatal(string(calls))
	}
	if got := f.request("review/ship-info", nil, 200); !strings.Contains(got, `"number":7`) {
		t.Fatal(got)
	}
	raw := f.request("review/pr-list", map[string]any{"branches": []string{"topic", "topic", ""}, "numbers": []int{9, 9}}, 200)
	var out struct {
		GHReady bool
		PRs     []struct {
			Number int
			State  string
		}
	}
	if e := json.Unmarshal([]byte(raw), &out); e != nil || !out.GHReady || len(out.PRs) != 2 || out.PRs[0].Number != 7 || out.PRs[1].State != "merged" {
		t.Fatal(raw, e)
	}
	f.request("review/push", map[string]any{}, 200)
	if got := f.request("review/create-pr", map[string]any{}, 200); got != `{"url":"https://example.invalid/42"}` {
		t.Fatal(got)
	}
	b, _ := os.ReadFile(filepath.Join(f.root, "fake-network"))
	if string(b) != strings.Repeat("push -u origin topic\n", 2) {
		t.Fatal(string(b))
	}
}
func TestDashboardGitLinkedWorktreeMock(t *testing.T) {
	f := newDashboardGit(t)
	installFakeGitHub(t)
	dir := filepath.Join(f.root, ".worktrees")
	if err := os.MkdirAll(filepath.Join(dir, "sample-one"), 0700); err != nil {
		t.Fatal(err)
	}
	got := f.request("worktree/add", map[string]any{"name": "Sample ONE", "base": "main"}, 200)
	if !strings.Contains(got, ".worktrees/sample-one-2") || !strings.Contains(got, "hermes/sample-one") {
		t.Fatal(got)
	}
	got = f.request("worktree/add", map[string]any{"existingBranch": "main"}, 200)
	if !strings.Contains(got, `"path":"`+f.root+`"`) {
		t.Fatal(got)
	}
	f.request("worktree/add", map[string]any{"base": "--help"}, 400)
	f.request("worktree/remove", map[string]any{"worktreePath": f.root, "force": true}, 400)
	f.request("worktree/remove", map[string]any{"worktreePath": filepath.Join(dir, "foreign"), "force": true}, 400)
	f.request("worktree/remove", map[string]any{"worktreePath": filepath.Join(dir, "linked"), "force": true}, 200)
	b, _ := os.ReadFile(filepath.Join(f.root, "fake-network"))
	if string(b) != "worktree add -b hermes/sample-one "+dir+"/sample-one-2 main\nworktree remove --force "+dir+"/linked\n" {
		t.Fatal(string(b))
	}
}
