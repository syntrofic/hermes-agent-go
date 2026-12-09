// Package videoanalyze runs the aux multimodal video call without importing
// tools/auxclient (avoids import cycles through chatcompletions → tools).
package videoanalyze

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

// Opts configures one video analysis completion.
type Opts struct {
	BaseURL, APIKey, Model string
	Prompt, VideoURL       string // VideoURL is http(s) or data: URL
	HTTP                   *httpx.Client
	Timeout                time.Duration
}

// Analyze POSTs a multimodal chat.completions request with a video_url part.
func Analyze(ctx context.Context, opt Opts) (string, error) {
	if strings.TrimSpace(opt.Prompt) == "" {
		return "", fmt.Errorf("videoanalyze: prompt is required")
	}
	if strings.TrimSpace(opt.VideoURL) == "" {
		return "", fmt.Errorf("videoanalyze: video URL is required")
	}
	base := strings.TrimRight(strings.TrimSpace(opt.BaseURL), "/")
	if base == "" {
		return "", fmt.Errorf("videoanalyze: base URL is required")
	}
	key := strings.TrimSpace(opt.APIKey)
	if key == "" {
		return "", fmt.Errorf("videoanalyze: API key is required")
	}
	model := opt.Model
	if model == "" {
		model = "gpt-4o"
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	body := map[string]any{
		"model": model,
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": opt.Prompt},
					map[string]any{"type": "video_url", "video_url": map[string]any{"url": opt.VideoURL}},
				},
			},
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	client := opt.HTTP
	if client == nil {
		c, err := httpx.New(httpx.Options{Timeout: timeout})
		if err != nil {
			return "", err
		}
		client = c
	}
	endpoint := base
	if !strings.HasSuffix(base, "/chat/completions") {
		if strings.HasSuffix(base, "/v1") {
			endpoint = base + "/chat/completions"
		} else {
			endpoint = base + "/v1/chat/completions"
		}
	}
	req, err := client.NewRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("videoanalyze: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("videoanalyze: HTTP %d: %s", resp.StatusCode, truncate(string(data), 400))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return "", fmt.Errorf("videoanalyze: decode: %w", err)
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("videoanalyze: empty video response")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
