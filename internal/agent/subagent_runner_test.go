package agent

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestMakeSubagentRunnerTextReply(t *testing.T) {
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		writeSSE(w, sseText("TESTONLY-subagent-done", "stop"))
	})
	env := tools.Env{Cwd: t.TempDir(), Home: t.TempDir(), HermesHome: t.TempDir(), MaxSpawnDepth: 2}
	run := MakeSubagentRunner(client, env, "test-model", nil)
	res := run(context.Background(), tools.SubagentTask{
		Index: 0, Goal: "Say hello briefly.", MaxIterations: 4,
	})
	if res.Status != "completed" || !strings.Contains(res.Summary, "TESTONLY-subagent-done") {
		t.Fatalf("%+v", res)
	}
	if res.APICalls < 1 {
		t.Fatalf("api_calls=%d", res.APICalls)
	}
}
