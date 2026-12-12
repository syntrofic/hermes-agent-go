package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func setupWizardTest(t *testing.T) string {
	t.Helper()
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_MANAGED", "")
	t.Setenv("HERMES_SHARED_AUTH_DIR", filepath.Join(dir, "shared"))
	prev := interactive
	interactive = func(*Ctx) bool { return true }
	t.Cleanup(func() { interactive = prev })
	return filepath.Join(dir, "config.yaml")
}

func TestSetupAgentInteractiveAndBackup(t *testing.T) {
	path := setupWizardTest(t)
	previous := "agent:\n  max_turns: 80\nextra: preserve\n"
	if err := os.WriteFile(path, []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	rc, out, e := runWithStdin("123\nnew\n0.75\n", "setup", "agent")
	if rc != 0 || !strings.Contains(out, "Agent Settings configuration complete!") {
		t.Fatalf("rc=%d err=%s", rc, e)
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"agent.max_turns": int64(123), "compression.threshold": 0.75, "display.tool_progress": "new", "extra": "preserve"} {
		got, _ := config.GetNested(cfg, strings.Split(key, "."))
		if got != want {
			t.Errorf("%s = %v, expected %v", key, got, want)
		}
	}
	backups := listConfigBackups(path, "pre-setup")
	if len(backups) != 1 {
		t.Fatal("expected one pre-setup backup")
	}
	data, err := os.ReadFile(backups[0])
	if err != nil || string(data) != previous {
		t.Fatal("backup did not preserve original configuration")
	}
}

func TestSetupSectionPersistence(t *testing.T) {
	path := setupWizardTest(t)
	for _, tc := range []struct{ section, input string }{{"model", "custom\nhttp://127.0.0.1:1/v1\nmodel-a\n"}, {"terminal", "2\n"}, {"telemetry", "n\n"}, {"tts", "openai\n"}, {"gateway", "telegram\nTESTONLY_bot\n42\n"}} {
		rc, out, e := runWithStdin(tc.input, "setup", tc.section)
		if rc != 0 || strings.Contains(out+e, "TESTONLY") {
			t.Fatalf("section %s rc=%d or secret echoed", tc.section, rc)
		}
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"model.provider": "custom", "model.default": "model-a", "terminal.backend": "docker", "telemetry.shared_metrics.send": false, "telemetry.shared_metrics.enabled": false, "tts.provider": "openai"} {
		got, _ := config.GetNested(cfg, strings.Split(key, "."))
		if got != want {
			t.Errorf("%s = %v, expected %v", key, got, want)
		}
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), ".env"))
	if err != nil || !strings.Contains(string(data), "TELEGRAM_BOT_TOKEN=") {
		t.Fatal("missing local gateway configuration")
	}
}

func TestSetupPortalUsesExistingGrant(t *testing.T) {
	path := setupWizardTest(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "auth.json"), []byte(`{"version":1,"providers":{"nous":{"access_token":"TESTONLY_local","inference_base_url":"http://127.0.0.1:1/v1"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"setup", "--portal"}, {"portal"}, {"portal", "login"}} {
		rc, out, e := runWithStdin("model-a\nn\n", args...)
		if rc != 0 || !strings.Contains(out, "Portal setup complete.") || strings.Contains(out+e, "TESTONLY") {
			t.Fatalf("failed or leaked grant for %v", args)
		}
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"model.provider": "nous", "model.default": "model-a", "model.base_url": "http://127.0.0.1:1/v1"} {
		got, _ := config.GetNested(cfg, strings.Split(key, "."))
		if got != want {
			t.Errorf("%s = %v, expected %v", key, got, want)
		}
	}
	if state, err := oauth.DefaultStore().ProviderState("nous"); err != nil || state == nil {
		t.Fatal("lost the existing grant")
	}
}
