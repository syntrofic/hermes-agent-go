package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func setupPicker(t *testing.T) string {
	t.Helper()
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	prev := interactive
	interactive = func(*Ctx) bool { return true }
	t.Cleanup(func() { interactive = prev })
	cfg := "model:\n  provider: local-one\n  default: a\n  api_key: TESTONLY_private\n  base_url: http://127.0.0.1:1/v1\nproviders:\n  local-one:\n    base_url: http://127.0.0.1:1/v1\n    models: [a, b]\n  local-two:\n    base_url: http://127.0.0.1:2/v1\n    models:\n      c: {}\n      d: {}\nextra: keep\n"
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFallbackPickerPreservesPrimary(t *testing.T) {
	path := setupPicker(t)
	auth := filepath.Join(filepath.Dir(path), "auth.json")
	previous := "{\"active_provider\":\"local-one\",\"credential_pool\":{},\"providers\":{}}"
	if err := os.WriteFile(auth, []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{{"1\n1\n", "matches the current primary"}, {"2\n1\n", "Added fallback: c  (via local-two)"}, {"2\n1\n", "already in the fallback chain"}, {"q\n", "No fallback added"}} {
		rc, out, e := runWithStdin(tc.input, "fallback", "add")
		if rc != 0 || !strings.Contains(out, tc.want) || strings.Contains(out+e, "TESTONLY") {
			t.Fatalf("unexpected picker result for %q (rc=%d)", tc.input, rc)
		}
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	chain := FallbackChain(cfg)
	if len(chain) != 1 || authString(chain[0], "provider") != "local-two" || authString(chain[0], "model") != "c" || authString(chain[0], "api_key") != "" {
		t.Fatal("wrong or duplicate fallback")
	}
	main := cfg.M["model"].(*pyval.Map)
	if main.M["api_key"] != "TESTONLY_private" || main.M["provider"] != "local-one" || cfg.M["extra"] != "keep" {
		t.Fatal("primary changed")
	}
	after, err := os.ReadFile(auth)
	if err != nil || string(after) != previous {
		t.Fatal("active credentials changed")
	}
}

func TestModelPickerSwitchDoesNotCarryKey(t *testing.T) {
	path := setupPicker(t)
	rc, out, e := runWithStdin("local-two\nd\n", "model")
	if rc != 0 || strings.Contains(out+e, "TESTONLY") {
		t.Fatalf("model selection failed or printed secret (rc=%d)", rc)
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	main := cfg.M["model"].(*pyval.Map)
	if main.M["api_key"] != nil || main.M["provider"] != "local-two" || main.M["default"] != "d" || main.M["base_url"] != "http://127.0.0.1:2/v1" || cfg.M["extra"] != "keep" {
		t.Fatal("stale route or missing provider")
	}
}

func TestMoaConfigureLocalPreset(t *testing.T) {
	path := setupPicker(t)
	rc, out, e := runWithStdin("1\n2\n2\n2\n1\n", "moa", "configure", "lab")
	if rc != 0 || !strings.Contains(out, "Aggregator is on local-two") || strings.Contains(out+e, "TESTONLY") {
		t.Fatalf("moa configuration failed (rc=%d): %s", rc, e)
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	preset := moaSection(cfg).M["presets"].(*pyval.Map).M["lab"].(*pyval.Map)
	refs := preset.M["reference_models"].([]any)
	if len(refs) != 1 || authString(refs[0].(*pyval.Map), "model") != "b" || authString(preset.M["aggregator"].(*pyval.Map), "model") != "c" {
		t.Fatal("wrong preset persisted")
	}
}
