package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	name := os.Getenv("HERMES_TEST_CLIPBOARD_TOOL")
	if name != "" && len(os.Args) > 1 {
		data := []byte("\x89PNG\r\n\x1a\nimage")
		var err error
		switch {
		case name == "pngpaste" && len(os.Args) >= 2 && strings.HasSuffix(os.Args[1], ".png"):
			err = os.WriteFile(os.Args[1], data, 0644)
		case name == "xclip" && len(os.Args) == 5 && os.Args[4] == "TARGETS":
			_, err = os.Stdout.WriteString("image/png\n")
		case name == "xclip":
			_, err = os.Stdout.Write(data)
		default:
			os.Exit(2)
		}
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestClipboardCLIAndInk(t *testing.T) {
	dir := t.TempDir()
	bindir := filepath.Join(dir, "fake")
	if err := os.MkdirAll(bindir, 0700); err != nil {
		t.Fatal(err)
	}
	// Keep only the fake clipboard tools and the system shell directory, so
	// osascript cannot read the current user's pasteboard.
	t.Setenv("PATH", bindir+string(os.PathListSeparator)+"/bin")
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", filepath.Join(dir, "empty-profile"))
	t.Setenv("HERMES_TUI_DIR", dir)
	dest := filepath.Join(dir, "copies", "photo.png")
	var stdout, stderr bytes.Buffer
	run := func() int {
		stdout.Reset()
		stderr.Reset()
		return Run([]string{"clipboard", "image", "--out", dest, "--json"}, &stdout, &stderr)
	}
	if code := run(); code != 3 || !strings.Contains(stdout.String(), `"reason": "no_tool"`) {
		t.Fatalf("%d %s %s", code, stdout.String(), stderr.String())
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pngpaste", "xclip"} {
		if err := os.Symlink(exe, filepath.Join(bindir, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HERMES_TEST_CLIPBOARD_TOOL", "pngpaste")
	if code := run(); code != 0 || stderr.Len() != 0 {
		t.Fatalf("%d %s %s", code, stdout.String(), stderr.String())
	}
	var result map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || result["ok"] != true || result["path"] != dest || result["mime"] != "image/png" || result["bytes"] != float64(13) {
		t.Fatalf("%v %v", result, err)
	}
	for _, sub := range []string{"scripts", "dist/scripts"} {
		helper := filepath.Join(dir, sub, "clipboard_image.py")
		out := filepath.Join(dir, sub, "out.png")
		prev := os.Stdout
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		var code int
		func() {
			os.Stdout = write
			defer func() { os.Stdout = prev; write.Close() }()
			code = Main([]string{helper, out})
		}()
		raw, err := io.ReadAll(read)
		read.Close()
		if err != nil || code != 0 || string(raw) != "true\n" {
			t.Fatalf("helper: %d %s %v", code, raw, err)
		}
		if data, err := os.ReadFile(out); err != nil || len(data) != 13 {
			t.Fatalf("helper data: %q %v", data, err)
		}
	}
}
