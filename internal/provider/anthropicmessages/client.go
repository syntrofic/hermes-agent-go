package anthropicmessages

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

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

// Official default betas for a native Anthropic API-key route (no 1M beta).
var defaultBetas = []string{InterleavedBeta, ToolStreamingBeta}

// Endpoint is official Messages URL construction: strip a trailing /v1 (the
// Anthropic SDK appends /v1/messages itself) then join /v1/messages.
func Endpoint(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	base = strings.TrimSuffix(base, "/v1")
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1/messages") {
		return base
	}
	return base + "/v1/messages"
}

// Client posts Anthropic Messages requests. API keys are sent as x-api-key
// (API-key style only) and are never logged.
type Client struct {
	HTTP      *http.Client
	BaseURL   string
	APIKey    string
	Headers   map[string]string
	MaxTokens int // 0 = DefaultMaxTokens
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

// Complete implements the same turn interface as chatcompletions.Client.
// Official prefer_stream defaults to true; JSON create() is accepted as a fallback.
func (c *Client) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	body, err := buildBody(req, c.maxTokens())
	if err != nil {
		return zero, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(c.BaseURL), bytes.NewReader(body))
	if err != nil {
		return zero, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	httpReq.Header.Set("anthropic-version", APIVersion)
	key := strings.TrimSpace(c.APIKey)
	oauth := IsOAuthToken(key)
	betas := defaultBetas
	if oauth {
		betas = append(append([]string{}, defaultBetas...), "claude-code-20250219", "oauth-2025-04-20")
	}
	httpReq.Header.Set("anthropic-beta", strings.Join(betas, ","))
	if key != "" {
		if oauth {
			httpReq.Header.Set("Authorization", "Bearer "+key)
		} else {
			httpReq.Header.Set("x-api-key", key)
		}
	}
	for k, v := range c.Headers {
		if k == "" || strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "x-api-key") {
			continue
		}
		httpReq.Header.Set(k, v)
	}
	resp, err := c.http().Do(httpReq)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		// Do not echo the request or x-api-key; status + short body only.
		return zero, fmt.Errorf("anthropic messages: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") && !strings.Contains(ct, "text/event-stream") {
		return readJSON(resp.Body)
	}
	return readSSE(resp.Body)
}

func (c *Client) maxTokens() int {
	if c.MaxTokens > 0 {
		return c.MaxTokens
	}
	return DefaultMaxTokens
}

func buildBody(req chatcompletions.Request, maxTokens int) ([]byte, error) {
	system, msgs := ConvertMessages(req.Messages)
	model := NormalizeModelName(req.Model)
	payload := map[string]any{
		"model":      model,
		"messages":   msgs,
		"max_tokens": maxTokens,
		"stream":     true, // official create_anthropic_message prefer_stream=True
	}
	if system != nil && system != "" {
		payload["system"] = system
	}
	if tools := convertTools(req.Tools); len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = map[string]any{"type": "auto"}
	}
	return json.Marshal(payload)
}

type anthropicMessage struct {
	Content    []contentBlock `json:"content"`
	StopReason string         `json:"stop_reason"`
}

type contentBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Thinking string          `json:"thinking,omitempty"`
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name,omitempty"`
	Input    json.RawMessage `json:"input,omitempty"`
}

func resultFromMessage(msg anthropicMessage) chatcompletions.Result {
	var text parts
	var calls []chatcompletions.ToolCall
	for _, b := range msg.Content {
		switch b.Type {
		case "text":
			text.add(b.Text)
		case "thinking", "redacted_thinking":
			// Thinking is not surfaced as the oneshot final text.
		case "tool_use":
			args := "{}"
			if len(b.Input) > 0 && string(b.Input) != "null" {
				args = string(b.Input)
			}
			calls = append(calls, chatcompletions.ToolCall{
				ID:   b.ID,
				Type: "function",
				Function: chatcompletions.ToolFunction{
					Name:      b.Name,
					Arguments: args,
				},
			})
		}
	}
	return chatcompletions.Result{
		Content:      text.String(),
		ToolCalls:    calls,
		FinishReason: mapStopReason(msg.StopReason, len(calls) > 0),
	}
}

func mapStopReason(reason string, hasTools bool) string {
	switch reason {
	case "end_turn", "stop_sequence":
		return "stop"
	case "tool_use":
		return "tool_calls"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "refusal":
		return "content_filter"
	}
	if hasTools {
		return "tool_calls"
	}
	return "stop"
}

func readJSON(r io.Reader) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	var msg anthropicMessage
	if err := json.NewDecoder(r).Decode(&msg); err != nil {
		return zero, err
	}
	return resultFromMessage(msg), nil
}

func readSSE(r io.Reader) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	var msg anthropicMessage
	blocks := map[int]*contentBlock{}
	var order []int
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var dataLines []string
	flush := func() error {
		if len(dataLines) == 0 {
			return nil
		}
		data := strings.Join(dataLines, "\n")
		dataLines = nil
		if data == "" || data == "[DONE]" {
			return nil
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return nil // ignore non-JSON comments
		}
		typ, _ := ev["type"].(string)
		switch typ {
		case "message_start":
			if raw, ok := ev["message"]; ok {
				b, _ := json.Marshal(raw)
				_ = json.Unmarshal(b, &msg)
			}
		case "content_block_start":
			idx := jsonInt(ev["index"])
			var blk contentBlock
			if raw, ok := ev["content_block"]; ok {
				b, _ := json.Marshal(raw)
				_ = json.Unmarshal(b, &blk)
			}
			if _, ok := blocks[idx]; !ok {
				order = append(order, idx)
			}
			blocks[idx] = &blk
		case "content_block_delta":
			idx := jsonInt(ev["index"])
			blk := blocks[idx]
			if blk == nil {
				blk = &contentBlock{}
				blocks[idx] = blk
				order = append(order, idx)
			}
			delta, _ := ev["delta"].(map[string]any)
			if delta == nil {
				return nil
			}
			switch d, _ := delta["type"].(string); d {
			case "text_delta":
				s, _ := delta["text"].(string)
				blk.Text += s
				if blk.Type == "" {
					blk.Type = "text"
				}
			case "thinking_delta":
				s, _ := delta["thinking"].(string)
				blk.Thinking += s
				if blk.Type == "" {
					blk.Type = "thinking"
				}
			case "input_json_delta":
				s, _ := delta["partial_json"].(string)
				blk.Input = append([]byte(blk.Input), s...)
				if blk.Type == "" {
					blk.Type = "tool_use"
				}
			}
		case "message_delta":
			if delta, ok := ev["delta"].(map[string]any); ok {
				if s, ok := delta["stop_reason"].(string); ok && s != "" {
					msg.StopReason = s
				}
			}
		}
		return nil
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if err := flush(); err != nil {
				return zero, err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			continue
		}
		// event: / id: / comments are ignored; type lives in the JSON body.
	}
	if err := flush(); err != nil {
		return zero, err
	}
	if err := sc.Err(); err != nil {
		return zero, err
	}
	msg.Content = make([]contentBlock, 0, len(order))
	for _, i := range order {
		if b := blocks[i]; b != nil {
			msg.Content = append(msg.Content, *b)
		}
	}
	return resultFromMessage(msg), nil
}

func jsonInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	default:
		return 0
	}
}

type parts struct{ b strings.Builder }

func (p *parts) add(s string) {
	if s == "" {
		return
	}
	if p.b.Len() > 0 {
		p.b.WriteByte('\n')
	}
	p.b.WriteString(s)
}

func (p *parts) String() string { return p.b.String() }
