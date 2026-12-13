package cli

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/clipboard"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/imageutil"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
	"golang.org/x/term"
)

// bindSlashAttachments gives the classic REPL a session-owned queue of images.
// The queue is consumed by the next normal turn, including editor and blueprint
// prompts. Bytes are captured when the user attaches them.
func bindSlashAttachments(c *Ctx, env *slash.Env) {
	var images []slash.QueuedImage
	consume := func() []slash.QueuedImage {
		queued := images
		images = nil
		return queued
	}
	attach := func(path string) (string, error) {
		path = strings.TrimSpace(path)
		path = strings.TrimPrefix(path, "file://")
		absolute, err := filepath.Abs(expandSlashHome(path))
		if err != nil {
			return "", err
		}
		st, err := os.Stat(absolute)
		if err != nil || !st.Mode().IsRegular() {
			return "", fmt.Errorf("File not found: %s", path)
		}
		if st.Size() > 32<<20 {
			return "", fmt.Errorf("Image is too large: %s", path)
		}
		data, err := os.ReadFile(absolute)
		if err != nil {
			return "", err
		}
		mime := clipboard.MIME(data)
		if mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" && mime != "image/webp" && mime != "image/bmp" {
			return "", fmt.Errorf("Unsupported image: %s", filepath.Base(path))
		}
		if err := imageutil.ValidateRasterImage(data); err != nil {
			return "", fmt.Errorf("Unsupported image: %s", filepath.Base(path))
		}
		images = append(images, slash.QueuedImage{MIME: mime, Base64: base64.StdEncoding.EncodeToString(data)})
		return filepath.Base(path), nil
	}
	env.AttachImage = func(raw string) slash.Result {
		if strings.TrimSpace(raw) == "" {
			return slashText("Usage: /image <path>  e.g. /image /path/to/image.png")
		}
		path := strings.TrimSpace(raw)
		remainder := ""
		if unquoted, err := proc.ShlexSplit(raw); err == nil && len(unquoted) > 1 {
			path, remainder = unquoted[0], strings.Join(unquoted[1:], " ")
		}
		name, err := attach(path)
		if err != nil {
			return slashText("  " + err.Error() + "\n")
		}
		text := fmt.Sprintf("  📎 Attached image: %s\n", name)
		if remainder != "" {
			text += "  Now type your prompt (or use --image in single-query mode): " + remainder + "\n"
		}
		return slashText(text)
	}
	env.PasteImage = func() slash.Result {
		if err := os.MkdirAll(filepath.Join(home.Dir(), "media"), 0700); err != nil {
			return slashText("  Could not attach the clipboard image: " + err.Error() + "\n")
		}
		path := filepath.Join(home.Dir(), "media", fmt.Sprintf("clipboard-%d.png", os.Getpid()))
		code, result := clipboard.Extract(path)
		if code != 0 {
			if result.Reason == "no_image" {
				return slashText("  (._.) No image found in clipboard\n")
			}
			if result.Reason == "no_tool" {
				return slashText("  No clipboard image tool found. " + result.Message + "\n")
			}
			return slashText("  (>_<) Clipboard has an image but extraction failed\n")
		}
		_, err := attach(result.Path)
		if err != nil {
			_ = os.Remove(result.Path)
			return slashText("  " + err.Error() + "\n")
		}
		_ = os.Remove(result.Path)
		return slashText(fmt.Sprintf("  📎 Image #%d attached from clipboard\n", len(images)))
	}
	env.ComposePrompt = func(initial string) slash.Result {
		editor := firstNonEmpty(os.Getenv("VISUAL"), os.Getenv("EDITOR"), "nano")
		f, err := os.CreateTemp("", "hermes_prompt_*.md")
		if err != nil {
			return slashText("  (>_<) Could not open editor: " + err.Error() + "\n")
		}
		path := f.Name()
		defer os.Remove(path)
		_, _ = f.WriteString("#! Compose your prompt below. Lines starting with '#!' are ignored.\n#! Save and quit to send; leave empty to cancel.\n\n")
		if initial != "" {
			_, _ = f.WriteString(initial)
		}
		_ = f.Close()
		argv, err := proc.ShlexSplit(editor)
		if err != nil || len(argv) == 0 {
			return slashText("  (>_<) Could not open editor: invalid editor command.\n")
		}
		if !stdinIsTTY(c.Stdin) || !stdoutIsTTY(c.Stdout) {
			return slashText("  (>_<) Could not open editor: /prompt requires an interactive terminal.\n")
		}
		cmd := exec.Command(argv[0], append(argv[1:], path)...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
		if err := cmd.Run(); err != nil {
			return slashText("  (>_<) Could not open editor: " + err.Error() + "\n")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return slashText("  (>_<) Could not open editor: " + err.Error() + "\n")
		}
		var lines []string
		for _, line := range bytes.Split(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), []byte{'\n'}) {
			if !bytes.HasPrefix(line, []byte("#!")) {
				lines = append(lines, string(line))
			}
		}
		prompt := strings.TrimSpace(strings.Join(lines, "\n"))
		if prompt == "" {
			return slashText("  (._.) Empty prompt — nothing sent.\n")
		}
		return slash.Result{Prompt: prompt}
	}
	env.ConsumeImages = consume
}

func expandSlashHome(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func slashText(text string) slash.Result {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return slash.Result{Output: text}
}

// terminalEditorAvailable centralizes the no-side-effect terminal probe used
// by the palette too.
func terminalEditorAvailable() bool {
	in, okIn := interface{}(os.Stdin).(*os.File)
	out, okOut := interface{}(os.Stdout).(*os.File)
	return okIn && okOut && term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(out.Fd()))
}
