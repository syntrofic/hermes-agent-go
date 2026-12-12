package tools

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

var (
	ttsOpenAIBase, ttsElevenLabsBase, ttsElevenLabsVoiceID, ttsElevenLabsModelID string
	ttsEdgeVoice, ttsEdgeWSSURL, ttsProviderOverride                             string
	unsafeSpeechPath                                                             = regexp.MustCompile(`[\x00-\x1f\x7f\x85\x{2028}\x{2029}]`)
	speechMediaDirective                                                         = regexp.MustCompile("(?i)media:\\s*[`'\"*_]*(?:[`'\"]|[a-z]:[/\\\\]|~?/)")
)

func ttsErr(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

func clampTTSSpeed(v any) (float64, string) {
	var f float64
	switch n := v.(type) {
	case nil:
		return 1, ""
	case float64:
		f = n
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	default:
		return 0, "speed must be a number between 0.25 and 4.0"
	}
	if math.IsNaN(f) {
		return 0, "speed must be a number between 0.25 and 4.0"
	}
	return math.Min(4, math.Max(.25, f)), ""
}

func ttsAPIKey() string {
	for _, k := range []string{"VOICE_TOOLS_OPENAI_KEY", "OPENAI_API_KEY"} {
		if key := strings.TrimSpace(os.Getenv(k)); key != "" {
			return key
		}
	}
	return ""
}

func elevenLabsAPIKey() string { return strings.TrimSpace(os.Getenv("ELEVENLABS_API_KEY")) }

func (s speechConfig) maxLength() int {
	if n, ok := s.value(s.provider, "max_text_length").(int64); ok && n > 0 {
		return int(n)
	}
	switch s.provider {
	case "edge":
		return 5000
	case "openai":
		return 4096
	case "xai":
		return 15000
	case "minimax":
		return 10000
	case "gemini":
		return 32000
	case "elevenlabs":
		switch s.text("elevenlabs", "model_id") {
		case "eleven_v3", "eleven_ttv_v3":
			return 5000
		case "eleven_flash_v2":
			return 30000
		case "eleven_flash_v2_5":
			return 40000
		}
		return 10000
	default:
		return 4000
	}
}

func (s speechConfig) delivery() tts.DeliveryProfile {
	platform := strings.ToLower(strings.TrimSpace(os.Getenv("HERMES_SESSION_PLATFORM")))
	if platform == "" {
		platform = "default"
	}
	limit := int64(10 << 20)
	if platform == "telegram" {
		limit = 50 << 20
	}
	if v := s.value("delivery_profiles", platform, "max_file_bytes"); v != nil {
		n, ok := v.(int64)
		if ok && n > 0 {
			limit = n
		} else {
			limit = 10 << 20
		}
	}
	ratio := .85
	switch v := s.value("delivery_profiles", platform, "safety_ratio").(type) {
	case int64:
		if v == 1 {
			ratio = 1
		}
	case float64:
		if v > 0 && v <= 1 {
			ratio = v
		}
	}
	target := int64(float64(limit) * ratio)
	if target < 1 {
		target = 1
	}
	return tts.DeliveryProfile{Platform: platform, MaxBytes: limit, TargetBytes: target}
}

func validateSpeechPath(raw string, env Env) (string, string) {
	if unsafeSpeechPath.MatchString(raw) {
		return "", "output_path contains control characters or line separators; use a plain filesystem path"
	}
	if speechMediaDirective.MatchString(raw) {
		return "", "output_path must not contain a media directive (MEDIA:<path>)"
	}
	if slices.Contains(strings.Split(filepath.ToSlash(raw), "/"), "..") {
		return "", fmt.Sprintf("output_path contains '..' traversal component: %s. Use an absolute path or one relative to the current directory without '..'.", raw)
	}
	path := expandPath(raw, env.Cwd, env.Home)
	resolved, err := resolvePotentialPath(path)
	if err != nil || unsafeSpeechPath.MatchString(path) || speechMediaDirective.MatchString(path) || getWriteDeniedError(resolved, path, env) != "" ||
		writeApprovalKey(resolved, env) != "" || writeApprovalKey(path, env) != "" || protectedInstructionTarget(path, resolved, env) != "" {
		return "", "output_path targets a protected credential or system path: " + path + ". Choose a normal audio output location."
	}
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return "", "output_path must be a regular file"
	}
	return path, ""
}

