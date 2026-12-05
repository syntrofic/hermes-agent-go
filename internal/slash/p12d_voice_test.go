package slash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVoiceStatusTypography(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"stt:\n  enabled: false\nvoice:\n  record_key: ctrl+b\n"), 0o644)

	env := &Env{CLI: true}
	got := Dispatch("/voice status", env).Output
	if !strings.Contains(got, "Voice Mode Status") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "  Mode:      OFF") || !strings.Contains(got, "  Record key: Ctrl+B") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "STT provider: DISABLED in config (stt.enabled: false)") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "Audio capture: MISSING (audio-io extra unavailable)") {
		t.Fatalf("%q", got)
	}
}

func TestVoiceStatusExplicitProvider(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"stt:\n  enabled: true\n  provider: local\n"), 0o644)
	got := Dispatch("/voice status", &Env{CLI: true, VoiceMode: true}).Output
	if !strings.Contains(got, "  Mode:      ON") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "STT provider: OK (local faster-whisper)") {
		t.Fatalf("%q", got)
	}
}

func TestVoiceMutatorsUnimplemented(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	for _, cmd := range []string{"/voice", "/voice on", "/voice off", "/voice tts"} {
		got := Dispatch(cmd, &Env{CLI: true}).Output
		if !strings.Contains(got, "is not implemented yet in hermes-agent-go.") {
			t.Fatalf("%s → %q", cmd, got)
		}
	}
}

func TestVoiceUnknownUsage(t *testing.T) {
	got := Dispatch("/voice nope", &Env{CLI: true}).Output
	if !strings.Contains(got, "Unknown subcommand: nope") || !strings.Contains(got, "Usage: /voice") {
		t.Fatalf("%q", got)
	}
}

func TestVoiceStatusDoesNotWrite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte("stt:\n  enabled: false\n"), 0o644)
	before, _ := os.ReadDir(home)
	_ = Dispatch("/voice status", &Env{CLI: true})
	after, _ := os.ReadDir(home)
	if len(after) != len(before) {
		t.Fatalf("status must not create files")
	}
}
