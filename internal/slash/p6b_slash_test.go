package slash

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func p6Golden(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../../testdata/golden/p6", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustEqualGolden(t *testing.T, got Result, name string) {
	t.Helper()
	want := p6Golden(t, name)
	if got.NotSlash || got.Exit {
		t.Fatalf("%s flags: %+v", name, got)
	}
	if got.Output != want {
		t.Fatalf("%s typography\n got: %q\nwant: %q", name, got.Output, want)
	}
}

func TestStatusTypography(t *testing.T) {
	env := &Env{
		SessionID:    "20260115_120000_abcdef",
		HomeDisplay:  "~/.hermes",
		Model:        "mock-model",
		Provider:     "openai",
		Created:      "2026-01-15 12:00",
		LastActivity: "2026-01-15 12:00",
	}
	mustEqualGolden(t, Dispatch("/status", env), "status.txt")

	env.Title = "Demo"
	env.Reasoning = "medium (display: on)"
	env.Approvals = "default"
	env.YOLO = true
	env.Context = "80% left · 1,024 / 5,120 tokens used"
	env.LastActivity = "2026-01-15 13:00"
	env.Tokens = 1234
	env.AgentRunning = true
	mustEqualGolden(t, Dispatch("/status", env), "status_optional.txt")
}

func TestConfigTypography(t *testing.T) {
	env := &Env{
		Model:         "mock-model",
		BaseURL:       "http://127.0.0.1:9",
		APIKeyDisplay: "Not set!",
		TerminalEnv:   "local",
		WorkingDir:    "/tmp/hermes-fixture-cwd",
		TimeoutSec:    "180s",
		MaxTurns:      "unlimited",
		SessionStart:  "2026-01-15 12:00:00",
		ConfigFile:    "~/.hermes/config.yaml",
		ConfigStatus:  "(not found)",
	}
	mustEqualGolden(t, Dispatch("/config", env), "config.txt")
	// Mask typography uses a clearly fake test value only; never a realistic token.
	env.APIKeyDisplay = "TESTONLY...-key"
	got := Dispatch("/config", env)
	if !strings.Contains(got.Output, "TESTONLY...-key") || !strings.Contains(got.Output, "API Key:") {
		t.Fatalf("masked key typography: %q", got.Output)
	}
	if strings.Contains(got.Output, "TESTONLY-fake-key") {
		t.Fatal("raw fixture leaked")
	}
}

func TestHistoryTypography(t *testing.T) {
	mustEqualGolden(t, Dispatch("/history", &Env{}), "history_empty.txt")
	env := &Env{History: []HistoryMessage{
		{Role: "user", Content: "hello there"},
		{Role: "assistant", Content: "hi, how can I help?"},
		{Role: "tool", Content: "ignored-1"},
		{Role: "tool", Content: "ignored-2"},
		{Role: "user", Content: "thanks"},
		{Role: "assistant", Content: "", ToolCalls: 1},
	}}
	mustEqualGolden(t, Dispatch("/history", env), "history_messages.txt")
}

func TestNewAndClearTypography(t *testing.T) {
	env := &Env{SessionID: "old", History: []HistoryMessage{{Role: "user", Content: "x"}}, MessageCount: 1}
	mustEqualGolden(t, Dispatch("/new", env), "cancelled_new.txt")
	if env.SessionID != "old" || len(env.History) != 1 {
		t.Fatalf("cancelled /new must not mutate: %+v", env)
	}
	mustEqualGolden(t, Dispatch("/clear", env), "cancelled_clear.txt")
	if env.SessionID != "old" || len(env.History) != 1 {
		t.Fatalf("cancelled /clear must not mutate: %+v", env)
	}

	got := Dispatch("/new now", env)
	mustEqualGolden(t, got, "new_session.txt")
	if env.SessionID == "old" || len(env.History) != 0 || env.MessageCount != 0 || env.Title != "" {
		t.Fatalf("/new now did not reset: %+v", env)
	}
	if len(env.SessionID) < len("20060102_150405_abcdef") {
		t.Fatalf("session id %q", env.SessionID)
	}

	env.MintSessionID = func() string { return "20260115_120000_newid" }
	got = Dispatch("/new --yes Demo", env)
	mustEqualGolden(t, got, "new_session_titled.txt")
	if env.SessionID != "20260115_120000_newid" || env.Title != "Demo" {
		t.Fatalf("/new --yes Demo: %+v", env)
	}

	// /reset is the official alias of /new; skip token still required.
	env.SkipDestructiveConfirm = false
	env.History = []HistoryMessage{{Role: "user", Content: "z"}}
	got = Dispatch("/reset -y", env)
	mustEqualGolden(t, got, "new_session.txt")
	if len(env.History) != 0 {
		t.Fatal("/reset -y should reset history")
	}

	env.History = []HistoryMessage{{Role: "user", Content: "z"}}
	env.SkipDestructiveConfirm = true
	got = Dispatch("/clear", env)
	mustEqualGolden(t, got, "clear_fresh.txt")
	if len(env.History) != 0 {
		t.Fatal("/clear with gate off should reset")
	}
	got = Dispatch("/clear now", &Env{History: []HistoryMessage{{Role: "user", Content: "z"}}})
	mustEqualGolden(t, got, "clear_fresh.txt")
}

