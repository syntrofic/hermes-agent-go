// Package chatcompletions is the OpenAI-compatible /v1/chat/completions client
// used by the P4 oneshot path.
package chatcompletions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// Message is one chat message (system / user / assistant).
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// StreamOptions is the official stream_options object.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// Request is the JSON body posted to /v1/chat/completions (oneshot shape).
type Request struct {
	Messages        []Message          `json:"messages"`
	Model           string             `json:"model"`
	ReasoningEffort string             `json:"reasoning_effort,omitempty"`
	Stream          bool               `json:"stream"`
	StreamOptions   *StreamOptions     `json:"stream_options,omitempty"`
	Tools           []tools.OpenAITool `json:"tools,omitempty"`
}

// NewOneshotRequest builds the official oneshot body (stream + usage + tools).
func NewOneshotRequest(model, system, user, effort string, toolList []tools.OpenAITool) Request {
	if effort == "" {
		effort = "medium"
	}
	return Request{
		Messages: []Message{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		},
		Model:           model,
		ReasoningEffort: effort,
		Stream:          true,
		StreamOptions:   &StreamOptions{IncludeUsage: true},
		Tools:           toolList,
	}
}

// Endpoint joins baseURL with /v1/chat/completions unless the base already
// ends at that path (or already includes /chat/completions).
func Endpoint(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

// Client posts chat completion requests. API keys are sent as Bearer tokens
// and are never logged.
type Client struct {
	HTTP    *http.Client
	BaseURL string
	APIKey  string
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

// Complete sends req and returns the concatenated assistant text.
// Tool-call deltas are ignored (the tool loop is P4 long-tail).
func (c *Client) Complete(ctx context.Context, req Request) (string, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(c.BaseURL), bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if k := strings.TrimSpace(c.APIKey); k != "" {
		httpReq.Header.Set("Authorization", "Bearer "+k)
	}
	resp, err := c.http().Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		// Do not echo the request or Authorization; status + short body only.
		return "", fmt.Errorf("chat completions: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if req.Stream {
		return readSSE(resp.Body)
	}
	return readJSON(resp.Body)
}

func readJSON(r io.Reader) (string, error) {
	var env struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(r).Decode(&env); err != nil {
		return "", err
	}
	if len(env.Choices) == 0 {
		return "", fmt.Errorf("chat completions: empty choices")
	}
	return env.Choices[0].Message.Content, nil
}

func readSSE(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	// chunks can be large (usage + many tools in first event)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 8*1024*1024)
	var text strings.Builder
	var data linesBuf
	flush := func() error {
		payload := data.Join()
		data.Reset()
		if payload == "" || payload == "[DONE]" {
			return nil
		}
		var env struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &env); err != nil {
			return nil // ignore keepalives / comments
		}
		if len(env.Choices) == 0 {
			return nil
		}
		if env.Choices[0].Delta.Content != "" {
			text.WriteString(env.Choices[0].Delta.Content)
		} else if env.Choices[0].Message.Content != "" && text.Len() == 0 {
			text.WriteString(env.Choices[0].Message.Content)
		}
		return nil
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if err := flush(); err != nil {
				return "", err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data.Add(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			continue
		}
		// ignore event:/id:/comment lines
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if err := flush(); err != nil {
		return "", err
	}
	return text.String(), nil
}

type linesBuf []string

func (b *linesBuf) Add(s string) { *b = append(*b, s) }
func (b *linesBuf) Reset()       { *b = (*b)[:0] }
func (b *linesBuf) Join() string {
	if len(*b) == 0 {
		return ""
	}
	return strings.Join(*b, "\n")
}
