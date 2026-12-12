package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// Exercise the same 18-tool request as one-shot users. The process handle
// is discovered from a real terminal result, not supplied by the test.
func TestLoopDeferredBackgroundProcess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Name, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		last := req.Messages[len(req.Messages)-1]
		switch last.Name {
		case "":
			writeSSE(w, sseTool("spawn", "terminal", `{"command":"printf ready","background":true}`)...)
		case "terminal":
			var msg struct {
				ID string `json:"session_id"`
			}
			if err := json.Unmarshal([]byte(last.Content), &msg); err != nil || !strings.HasPrefix(msg.ID, "proc_") {
				t.Errorf("spawn failed: %s", last.Content)
				writeSSE(w, sseText("ERROR", "stop"))
				return
			}
			args := fmt.Sprintf(`{"name":"process_manage","arguments":{"action":"wait","session_id":%q,"timeout":5}}`, msg.ID)
			writeSSE(w, sseTool("wait", "tool_call", args)...)
		case "tool_call":
			var result struct{ Status, Output string }
			if err := json.Unmarshal([]byte(last.Content), &result); err != nil || result.Status != "exited" || result.Output != "ready" {
				t.Errorf("process result: %s", last.Content)
			}
			writeSSE(w, sseText("DONE", "stop"))
		default:
			t.Errorf("unexpected tool: %s", last.Name)
			writeSSE(w, sseText("ERROR", "stop"))
		}
	})
	list, err := tools.OpenAITools(tools.DefaultOneshotNames)
	if err != nil {
		t.Fatal(err)
	}
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "run a job", "medium", list)
	got, err := RunLoop(context.Background(), LoopOpts{Client: client, Request: req, MaxTurns: 5, ToolEnv: tools.Env{Cwd: home, Home: home, HermesHome: home, TaskID: "test-owner"}})
	if err != nil || got.APICalls != 3 || got.Final != "DONE" {
		t.Fatalf("%v %+v", err, got)
	}
}
