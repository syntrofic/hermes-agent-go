package slash

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/backup"
)

func p11zHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	return home
}

func writeSnap(t *testing.T, home, id, label string, files int, size int64) {
	t.Helper()
	dir := filepath.Join(backup.QuickRoot(home), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"id": id, "file_count": files, "total_size": size, "label": label,
	})
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBackupSnapshotListEmpty(t *testing.T) {
	p11zHome(t)
	env := &Env{CLI: true, HomeDisplay: "~/.hermes-fixture"}
	got := Dispatch("/backup snapshot list", env).Output
	want := "  No state snapshots yet.\n  Create one: /backup snapshot create [label]\n"
	if got != want {
		t.Fatalf("empty list: %q", got)
	}
	got = Dispatch("/backup snapshot", env).Output
	if got != want {
		t.Fatalf("default list: %q", got)
	}
}

func TestBackupSnapshotListTypography(t *testing.T) {
	home := p11zHome(t)
	writeSnap(t, home, "20260102_120000", "TESTONLY-a", 2, 1500)
	env := &Env{CLI: true, HomeDisplay: "~/.hermes-fixture"}
	got := Dispatch("/backup snapshot ls", env).Output
	if !strings.Contains(got, "State snapshots (~/.hermes-fixture/state-snapshots/):") {
		t.Fatalf("header: %q", got)
	}
	if !strings.Contains(got, "TESTONLY-a") || !strings.Contains(got, "20260102_120000") {
		t.Fatalf("row: %q", got)
	}
	if !strings.Contains(got, "1 KB") {
		t.Fatalf("size: %q", got)
	}
}

func TestBackupUsageAndMutatorsUnimplemented(t *testing.T) {
	p11zHome(t)
	env := &Env{CLI: true}
	usage := Dispatch("/backup", env).Output
	if !strings.Contains(usage, "Usage: /backup <subcommand>") {
		t.Fatalf("usage: %q", usage)
	}
	for _, cmd := range []string{
		"/backup snapshot create TESTONLY-label",
		"/backup snapshot restore 1",
		"/backup snapshot prune 5",
		"/backup export",
		"/backup import TESTONLY-archive.tar.gz",
	} {
		got := Dispatch(cmd, env).Output
		if !strings.Contains(got, "is not implemented yet in hermes-agent-go.") {
			t.Fatalf("%s → %q", cmd, got)
		}
		if strings.Contains(strings.ToLower(got), "password") || strings.Contains(got, "sk-") {
			t.Fatalf("must not leak secrets: %q", got)
		}
	}
}

func TestRetiredSnapshotPointsAtBackup(t *testing.T) {
	got := Dispatch("/snapshot", &Env{CLI: true}).Output
	if !strings.Contains(got, "`/snapshot` is now `/backup snapshot`.") {
		t.Fatalf("retired: %q", got)
	}
}

func TestBackupSnapshotListDoesNotCreateRoot(t *testing.T) {
	home := p11zHome(t)
	_ = Dispatch("/backup snapshot list", &Env{CLI: true, HomeDisplay: home})
	if _, err := os.Stat(backup.QuickRoot(home)); !os.IsNotExist(err) {
		t.Fatalf("list must not create state-snapshots")
	}
}
