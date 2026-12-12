package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLearningRPC(t *testing.T) {
	base, profile := setupToolsHome(t)
	t.Setenv("HERMES_HOME", profile)
	dir := filepath.Join(profile, "memories")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "MEMORY.md")
	if err := os.WriteFile(path, []byte("\ufeff第一条\r\n§\r\n第二条"), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(method string, p map[string]any) map[string]any {
		t.Helper()

		req, err := json.Marshal(map[string]any{"id": 1, "method": "learning." + method, "params": p})
		if err != nil {
			t.Fatal(err)
		}
		res, err := json.Marshal((Conn{}).HandleLine(string(req)))
		if err != nil {
			t.Fatal(err)
		}
		var reply struct{ Result map[string]any }
		if err = json.Unmarshal(res, &reply); err != nil || reply.Result == nil {
			t.Fatalf("%s: %s %v", method, res, err)
		}
		return reply.Result
	}
	get := func() map[string]string {
		t.Helper()
		result := call("frames", map[string]any{"frames": 3})
		frames := result["frames"].([]any)
		if len(frames) != 3 || frames[2].(map[string]any)["visible"] != result["count"] {
			t.Fatal(result["count"])
		}
		ids := map[string]string{}
		for _, bucket := range result["buckets"].([]any) {
			for _, node := range bucket.(map[string]any)["nodes"].([]any) {
				row := node.(map[string]any)
				ids[row["body"].(string)] = row["id"].(string)
			}
		}
		return ids
	}
	ids := get()
	if len(ids) != 2 || !strings.HasPrefix(ids["第一条"], "memory:memory:0:") {
		t.Fatal(ids)
	}
	p := map[string]any{"id": ids["第一条"]}
	if res := call("detail", p); res["content"] != "第一条" || res["ok"] != true {
		t.Fatal(res)
	}
	p["content"] = "已修改"
	if res := call("edit", p); res["ok"] != true {
		t.Fatal(res)
	}
	delete(p, "content")
	if res := call("delete", p); res["ok"] != false || !strings.Contains(strOrEmpty(res["message"]), "stale") {
		t.Fatal(res)
	}
	if res := call("delete", map[string]any{"id": ids["第二条"]}); res["ok"] != true {
		t.Fatal(res)
	}
	if ids = get(); len(ids) != 1 || ids["已修改"] == "" {
		t.Fatal(ids)
	}
	if _, err := os.Stat(filepath.Join(base, "memories", "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("unrelated profile was written")
	}
}
