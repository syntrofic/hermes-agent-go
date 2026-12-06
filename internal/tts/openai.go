// Package tts is OpenAI-compatible speech synthesis (POST /audio/speech).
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
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

const (
	DefaultOpenAIBase  = "https://api.openai.com/v1"
	DefaultOpenAIModel = "gpt-4o-mini-tts"
	DefaultOpenAIVoice = "alloy"
)

// OpenAIOpts configures one speech.create-equivalent request.
type OpenAIOpts struct {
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
	req, err := client.NewRequest(ctx, http.MethodPost, base+"/audio/speech", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("tts speech: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("tts speech: HTTP %d: %s", resp.StatusCode, truncate(string(data), 400))
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(outputPath, data, 0o600); err != nil {
		return "", err
	}
	return outputPath, nil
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
