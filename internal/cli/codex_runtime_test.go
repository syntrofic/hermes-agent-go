package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexRuntimeCommands(t *testing.T) {
	h := oneshotHome(t)
	root := filepath.Join(h, "dummy-codex")
	t.Setenv("CODEX_HOME", root)
	if code, out, se := run("codex-runtime"); code != 0 || se != "" || !strings.Contains(out, "migrate") {
		t.Fatalf("help %d %q %q", code, out, se)
	}
	if e := os.WriteFile(filepath.Join(h, "config.yaml"), []byte("mcp_servers:\n  sample:\n    command: tool\n    timeout: 5\n"), 0600); e != nil {
		t.Fatal(e)
	}
	code, out, se := run("codex-runtime", "migrate", "--dry-run", "--json")
	var report struct {
		Migrated []string
		Target   string `json:"target_path"`
		Dry      bool   `json:"dry_run"`
	}
	if code != 0 || se != "" || json.Unmarshal([]byte(out), &report) != nil || !report.Dry || report.Target != filepath.Join(root, "config.toml") || len(report.Migrated) != 2 {
		t.Fatalf("migrate %d %q %q", code, out, se)
	}
	if _, e := os.Lstat(root); !os.IsNotExist(e) {
		t.Fatal("preview touched target")
	}
}
