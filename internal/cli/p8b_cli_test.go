package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func gatewayHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	for _, k := range []string{
		"TELEGRAM_BOT_TOKEN", "DISCORD_BOT_TOKEN", "SLACK_BOT_TOKEN", "SLACK_APP_TOKEN",
		"WHATSAPP_ENABLED", "MATRIX_ACCESS_TOKEN", "MATTERMOST_TOKEN",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	return home
}

func TestGatewayCLIStatusAndListNotRunning(t *testing.T) {
	gatewayHome(t)
	code, so, se := run("gateway", "status")
	if code != 0 {
		t.Fatalf("status exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "✗ Gateway is not running\n") ||
		!strings.Contains(so, "  hermes gateway run      # Run in foreground\n") ||
		!strings.Contains(so, "  hermes gateway install  # Install as user service\n") {
		t.Fatalf("status typography:\n%s", so)
	}
	code, so, se = run("gateway", "list")
	if code != 0 || so != "Gateways:\n  ✗ default (current)        — not running\n" {
		t.Fatalf("list typography exit=%d stderr=%q stdout=%q", code, se, so)
	}
}

func TestGatewayCLIStatusRunningFromPidFile(t *testing.T) {
	home := gatewayHome(t)
	if err := os.WriteFile(filepath.Join(home, "gateway.pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("gateway", "status")
	if code != 0 {
		t.Fatalf("status exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "✓ Gateway is running (PID: "+strconv.Itoa(os.Getpid())+")\n") ||
		!strings.Contains(so, "  (Running manually, not as a system service)\n") {
		t.Fatalf("running typography:\n%s", so)
	}
	code, so, se = run("gateway", "list")
	want := "Gateways:\n  ✓ default (current)        — PID " + strconv.Itoa(os.Getpid()) + "\n"
	if code != 0 || so != want {
		t.Fatalf("list running typography exit=%d stderr=%q stdout=%q", code, se, so)
	}
}

func TestAgentStatusCLITypographyAndRedaction(t *testing.T) {
	home := gatewayHome(t)
	const fake = "TESTONLY-telegram-bot-token"
	if err := os.WriteFile(filepath.Join(home, ".env"), []byte("TELEGRAM_BOT_TOKEN="+fake+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model:\n  default: fixture-model\n  provider: nous\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("status")
	if code != 0 {
		t.Fatalf("status exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "☤ Hermes Agent Status") ||
		!strings.Contains(so, "  Model:        fixture-model\n") ||
		!strings.Contains(so, "  Provider:     nous\n") ||
		!strings.Contains(so, "  Providers:    none connected\n") ||
		!strings.Contains(so, "  Gateway:      ✗ stopped\n") ||
		!strings.Contains(so, "  Platforms:    Telegram\n") ||
		!strings.Contains(so, "  Jobs:         0\n") {
		t.Fatalf("agent status typography:\n%s", so)
	}
	if strings.Contains(so, fake) || strings.Contains(se, fake) {
		t.Fatal("token leaked")
	}
}

func TestGatewayLifecycleCommandsStayExit70(t *testing.T) {
	gatewayHome(t)
	for _, args := range [][]string{
		{"gateway"},
		{"gateway", "run"},
		{"gateway", "start"},
		{"gateway", "stop"},
		{"gateway", "restart"},
		{"gateway", "install"},
		{"gateway", "uninstall"},
		{"gateway", "setup"},
		{"gateway", "ensure"},
		{"gateway", "attach"},
		{"gateway", "tickets", "--probe"},
		{"gateway", "tickets", "--serve"},
		{"gateway", "enroll"},
		{"gateway", "migrate"},
		{"status", "--deep"},
		{"status", "--full"},
		{"gateway", "status", "--deep"},
	} {
		code, so, se := run(args...)
		if code != 70 || !strings.Contains(se, "not implemented yet") {
			t.Fatalf("%v: exit %d stderr=%q stdout=%q", args, code, se, so)
		}
		if strings.Contains(so, "listening") || strings.Contains(se, "listening") {
			t.Fatalf("%v appeared to start a listener", args)
		}
	}
}

func TestGatewayTicketsBareIsArgparseError(t *testing.T) {
	gatewayHome(t)
	code, so, se := run("gateway", "tickets")
	if code != 2 {
		t.Fatalf("bare tickets should fail argparse, exit %d stderr=%q stdout=%q", code, se, so)
	}
	if strings.Contains(so, "listen") || strings.Contains(se, "listen") {
		t.Fatal("bare tickets appeared to start a listener")
	}
}

func TestGatewayHelpUnchanged(t *testing.T) {
	gatewayHome(t)
	code, so, se := run("gateway", "--help")
	if code != 0 || !strings.HasPrefix(so, "usage: hermes gateway") {
		t.Fatalf("help broken exit=%d stderr=%q stdout=%q", code, se, so)
	}
}
