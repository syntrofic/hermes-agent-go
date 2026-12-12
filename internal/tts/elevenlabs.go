package tts

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

const (
	DefaultElevenLabsBase    = "https://api.elevenlabs.io/v1"
	DefaultElevenLabsVoiceID = "pNInz6obpgDQGcFmaJgB" // Adam
	DefaultElevenLabsModelID = "eleven_multilingual_v2"
)

var elevenLabsVoiceIDRe = regexp.MustCompile(`^[A-Za-z0-9]{8,64}$`)

// ElevenLabsOpts configures one ElevenLabs text-to-speech.convert call.
type ElevenLabsOpts struct {
	BaseURL, APIKey, VoiceID, ModelID string
	HTTP                              *httpx.Client
}

// SynthesizeElevenLabs POSTs /text-to-speech/{voice_id} and writes audio to outputPath.
func SynthesizeElevenLabs(ctx context.Context, text, outputPath string, opts ElevenLabsOpts) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("tts: text is required")
	}
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		return "", fmt.Errorf("tts: ElevenLabs API key is required")
	}
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultElevenLabsBase
	}
	voice := strings.TrimSpace(opts.VoiceID)
	if voice == "" {
		voice = DefaultElevenLabsVoiceID
	}
	if !elevenLabsVoiceIDRe.MatchString(voice) {
		return "", fmt.Errorf("tts: invalid ElevenLabs voice_id")
	}
	model := strings.TrimSpace(opts.ModelID)
	if model == "" {
		model = DefaultElevenLabsModelID
	}
	format := "mp3_44100_128"
	switch strings.ToLower(filepath.Ext(outputPath)) {
	case ".ogg", ".opus":
		format = "opus_48000_64"
	}
	body := map[string]any{
		"text":          text,
		"model_id":      model,
		"output_format": format, // also as query for older endpoints
	}
	endpoint := fmt.Sprintf("%s/text-to-speech/%s?output_format=%s", base, voice, format)
	reply, err := speechRequest(ctx, opts.HTTP, endpoint, map[string]string{"Accept": "audio/mpeg", "xi-api-key": key}, body)
	if err != nil {
		return "", fmt.Errorf("tts elevenlabs: %w", err)
	}
	if err := reply.check("tts elevenlabs", key); err != nil {
		return "", err
	}
	return saveAudio(outputPath, reply.body)
}
