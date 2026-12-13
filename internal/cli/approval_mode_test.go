package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
)

func TestClassicREPLApprovalModePersists(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HERMES_HOME", profile)
	t.Setenv("HERMES_MANAGED_DIR", t.TempDir())
	ctx := &Ctx{Args: map[string]any{}, Stdout: &strings.Builder{}, Stderr: &strings.Builder{}}
	env := buildSlashEnv(ctx)
	for _, mode := range []string{"off", "manual", "smart"} {
		got := runSlashQuery(ctx, "/approvals "+mode, env)
		if got != 0 || env.ApprovalMode != mode || !approvals.Bypass(profile) != (mode != "off") {
			t.Fatalf("mode %s: code=%d env=%q output=%q", mode, got, env.ApprovalMode, ctx.Stdout)
		}
		info, err := os.Stat(filepath.Join(profile, "config.yaml"))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("config permissions: %v %v", info, err)
		}
	}
	ctx.Args["yolo"] = true
	locked := buildSlashEnv(ctx)
	if !locked.YOLO || !locked.YOLOLocked {
		t.Fatal("launch yolo was not locked")
	}
	before := locked.ApprovalMode
	runSlashQuery(ctx, "/yolo", locked)
	if !locked.YOLO {
		t.Fatal("locked yolo was disabled")
	}
	if locked.ApprovalMode != before {
		t.Fatal("yolo changed persistent approval mode")
	}
}
