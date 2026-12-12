package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type Transcriber struct {
	Provider                       string
	enabled                        bool
	key, base, model, language     string
	command                        []string
	format                         string
	timeout                        time.Duration
	diarize, tagEvents, formatText bool
}

type cloudBackend struct {
	provider, keyEnv, baseEnv, endpoint, model string
}

var cloudBackends = []cloudBackend{
	{"groq", "GROQ_API_KEY", "GROQ_BASE_URL", "https://api.groq.com/openai/v1", "whisper-large-v3-turbo"},
	{"openai", "OPENAI_API_KEY", "STT_OPENAI_BASE_URL", "https://api.openai.com/v1", "whisper-1"},
	{"mistral", "MISTRAL_API_KEY", "MISTRAL_BASE_URL", "https://api.mistral.ai/v1", "voxtral-mini-latest"},
	{"xai", "XAI_API_KEY", "XAI_STT_BASE_URL", "https://api.x.ai/v1", "grok-voice-transcribe-2.0"},
	{"elevenlabs", "ELEVENLABS_API_KEY", "ELEVENLABS_STT_BASE_URL", "https://api.elevenlabs.io/v1", "scribe_v2"},
	{"deepinfra", "DEEPINFRA_API_KEY", "DEEPINFRA_BASE_URL", "https://api.deepinfra.com/v1/openai", ""},
}

func first(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ResolveTranscriber is read-only. An explicit local choice does not fall
// back to sending recordings to the first configured cloud account.
func ResolveTranscriber(cfg *pyval.Map) *Transcriber {
	enabled, provider, pinned := STTFromConfig(cfg)
	t := &Transcriber{enabled: enabled, format: "txt", timeout: 60 * time.Second}
	if !enabled {
		return t
	}
	value := func(key ...string) any {
		if cfg == nil {
			return nil
		}
		v, _ := config.GetNested(cfg, append([]string{"stt"}, key...))
		return v
	}
	text := func(key ...string) string { v, _ := value(key...).(string); return strings.TrimSpace(v) }
	if strings.EqualFold(text("provider"), "nous") {
		return t
	}
	t.language = first(text(provider, "language"), text("language"), os.Getenv("HERMES_LOCAL_STT_LANGUAGE"), "en")
	if pinned && text("providers", provider, "type") == "command" {
		custom := func(k string) string { return text("providers", provider, k) }
		t.command, _ = proc.ShlexSplit(custom("command"))
		t.model = custom("model")
		t.language = first(custom("language"), t.language)
		if f := custom("output_format"); f == "json" || f == "txt" || f == "vtt" || f == "srt" {
			t.format = f
		}
		if n, ok := value("providers", provider, "timeout").(int64); ok && n > 0 && n <= 3600 {
			t.timeout = time.Duration(n) * time.Second
		}
		if len(t.command) > 0 {
			t.Provider = provider
		}
		return t
	}
	if !pinned || provider == "local" || provider == "local_command" {
		if raw := strings.TrimSpace(os.Getenv("HERMES_LOCAL_STT_COMMAND")); raw != "" {
			t.command, _ = proc.ShlexSplit(raw)
		} else if whisper, err := exec.LookPath("whisper"); err == nil {
			t.command = []string{whisper, "{input_path}", "--model", "{model}", "--output_format", "txt", "--output_dir", "{output_dir}", "--language", "{language}"}
		}
		if len(t.command) != 0 {
			t.Provider = "local_command"
			t.language = first(text("local", "language"), t.language)
			t.model = first(text("local", "model"), "base")
			return t
		}
		if pinned {
			return t
		}
	}
	for _, spec := range cloudBackends {
		p := spec.provider
		if pinned && p != provider {
			continue
		}
		key := first(text(p, "api_key"), os.Getenv(spec.keyEnv))
		if p == "openai" {
			key = first(text(p, "api_key"), os.Getenv("VOICE_TOOLS_OPENAI_KEY"), key)
		}
		if key == "" {
			continue
		}
		t.key = key
		t.base = strings.TrimRight(first(text(p, "base_url"), os.Getenv(spec.baseEnv), spec.endpoint), "/")
		modelKey := "model"
		if p == "elevenlabs" {
			modelKey = "model_id"
		}
		t.model = first(text(p, modelKey), os.Getenv("STT_"+strings.ToUpper(p)+"_MODEL"), spec.model)
		if p == "xai" && t.model == "grok-stt" || p == "groq" && t.model == "distil-whisper-large-v3-en" {
			t.model = spec.model
		}
		if t.model == "" {
			return t
		}
		t.language = first(text(p, "language"), text(p, "language_code"), t.language)
		if raw, ok := value("language").(string); ok && raw == "" && text(p, "language") == "" && text(p, "language_code") == "" {
			t.language = ""
		}
		t.diarize = Truthy(value(p, "diarize"), false)
		t.tagEvents = Truthy(value(p, "tag_audio_events"), false)
		t.formatText = Truthy(value(p, "format"), true)
		t.Provider = p
		return t
	}
	return t
}

func (t *Transcriber) Available() bool { return t != nil && t.enabled && t.Provider != "" }
func (t *Transcriber) Detail() string {
	if len(t.command) > 0 && t.Provider != "local_command" {
		return "STT provider: OK (command: " + t.Provider + ")"
	}
	return STTDetail(t.enabled, t.Provider, t.Available())
}

func (t *Transcriber) Transcribe(ctx context.Context, wave []byte) (string, error) {
	if !t.Available() {
		return "", errors.New("no speech-to-text provider available")
	}
	if len(wave) < 44 || len(wave) > maxCapture+44 || !bytes.HasPrefix(wave, []byte("RIFF")) || string(wave[8:12]) != "WAVE" {
		return "", errors.New("invalid recording")
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	default:
	}
	if len(t.command) > 0 {
		return t.local(ctx, wave)
	}
	return t.upload(ctx, wave)
}

func (t *Transcriber) local(ctx context.Context, wave []byte) (string, error) {
	dir, err := os.MkdirTemp("", "hermes-stt-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "recording.wav")
	if err := os.WriteFile(input, wave, 0600); err != nil {
		return "", err
	}
	out := "transcript." + t.format
	replacer := strings.NewReplacer("{{", "{", "}}", "}", "{model}", t.model, "{language}", t.language, "{input_path}", input, "{output_dir}", dir, "{format}", t.format, "{output_path}", filepath.Join(dir, out))
	// Replace after tokenization so a filename or spoken language cannot
	// inject extra arguments, redirects or shell syntax.
	args := make([]string, len(t.command))
	for i, arg := range t.command {
		args[i] = replacer.Replace(arg)
	}
	result := proc.Run(ctx, proc.Cmd{Argv: args, Dir: dir, Env: childEnv(), Timeout: t.timeout, MaxOutput: 2 << 20})
	if result.Err != nil || result.ExitCode != 0 || result.TimedOut || result.Truncated {
		return "", errors.New("speech-to-text command failed")
	}
	b := result.Stdout
	paths := []string{out}
	if t.Provider == "local_command" {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".txt") {
				paths = append(paths, entry.Name())
			}
		}
	}
	for _, name := range paths {
		stat, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !stat.Mode().IsRegular() || stat.Size() > 2<<20 {
			continue
		}
		f, err := os.OpenInRoot(dir, name)
		if err != nil {
			return "", err
		}
		b, err = io.ReadAll(io.LimitReader(f, 2<<20))
		_ = f.Close()
		if err != nil {
			return "", err
		}
		break
	}
	if t.format == "json" {
		return transcriptJSON(b)
	}
	return strings.TrimSpace(string(b)), nil
}

