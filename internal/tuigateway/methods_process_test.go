package tuigateway

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestOracleTUIProcesses(t *testing.T) {
	replayOracleTUISuite(t, "tui_processes", nil)
}

func TestGatewayProcessScopeAndCompression(t *testing.T) {
	dir, otherProfile := setupToolsHome(t)
	db, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id,source,started_at,ended_at,parent_session_id,end_reason,model_config) VALUES
        ('parent','cli',0,0.5,NULL,'compression','{}'),
        ('continued','cli',1,NULL,'parent',NULL,'{}'),
        ('branch','cli',2,NULL,'parent',NULL,'{"_branched_from":"parent"}'),
        ('delegated','cli',3,NULL,'parent',NULL,'{"_delegate_from":"parent"}')`); err != nil {
		t.Fatal(err)
	}
	makeSession := func(key, profile string) *liveSession {
		state := tools.NewSessionState()
		live := &liveSession{RuntimeID: mintRuntimeID(), SessionKey: key, ToolState: state, ProfileHome: profile}
		liveMu.Lock()
		liveByRuntime[live.RuntimeID] = live
		liveMu.Unlock()
		t.Cleanup(func() {
			liveMu.Lock()
			delete(liveByRuntime, live.RuntimeID)
			liveMu.Unlock()
			state.ReleaseProcesses()
		})
		return live
	}
	start := func(s *liveSession, command string) string {
		t.Helper()
		env := tools.Env{Home: filepath.Dir(dir), HermesHome: s.ProfileHome, Cwd: dir, TaskID: s.SessionKey, State: s.ToolState}
		raw := tools.Terminal(map[string]any{"command": command, "background": true}, env)
		var result struct {
			ID string `json:"session_id"`
		}
		if err := json.Unmarshal([]byte(raw), &result); err != nil || result.ID == "" {
			t.Fatalf("start: %v %s", err, raw)
		}
		return result.ID
	}
	call := func(method string, live *liveSession, params map[string]any) rpcResponse {
		t.Helper()
		if params == nil {
			params = map[string]any{}
		}
		if live != nil {
			params["session_id"] = live.RuntimeID
		}
		h, ok := Lookup(method)
		if !ok {
			t.Fatalf("missing %s", method)
		}
		return h(Conn{}, 1, params).(rpcResponse)
	}
	list := func(live *liveSession) []map[string]any {
		t.Helper()
		method := "process.list"
		if live == nil {
			method = "agents.list"
		}
		resp := call(method, live, nil)
		if resp.Error != nil {
			t.Fatal(resp.Error)
		}
		return resp.Result.(map[string]any)["processes"].([]map[string]any)
	}
	parent := makeSession("parent", dir)
	continued := makeSession("continued", dir)
	id := start(parent, "printf '"+strings.Repeat("同", 4100)+"'; sleep 40")
	for _, who := range []*liveSession{makeSession("branch", dir), makeSession("delegated", dir), makeSession("parent", otherProfile)} {
		if entries := list(who); len(entries) != 0 {
			t.Fatalf("exposed process to %q", who.SessionKey)
		}
		if r := call("process.kill", who, map[string]any{"process_id": id}); r.Error == nil || r.Error.Code != 4044 {
			t.Fatalf("foreign kill: %+v", r)
		}
	}
	if r := call("process.kill", parent, nil); r.Error == nil || r.Error.Code != 4012 {
		t.Fatalf("missing process id: %+v", r)
	}
	if r := call("terminal.resize", parent, map[string]any{"cols": "128"}); r.Error != nil || r.Result.(map[string]any)["cols"] != 128 {
		t.Fatalf("cols: %+v", r)
	}
	liveMu.Lock()
	if parent.Cols != 128 {
		t.Error("size not recorded")
	}
	liveMu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		entries := list(continued)
		if len(entries) != 1 || entries[0]["session_id"] != id {
			t.Fatalf("compression lineage: %+v", entries)
		}
		if entries[0]["output_tail"] == strings.Repeat("同", 4000) && entries[0]["output_preview"] == strings.Repeat("同", 200) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("output tail: %d bytes", len(entries[0]["output_tail"].(string)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rows := list(nil); len(rows) != 1 || len([]rune(rows[0]["command"].(string))) != 80 || len(rows[0]) != 4 {
		t.Fatalf("summary: %+v", rows)
	}
	if r := call("process.kill", continued, map[string]any{"process_id": id[5:12]}); r.Error != nil || r.Result.(map[string]any)["status"] != "killed" {
		t.Fatalf("own kill: %+v", r)
	}
	foreign := makeSession("independent", dir)
	start(foreign, "sleep 40")
	if r := call("process.stop", continued, nil); r.Error != nil || r.Result.(map[string]any)["killed"] != 0 {
		t.Fatalf("scoped stop: %+v", r)
	}
	if rows := list(foreign); len(rows) != 1 || rows[0]["status"] != "running" {
		t.Fatalf("foreign job touched: %+v", rows)
	}
	if r := call("process.stop", nil, nil); r.Error != nil || r.Result.(map[string]any)["killed"] != 1 {
		t.Fatalf("global stop: %+v", r)
	}
}

func TestGatewayShellUnicodeTail(t *testing.T) {
	if text := shellRPCTail("prefix\r"+strings.Repeat("中文", 2020)+"\r\n", 4000); text != "文"+strings.Repeat("中文", 1999)+"\n" {
		t.Errorf("Unicode tail has %d runes", len([]rune(text)))
	}
	if text := shellRPCTail("https://tester:example-password@localhost/path", 50); strings.Contains(text, "example-password") {
		t.Error("leaked URL credential")
	}
}
