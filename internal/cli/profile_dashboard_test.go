package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/server"
)

func TestDashboardProfileLifecycle(t *testing.T) {
	user := t.TempDir()
	root := filepath.Join(user, ".hermes")
	t.Setenv("HOME", user)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HERMES_MANAGED", "")
	t.Setenv("HERMES_MANAGED_CONFIG_DIR", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	if e := os.MkdirAll(filepath.Join(root, "skills", "one"), 0700); e != nil {
		t.Fatal(e)
	}
	write := func(rel, text string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(root, rel), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("config.yaml", "model:\n  provider: local\n  default: offline\n")
	write("SOUL.md", "source")
	write("skills/one/SKILL.md", "# One")
	write(".env", "TELEGRAM_BOT_TOKEN=test-only\n")
	actions := profileActions()
	var terminal string
	actions.Terminal = func(name string) error { terminal = name; return nil }
	srv, e := server.Listen(server.Options{Host: "127.0.0.1", Token: "only-test", ProfileActions: actions})
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	call := func(method, path, body string, status int) map[string]any {
		t.Helper()
		req, e := http.NewRequest(method, "http://"+srv.Addr()+"/api/profiles"+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set(server.SessionHeaderName, "only-test")
		req.Header.Set("Content-Type", "application/json")
		reply, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer reply.Body.Close()
		b, e := io.ReadAll(reply.Body)
		var result map[string]any
		if e != nil || json.Unmarshal(b, &result) != nil || reply.StatusCode != status {
			t.Fatalf("%s %s status %d, want %d, %.300s", method, path, reply.StatusCode, status, b)
		}
		return result
	}
	create := `{"name":"writer","clone_from":"default","description":"news","soul":"private notes","mirror_credentials":false,"keep_skills":["other"],"mcp_servers":[{"name":"notes","url":"https://example.invalid/notes"}]}`
	made := call("POST", "", create, 200)
	if made["ok"] != true || made["mcp_written"] != float64(1) || made["soul_set"] != true || made["path"] != filepath.Join(root, "profiles", "writer") {
		t.Fatal(made)
	}
	call("POST", "", create, 400)
	if list := call("GET", "", "", 200)["profiles"].([]any); len(list) != 2 || list[1].(map[string]any)["name"] != "writer" {
		t.Fatal(list)
	}
	if r := call("POST", "/active", `{"name":"writer"}`, 200); r["active"] != "writer" {
		t.Fatal(r)
	}
	if r := call("GET", "/active", "", 200); r["active"] != "writer" || r["current"] != "default" {
		t.Fatal(r)
	}
	if r := call("GET", "/writer/setup-command", "", 200); r["command"] != "writer setup" {
		t.Fatal(r)
	}
	call("POST", "/writer/open-terminal", "{}", 200)
	if terminal != "writer" {
		t.Fatal(terminal)
	}
	if r := call("GET", "/writer/soul", "", 200); r["content"] != "private notes" {
		t.Fatal(r)
	}
	call("PUT", "/writer/soul", `{"content":"changed"}`, 200)
	if r := call("GET", "/writer/soul", "", 200); r["content"] != "changed" {
		t.Fatal(r)
	}
	if r := call("PUT", "/writer/description", `{"description":"  kept  "}`, 200); r["description"] != "kept" || r["description_auto"] != false {
		t.Fatal(r)
	}
	if r := call("POST", "/writer/describe-auto", "{}", 200); r["ok"] != false {
		t.Fatal(r)
	}
	if r := call("GET", "/writer/desktop-overlay", "", 200); r["exists"] != false {
		t.Fatal(r)
	}
	if r := call("PATCH", "/writer", `{"new_name":"columnist"}`, 200); r["name"] != "columnist" {
		t.Fatal(r)
	}
	if r := call("GET", "/active", "", 200); r["active"] != "columnist" {
		t.Fatal(r)
	}
	call("POST", "/columnist/export", `{"extra_files":{"../unsafe":"no"}}`, 400)
	archive := call("POST", "/columnist/export", `{"extra_files":{"desktop.json":"{\"theme\":\"dark\"}"}}`, 200)["archive"].(string)
	encoded, _ := json.Marshal(map[string]any{"name": "copy", "archive": archive})
	imported := call("POST", "/import", string(encoded), 200)
	if imported["desktop"].(map[string]any)["theme"] != "dark" {
		t.Fatal(imported)
	}
	if r := call("GET", "/copy/desktop-overlay", "", 200); r["desktop"].(map[string]any)["theme"] != "dark" {
		t.Fatal(r)
	}
	call("POST", "/import", string(encoded), 400)
	call("DELETE", "/default", "", 400)
	if r := call("DELETE", "/columnist", "", 200); r["ok"] != true {
		t.Fatal(r)
	}
	call("GET", "/columnist/soul", "", 404)
	if r := call("GET", "/active", "", 200); r["active"] != "default" {
		t.Fatal(r)
	}
	if r := call("GET", "/default/soul", "", 200); r["content"] != "source" {
		t.Fatal(r)
	}
	if r := call("GET", "/copy/soul", "", 200); r["content"] != "changed" {
		t.Fatal(r)
	}
}
