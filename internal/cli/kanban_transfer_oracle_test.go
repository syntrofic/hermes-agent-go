package cli

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKanbanTransferMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_transfer.json")
}

// Official kanban import calls safe_extract_targz(allow_symlinks=False):
// a symlink member is rejected and no board is created.
func TestKanbanImportRejectsSymlinkMembers(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HERMES_HOME", filepath.Join(tmp, "home"))
	t.Setenv("HERMES_KANBAN_HOME", "")
	archive := filepath.Join(tmp, "evil.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	manifest := `{"format": "hermes-kanban-board", "format_version": 1}`
	tw.WriteHeader(&tar.Header{Name: "r/", Typeflag: tar.TypeDir, Mode: 0o755})
	tw.WriteHeader(&tar.Header{Name: "r/manifest.json", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(manifest))})
	tw.Write([]byte(manifest))
	tw.WriteHeader(&tar.Header{Name: "r/kanban.db", Typeflag: tar.TypeSymlink, Linkname: "/etc/hostname"})
	tw.Close()
	gz.Close()
	f.Close()

	_, err = importKanbanBoard(archive, "", false)
	if err == nil || !strings.Contains(err.Error(), "Unsupported archive member type: r/kanban.db") {
		t.Fatalf("want unsupported member error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "home", "kanban")); !os.IsNotExist(err) {
		t.Fatalf("import must not create kanban dir, stat err=%v", err)
	}
}

func TestPyJSONDecodeErrorMessages(t *testing.T) {
	for in, want := range map[string]string{
		"not json":   "Expecting value: line 1 column 1 (char 0)",
		"":           "Expecting value: line 1 column 1 (char 0)",
		"  \n  x":    "Expecting value: line 2 column 3 (char 5)",
		`{"a": 1} 2`: "Extra data: line 1 column 10 (char 9)",
		`{"a": 1}`:   "",
	} {
		if got := pyJSONDecodeError(in); got != want {
			t.Errorf("pyJSONDecodeError(%q) = %q, want %q", in, got, want)
		}
	}
}
