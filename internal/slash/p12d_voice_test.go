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

func TestVoiceMutatorsDispatchToRuntime(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	var calls []string
	env := &Env{CLI: true, SlashCommand: func(command, args string) Result {
		calls = append(calls, command+" "+args)
		return Result{Output: "runtime " + args}
	}}
	for _, cmd := range []string{"/voice on", "/voice off", "/voice tts"} {
		got := Dispatch(cmd, env)
		if got.Output != "runtime "+strings.TrimPrefix(cmd, "/voice ") {
			t.Fatalf("%s → %q", cmd, got.Output)
		}
	}
	if len(calls) != 3 {
		t.Fatalf("runtime calls: %#v", calls)
	}
	env.VoiceMode = true
	if got := Dispatch("/voice", env).Output; got != "runtime off" {
		t.Fatalf("bare voice toggle: %q", got)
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
