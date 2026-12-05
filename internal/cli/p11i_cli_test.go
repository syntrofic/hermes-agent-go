package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p11iHome(t *testing.T) string {
	t.Helper()
	home := oneshotHome(t)
	t.Setenv("OPENAI_API_KEY", "")
	os.Unsetenv("OPENAI_API_KEY")
	return home
}

func TestPluginsShowSignInAndSettings(t *testing.T) {
	home := p11iHome(t)
	dir := filepath.Join(home, "plugins", "testonly-show-extra")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "" +
		"name: testonly-show-extra\n" +
		"version: \"1.0.0\"\n" +
		"description: extras\n" +
		"requires_auth:\n" +
		"  - openai\n" +
		"config_schema:\n" +
		"  endpoint:\n" +
		"    type: string\n" +
		"  api_key:\n" +
		"    type: secret\n" +
		"    env: TESTONLY_SHOW_API_KEY\n" +
		"requires_env:\n" +
		"  - TESTONLY_SHOW_OTHER\n" +
		"emits:\n" +
		"  - ping\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	// Plant secret in .env — show must not print it.
	if err := os.WriteFile(filepath.Join(home, ".env"), []byte("TESTONLY_SHOW_API_KEY=should-never-appear\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, so, se := run("plugins", "show", "testonly-show-extra")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Sign-in: Uses your sign-in for: openai (Hermes sends the requests; the plugin never receives the token)") {
		t.Fatalf("sign-in missing: %q", so)
	}
	if !strings.Contains(so, "Settings: 3 — edit with hermes plugins config testonly-show-extra") {
		t.Fatalf("settings missing: %q", so)
	}
	if !strings.Contains(so, "Runs in: Hermes process — portable plugin (no Python): runs anywhere") {
		t.Fatalf("runs-in drifted: %q", so)
	}
	if !strings.Contains(so, "Emits: ping") {
		t.Fatalf("emits drifted: %q", so)
	}
	if strings.Contains(so, "should-never-appear") || strings.Contains(so, "TESTONLY_SHOW_API_KEY=") {
		t.Fatalf("secret leaked")
	}
	if strings.Contains(so, "hermes auth add") {
		t.Fatalf("OAuth leftover leaked")
	}
}

func TestPluginsShowOmitsEmptySignInSettings(t *testing.T) {
	home := p11iHome(t)
	dir := filepath.Join(home, "plugins", "testonly-bare-show")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-bare-show\nversion: \"1\"\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "show", "testonly-bare-show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if strings.Contains(so, "Sign-in:") || strings.Contains(so, "Settings:") {
		t.Fatalf("empty extras should omit lines: %q", so)
	}
}
