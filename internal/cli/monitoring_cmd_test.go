package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

func TestPauseResumeProfile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	if code, out, err := run("pause", "--reason", "testing"); code != 0 || err != "" || !strings.HasPrefix(out, "⏸️  Hermes paused — reason: testing\n    sentinel: "+filepath.Join(root, "ESTOP")) {
		t.Fatal(code, out, err)
	}
	p := filepath.Join(root, "profiles", "testprofile")
	t.Setenv("HERMES_HOME", p)
	if !estop.Engaged(p) || estop.Reason(p) != "testing" {
		t.Fatal("profile missed root stop")
	}
	if _, err := kanban.DispatchOnce(nil, kanban.DispatchOnceOpts{}); err != nil {
		t.Fatal(err)
	}
	if code, out, err := run("-z", "hello"); code != 0 || !strings.Contains(out, "Hermes is paused (testing)") || err != "" {
		t.Fatal(code, out, err)
	}
	if code, out, err := run("pause", "--reason", "local"); code != 0 || err != "" || !strings.Contains(out, "Still paused — reason: local") {
		t.Fatal(code, out, err)
	}
	if code, out, err := run("resume"); code != 0 || err != "" || !strings.Contains(out, "Hermes resumed") || estop.Engaged(p) {
		t.Fatal(code, out, err)
	}
	if code, out, _ := run("resume"); code != 0 || !strings.Contains(out, "Hermes is not paused") {
		t.Fatal(code, out)
	}
	for _, tc := range []struct{ input, fragment string }{{"/pause server offline", "Paused (reason: server offline)"}, {"/pause", "already paused (reason: server offline)"}, {"/pause off", "Resumed — new work is accepted again."}, {"/pause off", "wasn't paused."}} {
		if out := slash.Dispatch(tc.input, &slash.Env{}); !strings.Contains(out.Output, tc.fragment) {
			t.Fatal(tc.input, out)
		}
	}
}
func TestMonitoringStatus(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	code, out, err := run("monitoring")
	if code != 0 || err != "" || !strings.Contains(out, "Health export:  disabled") {
		t.Fatal(code, out, err)
	}
	cfg := `monitoring:
  gateway_health_export:
    enabled: true
    metrics_enabled: false
    export_interval_seconds: 21
  export:
    otlp:
      enabled: true
      endpoint: https://example.invalid/
`
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, err = run("monitoring", "status")
	if code != 0 || err != "" || !strings.Contains(out, "Metrics:            off (interval 21s)") || !strings.Contains(out, "OTLP endpoint:  https://example.invalid/") {
		t.Fatal(code, out, err)
	}
}
