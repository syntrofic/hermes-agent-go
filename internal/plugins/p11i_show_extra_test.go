package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestFormatSignInLineRequiresAuthOnly(t *testing.T) {
	if got := plugins.FormatSignInLine(nil); got != "" {
		t.Fatalf("%q", got)
	}
	got := plugins.FormatSignInLine([]string{"openai", "anthropic"})
	want := "Sign-in: Uses your sign-in for: openai, anthropic (Hermes sends the requests; the plugin never receives the token)"
	if got != want {
		t.Fatalf("%q", got)
	}
	// Must not invent OAuth hermes auth add wording.
	if strings.Contains(got, "hermes auth") || strings.Contains(strings.ToLower(got), "token url") {
		t.Fatalf("OAuth leftover leaked: %q", got)
	}
}

func TestCountSettingsSchemaAndRequiresEnv(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-settings", ""+
		"name: testonly-settings\n"+
		"version: \"1\"\n"+
		"config_schema:\n"+
		"  endpoint:\n"+
		"    type: string\n"+
		"  api_key:\n"+
		"    type: secret\n"+
		"    env: TESTONLY_PLUGIN_API_KEY\n"+
		"  model:\n"+
		"    type: string\n"+ // reserved root → skipped
		"requires_env:\n"+
		"  - TESTONLY_OTHER_ENV\n"+
		"  - name: TESTONLY_PLUGIN_API_KEY\n"+ // already covered by secret env → skip
		"  - name: TESTONLY_NAMED\n"+
		"    password: true\n")
	n := plugins.CountSettingsFields("testonly-settings", dir)
	// endpoint + api_key + TESTONLY_OTHER_ENV + TESTONLY_NAMED = 4 (model reserved skipped; api_key env dup skipped)
	if n != 4 {
		t.Fatalf("count=%d want 4", n)
	}
	line := plugins.FormatSettingsLine(n, "testonly-settings")
	if line != "Settings: 4 — edit with hermes plugins config testonly-settings" {
		t.Fatalf("%q", line)
	}
}

func TestCountSettingsDoesNotReadEnvFile(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-nosecretread", ""+
		"name: testonly-nosecretread\n"+
		"config_schema:\n"+
		"  token:\n"+
		"    type: secret\n"+
		"    env: TESTONLY_SHOULD_NOT_READ\n")
	// Plant a fake .env under hermes home — counting must not need/open it.
	envPath := filepath.Join(home, ".env")
	if err := os.WriteFile(envPath, []byte("TESTONLY_SHOULD_NOT_READ=super-secret-value-do-not-print\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := plugins.CountSettingsFields("testonly-nosecretread", dir)
	if n != 1 {
		t.Fatalf("count=%d", n)
	}
	// Ensure our public formatters never echo the planted value.
	out := plugins.FormatShow(
		plugins.Entry{Name: "testonly-nosecretread", Source: "user", Key: "testonly-nosecretread", Dir: dir},
		plugins.ManifestMeta{},
		"not enabled",
		plugins.ShowExtra{Settings: plugins.FormatSettingsLine(n, "testonly-nosecretread")},
	)
	if strings.Contains(out, "super-secret") || strings.Contains(out, "TESTONLY_SHOULD_NOT_READ=") {
		t.Fatalf("secret value leaked into show output")
	}
}

func TestFormatShowSignInAndSettingsOrder(t *testing.T) {
	e := plugins.Entry{Name: "demo", Version: "1", Source: "user", Key: "demo"}
	meta := plugins.ManifestMeta{Emits: []string{"a"}, Listens: []string{"b"}, RequiresAuth: []string{"openai"}}
	extra := plugins.ShowExtra{
		RunsIn:   "Runs in: Hermes process — portable plugin (no Python): runs anywhere",
		SignIn:   plugins.FormatSignInLine(meta.RequiresAuth),
		Settings: plugins.FormatSettingsLine(2, "demo"),
	}
	out := plugins.FormatShow(e, meta, "enabled", extra)
	runs := strings.Index(out, "Runs in:")
	sign := strings.Index(out, "Sign-in:")
	emits := strings.Index(out, "Emits:")
	settings := strings.Index(out, "Settings:")
	if !(runs < sign && sign < emits && emits < settings) {
		t.Fatalf("order wrong: %q", out)
	}
}

func TestReadManifestMetaRequiresAuth(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-auth", ""+
		"name: testonly-auth\n"+
		"requires_auth:\n"+
		"  - openai\n"+
		"  - ' anthropic '\n"+
		"emits:\n"+
		"  - ping\n")
	meta := plugins.ReadManifestMeta(dir)
	if strings.Join(meta.RequiresAuth, ",") != "openai,anthropic" {
		t.Fatalf("%#v", meta.RequiresAuth)
	}
}
