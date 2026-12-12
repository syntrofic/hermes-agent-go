package tuigateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func TestOracleTUIToolsSkills(t *testing.T) {
	replayOracleTUISuite(t, "tui_tools_skills", nil)
	replayOracleTUISuite(t, "tui_skills_install", nil)
}

func setupToolsHome(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	base := filepath.Join(dir, ".hermes")
	profile := filepath.Join(base, "profiles", "worker")
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", base)
	t.Setenv("HERMES_TUI_TOOLSETS", "")
	t.Setenv("HERMES_BUNDLED_SKILLS", filepath.Join(dir, "bundled"))
	t.Setenv("HERMES_OPTIONAL_SKILLS", filepath.Join(dir, "optional"))
	for _, d := range []string{base, profile} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "config.yaml"), []byte("platform_toolsets:\n  cli: [terminal, file]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return base, profile
}

func TestGatewayToolSessionScopeAndBusy(t *testing.T) {
	base, profile := setupToolsHome(t)
	snap := func(dir string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := snap(base)
	sid := mintRuntimeID()
	saved := []any{map[string]any{"role": "user", "content": "keep"}}
	live := &liveSession{RuntimeID: sid, SessionKey: "persisted-key", CWD: base, ProfileHome: profile, Source: "cli", History: saved, Running: true}
	liveMu.Lock()
	liveByRuntime[sid] = live
	liveMu.Unlock()
	t.Cleanup(func() {
		liveMu.Lock()
		delete(liveByRuntime, sid)
		liveMu.Unlock()
	})
	params := map[string]any{"action": "disable", "names": []any{"terminal"}, "session_id": sid, "profile": "default"}
	configure := func() rpcResponse { return gatewayToolsConfigure(Conn{}, 1, params).(rpcResponse) }
	if r := configure(); r.Error == nil || r.Error.Code != 4009 || snap(profile) != before {
		t.Fatalf("busy configuration: %+v", r)
	}
	liveMu.Lock()
	if len(live.History) != 1 {
		t.Error("busy session was reset")
	}
	live.Running = false
	liveMu.Unlock()
	resp := configure()
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	result := resp.Result.(map[string]any)
	if result["reset"] != true || result["info"].(map[string]any)["profile_name"] != "worker" || slices.Contains(result["enabled_toolsets"].([]string), "terminal") {
		t.Fatalf("reset: %#v", result)
	}
	if snap(base) != before || snap(profile) == before {
		t.Fatal("changed wrong profile")
	}
	liveMu.Lock()
	if len(live.History) != 0 || live.SessionKey != "persisted-key" || saved[0].(map[string]any)["content"] != "keep" {
		t.Error("reset changed stored conversation")
	}
	liveMu.Unlock()
	view, err := loadGatewayToolView(params)
	if err != nil || view.enabled["terminal"] {
		t.Fatalf("stale config: %+v %v", view, err)
	}
	t.Setenv("HERMES_TUI_TOOLSETS", "terminal")
	view, err = loadGatewayToolView(params)
	if err != nil || !view.enabled["terminal"] || view.enabled["file"] {
		t.Fatalf("pinned override: %+v %v", view, err)
	}
}

func TestGatewaySkillInstallBlocksUnsafeAndRespectsProfile(t *testing.T) {
	root, profile := setupToolsHome(t)
	t.Setenv("HERMES_ALLOW_PRIVATE_URLS", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown")
		_, _ = w.Write([]byte("---\nname: untrusted\ndescription: fixture\n---\n\n!`echo review`\n"))
	}))
	defer server.Close()
	r := gatewaySkillsManage(Conn{}, 1, map[string]any{"profile": "worker", "action": "install", "query": server.URL + "/SKILL.md"}).(rpcResponse)
	if r.Error == nil || r.Error.Code != 5031 {
		t.Fatalf("install: %+v", r)
	}
	data := r.Error.Data.(map[string]any)
	if data["installed"] != false || !strings.Contains(data["log"].(string), "Not installed") {
		t.Fatalf("verdict lost: %+v", r.Error)
	}
	hub := skills.HubForProfile(profile)
	if _, err := os.Stat(filepath.Join(root, "skills")); !os.IsNotExist(err) {
		t.Fatal("install touched launch profile")
	}
	if _, ok := hub.Lock().Get("untrusted"); ok {
		t.Fatal("blocked skill installed")
	}
	if entries, err := os.ReadDir(hub.QuarantineDir()); err != nil || len(entries) != 0 {
		t.Fatalf("discard: %v %v", entries, err)
	}
	log, err := os.ReadFile(filepath.Join(hub.Dir(), "audit.log"))
	if err != nil || !strings.Contains(string(log), "BLOCKED") {
		t.Fatalf("audit: %s %v", log, err)
	}
}
