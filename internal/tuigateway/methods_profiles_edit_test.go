package tuigateway

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestProfilesEditor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	dir := filepath.Join(home, "profiles", "writing")
	if e := os.MkdirAll(filepath.Join(dir, "skills", "active"), 0700); e != nil {
		t.Fatal(e)
	}
	write := func(p, s string) {
		t.Helper()
		if e := os.WriteFile(p, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(filepath.Join(dir, "skills", "active", "SKILL.md"), "# Test\n")
	write(filepath.Join(dir, "config.yaml"), "model:\n  provider: local\n  default: test-model\nmcp_servers:\n  old:\n    disabled: true\n    command: unused\n")
	write(filepath.Join(home, "config.yaml"), "mcp_servers:\n  new:\n    url: https://example.invalid/mcp\n")
	db, e := store.Open(store.DefaultPath(dir))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.SQL.Exec(`INSERT INTO sessions(id,source,started_at,title) VALUES ('bot','cli',1,'Bot Chat'),('w','kanban',20,'worker');
 INSERT INTO messages(session_id,role,content,timestamp,display_order) VALUES ('bot','user','first',2,1),('bot','assistant','last   response',4,2);`)
	db.Close()
	if e != nil {
		t.Fatal(e)
	}
	call := func(op string, p ownerParams) ownerParams {
		t.Helper()
		if op != "list" {
			p["name"] = "writing"
		}
		r := ownerRPC(t, Conn{}, "profiles."+op, p, "")
		b, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		var out ownerParams
		if e = json.Unmarshal(b, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	r := call("configure", ownerParams{"soul": "hello", "description": " test ", "ui_meta": ownerParams{"card": ownerParams{"title": "A"}}, "ui_meta_expected_revisions": ownerParams{"card": 0}, "enabled_toolsets": []string{"web"}, "disabled_skills": []string{"active"}, "enabled_mcp_servers": []string{"new"}})
	if r["ok"] != true {
		t.Fatal(r)
	}
	if stale := call("configure", ownerParams{"ui_meta": ownerParams{"card": nil, "other": "bad"}, "ui_meta_expected_revisions": ownerParams{"card": 0, "other": 0}}); stale["ok"] != false || stale["applied"].(ownerParams)["ui_meta_conflicts"] == nil {
		t.Fatal(stale)
	}
	d := call("describe", ownerParams{})
	if d["description"] != "test" || d["soul"] != "hello" || d["toolsets_pinned"] != true || d["model"].(ownerParams)["default"] != "test-model" || len(d["toolsets"].([]any)) == 0 || d["skills"].([]any)[0].(ownerParams)["enabled"] != false {
		t.Fatalf("unexpected editor %#v", d["model"])
	}
	mcp := d["mcp_servers"].([]any)
	if len(mcp) != 2 || mcp[0].(ownerParams)["enabled"] != true || mcp[0].(ownerParams)["transport"] != "http" || mcp[1].(ownerParams)["enabled"] != false {
		t.Fatal(mcp)
	}
	rows := call("list", ownerParams{})["profiles"].([]any)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	row := rows[1].(ownerParams)
	if row["name"] != "writing" || row["description"] != "test" || row["skill_count"] != float64(1) || row["ui_meta"].(ownerParams)["other"] != nil || row["worker_session"].(ownerParams)["id"] != "w" || row["canonical_session"].(ownerParams)["id"] != "bot" || row["last_session"].(ownerParams)["preview"] != "last response" {
		t.Fatal(row)
	}
	if deleted := call("configure", ownerParams{"ui_meta": ownerParams{"card": nil}, "ui_meta_expected_revisions": ownerParams{"card": 1}, "enabled_toolsets": []string{}}); deleted["ok"] != true {
		t.Fatal(deleted)
	}
	row = call("list", ownerParams{"include_sessions": false})["profiles"].([]any)[1].(ownerParams)
	if row["last_session"] != nil || row["ui_meta"] != nil || row["ui_meta_revisions"].(ownerParams)["card"] != float64(2) {
		t.Fatal(row)
	}
	ownerRPC(t, Conn{}, "profiles.describe", ownerParams{"name": "../../"}, "profile '../../' not found")
}
func TestProfilesAvatar(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	data := []byte("\x89PNG\r\n\x1a\nsample")
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	call := func(op string, p ownerParams) ownerParams {
		p["name"] = "default"
		return ownerRPC(t, Conn{}, "profiles."+op, p, "")
	}
	r := call("set_asset", ownerParams{"data": url})
	if r["size"] != len(data) {
		t.Fatal(r)
	}
	if got := call("get_asset", ownerParams{}); got["data"] != url {
		t.Fatal(got)
	}
	if clear := call("set_asset", ownerParams{"clear": true}); clear["removed"] != 1 {
		t.Fatal(clear)
	}
	if absent := call("get_asset", ownerParams{}); absent["found"] != false {
		t.Fatal(absent)
	}
	ownerRPC(t, Conn{}, "profiles.set_asset", ownerParams{"name": "default", "data": "YWJj"}, "unsupported image format (PNG/JPEG/WebP only)")
	if e := os.Symlink(filepath.Join(home, "secret"), filepath.Join(home, "assets", "avatar.png")); e != nil {
		t.Fatal(e)
	}
	ownerRPC(t, Conn{}, "profiles.set_asset", ownerParams{"name": "default", "data": url}, "unsafe profile asset")
}
