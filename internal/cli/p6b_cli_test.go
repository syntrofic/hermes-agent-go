package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func slashHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	if err := os.MkdirAll(filepath.Join(home, "uh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TZ", "UTC")
	// No API keys: slash typography must work without a provider, and /config
	// must not print a masked real-looking fixture.
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "")
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model: mock-model\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func runWithStdin(stdin string, args ...string) (int, string, string) {
	var o, e bytes.Buffer
	prev := runStdin
	runStdin = strings.NewReader(stdin)
	defer func() { runStdin = prev }()
	c := Run(args, &o, &e)
	return c, o.String(), e.String()
}

func TestSlashOneshotHelpNotAPrompt(t *testing.T) {
	slashHome(t)
	want, err := os.ReadFile("../../testdata/golden/p6/help.txt")
	if err != nil {
		t.Fatal(err)
	}
	code, so, se := run("-z", "/help")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != string(want) {
		t.Fatalf("oneshot /help typography mismatch (%d vs %d bytes)", len(so), len(want))
	}
	if strings.Contains(so, "MOCK_REPLY") || strings.Contains(se, "base URL") {
		t.Fatalf("slash leaked into the model path: stdout=%q stderr=%q", so, se)
	}
}

func TestSlashChatQueryHelp(t *testing.T) {
	slashHome(t)
	want, err := os.ReadFile("../../testdata/golden/p6/help.txt")
	if err != nil {
		t.Fatal(err)
	}
	code, so, se := run("chat", "-q", "/help")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if so != string(want) {
		t.Fatalf("chat -q /help typography mismatch (%d vs %d bytes)", len(so), len(want))
	}
}

func TestSlashScriptableStdinLoop(t *testing.T) {
	slashHome(t)
	in := "/version\n/new now\n/status\n/clear now\n/quit\n"
	code, so, se := runWithStdin(in, "chat")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.HasPrefix(so, "Hermes Agent v0.23.6") {
		t.Fatalf("version prefix: %q", so)
	}
	if !strings.Contains(so, "(^_^)v New session started!") {
		t.Fatalf("missing /new: %q", so)
	}
	if !strings.Contains(so, "Hermes CLI Status") || !strings.Contains(so, "Session ID:") {
		t.Fatalf("missing /status: %q", so)
	}
	if !strings.Contains(so, "✨ (◕‿◕)✨ Fresh start! Screen cleared and conversation reset.") {
		t.Fatalf("missing /clear: %q", so)
	}
	if !strings.Contains(so, "Goodbye! ☤") {
		t.Fatalf("missing /quit: %q", so)
	}
	if strings.Contains(so, "not implemented yet in hermes-agent-go (see PARITY.md)") {
		t.Fatalf("scriptable chat fell through to not-implemented: %q", so+se)
	}
}

func TestSlashNewCancelledWithoutSkip(t *testing.T) {
	slashHome(t)
	code, so, se := run("-z", "/new")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	want, _ := os.ReadFile("../../testdata/golden/p6/cancelled_new.txt")
	if so != string(want) {
		t.Fatalf("got %q want %q", so, string(want))
	}
}

func TestSlashConfigDoesNotLeakKey(t *testing.T) {
	slashHome(t)
	code, so, se := run("-z", "/config")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if !strings.Contains(so, "(^_^) Configuration") || !strings.Contains(so, "API Key:") {
		t.Fatalf("config typography: %q", so)
	}
	if !strings.Contains(so, "Not set!") {
		t.Fatalf("expected Not set! typography, got %q", so)
	}
	for _, needle := range []string{"sk-", "xoxb-", "ghp_", "AKIA", "Bearer "} {
		if strings.Contains(so, needle) || strings.Contains(se, needle) {
			t.Fatalf("credential-shaped typography leaked")
		}
	}
}

func TestSlashResumeFromStore(t *testing.T) {
	h := slashHome(t)
	db, err := store.Open(store.DefaultPath(home.Dir()))
	if err != nil {
		t.Fatal(err)
	}
	started := float64(time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC).Unix())
	sess, err := db.CreateSession(store.Session{
		ID:            "20260115_120000_abcdef",
		Source:        "local",
		CreatedSource: "cli",
		Title:         "Demo",
		Model:         "mock-model",
		StartedAt:     started,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: sess.ID, Role: "user", Content: "hello", Timestamp: started}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: sess.ID, Role: "assistant", Content: "hi", Timestamp: started + 1}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	code, so, se := run("-z", "/resume 20260115_120000_abcdef")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	want := "  ↻ Resumed session 20260115_120000_abcdef \"Demo\" (1 user message, 2 total)\n"
	if so != want {
		t.Fatalf("resume typography\n got: %q\nwant: %q", so, want)
	}
	_ = h
}

func TestSlashStatusOnOneshotPath(t *testing.T) {
	slashHome(t)
	code, so, se := run("chat", "-q", "/status")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if !strings.HasPrefix(so, "Hermes CLI Status\n") {
		t.Fatalf("status prefix: %q", so)
	}
	if !strings.Contains(so, "Path:") || !strings.Contains(so, "Agent Running: No") {
		t.Fatalf("status fields: %q", so)
	}
}
