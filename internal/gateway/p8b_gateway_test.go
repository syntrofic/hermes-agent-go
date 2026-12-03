package gateway

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func isolateHome(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", filepath.Join(root, "uh"))
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	// Do not inherit real messaging credentials from the process environment.
	for _, p := range bundledPlatforms {
		for _, k := range p.Env {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
	return root
}

func TestGatewayStatusNotRunningTypography(t *testing.T) {
	isolateHome(t)
	got := FormatGatewayStatus(Snapshot{Manager: "manual process"}, "other", nil)
	want := "✗ Gateway is not running\n\nTo start:\n  hermes gateway run      # Run in foreground\n  hermes gateway install  # Install as user service\n  sudo hermes gateway install --system  # Install as boot-time system service\n"
	if got != want {
		t.Fatalf("not-running typography:\n got %q\nwant %q", got, want)
	}
}

func TestGatewayStatusRunningManualTypography(t *testing.T) {
	got := FormatGatewayStatus(Snapshot{Running: true, PIDs: []int{4242}, Manager: "manual process"}, "other", nil)
	want := "✓ Gateway is running (PID: 4242)\n  (Running manually, not as a system service)\n\nTo install as a service:\n  hermes gateway install\n  sudo hermes gateway install --system\n"
	if got != want {
		t.Fatalf("running typography:\n got %q\nwant %q", got, want)
	}
}

func TestProbeHomePidFileLiveAndStale(t *testing.T) {
	root := isolateHome(t)
	// Live: this test process.
	live := os.Getpid()
	if err := os.WriteFile(filepath.Join(root, "gateway.pid"), []byte(strconv.Itoa(live)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := ProbeHome(root)
	if !snap.Running || len(snap.PIDs) != 1 || snap.PIDs[0] != live {
		t.Fatalf("live pid file: %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(root, "gateway.pid")); err != nil {
		t.Fatal("pid file was unlinked; probes must stay read-only")
	}

	// JSON record.
	if err := os.WriteFile(filepath.Join(root, "gateway.pid"), []byte(`{"pid":`+strconv.Itoa(live)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	snap = ProbeHome(root)
	if !snap.Running || snap.PIDs[0] != live {
		t.Fatalf("json pid file: %+v", snap)
	}

	// Stale: a pid that cannot be alive.
	if err := os.WriteFile(filepath.Join(root, "gateway.pid"), []byte("999999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap = ProbeHome(root)
	if snap.Running {
		t.Fatalf("stale pid reported running: %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(root, "gateway.pid")); err != nil {
		t.Fatal("stale pid file was unlinked")
	}
}

func TestGatewayListTypography(t *testing.T) {
	root := isolateHome(t)
	// default-only, not running
	got := FormatGatewayList(ListProfiles(), ActiveProfileName())
	want := "Gateways:\n  ✗ default (current)        — not running\n"
	if got != want {
		t.Fatalf("empty list typography:\n got %q\nwant %q", got, want)
	}

	// Named live profile.
	named := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(named, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(named, "config.yaml"), []byte("model: fixture-model\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = FormatGatewayList(ListProfiles(), "default")
	if !strings.Contains(got, "  ✗ default (current)        — not running\n") ||
		!strings.Contains(got, "  ✗ work                     — not running\n") {
		t.Fatalf("named typography:\n%s", got)
	}

	// Empty tree: no default dir.
	t.Setenv("HERMES_HOME", filepath.Join(root, "missing"))
	t.Setenv("HOME", filepath.Join(root, "uh2"))
	if got = FormatGatewayList(ListProfiles(), ActiveProfileName()); got != "No profiles found.\n" {
		t.Fatalf("missing root typography: %q", got)
	}
}

func TestConfiguredPlatformsLocalOnlyAndRedaction(t *testing.T) {
	root := isolateHome(t)
	if labs := ConnectedLabels(); len(labs) != 0 {
		t.Fatalf("expected none configured, got %v", labs)
	}
	const fake = "TESTONLY-telegram-bot-token"
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("TELEGRAM_BOT_TOKEN="+fake+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	labs := ConnectedLabels()
	if len(labs) != 1 || labs[0] != "Telegram" {
		t.Fatalf("telegram labels: %v", labs)
	}
	// Disabled in yaml wins over env.
	if err := os.WriteFile(home.ConfigPath(), []byte("platforms:\n  telegram:\n    enabled: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if labs = ConnectedLabels(); len(labs) != 0 {
		t.Fatalf("explicit disable should win: %v", labs)
	}

	sum := FormatAgentStatus("(not set)", "auto", nil, ConnectedLabels(), false, "stopped", "0")
	if strings.Contains(sum, fake) {
		t.Fatal("secret leaked into status typography")
	}
	status := FormatGatewayStatus(ProbeHome(root), "other", nil)
	if strings.Contains(status, fake) {
		t.Fatal("secret leaked into gateway status typography")
	}
}

func TestAgentStatusTypography(t *testing.T) {
	isolateHome(t)
	got := FormatAgentStatus("(not set)", "auto", nil, nil, false, "stopped", "0")
	if !strings.Contains(got, statusHeaderMid) {
		t.Fatalf("missing header:\n%s", got)
	}
	for _, line := range []string{
		"  Model:        (not set)",
		"  Provider:     auto",
		"  Providers:    none connected",
		"  Gateway:      ✗ stopped",
		"  Platforms:    none configured",
		"  Jobs:         0",
		"  Run 'hermes status --full' for every section",
	} {
		if !strings.Contains(got, line+"\n") {
			t.Fatalf("missing %q in\n%s", line, got)
		}
	}

	root := home.Dir()
	if err := os.MkdirAll(filepath.Join(root, "cron"), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "{\n  \"jobs\": [{\"id\": \"abc123abc123\", \"enabled\": true}, {\"id\": \"def456def456\", \"enabled\": false}],\n  \"updated_at\": \"2026-06-15T12:00:00+00:00\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, "cron", "jobs.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CronJobSummary(root); got != "1 active, 2 total" {
		t.Fatalf("jobs summary: %q", got)
	}

	if err := os.WriteFile(home.ConfigPath(), []byte("model:\n  default: fixture-model\n  provider: nous\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ConfiguredModelLabel() != "fixture-model" {
		t.Fatalf("model label %q", ConfiguredModelLabel())
	}
	if ConfiguredProviderLabel() != "nous" {
		t.Fatalf("provider label %q", ConfiguredProviderLabel())
	}
}

func TestActiveProfileNameOfficial(t *testing.T) {
	root := isolateHome(t)
	if got := ActiveProfileName(); got != "default" {
		t.Fatalf("default: %s", got)
	}
	named := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(named, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", named)
	if got := ActiveProfileName(); got != "work" {
		t.Fatalf("named: %s", got)
	}
	t.Setenv("HERMES_HOME", filepath.Join(root, "elsewhere"))
	if got := ActiveProfileName(); got != "default" {
		t.Fatalf("isolated root: %s", got)
	}
}

func TestProbeDoesNotListenOrDial(t *testing.T) {
	root := isolateHome(t)
	_ = ProbeHome(root)
	_ = ListProfiles()
	_ = ConfiguredPlatforms()
	// There is no listener artifact under the isolated home.
	for _, name := range []string{"listen", "socket", "systemd", "launchd"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			t.Fatalf("unexpected %s artifact", name)
		}
	}
}