func (t *Transcriber) upload(ctx context.Context, wave []byte) (string, error) {
	u, err := url.Parse(t.base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && (u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback()) {
		return "", errors.New("invalid transcription endpoint")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	file, err := mw.CreateFormFile("file", "recording.wav")
	if err != nil {
		return "", err
	}
	if _, err := file.Write(wave); err != nil {
		return "", err
	}
	modelKey, langKey, suffix := "model", "language", "/audio/transcriptions"
	switch t.Provider {
	case "elevenlabs":
		suffix = "/speech-to-text"
		modelKey, langKey = "model_id", "language_code"
		_ = mw.WriteField("tag_audio_events", fmt.Sprint(t.tagEvents))
		_ = mw.WriteField("diarize", fmt.Sprint(t.diarize))
	case "xai":
		suffix = "/stt"
		if t.formatText && t.language != "" {
			_ = mw.WriteField("format", "true")
		}
		if t.diarize {
			_ = mw.WriteField("diarize", "true")
		}
	}
	_ = mw.WriteField(modelKey, t.model)
	if t.language != "" {
		_ = mw.WriteField(langKey, t.language)
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+suffix, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if t.Provider == "elevenlabs" {
		req.Header.Set("xi-api-key", t.key)
	} else {
		req.Header.Set("Authorization", "Bearer "+t.key)
	}
	client := &http.Client{Timeout: t.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("transcription service unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("transcription failed with HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	return transcriptJSON(b)
}

func transcriptJSON(b []byte) (string, error) {
	var result struct {
		Text       string
		Transcript string
	}
	if json.Unmarshal(b, &result) != nil {
		return "", errors.New("invalid transcription response")
	}
	return first(result.Text, result.Transcript), nil
}
