package agent

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/delegation"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestSubagentHonorsProfileDepthAndConcurrentLimit(t *testing.T) {
	profile := t.TempDir()
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte("delegation:\n  max_spawn_depth: 2\n  max_concurrent_children: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		writeSSE(w, sseText("TESTONLY-child-complete", "stop"))
	})
	parent := tools.Env{Cwd: t.TempDir(), Home: t.TempDir(), HermesHome: profile}
	parent.SubagentRunner = MakeSubagentRunner(client, parent, "test-model", nil)
	first := parent.SubagentRunner(context.Background(), tools.SubagentTask{Index: 0, Goal: "First child task.", MaxIterations: 2})
	if first.Status != "completed" {
		t.Fatalf("first child = %+v", first)
	}
	second := parent.SubagentRunner(context.Background(), tools.SubagentTask{Index: 1, Goal: "Second child task.", MaxIterations: 2})
	if second.Status != "completed" {
		t.Fatalf("second child = %+v", second)
	}
	parent.DelegateDepth = 1
	third := parent.SubagentRunner(context.Background(), tools.SubagentTask{Index: 2, Goal: "Nested child task.", MaxIterations: 2})
	if third.Status != "completed" || !strings.Contains(third.Summary, "TESTONLY-child-complete") {
		t.Fatalf("nested child = %+v", third)
	}
	if delegation.Active(profile) != 0 {
		t.Fatal("child slots leaked")
	}
}

type delegateCompleter struct {
	calls int
}

func (c *delegateCompleter) Complete(_ context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	c.calls++
	if c.calls == 1 {
		return chatcompletions.Result{ToolCalls: []chatcompletions.ToolCall{{
			ID: "delegate-1", Type: "function",
			Function: chatcompletions.ToolFunction{Name: "delegate_task", Arguments: `{"tasks":[{"goal":"Inspect the repository and report its structure."}]}`},
		}}}, nil
	}
	return chatcompletions.Result{Content: "parent complete"}, nil
}

func TestRunLoopDelegateTaskUsesDynamicChildLimit(t *testing.T) {
	profile := t.TempDir()
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte("delegation:\n  max_spawn_depth: 1\n  max_concurrent_children: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var childCalls int
	env := tools.Env{
		Cwd: t.TempDir(), Home: t.TempDir(), HermesHome: profile,
		ValidNames: []string{"delegate_task"}, State: tools.NewSessionState(),
	}
	env.SubagentRunner = func(_ context.Context, task tools.SubagentTask) tools.SubagentResult {
		childCalls++
		return tools.SubagentResult{Status: "completed", ExitReason: "completed", Summary: "child " + task.Goal}
	}
	client := &delegateCompleter{}
	request := chatcompletions.NewOneshotRequest("test-model", "SYS", "delegate this", "medium", nil)
	result, err := RunLoop(context.Background(), LoopOpts{Client: client, Request: request, ToolEnv: env, ValidNames: env.ValidNames, MaxTurns: 4})
	if err != nil || result.Final != "parent complete" || childCalls != 1 {
		t.Fatalf("result = %+v, err = %v, children = %d", result, err, childCalls)
	}
	if got := tools.DelegateTask(map[string]any{"tasks": []any{
		map[string]any{"goal": "Inspect the repository and report its structure."},
		map[string]any{"goal": "Check the tests and report their current state."},
	}}, env); !strings.Contains(got, "max_concurrent_children is 1") {
		t.Fatalf("dynamic limit = %s", got)
	}
}