func (s speechConfig) synthesize(text, dst string, speed float64, instructions, voice string) (string, error) {
	return s.synthesizeContext(context.Background(), text, dst, speed, instructions, voice)
}

func (s speechConfig) synthesizeContext(parent context.Context, text, dst string, speed float64, instructions, voice string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	switch s.provider {
	case "edge":
		v := s.text("edge", "voice")
		if ttsEdgeVoice != "" {
			v = ttsEdgeVoice
		}
		return tts.SynthesizeEdge(ctx, text, dst, tts.EdgeOpts{Voice: v, Rate: tts.EdgeRateFromSpeed(speed), WSSURL: ttsEdgeWSSURL})
	case "elevenlabs":
		opts := s.elevenLabs()
		if opts.APIKey == "" {
			return "", fmt.Errorf("ELEVENLABS_API_KEY not set. Get one at https://elevenlabs.io/")
		}
		if voice != "" {
			opts.VoiceID = voice
		}
		return tts.SynthesizeElevenLabs(ctx, text, dst, opts)
	case "openai":
		key := s.text("openai", "api_key")
		if key == "" {
			key = ttsAPIKey()
		}
		if key == "" {
			return "", fmt.Errorf("OPENAI_API_KEY not set")
		}
		base := s.text("openai", "base_url")
		if ttsOpenAIBase != "" {
			base = ttsOpenAIBase
		}
		if v := s.value("openai", "speed"); v != nil {
			if rate, msg := clampTTSSpeed(v); msg == "" {
				speed = rate
			}
		}
		return tts.SynthesizeOpenAI(ctx, text, dst, tts.OpenAIOpts{Language: s.text("openai", "language"), ConsentAttestation: s.value("openai", "consent_attestation"), BaseURL: base, APIKey: key, Model: s.text("openai", "model"), Voice: s.text("openai", "voice"), Speed: speed, Instructions: instructions})
	default:
		opts, err := s.service(speed)
		if err != nil {
			return "", err
		}
		return opts.Synthesize(ctx, text, dst)
	}
}

// SpeakForPlayback uses the selected voice provider with a cancellable
// private file per chunk. No audio is published to the user's media cache.
func SpeakForPlayback(ctx context.Context, home, text string, play func(context.Context, string) error) error {
	cfg := loadSpeechConfig(Env{HermesHome: home})
	text = tts.PrepareSpokenText(text)
	if text == "" {
		return nil
	}
	speed, msg := clampTTSSpeed(cfg.value("speed"))
	if msg != "" {
		return fmt.Errorf("%s", msg)
	}
	dir, err := os.MkdirTemp("", "hermes-voice-tts-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for i, chunk := range tts.SplitText(text, cfg.maxLength()) {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := cfg.synthesizeContext(ctx, chunk, filepath.Join(dir, fmt.Sprintf("speech-%03d.mp3", i)), speed, "", "")
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = play(ctx, file); err != nil {
			return err
		}
		_ = os.Remove(file)
	}
	return nil
}

