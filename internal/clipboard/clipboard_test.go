package clipboard

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// All platform cases use a virtual command table; no test invokes a native
// clipboard API or depends on a graphical session.
func fixtureBackend(platform string, tools ...string) backend {
	return backend{platform: platform, available: func(name string) bool { return slices.Contains(tools, name) }, run: func(int, []byte, ...string) ([]byte, bool) { return nil, false }}
}
func TestClipboardFailureKeepsDestination(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "image.png")
	if err := os.WriteFile(dest, []byte("prior"), 0600); err != nil {
		t.Fatal(err)
	}
	b := fixtureBackend("linux")
	b.wsl, b.wayland = true, true
	if code, res := b.extract(dest); code != 3 || res.Reason != "no_tool" || !slices.Equal(res.Tools, []string{"powershell.exe", "wl-paste", "xclip"}) {
		t.Fatalf("%d %+v", code, res)
	}
	if code, res := b.extract(dir); code != 4 || res.Message != "cannot write "+dir+": file is not writable" {
		t.Fatalf("%d %+v", code, res)
	}
	b = fixtureBackend("darwin", "pngpaste")
	b.run = func(_ int, _ []byte, argv ...string) ([]byte, bool) {
		if argv[0] != "pngpaste" {
			t.Fatal(argv)
		}
		if err := os.WriteFile(argv[1], []byte("partial"), 0644); err != nil {
			t.Fatal(err)
		}
		return nil, false
	}
	if code, res := b.extract(dest); code != 1 || res.Reason != "no_image" {
		t.Fatalf("%d %+v", code, res)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "prior" {
		t.Fatal("overwrote old destination")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("leaked staging: %v %v", entries, err)
	}
}

func TestClipboardWindowsFileDropAndPermissions(t *testing.T) {
	data := []byte("RIFFxxxxWEBPsynthetic")
	dir := t.TempDir()
	dest := filepath.Join(dir, "原图.png")
	if err := os.WriteFile(dest, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	b := fixtureBackend("windows", "powershell", "pwsh")
	b.run = func(_ int, _ []byte, args ...string) ([]byte, bool) {
		if args[0] != "pwsh" {
			return nil, false
		}
		switch script := args[len(args)-1]; {
		case script == "echo ok":
			return []byte("ok\n"), true
		case strings.Contains(script, "FileDropList"):
			return []byte(base64.StdEncoding.EncodeToString(data)), true
		default:
			return []byte("!"), true
		}
	}
	code, res := b.extract(dest)
	if code != 0 || res.Path != dest || res.MIME != "image/webp" || res.Bytes != int64(len(data)) {
		t.Fatalf("%d %+v", code, res)
	}
	if st, err := os.Stat(dest); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %+v %v", st, err)
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("image bytes: %v %v", got, err)
	}
}
func TestClipboardImageBackends(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "clipboard.png")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 4)), nil); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(file, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	b := fixtureBackend("darwin", "osascript")
	b.run = func(_ int, _ []byte, args ...string) ([]byte, bool) {
		if args[2] == "clipboard info" {
			return []byte("«class furl»"), true
		}
		if !strings.HasPrefix(args[2], "POSIX path") {
			t.Fatal(args)
		}
		return []byte(file + "\n"), true
	}
	if !b.image("") {
		t.Fatal("missing macOS Finder photo")
	}
	if code, res := b.extract(dest); code != 0 || res.MIME != "image/png" {
		t.Fatalf("%d %+v", code, res)
	}
	b = fixtureBackend("linux", "powershell.exe", "wl-paste", "xclip")
	b.wsl, b.wayland = true, true
	order := []string{}
	b.run = func(_ int, _ []byte, args ...string) ([]byte, bool) {
		order = append(order, args[0])
		switch args[0] {
		case "powershell.exe":
			return nil, false
		case "wl-paste":
			if args[1] == "--list-types" {
				return []byte("text/plain\nimage/jpeg\nimage/png\n"), true
			}
			if args[2] != "image/png" {
				t.Fatal("PNG not preferred")
			}
			return nil, false
		case "xclip":
			if args[4] == "TARGETS" {
				return []byte("image/png\n"), true
			}
			return []byte("\x89PNG\r\n\x1a\nfake"), true
		}
		return nil, false
	}
	if code, res := b.extract(dest); code != 0 || res.MIME != "image/png" {
		t.Fatalf("%d %+v", code, res)
	}
	if !slices.Equal(order, []string{"powershell.exe", "powershell.exe", "powershell.exe", "wl-paste", "wl-paste", "xclip", "xclip"}) {
		t.Fatal(order)
	}
}
func TestClipboardTextFallback(t *testing.T) {
	b := fixtureBackend("linux")
	b.wsl, b.wayland = true, true
	const text = "hello ' \\n中文"
	calls := []string{}
	b.run = func(seconds int, data []byte, args ...string) ([]byte, bool) {
		calls = append(calls, args[0])
		if seconds != 10 {
			t.Fatal(seconds)
		}
		if args[0] == "powershell.exe" {
			if data != nil || !strings.Contains(args[4], base64.StdEncoding.EncodeToString([]byte(text))) {
				t.Fatalf("unexpected powershell args: %q", args)
			}
		} else if string(data) != text {
			t.Fatal("changed payload")
		}
		return nil, args[0] == "xsel"
	}
	if !b.writeText(text) || !slices.Equal(calls, []string{"powershell.exe", "wl-copy", "xclip", "xsel"}) {
		t.Fatal(calls)
	}
}
