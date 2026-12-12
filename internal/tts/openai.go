// Package tts is OpenAI-compatible speech synthesis (POST /audio/speech).
package tts

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

const (
	DefaultOpenAIBase  = "https://api.openai.com/v1"
	DefaultOpenAIModel = "gpt-4o-mini-tts"
	DefaultOpenAIVoice = "alloy"
)

// OpenAIOpts configures one speech.create-equivalent request.
type OpenAIOpts struct {
	Language                                            string
	ConsentAttestation                                  any
	BaseURL, APIKey, Model, Voice, Format, Instructions string
	Speed                                               float64
	HTTP                                                *httpx.Client
}

// SynthesizeOpenAI POSTs /audio/speech and writes the audio body to outputPath.
func SynthesizeOpenAI(ctx context.Context, text, outputPath string, opts OpenAIOpts) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("tts: text is required")
	}
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		return "", fmt.Errorf("tts: API key is required")
	}
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultOpenAIBase
	}
	model := opts.Model
	if model == "" {
		model = DefaultOpenAIModel
	}
	voice := opts.Voice
	if voice == "" {
		voice = DefaultOpenAIVoice
	}
	format := opts.Format
	if format == "" {
		format = formatFromPath(outputPath)
	}
	body := map[string]any{
		"model":           model,
		"voice":           voice,
		"input":           text,
		"response_format": format,
	}
	if opts.Speed > 0 && opts.Speed != 1.0 {
		sp := opts.Speed
		if sp < 0.25 {
			sp = 0.25
		}
		if sp > 4.0 {
			sp = 4.0
		}
		body["speed"] = sp
	}
	if strings.TrimSpace(opts.Instructions) != "" {
		body["instructions"] = opts.Instructions
	}
	if opts.Language != "" {
		body["lang_code"] = opts.Language
	}
	if opts.ConsentAttestation != nil && opts.ConsentAttestation != false && opts.ConsentAttestation != "" {
		body["consent_attestation"] = opts.ConsentAttestation
	}
	for {
		reply, err := speechRequest(ctx, opts.HTTP, base+"/audio/speech", map[string]string{"Authorization": "Bearer " + key, "x-idempotency-key": uuid.NewString()}, body)
		if err != nil {
			return "", fmt.Errorf("tts speech: %w", err)
		}
		// A format-specific rejection occurs before any audio is generated.
		// Retry only this precise case and use a distinct idempotency key.
		if body["response_format"] == "opus" && (reply.status == 400 || reply.status == 422) && strings.Contains(string(reply.body), "response_format") {
			body["response_format"] = "mp3"
			continue
		}
		if err := reply.check("tts speech", key); err != nil {
			return "", err
		}
		return saveAudio(outputPath, reply.body)
	}
}

func formatFromPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav":
		return "wav"
	case ".flac":
		return "flac"
	case ".ogg", ".opus":
		return "opus"
	case ".pcm":
		return "pcm"
	default:
		return "mp3"
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
