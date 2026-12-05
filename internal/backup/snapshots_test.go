package backup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeManifest(t *testing.T, dir string, m map[string]any) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListQuickSnapshotsEmpty(t *testing.T) {
	home := t.TempDir()
	if got := ListQuickSnapshots(home, 20); len(got) != 0 {
		t.Fatalf("want empty, got %#v", got)
	}
}

func TestListQuickSnapshotsOrderAndFields(t *testing.T) {
	home := t.TempDir()
	root := QuickRoot(home)
	writeManifest(t, filepath.Join(root, "20260101_100000"), map[string]any{
		"id": "20260101_100000", "file_count": 3, "total_size": 2048, "label": "TESTONLY-older",
	})
	writeManifest(t, filepath.Join(root, "20260102_120000"), map[string]any{
		"id": "20260102_120000", "file_count": 10, "total_size": 5 * 1024 * 1024, "label": "TESTONLY-newer",
	})
	_ = os.MkdirAll(filepath.Join(root, ".hidden"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "partial.partial"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "20251201_000000"), 0o755) // no manifest → skip

	got := ListQuickSnapshots(home, 20)
	if len(got) != 2 {
		t.Fatalf("want 2, got %#v", got)
	}
	if got[0].ID != "20260102_120000" || got[0].Label != "TESTONLY-newer" || got[0].FileCount != 10 {
		t.Fatalf("newest first: %#v", got[0])
	}
	if got[1].ID != "20260101_100000" {
		t.Fatalf("older second: %#v", got[1])
	}
}

func TestListQuickSnapshotsCorruptManifest(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(QuickRoot(home), "20260103_010101")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ListQuickSnapshots(home, 5)
	if len(got) != 1 || got[0].ID != "20260103_010101" || got[0].FileCount != 0 {
		t.Fatalf("corrupt → id+zeros: %#v", got)
	}
}

func TestListQuickSnapshotsRefuseSymlinkRoot(t *testing.T) {
	home := t.TempDir()
	real := t.TempDir()
	if err := os.Symlink(real, QuickRoot(home)); err != nil {
		t.Skip("symlink:", err)
	}
	if got := ListQuickSnapshots(home, 5); len(got) != 0 {
		t.Fatalf("symlink root must be refused, got %#v", got)
	}
}

func TestListQuickSnapshotsDoesNotWrite(t *testing.T) {
	home := t.TempDir()
	_ = ListQuickSnapshots(home, 5)
	if _, err := os.Stat(QuickRoot(home)); !os.IsNotExist(err) {
		t.Fatalf("list must not create state-snapshots: %v", err)
	}
}

func TestFormatSnapshotListEmpty(t *testing.T) {
	out := FormatSnapshotList(nil, "~/.hermes")
	if out != "  No state snapshots yet.\n  Create one: /backup snapshot create [label]\n" {
		t.Fatalf("empty typography: %q", out)
	}
}

func TestFormatSnapshotListHeader(t *testing.T) {
	out := FormatSnapshotList([]Snapshot{{
		ID: "20260102_120000", FileCount: 2, TotalSize: 1500, Label: "TESTONLY-a",
	}}, "~/.hermes")
	if !strings.Contains(out, "State snapshots (~/.hermes/state-snapshots/):") {
		t.Fatalf("header: %q", out)
	}
	if !strings.Contains(out, "TESTONLY-a") || !strings.Contains(out, "20260102_120000") {
		t.Fatalf("row: %q", out)
	}
	if !strings.Contains(out, "1 KB") {
		t.Fatalf("size unit: %q", out)
	}
}

func TestFormatSizeOfficial(t *testing.T) {
	if FormatSize(500) != "500 B" {
		t.Fatalf("%q", FormatSize(500))
	}
	if FormatSize(1536) != "2 KB" { // official %.0f rounds 1.5 → 2
		t.Fatalf("%q", FormatSize(1536))
	}
	if FormatSize(5*1024*1024) != "5.0 MB" {
		t.Fatalf("%q", FormatSize(5*1024*1024))
	}
}

func TestFormatBackupUsage(t *testing.T) {
	out := FormatBackupUsage()
	if !strings.HasPrefix(out, "  Usage: /backup <subcommand>\n") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "/backup snapshot") || !strings.Contains(out, "/backup export") {
		t.Fatalf("%q", out)
	}
}
