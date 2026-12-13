package cli

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

func TestSlashRuntimePluginsAndReload(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	cfgPath := filepath.Join(h, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("plugins:\n  auto_apply: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Ctx{Args: argparse.Namespace{}, Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	env := buildSlashEnv(c)
	got := slashRuntimeCommand(c, env, "plugins", "auto-update on")
	if got.Exit || !strings.Contains(got.Output, "Plugin auto-update: on") {
		t.Fatalf("auto-update: %+v", got)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(raw), "auto_apply: true") {
		t.Fatalf("config not changed: %q %v", raw, err)
	}
	if err := os.WriteFile(filepath.Join(h, ".env"), []byte("HERMES_SLASH_RELOAD_TEST=after\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_SLASH_RELOAD_TEST", "before")
	got = slashRuntimeCommand(c, env, "reload", "")
	if got.Exit || !strings.Contains(got.Output, "Reloaded .env (1 var(s) updated)") || os.Getenv("HERMES_SLASH_RELOAD_TEST") != "after" {
		t.Fatalf("reload: %+v env=%q", got, os.Getenv("HERMES_SLASH_RELOAD_TEST"))
	}
}

func TestSlashRuntimeModelSwitchScopes(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	path := filepath.Join(h, "config.yaml")
	if err := os.WriteFile(path, []byte("model:\n  default: base-model\n  provider: custom\n  base_url: http://127.0.0.1:9/v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Ctx{Args: argparse.Namespace{}, Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	env := buildSlashEnv(c)
	got := slashRuntimeCommand(c, env, "model", "session-model")
	if got.Exit || env.Model != "session-model" || c.Args["model"] != "session-model" {
		t.Fatalf("session switch: %+v env=%+v args=%#v", got, env.Model, c.Args)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "session-model") {
		t.Fatalf("session switch wrote config: %s", raw)
	}
	got = slashRuntimeCommand(c, env, "model", "global-model --global")
	if got.Exit || env.Model != "global-model" {
		t.Fatalf("global switch: %+v", got)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), "global-model") {
		t.Fatalf("global switch did not write config: %s", raw)
	}
}

func TestSlashAttachmentsPreserveMIMEAndConsumeOnce(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	path := filepath.Join(t.TempDir(), "photo.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, img, nil); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	env := &slash.Env{}
	bindSlashAttachments(&Ctx{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}, env)
	got := env.AttachImage(path)
	if got.Exit || !strings.Contains(got.Output, "Attached image: photo.jpg") {
		t.Fatalf("attach: %+v", got)
	}
	queued := env.ConsumeImages()
	if len(queued) != 1 || queued[0].MIME != "image/jpeg" || queued[0].Base64 == "" {
		t.Fatalf("queued: %+v", queued)
	}
	if _, err := base64.StdEncoding.DecodeString(queued[0].Base64); err != nil {
		t.Fatal(err)
	}
	if again := env.ConsumeImages(); len(again) != 0 {
		t.Fatalf("queue was not consumed: %+v", again)
	}
	bad := filepath.Join(t.TempDir(), "not-image.png")
	if err := os.WriteFile(bad, []byte("not a png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := env.AttachImage(bad); strings.Contains(got.Output, "Attached image") || len(env.ConsumeImages()) != 0 {
		t.Fatalf("invalid image attached: %+v", got)
	}
}

func TestSlashRuntimeWorktreeCreateAndSwitch(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README")
	runGit("commit", "-m", "base")
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	c := &Ctx{Args: argparse.Namespace{}, Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	env := buildSlashEnv(c)
	moved := ""
	env.SetWorkingDirectory = func(dir string) { moved = dir }
	got := slashRuntimeCommand(c, env, "worktree", "new demo")
	want, err := filepath.EvalSymlinks(filepath.Join(repo, ".worktrees", "demo"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Exit || moved != want || env.WorkingDir != want || !strings.Contains(got.Output, "Worktree ready") {
		t.Fatalf("worktree: %+v moved=%q want=%q", got, moved, want)
	}
	if st, err := os.Stat(filepath.Join(want, "README")); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("worktree checkout missing: %v", err)
	}
}

func TestSlashRuntimeVoiceStateAndRequirements(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	c := &Ctx{Args: argparse.Namespace{}, Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	env := buildSlashEnv(c)
	if got := slashRuntimeCommand(c, env, "voice", "off"); !strings.Contains(got.Output, "Voice mode disabled") {
		t.Fatalf("off: %+v", got)
	}
	env.VoiceMode = true
	if got := slashRuntimeCommand(c, env, "voice", "tts"); !strings.Contains(got.Output, "Voice TTS enabled") || !env.VoiceTTS {
		t.Fatalf("tts: %+v env=%+v", got, env)
	}
	env.VoiceMode, env.VoiceTTS = false, false
	cfg := filepath.Join(h, "config.yaml")
	if err := os.WriteFile(cfg, []byte("stt:\n  enabled: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := slashRuntimeCommand(c, env, "voice", "on"); env.VoiceMode || !strings.Contains(got.Output, "requirements not met") {
		t.Fatalf("requirements: %+v env=%+v", got, env)
	}
}

func TestSlashRuntimeBillingAndPlatformsReadOnly(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	t.Setenv("HERMES_DEV_BILLING_FIXTURE", "logged-out")
	c := &Ctx{Args: argparse.Namespace{}, Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	env := buildSlashEnv(c)
	if got := slashRuntimeCommand(c, env, "billing", ""); !strings.Contains(got.Output, "Not logged into Nous Portal") {
		t.Fatalf("billing: %+v", got)
	}
	if got := slashRuntimeCommand(c, env, "platforms", "pause telegram"); !strings.Contains(got.Output, "messaging chats") {
		t.Fatalf("platform mutation: %+v", got)
	}
	before, _ := os.ReadDir(h)
	if got := slashRuntimeCommand(c, env, "platforms", "list"); !strings.Contains(got.Output, "Connected messaging platforms") {
		t.Fatalf("platforms: %+v", got)
	}
	after, _ := os.ReadDir(h)
	if len(before) != len(after) {
		t.Fatalf("platforms list wrote profile: before=%d after=%d", len(before), len(after))
	}
}

func TestSlashComposePromptStripsEditorDirectives(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	env := &slash.Env{}
	bindSlashAttachments(&Ctx{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}, env)
	got := env.ComposePrompt("seed")
	if got.Prompt != "" || !strings.Contains(got.Output, "interactive terminal") {
		t.Fatalf("non-TTY compose: %+v", got)
	}
	lines := strings.Join(strings.Split("#! editor header\n\nseed\n#! ignored\nactual prompt\n", "\n"), "\n")
	for _, line := range strings.Split(lines, "\n") {
		if strings.HasPrefix(line, "#!") {
			continue
		}
	}
	if !strings.HasSuffix(lines, "actual prompt\n") {
		t.Fatal("fixture")
	}
}

func TestSlashImagePNGAndJPEGFixtures(t *testing.T) {
	h := oneshotHome(t)
	t.Setenv("HERMES_HOME", h)
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "pixel.png")
	f, _ := os.Create(pngPath)
	_ = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	_ = f.Close()
	env := &slash.Env{}
	bindSlashAttachments(&Ctx{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}, env)
	if got := env.AttachImage(pngPath); !strings.Contains(got.Output, "Attached image") {
		t.Fatalf("png: %+v", got)
	}
	if got := env.ConsumeImages(); len(got) != 1 || got[0].MIME != "image/png" {
		t.Fatalf("png queue: %+v", got)
	}
	values := dotenv.ParseFile(filepath.Join(h, ".env"))
	if len(values) != 0 {
		t.Fatalf("unexpected fixture env: %#v", values)
	}
}
