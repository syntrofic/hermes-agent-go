package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKanbanShowConfigFailureLimitTypography(t *testing.T) {
	home := p11mHome(t)
	cfg := "model: mock-model\nkanban:\n  failure_limit: 6\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	seedCLIShow(t, home)
	// seedCLIShow inserts t_cli_show with max_retries NULL — config line must appear.
	code, so, se := run("kanban", "show", "t_cli_show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "  max-retries: 6 (config kanban.failure_limit)\n") {
		t.Fatalf("%q", so)
	}
	if strings.Contains(so, "(default)") {
		t.Fatalf("must not print default when config differs: %q", so)
	}
}

func TestKanbanShowDefaultWhenNoFailureLimit(t *testing.T) {
	home := p11mHome(t)
	// oneshotHome writes model: mock-model only — no kanban.failure_limit.
	seedCLIShow(t, home)
	code, so, se := run("kanban", "show", "t_cli_show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "  max-retries: 2 (default)\n") {
		t.Fatalf("%q", so)
	}
}
