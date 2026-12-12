package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func isolateFull(t *testing.T) string {
	t.Helper()
	root := isolateHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	t.Setenv("SUDO_PASSWORD", "")
	os.Unsetenv("SUDO_PASSWORD")
	t.Setenv("TERMINAL_ENV", "")
	os.Unsetenv("TERMINAL_ENV")
	for _, r := range apiKeyRows {
		for _, k := range r.Env {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
	for _, r := range apiKeyProviderRows {
		for _, k := range r.Env {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
	return root
}

func TestFullStatusLocalSectionsTypography(t *testing.T) {
	isolateFull(t)
	got := FormatFullStatus(FullStatus{
		Project:        "/tmp/fixture-project",
		EnvExists:      false,
		Model:          "(not set)",
		Provider:       "auto",
		Gateway:        Snapshot{Manager: "manual process"},
		Manager:        "systemd (user)",
		Jobs:           "0",
		SessionsActive: "0",
		Platforms:      ConfiguredPlatforms(),
	})
	for _, want := range []string{
		statusHeaderMid,
		"◆ Environment",
		"  Project:      /tmp/fixture-project",
		"  Python:       n/a (hermes-agent-go)",
		"  .env file:    ✗ not found",
		"  Model:        (not set)",
		"  Provider:     auto",
		"◆ API Keys",
		"  OpenRouter    ✗ (not set)",
		"  OpenAI        ✗ (not set)",
		"  Anthropic     ✗ (not set)",
		"◆ Auth Providers",
		"  Nous Portal   ✗ not logged in (run: hermes portal)",
		"  OpenAI Codex  ✗ not logged in (run: hermes model)",
		"  Qwen OAuth    ✗ not logged in (run: hermes model)",
		"  MiniMax OAuth  ✗ not logged in (run: hermes auth add minimax-oauth)",
		"  xAI OAuth     ✗ not logged in (run: hermes auth add xai-oauth)",
		"◆ API-Key Providers",
		"  Z.AI / GLM       ✗ not configured (run: hermes model)",
		"◆ Terminal Backend",
		"  Backend:      local",
		"  Sudo:         ✗ disabled",
		"◆ Messaging Platforms",
		"  Telegram      ✗ not configured",
		"  Discord       ✗ not configured",
		"◆ Gateway Service",
		"  Status:       ✗ stopped",
		"  Manager:      systemd (user)",
		"◆ Scheduled Jobs",
		"  Jobs:         0",
		"◆ Sessions",
		"  Active:       0",
		"  Run 'hermes doctor' for detailed diagnostics",
		"  Run 'hermes setup' to configure",
	} {
		if !strings.Contains(got, want+"\n") && !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "◆ Deep Checks") || strings.Contains(got, "OpenRouter:") && strings.Contains(got, "reachable") {
		t.Fatalf("deep checks leaked into --full typography:\n%s", got)
	}
	if strings.Contains(got, "18789") || strings.Contains(got, "journalctl") {
		t.Fatal("port probe or journalctl typography appeared")
	}
}

func TestFullStatusRedactsSecretsAndSudo(t *testing.T) {
	root := isolateFull(t)
	const (
		orKey = "TESTONLY-openrouter-key-0001"
		sudo  = "TESTONLY-sudo-password"
		tg    = "TESTONLY-telegram-bot-token"
	)
	t.Setenv("OPENROUTER_API_KEY", orKey)
	t.Setenv("SUDO_PASSWORD", sudo)
	t.Setenv("TELEGRAM_BOT_TOKEN", tg)
	if err := os.WriteFile(home.EnvPath(), []byte("OPENAI_API_KEY=TESTONLY-openai-key-0002\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := CollectFullStatus()
	st.Project = "/tmp/fixture-project"
	st.Manager = "systemd (user)"
	got := FormatFullStatus(st)
	for _, secret := range []string{orKey, sudo, tg, "TESTONLY-openai-key-0002"} {
		if strings.Contains(got, secret) {
			t.Fatalf("secret leaked: %q should not appear in typography", "TESTONLY-…")
		}
	}
	masked := RedactKey(orKey)
	if masked == orKey || masked == "(not set)" || masked == "***" && len([]rune(orKey)) >= 12 {
		if masked == orKey {
			t.Fatal("RedactKey returned the raw secret")
		}
	}
	if !strings.Contains(got, "  OpenRouter    ✓ "+RedactKey(orKey)+"\n") {
		t.Fatalf("openrouter typography:\n%s", got)
	}
	if !strings.Contains(got, "  OpenAI        ✓ "+RedactKey("TESTONLY-openai-key-0002")+"\n") {
		t.Fatalf("openai typography from .env:\n%s", got)
	}
	if !strings.Contains(got, "  Sudo:         ✓ enabled\n") {
		t.Fatalf("sudo typography should be enabled without the password:\n%s", got)
	}
	if !strings.Contains(got, "  Telegram      ✓ configured\n") {
		t.Fatalf("telegram typography:\n%s", got)
	}
	if !strings.Contains(got, "  .env file:    ✓ exists\n") {
		t.Fatalf("env exists typography:\n%s", got)
	}
	_ = root
}

func TestFullStatusSessionsAndJobs(t *testing.T) {
	root := isolateFull(t)
	if err := os.MkdirAll(filepath.Join(root, "cron"), 0o700); err != nil {
		t.Fatal(err)
	}
	jobs := "{\n  \"jobs\": [{\"id\": \"abc123abc123\", \"enabled\": true}],\n  \"updated_at\": \"2026-06-15T12:00:00+00:00\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, "cron", "jobs.json"), []byte(jobs), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	// sessions.json keys only; no transcript bodies, no secrets.
	body := "{\n  \"sess-one\": {},\n  \"_meta\": {}\n}\n"
	if err := os.WriteFile(filepath.Join(root, "sessions", "sessions.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	st := CollectFullStatus()
	st.Project = "/tmp/fixture-project"
	st.Manager = "manual process"
	got := FormatFullStatus(st)
	if !strings.Contains(got, "  Jobs:         1 active, 1 total\n") {
		t.Fatalf("jobs typography:\n%s", got)
	}
	if !strings.Contains(got, "  Active:       1 session(s)\n") {
		t.Fatalf("sessions typography:\n%s", got)
	}
}

func TestServiceProbeIsReadOnly(t *testing.T) {
	root := isolateFull(t)
	t.Setenv("HERMES_HOME", filepath.Join(os.Getenv("HOME"), ".hermes"))
	unitDir := filepath.Join(root, "xdg", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(unitDir, "hermes-gateway.service")
	if err := os.WriteFile(unit, []byte("[Service]\nExecStart=/bin/false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := ProbeService()
	if goOS == "linux" && HostKind() == "other" {
		if !info.Installed || info.UnitPath != unit {
			t.Fatalf("expected unit at %s, got %+v", unit, info)
		}
		if info.Running {
			t.Fatal("ProbeService must not report running without a process probe that starts a service")
		}
		if info.Manager != "systemd (user)" {
			t.Fatalf("manager %q", info.Manager)
		}
	}
	// The unit file must still be the fixture we wrote (not rewritten/started).
	raw, err := os.ReadFile(unit)
	if err != nil || !strings.Contains(string(raw), "ExecStart=/bin/false") {
		t.Fatalf("unit file mutated: %v %q", err, raw)
	}
}

func TestRedactKeyTypography(t *testing.T) {
	if RedactKey("") != "(not set)" || RedactKey("   ") != "(not set)" {
		t.Fatalf("empty typography: %q", RedactKey(""))
	}
	short := RedactKey("TESTONLY")
	if short != "***" {
		t.Fatalf("short typography: %q", short)
	}
	long := "TESTONLY-abcdefgh"
	got := RedactKey(long)
	if got == long || !strings.HasPrefix(got, "TEST") || !strings.HasSuffix(got, "efgh") || !strings.Contains(got, "...") {
		t.Fatalf("long typography: %q", got)
	}
}
