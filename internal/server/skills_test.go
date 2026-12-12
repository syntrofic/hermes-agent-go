package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func localAdminCall(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set(SessionHeaderName, fixtureToken)
	req.Header.Set("Origin", "http://127.0.0.1")
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)
	return resp
}
func TestDashboardSkillsMatchOfficial(t *testing.T) {
	dir := p10bHome(t)
	t.Setenv("HERMES_SAFE_MODE", "")
	t.Setenv("HERMES_IGNORE_USER_CONFIG", "")
	opt := filepath.Join(dir, "optional-skills")
	t.Setenv("HERMES_OPTIONAL_SKILLS", opt)
	fixture, err := os.ReadFile("testdata/dashboard_skills.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		MD   string
		Rows []struct {
			Method, Path string
			Body         json.RawMessage
			Status       int
			Out          any
		}
	}
	if err = json.Unmarshal([]byte(strings.ReplaceAll(string(fixture), "@HOME@", dir)), &suite); err != nil || len(suite.Rows) != 21 {
		t.Fatal(err, len(suite.Rows))
	}
	folder := filepath.Join(opt, "docs", "office")
	if err = os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	dashboardSeed(t, filepath.Join(folder, "SKILL.md"), suite.MD)
	dashboardSeed(t, filepath.Join(folder, "notes.txt"), "a note")
	s := &Server{token: fixtureToken}
	h := s.Handler()
	for i, row := range suite.Rows {
		resp := localAdminCall(h, row.Method, row.Path, string(row.Body))
		var got any
		if resp.Code != row.Status || json.Unmarshal(resp.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, row.Out) {
			t.Errorf("#%d %s %s HTTP %d: %.380s, want %.380v", i, row.Method, row.Path, resp.Code, resp.Body.String(), row.Out)
		}
		if i == 6 {
			reply := tools.SkillManage(map[string]any{"name": "desk-notes", "action": "delete"}, tools.Env{HermesHome: dir})
			if !strings.Contains(reply, `"_locked": true`) {
				t.Fatal("agent lock", reply)
			}
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "skills", ".hub", "quarantine")); len(entries) > 0 {
		t.Fatal("quarantine leak")
	}
}
func TestDashboardSkillActionsScoped(t *testing.T) {
	dir := p10bHome(t)
	t.Setenv("HERMES_SAFE_MODE", "")
	t.Setenv("HERMES_IGNORE_USER_CONFIG", "")
	sub := filepath.Join(dir, "profiles", "other")
	if e := os.MkdirAll(filepath.Join(sub, "skills", "docs", "alpha"), 0700); e != nil {
		t.Fatal(e)
	}
	dashboardSeed(t, filepath.Join(sub, "config.yaml"), "skills:\n  disabled: [beta]\n")
	dashboardSeed(t, filepath.Join(sub, "skills", "docs", "alpha", "SKILL.md"), "---\nname: alpha\ndescription: demo\n---\n# Hello\n")
	dashboardSeed(t, filepath.Join(sub, "skills", ".usage.json"), `{"alpha":{"use_count":2,"view_count":3,"patch_count":4}}`)
	dashboardSeed(t, filepath.Join(sub, "skills", ".bundled_manifest"), "docs/alpha:fake\n")
	s := &Server{token: fixtureToken}
	var invocations [][]string
	s.gatewayActions.start = func(name string, args []string) (*proc.Process, error) {
		invocations = append(invocations, append([]string{name}, args...))
		return proc.StartWithOutput(context.Background(), proc.Cmd{Argv: []string{"/usr/bin/true"}, Env: []string{"HOME=" + dir}}, io.Discard, io.Discard)
	}
	h := s.Handler()
	call := func(method, path, body string, want int) string {
		t.Helper()
		r := localAdminCall(h, method, "/api/skills"+path, body)
		if r.Code != want {
			t.Fatalf("%s %s HTTP %d: %.190s", method, path, r.Code, r.Body.String())
		}
		return r.Body.String()
	}
	if r := dashboardSettingsCall(h, "GET", "/api/skills", fixtureToken, ""); r.Code != 403 {
		t.Fatal("remote peer accepted", r.Code)
	}
	call("GET", "?profile=missing", "", 404)
	call("PUT", "/toggle", `{"name":"alpha","enabled":"false"}`, 422)
	call("PUT", "/toggle?profile=missing", `{"profile":"other","name":"alpha","enabled":false}`, 200)
	call("PUT", "/lock?profile=other", `{"name":"alpha","locked":true}`, 200)
	got := call("GET", "?profile=other", "", 200)
	for _, token := range []string{`"usage":9`, `"locked":true`, `"enabled":false`, `"provenance":"bundled"`} {
		if !strings.Contains(got, token) {
			t.Errorf("missing %q in %.200s", token, got)
		}
	}
	if got := call("GET", "/hub/sources?profile=other", "", 200); !strings.Contains(got, "Official catalog") {
		t.Error(got)
	}
	if got := call("GET", "", "", 200); strings.TrimSpace(got) != "[]" {
		t.Error("profile leak", got)
	}
	call("POST", "/hub/install", `{"identifier":"--unsafe"}`, 400)
	call("POST", "/hub/install", `{"identifier":"official/docs/office","profile":"other"}`, 200)
	call("POST", "/hub/uninstall?profile=other", `{"name":"alpha"}`, 200)
	call("POST", "/hub/update", "", 200)
	if len(invocations) != 3 || !slices.Equal(invocations[0][1:], []string{"-p", "other", "skills", "install", "official/docs/office", "--yes"}) || !slices.Equal(invocations[1][1:], []string{"-p", "other", "skills", "uninstall", "alpha", "--yes"}) || !slices.Equal(invocations[2], []string{"action-skills-update", "skills", "update"}) {
		t.Fatal(invocations)
	}
	dashboardSeed(t, filepath.Join(sub, "skills", ".usage.json"), "{")
	call("PUT", "/lock?profile=other", `{"name":"alpha","locked":false}`, 500)
	if b, _ := os.ReadFile(filepath.Join(sub, "skills", ".usage.json")); string(b) != "{" {
		t.Fatal("damaged sidecar overwritten")
	}
	if err := os.Symlink(filepath.Join(sub, "skills"), filepath.Join(dir, "skills")); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/lock", `{"name":"alpha","locked":false}`, 500)
}
