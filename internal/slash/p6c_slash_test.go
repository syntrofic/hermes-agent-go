package slash

import (
	"os"
	"strings"
	"testing"
)

func TestContextAndUsageTypography(t *testing.T) {
	mustEqualGolden(t, Dispatch("/context", &Env{}), "context_no_agent.txt")
	mustEqualGolden(t, Dispatch("/ctx", &Env{}), "context_no_agent.txt")
	got := Dispatch("/context", &Env{HasAgent: true})
	if !strings.Contains(got.Output, "Error: /context is not implemented yet in hermes-agent-go.") {
		t.Fatalf("context with agent: %q", got.Output)
	}

	mustEqualGolden(t, Dispatch("/usage", &Env{}), "usage_no_agent.txt")
	mustEqualGolden(t, Dispatch("/usage", &Env{HasAgent: true}), "usage_no_calls.txt")
	mustEqualGolden(t, Dispatch("/usage foo", &Env{}), "usage_unknown.txt")
	got = Dispatch("/usage reset", &Env{})
	if !strings.Contains(got.Output, "Error: /usage is not implemented yet") {
		t.Fatalf("usage reset: %q", got.Output)
	}
	env := &Env{
		HasAgent: true, APICalls: 3, Model: "mock-model",
		InputTokens: 1000, OutputTokens: 200, ReasoningTokens: 40,
		PromptTokens: 1000, CompletionTokens: 200, TotalTokens: 1200,
		SessionDuration: "12s", ContextUsed: 1024, ContextMax: 8192,
		MessageCount: 4,
	}
	mustEqualGolden(t, Dispatch("/usage", env), "usage_session.txt")
}

func TestVerboseTimestampsFooterTypography(t *testing.T) {
	env := &Env{ToolProgressMode: "new"}
	mustEqualGolden(t, Dispatch("/verbose all", env), "verbose_all.txt")
	if env.ToolProgressMode != "all" {
		t.Fatalf("mode %q", env.ToolProgressMode)
	}
	// default unknown/all cycles to verbose, then off
	env = &Env{}
	got := Dispatch("/verbose", env)
	if env.ToolProgressMode != "verbose" || !strings.Contains(got.Output, "Tool progress: VERBOSE") {
		t.Fatalf("cycle from default all: mode=%q out=%q", env.ToolProgressMode, got.Output)
	}
	mustEqualGolden(t, Dispatch("/verbose", env), "verbose_off.txt")
	mustEqualGolden(t, Dispatch("/verbose maybe", &Env{}), "verbose_usage.txt")
	mustEqualGolden(t, Dispatch("/verbose focus", &Env{}), "verbose_focus_usage.txt")
	got = Dispatch("/verbose focus on", &Env{})
	if !strings.Contains(got.Output, "Error: /verbose is not implemented yet") {
		t.Fatalf("focus on: %q", got.Output)
	}

	env = &Env{}
	mustEqualGolden(t, Dispatch("/timestamps status", env), "timestamps_off.txt")
	mustEqualGolden(t, Dispatch("/timestamps", env), "timestamps_on.txt")
	if !env.ShowTimestamps {
		t.Fatal("timestamps should be on")
	}
	mustEqualGolden(t, Dispatch("/ts off", env), "timestamps_off.txt")
	mustEqualGolden(t, Dispatch("/timestamps zoom", env), "timestamps_usage.txt")
	mustEqualGolden(t, Dispatch("/footer status", &Env{}), "footer_status_off.txt")
	got = Dispatch("/footer", &Env{})
	if !strings.Contains(got.Output, "Runtime footer: ON") {
		t.Fatalf("footer toggle: %q", got.Output)
	}
}

