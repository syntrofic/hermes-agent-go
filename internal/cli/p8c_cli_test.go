package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fullStatusHome(t *testing.T) string {
	t.Helper()
	home := gatewayHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("SUDO_PASSWORD", "")
	os.Unsetenv("SUDO_PASSWORD")
	t.Setenv("TERMINAL_ENV", "")
	os.Unsetenv("TERMINAL_ENV")
	for _, k := range []string{
		"OPENROUTER_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY",
		"GOOGLE_API_KEY", "GEMINI_API_KEY", "GITHUB_TOKEN",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	return home
}

func TestStatusFullLocalTypography(t *testing.T) {
	home := fullStatusHome(t)
	const fake = "TESTONLY-openrouter-key-0001"
	if err := os.WriteFile(filepath.Join(home, ".env"), []byte("OPENROUTER_API_KEY="+fake+"\nTELEGRAM_BOT_TOKEN=TESTONLY-telegram-bot-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model:\n  default: fixture-model\n  provider: nous\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("status", "--full")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	for _, want := range []string{
		"☤ Hermes Agent Status",
		"◆ Environment",
		"  Python:       n/a (hermes-agent-go)",
		"  .env file:    ✓ exists",
		"  Model:        fixture-model",
		"  Provider:     nous",
		"◆ API Keys",
		"◆ Auth Providers",
		"  Nous Portal   ✗ not logged in (run: hermes portal)",
		"◆ API-Key Providers",
		"◆ Terminal Backend",
		"  Backend:      local",
		"◆ Messaging Platforms",
		"  Telegram      ✓ configured",
		"◆ Gateway Service",
		"  Status:       ✗ stopped",
		"◆ Scheduled Jobs",
		"  Jobs:         0",
		"◆ Sessions",
		"  Active:       0",
		"  Run 'hermes doctor' for detailed diagnostics",
	} {
		if !strings.Contains(so, want) {
			t.Fatalf("missing %q in\n%s", want, so)
		}
	}
	if strings.Contains(so, fake) || strings.Contains(se, fake) ||
		strings.Contains(so, "TESTONLY-telegram-bot-token") ||
		strings.Contains(so, "◆ Deep Checks") ||
		strings.Contains(so, "18789") {
		t.Fatalf("secret, deep check, or port typography leaked:\nstdout=%s\nstderr=%s", so, se)
	}
	if !strings.Contains(so, "  OpenRouter    ✓ TEST...0001\n") {
		t.Fatalf("expected redacted openrouter typography:\n%s", so)
	}
}

func TestStatusDeepStillExit70(t *testing.T) {
	fullStatusHome(t)
	code, so, se := run("status", "--deep")
	if code != 70 || !strings.Contains(se, "hermes status --deep: not implemented yet") {
		t.Fatalf("deep exit %d stderr=%q stdout=%q", code, se, so)
	}
	if strings.Contains(so, "reachable") || strings.Contains(se, "OPENROUTER") {
		t.Fatal("deep path appeared to probe")
	}
}

func TestStatusFullDoesNotStartGateway(t *testing.T) {
	fullStatusHome(t)
	for _, args := range [][]string{
		{"gateway", "run"},
		{"gateway", "start"},
		{"gateway", "setup"},
		{"gateway", "enroll"},
	} {
		code, _, se := run(args...)
		if code != 70 || !strings.Contains(se, "not implemented yet") {
			t.Fatalf("%v: exit %d stderr=%q", args, code, se)
		}
	}
}
