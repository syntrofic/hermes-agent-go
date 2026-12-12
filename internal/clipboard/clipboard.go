// Package clipboard handles only the invoking device's native clipboard.
// It does not initialize profiles, plugins, or a gateway.
package clipboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"golang.org/x/sys/unix"
)

type Result struct {
	OK              bool
	Path, MIME      string
	Bytes           int64
	Reason, Message string
	Tools           []string
}

type backend struct {
	platform     string
	wsl, wayland bool
	available    func(string) bool
	run          func(seconds int, stdin []byte, argv ...string) ([]byte, bool)
}

func local() backend {
	wsl := false
	if runtime.GOOS == "linux" {
		b, _ := os.ReadFile("/proc/version")
		wsl = bytes.Contains(bytes.ToLower(b), []byte("microsoft"))
	}
	return backend{platform: runtime.GOOS, wsl: wsl, wayland: os.Getenv("WAYLAND_DISPLAY") != "", available: func(name string) bool { _, err := exec.LookPath(name); return err == nil }, run: run}
}

func run(seconds int, stdin []byte, argv ...string) ([]byte, bool) {
	res := proc.Run(context.Background(), proc.Cmd{Argv: argv, Stdin: stdin, Env: proc.EnvList(proc.HermesSubprocessEnv(nil, false)), Timeout: time.Duration(seconds) * time.Second, MaxOutput: 128 << 20})
	return res.Stdout, res.Err == nil && !res.TimedOut && !res.Truncated && res.ExitCode == 0
}

func (b backend) tools() []string {
	switch b.platform {
	case "darwin":
		return []string{"pngpaste", "osascript"}
	case "windows":
		return []string{"powershell", "pwsh"}
	}
	var candidates []string
	if b.wsl {
		candidates = append(candidates, "powershell.exe")
	}
	if b.wayland {
		candidates = append(candidates, "wl-paste")
	}
	return append(candidates, "xclip")
}

func MIME(head []byte) string {
	if len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP" {
		return "image/webp"
	}
	for _, item := range [][2]string{{"\x89PNG\r\n\x1a\n", "image/png"}, {"\xff\xd8\xff", "image/jpeg"}, {"GIF8", "image/gif"}, {"BM", "image/bmp"}, {"II*\x00", "image/tiff"}, {"MM\x00*", "image/tiff"}} {
		if bytes.HasPrefix(head, []byte(item[0])) {
			return item[1]
		}
	}
	return "application/octet-stream"
}

func Extract(destination string) (int, Result) { return local().extract(destination) }
func Save(destination string) bool             { code, _ := Extract(destination); return code == 0 }
func HasImage() bool                           { return local().image("") }

func (b backend) extract(destination string) (int, Result) {
	if destination == "~" || strings.HasPrefix(destination, "~/") {
		if dir, err := os.UserHomeDir(); err == nil {
			destination = filepath.Join(dir, strings.TrimPrefix(strings.TrimPrefix(destination, "~"), "/"))
		}
	}
	path, err := filepath.Abs(destination)
	fail := func(message string) (int, Result) {
		return 4, Result{Reason: "write_failed", Message: fmt.Sprintf("cannot write %s: %s", path, message)}
	}
	if err != nil {
		return fail(err.Error())
	}
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return fail(err.Error())
	}
	if unix.Access(parent, unix.W_OK) != nil {
		return fail("directory is not writable")
	}
	old, err := os.Stat(path)
	if _, e := os.Lstat(path); e == nil && (err != nil || !old.Mode().IsRegular() || unix.Access(path, unix.W_OK) != nil) {
		return fail("file is not writable")
	}
	dir, err := os.MkdirTemp(parent, ".hermes-clipboard-")
	if err != nil {
		return fail(err.Error())
	}
	defer os.RemoveAll(dir)
	staged := filepath.Join(dir, filepath.Base(path))
	if b.image(staged) {
		info, err := os.Lstat(staged)
		if err != nil {
			return fail(err.Error())
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fail("invalid clipboard output")
		}
		f, err := os.Open(staged)
		if err != nil {
			return fail(err.Error())
		}
		head, err := io.ReadAll(io.LimitReader(f, 16))
		f.Close()
		if err != nil {
			return fail(err.Error())
		}
		if old != nil {
			if err := os.Chmod(staged, old.Mode()&(os.ModePerm|os.ModeSetgid|os.ModeSetuid|os.ModeSticky)); err != nil {
				return fail(err.Error())
			}
		}
		if err := os.Rename(staged, path); err != nil {
			return fail(err.Error())
		}
		return 0, Result{OK: true, Path: path, MIME: MIME(head), Bytes: info.Size()}
	}
	candidates := b.tools()
	for _, command := range candidates {
		if b.available(command) {
			return 1, Result{Reason: "no_image", Message: "the clipboard holds no image"}
		}
	}
	return 3, Result{Reason: "no_tool", Tools: candidates, Message: "no clipboard tool found; install one of: " + strings.Join(candidates, ", ")}
}

func RemoteShell() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CLIENT") != ""
}
func WriteText(text string) bool { return local().writeText(text) }
func (b backend) writeText(text string) bool {
	data := []byte(text)
	command := func(name string, args ...string) bool {
		_, ok := b.run(10, data, append([]string{name}, args...)...)
		return ok
	}
	powershell := func(name string) bool {
		expr := "Set-Clipboard -Value ([System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(data) + "')))"
		_, ok := b.run(10, nil, name, "-NoProfile", "-NonInteractive", "-Command", expr)
		return ok
	}
	switch b.platform {
	case "darwin":
		return command("pbcopy")
	case "windows":
		return powershell("powershell")
	}
	return b.wsl && powershell("powershell.exe") || b.wayland && command("wl-copy", "--type", "text/plain") || command("xclip", "-selection", "clipboard", "-in") || command("xsel", "--clipboard", "--input")
}