// TextToSpeech stages every chunk in a private directory. A failure during
// synthesis, conversion or packing leaves existing destinations untouched.
func TextToSpeech(args map[string]any, env Env) string {
	cfg := loadSpeechConfig(env)
	if raw := args["find_voices"]; raw != nil {
		return cfg.searchVoices(raw)
	}
	text := argString(args, "text", "")
	if strings.TrimSpace(text) == "" {
		return ttsErr("Text is required")
	}
	text = tts.PrepareSpokenText(text)
	if text == "" {
		return ttsErr("Text is empty after TTS cleanup")
	}
	rawSpeed := args["speed"]
	if rawSpeed == nil {
		rawSpeed = cfg.value("speed")
	}
	speed, errMsg := clampTTSSpeed(rawSpeed)
	if errMsg != "" {
		return ttsErr(errMsg)
	}
	voice := strings.TrimSpace(argString(args, "voice_id", ""))
	if cfg.provider == "elevenlabs" && voice != "" && !tts.ValidElevenLabsVoiceID(voice) {
		return ttsErr("Invalid ElevenLabs voice_id " + pyRepr(voice) + ": use a voice_id returned by find_voices.")
	}
	instructions := strings.TrimSpace(argString(args, "instructions", ""))
	profile := cfg.delivery()
	native := cfg.provider == "elevenlabs" || cfg.provider == "openai" || cfg.provider == "gemini" || cfg.provider == "mistral"
	raw := argString(args, "output_path", "")
	if raw == "" {
		ext := ".mp3"
		if profile.WantsOpus() && native {
			ext = ".ogg"
		}
		dir := filepath.Join(cfg.dir, "audio_cache")
		if st, err := os.Stat(filepath.Join(cfg.dir, "cache", "audio")); err == nil && st.IsDir() {
			dir = filepath.Join(cfg.dir, "cache", "audio")
		}
		raw = filepath.Join(dir, "tts_"+time.Now().Format("20060102_150405.000000")+ext)
	}
	path, msg := validateSpeechPath(raw, env)
	if msg != "" {
		return ttsErr(msg)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return ttsErr(err.Error())
	}
	scratch, err := os.MkdirTemp(filepath.Dir(path), ".hermes-tts-")
	if err != nil {
		return ttsErr(err.Error())
	}
	defer os.RemoveAll(scratch)

	chunks := tts.SplitText(text, cfg.maxLength())
	ext := filepath.Ext(path)
	encoded := make([]string, 0, len(chunks))
	compatible := true
	for i, chunk := range chunks {
		tmp := filepath.Join(scratch, fmt.Sprintf("chunk%03d%s", i+1, ext))
		audio, err := cfg.synthesize(chunk, tmp, speed, instructions, voice)
		if err != nil {
			return ttsErr(fmt.Sprintf("TTS chunk %d failed (%s): %s", i+1, cfg.provider, err))
		}
		audio, ok, err := profile.PrepareAudio(audio, native)
		if err != nil {
			return ttsErr(err.Error())
		}
		compatible = compatible && ok
		encoded = append(encoded, audio)
	}
	packed, combined, err := profile.PackAudio(encoded, compatible)
	if err != nil {
		return ttsErr(fmt.Sprintf("TTS delivery error (%s): %s", cfg.provider, err))
	}
	final := make([]string, len(packed))
	tags := []string{}
	if compatible {
		tags = append(tags, "[[audio_as_voice]]")
	}
	for i, src := range packed {
		base := strings.TrimSuffix(path, ext)
		if len(packed) > 1 {
			base += fmt.Sprintf(".part%02d", i+1)
		}
		dst, msg := validateSpeechPath(base+filepath.Ext(src), env)
		if msg != "" {
			return ttsErr(msg)
		}
		final[i] = dst
		tags = append(tags, "MEDIA:"+dst)
	}
	for i, src := range packed {
		if err := os.Chmod(src, 0600); err != nil {
			return ttsErr(err.Error())
		}
		if err := os.Rename(src, final[i]); err != nil {
			return ttsErr(err.Error())
		}
	}
	return officialJSON(map[string]any{"success": true, "file_path": final[0], "file_paths": final, "media_tag": strings.Join(tags, "\n"), "provider": cfg.provider, "voice_compatible": compatible, "chunk_count": len(chunks), "delivery_file_count": len(final), "combined_chunks": combined, "delivery_profile": profile})
}
