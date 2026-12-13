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

// Message is one chat message (system / user / assistant / tool).
type Message struct {
	Images []Image `json:"-"`
	// ToolSummary is the durable text-only view of a multimodal tool result.
	// Content keeps every model-visible text part. Empty means Content is
	// also the summary.
	ToolSummary string     `json:"-"`
	Role        string     `json:"role"`
	Content     string     `json:"content"`
	Name        string     `json:"name,omitempty"`
	ToolCallID  string     `json:"tool_call_id,omitempty"`
	ToolCalls   []ToolCall `json:"tool_calls,omitempty"`
}

// ToolCall is one OpenAI-style assistant tool_calls[] entry.
type ToolCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Index    int          `json:"index,omitempty"`
	Function ToolFunction `json:"function"`
}

// ToolFunction holds the name and JSON-string arguments.
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Result is one assistant completion (text and/or tool_calls).
type Result struct {
	Content      string
	ToolCalls    []ToolCall
	FinishReason string
	// Some providers place schema-constrained JSON in a separate field.
	// Keep these out of the serialized conversation and ordinary output.
	ReasoningContent string `json:"-"`
	Reasoning        string `json:"-"`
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
	Temperature     *float64           `json:"temperature,omitempty"`
	MaxTokens       *int               `json:"max_tokens,omitempty"`
	ResponseFormat  json.RawMessage    `json:"response_format,omitempty"`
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
	OnDelta func(string) // invoked synchronously for each received text fragment
	HTTP    *http.Client
	BaseURL string
	APIKey  string
	// Headers are extra request headers (e.g. official OpenRouter HTTP-Referer / X-Title).
	// Authorization is set from APIKey only and must not be placed here.
	Headers map[string]string
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

// Complete sends req and returns the assistant text and any tool_calls.
func (c *Client) Complete(ctx context.Context, req Request) (Result, error) {
	var zero Result
	raw, err := json.Marshal(req)
	if err != nil {
		return zero, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(c.BaseURL), bytes.NewReader(raw))
	if err != nil {
		return zero, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if k := strings.TrimSpace(c.APIKey); k != "" {
		httpReq.Header.Set("Authorization", "Bearer "+k)
	}
	for k, v := range c.Headers {
		if k == "" || strings.EqualFold(k, "Authorization") {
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
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		// Do not echo the request or Authorization; status + short body only.
		return zero, fmt.Errorf("chat completions: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if req.Stream {
		return streamSSE(resp.Body, c.OnDelta)
	}
	return readJSON(resp.Body)
}

func readJSON(r io.Reader) (Result, error) {
	var env struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          string          `json:"content"`
				ToolCalls        []ToolCall      `json:"tool_calls"`
				ReasoningContent json.RawMessage `json:"reasoning_content"`
				Reasoning        json.RawMessage `json:"reasoning"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(r).Decode(&env); err != nil {
		return Result{}, err
	}
	if len(env.Choices) == 0 {
		return Result{}, fmt.Errorf("chat completions: empty choices")
	}
	ch := env.Choices[0]
	result := Result{Content: ch.Message.Content, ToolCalls: ch.Message.ToolCalls, FinishReason: ch.FinishReason}
	if result.Content == "" {
		_ = json.Unmarshal(ch.Message.ReasoningContent, &result.ReasoningContent)
		_ = json.Unmarshal(ch.Message.Reasoning, &result.Reasoning)
	}
	return result, nil
}

type sseDelta struct {
	Content   string `json:"content"`
	ToolCalls []struct {
		Index    *int   `json:"index"`
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

func readSSE(r io.Reader) (Result, error) { return streamSSE(r, nil) }
func streamSSE(r io.Reader, onDelta func(string)) (Result, error) {
	sc := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 8*1024*1024)
	var text strings.Builder
	acc := newToolCallAcc()
	finish := ""
	var data linesBuf
	flush := func() error {
		payload := data.Join()
		data.Reset()
		if payload == "" || payload == "[DONE]" {
			return nil
		}
		var env struct {
			Choices []struct {
				Delta        sseDelta `json:"delta"`
				Message      sseDelta `json:"message"`
				FinishReason string   `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &env); err != nil {
			return nil
		}
		if len(env.Choices) == 0 {
			return nil
		}
		ch := env.Choices[0]
		if ch.FinishReason != "" {
			finish = ch.FinishReason
		}
		if ch.Delta.Content != "" {
			text.WriteString(ch.Delta.Content)
			if onDelta != nil {
				onDelta(ch.Delta.Content)
			}
		} else if ch.Message.Content != "" && text.Len() == 0 {
			text.WriteString(ch.Message.Content)
			if onDelta != nil {
				onDelta(ch.Message.Content)
			}
		}
		acc.feed(ch.Delta.ToolCalls)
		if len(ch.Message.ToolCalls) > 0 && acc.empty() {
			acc.feed(ch.Message.ToolCalls)
		}
		return nil
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if err := flush(); err != nil {
				return Result{}, err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data.Add(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			continue
		}
	}
	if err := sc.Err(); err != nil {
		return Result{}, err
	}
	if err := flush(); err != nil {
		return Result{}, err
	}
	calls := acc.materialize()
	if finish == "" && len(calls) > 0 {
		finish = "tool_calls"
	}
	return Result{Content: text.String(), ToolCalls: calls, FinishReason: finish}, nil
}

type toolCallAcc struct {
	slots map[int]*ToolCall
	args  map[int]*strings.Builder
	order []int
}

func newToolCallAcc() *toolCallAcc {
	return &toolCallAcc{slots: map[int]*ToolCall{}, args: map[int]*strings.Builder{}}
}

func (a *toolCallAcc) empty() bool { return len(a.order) == 0 }

func (a *toolCallAcc) feed(deltas []struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}) {
	for _, d := range deltas {
		idx := 0
		if d.Index != nil {
			idx = *d.Index
		} else if len(a.order) > 0 {
			idx = a.order[len(a.order)-1]
		}
		slot, ok := a.slots[idx]
		if !ok {
			slot = &ToolCall{Type: "function"}
			a.slots[idx] = slot
			a.order = append(a.order, idx)
			a.args[idx] = &strings.Builder{}
		}
		if d.ID != "" {
			slot.ID = d.ID
		}
		if d.Type != "" {
			slot.Type = d.Type
		}
		if d.Function.Name != "" {
			slot.Function.Name = d.Function.Name
		}
		if d.Function.Arguments != "" {
			a.args[idx].WriteString(d.Function.Arguments)
		}
	}
}

func (a *toolCallAcc) materialize() []ToolCall {
	if len(a.order) == 0 {
		return nil
	}
	out := make([]ToolCall, 0, len(a.order))
	for _, idx := range a.order {
		tc := *a.slots[idx]
		if b := a.args[idx]; b != nil {
			tc.Function.Arguments = b.String()
		}
		if tc.Type == "" {
			tc.Type = "function"
		}
		out = append(out, tc)
	}
	return out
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