func TestSaveRetryUndoTypography(t *testing.T) {
	mustEqualGolden(t, Dispatch("/save", &Env{}), "save_usage.txt")
	mustEqualGolden(t, Dispatch("/save json", &Env{}), "save_nothing.txt")
	mustEqualGolden(t, Dispatch("/save pdf", &Env{}), "save_unknown.txt")
	got := Dispatch("/save md", &Env{History: []HistoryMessage{{Role: "user", Content: "hi"}}})
	if !strings.Contains(got.Output, "Error: /save is not implemented yet") {
		t.Fatalf("save with history: %q", got.Output)
	}

	mustEqualGolden(t, Dispatch("/retry", &Env{}), "retry_empty.txt")
	got = Dispatch("/retry", &Env{History: []HistoryMessage{{Role: "assistant", Content: "x"}}})
	if !strings.Contains(got.Output, retryNoUser) {
		t.Fatalf("retry no user: %q", got.Output)
	}
	got = Dispatch("/retry", &Env{History: []HistoryMessage{{Role: "user", Content: "hi"}}})
	if !strings.Contains(got.Output, "Error: /retry is not implemented yet") {
		t.Fatalf("retry with user: %q", got.Output)
	}

	mustEqualGolden(t, Dispatch("/undo", &Env{}), "undo_empty.txt")
	mustEqualGolden(t, Dispatch("/undo xyz", &Env{History: []HistoryMessage{{Role: "user", Content: "hi"}}}), "undo_invalid.txt")
	mustEqualGolden(t, Dispatch("/undo", &Env{History: []HistoryMessage{{Role: "user", Content: "hi"}}}), "undo_cancelled.txt")
	got = Dispatch("/undo 1 --yes", &Env{History: []HistoryMessage{{Role: "user", Content: "hi"}}})
	if !strings.Contains(got.Output, "Error: /undo is not implemented yet") {
		t.Fatalf("undo confirmed: %q", got.Output)
	}
}

func TestStopAgentsQueueSteerCopy(t *testing.T) {
	mustEqualGolden(t, Dispatch("/stop", &Env{}), "stop_none.txt")
	got := Dispatch("/stop", &Env{AgentRunning: true})
	if !strings.Contains(got.Output, "Error: /stop is not implemented yet") {
		t.Fatalf("stop running: %q", got.Output)
	}
	mustEqualGolden(t, Dispatch("/agents", &Env{}), "agents_idle.txt")
	got = Dispatch("/tasks", &Env{})
	if got.Output != mustReadP6(t, "agents_idle.txt") {
		t.Fatalf("alias /tasks: %q", got.Output)
	}

	mustEqualGolden(t, Dispatch("/queue", &Env{}), "queue_empty.txt")
	env := &Env{}
	mustEqualGolden(t, Dispatch("/queue write a test", env), "queue_queued.txt")
	if len(env.Queue) != 1 || env.Queue[0] != "write a test" {
		t.Fatalf("queued: %#v", env.Queue)
	}
	got = Dispatch("/queue list", env)
	if !strings.Contains(got.Output, "Queue (1 pending):") || !strings.Contains(got.Output, "1. write a test") {
		t.Fatalf("list: %q", got.Output)
	}
	got = Dispatch("/q edit 1 write two", env)
	if !strings.Contains(got.Output, "Updated queue item 1: write two") || env.Queue[0] != "write two" {
		t.Fatalf("edit: %q %#v", got.Output, env.Queue)
	}
	Dispatch("/queue add also", env)
	got = Dispatch("/queue move 2 1", env)
	if !strings.Contains(got.Output, "Moved queue item 2 to 1.") || env.Queue[0] != "also" {
		t.Fatalf("move: %q %#v", got.Output, env.Queue)
	}
	got = Dispatch("/queue rm 1", env)
	if !strings.Contains(got.Output, "Removed queue item 1: also") || len(env.Queue) != 1 {
		t.Fatalf("rm: %q %#v", got.Output, env.Queue)
	}
	got = Dispatch("/queue clear", env)
	if !strings.Contains(got.Output, "Cleared 1 queued prompt.") || len(env.Queue) != 0 {
		t.Fatalf("clear: %q", got.Output)
	}
	// "clear the logs" is still a prompt, not the clear verb.
	got = Dispatch("/queue clear the logs", env)
	if !strings.Contains(got.Output, "Queued: clear the logs") || len(env.Queue) != 1 {
		t.Fatalf("clear the logs: %q %#v", got.Output, env.Queue)
	}

	mustEqualGolden(t, Dispatch("/steer", &Env{}), "steer_usage.txt")
	env = &Env{}
	got = Dispatch("/s hello there", env)
	if !strings.Contains(got.Output, "No agent running; queued as next turn: hello there") || len(env.Queue) != 1 {
		t.Fatalf("steer idle: %q %#v", got.Output, env.Queue)
	}
	got = Dispatch("/steer later", &Env{AgentRunning: true, HasAgent: true, SlashCommand: func(command, args string) Result {
		return Result{Output: "steered " + args}
	}})
	if !strings.Contains(got.Output, "steered later") {
		t.Fatalf("steer live: %q", got.Output)
	}

	mustEqualGolden(t, Dispatch("/copy", &Env{}), "copy_empty.txt")
	got = Dispatch("/copy", &Env{History: []HistoryMessage{{Role: "assistant", Content: "hi"}}})
	if !strings.Contains(got.Output, "Error: /copy is not implemented yet") {
		t.Fatalf("copy with text: %q", got.Output)
	}
}

