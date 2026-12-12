package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestMemoryAliasStatus(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("memory")
	status, want, err := run("memory", "status")
	if code != 0 || status != 0 || err != "" || se != "" || so != want || !strings.Contains(so, "Memory status") {
		t.Fatalf("memory %d %q %q, status %d %q %q", code, so, se, status, want, err)
	}
}

func TestMemorySetupEmpty(t *testing.T) {
	h := oneshotHome(t)
	before, _ := os.ReadFile(filepath.Join(h, "config.yaml"))
	for name, part := range map[string]string{
		"":             "No memory provider plugins detected.",
		"honcho":       "It is a catalog plugin that is not installed. Install it with: hermes plugins install honcho",
		"non-provider": "Run 'hermes memory setup' to see available providers.",
	} {
		args := []string{"memory", "setup"}
		if name != "" {
			args = append(args, name)
		}
		code, out, se := run(args...)
		if code != 0 || se != "" || !strings.Contains(out, part) {
			t.Fatalf("%q %d %q %q", name, code, out, se)
		}
	}
	after, _ := os.ReadFile(filepath.Join(h, "config.yaml"))
	if string(before) != string(after) {
		t.Fatal("missing provider changed config")
	}
}

const memoryFixture = `
from hermes import MemoryProvider
raise RuntimeError("never execute")
class Sample(MemoryProvider):
    def is_available(self):
        return False
    def get_config_schema(self):
        return [
            {"key":"mode","choices":["remote","local"]},
            {"key":"location","when":{"mode":"remote"},"env_var":"TESTONLY_REMOTE"},
            {"key":"path","default_from":{"field":"mode","map":{"local":"/tmp/example"}},"env_var":"TESTONLY_PATH"},
            {"key":"token","secret":True,"env_var":"TESTONLY_MEMORY_TOKEN","url":"https://example.invalid"},
            {"key":"invalid","env_var":"HERMES_HOME"}
        ]
`

func memoryPlugin(t *testing.T, h string, source string) {
	t.Helper()
	p := filepath.Join(h, "plugins", "sample")
	if e := os.MkdirAll(p, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p, "__init__.py"), []byte(source), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p, "plugin.yaml"), []byte("name: sample-alias\n"), 0600); e != nil {
		t.Fatal(e)
	}
}

func TestMemorySetupPicker(t *testing.T) {
	h := oneshotHome(t)
	memoryPlugin(t, h, memoryFixture)
	t.Setenv("TESTONLY_MEMORY_TOKEN", "")
	t.Setenv("TESTONLY_PATH", "")
	t.Setenv("TESTONLY_REMOTE", "")
	for _, input := range []string{"", "q\n", "1\nq\n", "1\n2\n\n"} {
		code, out, se := runWithStdin(input, "memory", "setup")
		if code != 0 || se != "" || !strings.Contains(out, "Cancelled. No changes saved.") || plugins.ActiveMemoryProvider(h) != "" {
			t.Fatalf("cancel %q %d %q %q", input, code, out, se)
		}
	}
	code, out, se := runWithStdin("1\n2\n\nTESTONLY_PRIVATE\n", "memory", "setup")
	if code != 0 || se != "" || !strings.Contains(out, "sample - — API key / local") || strings.Contains(out, "TESTONLY_PRIVATE") || strings.Contains(out, "location:") || !strings.Contains(out, "Skipping HERMES_HOME") || !strings.Contains(out, "API keys saved to .env") || plugins.ActiveMemoryProvider(h) != "sample" {
		t.Fatalf("wizard %d %q %q", code, out, se)
	}
	env := filepath.Join(h, ".env")
	if st, e := os.Stat(env); e != nil || st.Mode().Perm() != 0600 || os.Getenv("TESTONLY_MEMORY_TOKEN") != "TESTONLY_PRIVATE" || os.Getenv("TESTONLY_PATH") != "/tmp/example" || os.Getenv("HERMES_HOME") != h {
		t.Fatal("unexpected env write")
	}
	cfg, _ := os.ReadFile(filepath.Join(h, "config.yaml"))
	if strings.Contains(string(cfg), "TESTONLY_PRIVATE") {
		t.Fatal("config contained secret")
	}
	code, out, se = run("memory")
	if code != 0 || se != "" || !strings.Contains(out, "sample  (API key / local) ← active") || !strings.Contains(out, "✓ TESTONLY_MEMORY_TOKEN") || strings.Contains(out, "TESTONLY_PRIVATE") {
		t.Fatalf("memory status %d %q %q", code, out, se)
	}
	code, out, se = runWithStdin("2\n", "memory", "setup")
	if code != 0 || se != "" || !strings.Contains(out, "built-in only") || plugins.ActiveMemoryProvider(h) != "" {
		t.Fatalf("builtin %d %q %q", code, out, se)
	}
}

func TestMemorySetupNamedAndDisabled(t *testing.T) {
	h := oneshotHome(t)
	memoryPlugin(t, h, memoryFixture)
	code, out, se := run("memory", "setup", "sample")
	if code != 0 || se != "" || out != "\n  Memory provider: sample\n  Activation saved to config.yaml\n\n" || plugins.ActiveMemoryProvider(h) != "sample" {
		t.Fatalf("named %d %q %q", code, out, se)
	}
	if e := os.WriteFile(filepath.Join(h, "config.yaml"), []byte("memory:\n  provider: sample\n  sample:\n    token: TESTONLY_PRIVATE\nplugins:\n  disabled: [sample-alias]\n"), 0600); e != nil {
		t.Fatal(e)
	}
	code, out, se = run("memory", "status")
	if code != 0 || se != "" || strings.Contains(out, "TESTONLY_PRIVATE") || !strings.Contains(out, "turned off ✗") || !strings.Contains(out, "plugins enable sample.") || strings.Contains(out, "← active") {
		t.Fatalf("parked %d %q %q", code, out, se)
	}
	code, out, se = run("memory", "setup", "sample")
	if code != 0 || se != "" || !strings.Contains(out, "not found.") {
		t.Fatalf("disabled provider %d %q %q", code, out, se)
	}
}

func TestMemorySetupDynamicHook(t *testing.T) {
	h := oneshotHome(t)
	memoryPlugin(t, h, memoryFixture+"\n    def post_setup(self, home, config):\n        raise RuntimeError('TESTONLY')\n")
	code, out, se := run("memory", "setup", "sample")
	if code != 1 || out != "" || !strings.Contains(se, "requires a Python setup hook") || plugins.ActiveMemoryProvider(h) != "" {
		t.Fatalf("dynamic %d %q %q", code, out, se)
	}
}
