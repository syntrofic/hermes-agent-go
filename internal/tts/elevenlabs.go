package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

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
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	client := opts.HTTP
	if client == nil {
		c, err := httpx.New(httpx.Options{Timeout: 60 * time.Second})
		if err != nil {
			return "", err
		}
		client = c
	}
	endpoint := fmt.Sprintf("%s/text-to-speech/%s?output_format=%s", base, voice, format)
	req, err := client.NewRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/mpeg")
	req.Header.Set("xi-api-key", key)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("tts elevenlabs: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("tts elevenlabs: HTTP %d: %s", resp.StatusCode, truncate(string(data), 400))
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(outputPath, data, 0o600); err != nil {
		return "", err
	}
	return outputPath, nil
}