func mustReadP6(t *testing.T, name string) string {
	t.Helper()
	return p6Golden(t, name)
}

func TestInsightsDebugApprovalsBgReasoning(t *testing.T) {
	mustEqualGolden(t, Dispatch("/insights", &Env{}), "insights_empty.txt")
	got := Dispatch("/insights 7 --source telegram --days 5", &Env{HasSessionDB: true, Insights: func(days int, source string) string {
		if days != 5 || source != "telegram" {
			t.Fatalf("insights arguments: %v %v", days, source)
		}
		return "report\n"
	}})
	if got.Output != "report\n\n" {
		t.Fatalf("insights with db: %q", got.Output)
	}
	if got := Dispatch("/insights --days bad", &Env{}); got.Output != "  Invalid --days value: bad\n" {
		t.Fatal(got.Output)
	}

	mustEqualGolden(t, Dispatch("/debug", &Env{}), "debug_privacy.txt")
	for _, needle := range []string{"sk-", "xoxb-", "ghp_", "AKIA", "Bearer "} {
		if strings.Contains(Dispatch("/debug", &Env{}).Output, needle) {
			t.Fatalf("debug typography leaked a credential-shaped token")
		}
	}
	got = Dispatch("/debug upload", &Env{})
	if !strings.Contains(got.Output, "Error: /debug is not implemented yet") {
		t.Fatalf("debug upload: %q", got.Output)
	}

	mustEqualGolden(t, Dispatch("/approvals", &Env{}), "approvals_smart.txt")
	mustEqualGolden(t, Dispatch("/approvals banana", &Env{}), "approvals_usage.txt")
	env := &Env{ApprovalMode: "smart"}
	got = Dispatch("/approvals off", env)
	if !strings.Contains(got.Output, "Error: /approvals is not implemented yet") || env.ApprovalMode != "smart" {
		t.Fatalf("slash package must not implicitly write a profile: %q", got.Output)
	}
	var persisted string
	env.SetApprovalMode = func(mode string) (string, error) { persisted = mode; return mode, nil }
	got = Dispatch("/approvals off", env)
	if persisted != "off" || env.ApprovalMode != "off" || !strings.Contains(got.Output, "Approval mode: off") {
		t.Fatalf("approval mode did not persist: %q %q", persisted, got.Output)
	}

	mustEqualGolden(t, Dispatch("/bg", &Env{}), "bg_usage.txt")
	got = Dispatch("/bg do something", &Env{})
	if !strings.Contains(got.Output, "Error: /bg is not implemented yet") {
		t.Fatalf("bg spawn: %q", got.Output)
	}
	mustEqualGolden(t, Dispatch("/btw", &Env{}), "btw_usage.txt")

	mustEqualGolden(t, Dispatch("/reasoning", &Env{}), "reasoning_status.txt")
	got = Dispatch("/reasoning high", &Env{})
	if !strings.Contains(got.Output, "Error: /reasoning is not implemented yet") {
		t.Fatalf("reasoning set: %q", got.Output)
	}
}

func TestP6cGoldensHaveNoSecrets(t *testing.T) {
	dir := "../../testdata/golden/p6"
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(dir + "/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, needle := range []string{"sk-live", "xoxb-", "ghp_", "AKIA", "-----BEGIN"} {
			if strings.Contains(s, needle) {
				t.Fatalf("%s contains a credential-shaped needle", e.Name())
			}
		}
	}
}