func TestResumeTypography(t *testing.T) {
	mustEqualGolden(t, Dispatch("/resume", &Env{HasSessionDB: true}), "resume_usage_empty.txt")
	mustEqualGolden(t, Dispatch("/resume missing-id", &Env{HasSessionDB: true}), "resume_not_found.txt")

	sess := RecentSession{ID: "20260115_120000_abcdef", Title: "Demo"}
	env := &Env{
		SessionID:    "20260115_120000_abcdef",
		HasSessionDB: true,
		Recent:       []RecentSession{sess},
	}
	mustEqualGolden(t, Dispatch("/resume 1", env), "resume_already_on.txt")
	mustEqualGolden(t, Dispatch("/resume 20260115_120000_abcdef", env), "resume_already_on.txt")

	env = &Env{
		SessionID:    "current",
		HasSessionDB: true,
		Recent:       []RecentSession{{ID: "20260115_120000_abcdef"}},
	}
	mustEqualGolden(t, Dispatch("/resume 20260115_120000_abcdef", env), "resume_empty.txt")
	if env.SessionID != "20260115_120000_abcdef" {
		t.Fatalf("resume did not switch: %q", env.SessionID)
	}

	env = &Env{
		SessionID:    "current",
		HasSessionDB: true,
		Recent:       []RecentSession{sess},
		Histories: map[string][]HistoryMessage{
			"20260115_120000_abcdef": {
				{Role: "user", Content: "hello"},
				{Role: "assistant", Content: "hi"},
			},
		},
	}
	mustEqualGolden(t, Dispatch("/resume Demo", env), "resume_one.txt")
	if env.SessionID != "20260115_120000_abcdef" || env.Title != "Demo" || len(env.History) != 2 {
		t.Fatalf("resume by title: %+v", env)
	}

	got := Dispatch("/resume 9", &Env{HasSessionDB: true, Recent: []RecentSession{sess}})
	if !strings.Contains(got.Output, "Resume index 9 is out of range.") {
		t.Fatalf("out of range: %q", got.Output)
	}
	if !strings.Contains(got.Output, "Use `/resume` with no arguments") {
		t.Fatalf("out of range hint: %q", got.Output)
	}

	// /resume all|full|search stay explicit not-implemented (subset, not official browse modes).
	for _, cmd := range []string{"/resume all", "/resume full", "/resume search demo"} {
		got := Dispatch(cmd, &Env{HasSessionDB: true})
		if !strings.Contains(got.Output, "Session not found:") && !strings.Contains(got.Output, "not implemented") {
			// "all" is a target name, not a subcommand in this subset — official
			// would treat it as a title/id. We document that all/full/search
			// special modes are not ported; a miss is not-found, not a fake list.
			if !strings.Contains(got.Output, "Session not found: all") &&
				!strings.Contains(got.Output, "Session not found: full") &&
				!strings.Contains(got.Output, "Session not found: search") {
				t.Fatalf("%s: %q", cmd, got.Output)
			}
		}
	}
}

func TestHistoryRecentFallback(t *testing.T) {
	env := &Env{
		NowUnix: 1_768_003_200, // 2026-01-15 12:00:00 UTC
		Recent: []RecentSession{{
			ID:         "20260115_110000_abc123",
			Title:      "Prior",
			Preview:    "last line",
			LastActive: 1_768_003_200 - 30,
		}},
	}
	got := Dispatch("/history", env)
	if !strings.Contains(got.Output, recentIntro) {
		t.Fatalf("missing intro: %q", got.Output)
	}
	if !strings.Contains(got.Output, "just now") || !strings.Contains(got.Output, "20260115_110000_abc123") {
		t.Fatalf("recent row: %q", got.Output)
	}
	if !strings.Contains(got.Output, resumeHintUsage) || !strings.Contains(got.Output, resumeHintExample) {
		t.Fatalf("resume hints: %q", got.Output)
	}
}
