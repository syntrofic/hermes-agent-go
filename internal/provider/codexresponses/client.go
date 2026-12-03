package codexresponses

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

// Client posts official OpenAI Responses API requests (`api_mode=codex_responses`).
// API keys are sent as Authorization: Bearer and are never logged or placed in the URL.
type Client struct {
	HTTP    *http.Client
	BaseURL string
	APIKey  string
	Headers map[string]string
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

// Complete implements Completer. Official _should_stream defaults to true, so the
// body carries `"stream": true`; a JSON completed-response body is accepted as a
// fallback when Content-Type is application/json.
func (c *Client) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	if strings.TrimSpace(c.APIKey) == "" {
		return zero, fmt.Errorf("No usable credentials found for provider 'openai'. Set OPENAI_API_KEY.")
	}
	body, err := json.Marshal(BuildRequest(req))
	if err != nil {
		return zero, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint(c.BaseURL), bytes.NewReader(body))
	if err != nil {
		return zero, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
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
		return zero, c.httpError(resp)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") && !strings.Contains(ct, "text/event-stream") {
		return readJSON(resp.Body)
	}
	return readSSE(resp.Body)
}

func (c *Client) httpError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	text := strings.TrimSpace(string(raw))
	if k := strings.TrimSpace(c.APIKey); k != "" {
		text = strings.ReplaceAll(text, k, "")
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err == nil {
		if errObj, ok := parsed["error"].(map[string]any); ok {
			msg, _ := errObj["message"].(string)
			if k := strings.TrimSpace(c.APIKey); k != "" {
				msg = strings.ReplaceAll(msg, k, "")
			}
			if strings.TrimSpace(msg) != "" {
				return fmt.Errorf("responses: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(msg))
			}
		}
	}
	if len(text) > 500 {
		text = text[:500]
	}
	return fmt.Errorf("responses: HTTP %d: %s", resp.StatusCode, text)
}

func readJSON(r io.Reader) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	raw, err := io.ReadAll(r)
	if err != nil {
		return zero, err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return zero, fmt.Errorf("Invalid JSON from Responses API: %w", err)
	}
	return translateResponse(payload)
}

func readSSE(r io.Reader) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	var event string
	var textParts []string
	var calls []chatcompletions.ToolCall
	callByID := map[string]int{}
	finish := "completed"
	var lastResponse map[string]any
	saw := false
	flush := func(data string) {
		data = strings.TrimSpace(data)
		if data == "" || data == "[DONE]" {
			return
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			return
		}
		saw = true
		typ, _ := payload["type"].(string)
		if typ == "" {
			typ = event
		}
		switch {
		case typ == "response.completed" || typ == "response.incomplete" || typ == "response.failed":
			if resp, ok := payload["response"].(map[string]any); ok {
				lastResponse = resp
			} else {
				lastResponse = payload
			}
			if typ == "response.incomplete" {
				finish = "incomplete"
			} else if typ == "response.failed" {
				finish = "failed"
			} else {
				finish = "completed"
			}
		case strings.Contains(typ, "output_text.delta") || typ == "response.text.delta":
			if d, ok := payload["delta"].(string); ok {
				textParts = append(textParts, d)
			}
		case strings.Contains(typ, "function_call_arguments.delta"):
			delta, _ := payload["delta"].(string)
			if idx, ok := callIndex(payload, callByID, &calls); ok && delta != "" {
				calls[idx].Function.Arguments += delta
			}
		case typ == "response.output_item.added" || typ == "response.output_item.done":
			item, _ := payload["item"].(map[string]any)
			if item == nil {
				return
			}
			if it, _ := item["type"].(string); it == "function_call" || it == "custom_tool_call" {
				upsertCall(item, callByID, &calls)
			}
			if it, _ := item["type"].(string); it == "message" && typ == "response.output_item.done" {
				if parts := messageTexts(item); len(parts) > 0 && len(textParts) == 0 {
					textParts = append(textParts, parts...)
				}
			}
		}
		event = ""
	}
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimSpace(line[7:])
			continue
		}
		if strings.HasPrefix(line, "data: ") {
			flush(line[6:])
		}
	}
	if err := sc.Err(); err != nil {
		return zero, err
	}
	if lastResponse != nil {
		res, err := translateResponse(lastResponse)
		if err != nil {
			return zero, err
		}
		// Prefer assembled stream text if the completed payload omitted output (official note).
		if res.Content == "" && len(textParts) > 0 {
			res.Content = strings.Join(textParts, "")
		}
		if len(res.ToolCalls) == 0 && len(calls) > 0 {
			res.ToolCalls = calls
			if res.FinishReason == "stop" {
				res.FinishReason = "tool_calls"
			}
		}
		return res, nil
	}
	if !saw {
		return zero, fmt.Errorf("responses: empty stream")
	}
	mapped := mapFinish(finish, nil)
	if len(calls) > 0 && mapped == "stop" {
		mapped = "tool_calls"
	}
	return chatcompletions.Result{
		Content:      strings.Join(textParts, ""),
		ToolCalls:    calls,
		FinishReason: mapped,
	}, nil
}

func callIndex(payload map[string]any, byID map[string]int, calls *[]chatcompletions.ToolCall) (int, bool) {
	id, _ := payload["call_id"].(string)
	if id == "" {
		if item, ok := payload["item"].(map[string]any); ok {
			id, _ = item["call_id"].(string)
		}
	}
	if id == "" && len(*calls) > 0 {
		return len(*calls) - 1, true
	}
	if id == "" {
		return 0, false
	}
	if idx, ok := byID[id]; ok {
		return idx, true
	}
	upsertCall(map[string]any{"call_id": id, "name": "", "arguments": ""}, byID, calls)
	return byID[id], true
}

func upsertCall(item map[string]any, byID map[string]int, calls *[]chatcompletions.ToolCall) {
	id, _ := item["call_id"].(string)
	if id == "" {
		if s, ok := item["id"].(string); ok {
			id = s
		}
	}
	name, _ := item["name"].(string)
	args := "{}"
	switch v := item["arguments"].(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			args = v
		}
	default:
		if item["arguments"] != nil {
			if b, err := json.Marshal(item["arguments"]); err == nil {
				args = string(b)
			}
		}
	}
	if id != "" {
		if idx, ok := byID[id]; ok {
			if name != "" {
				(*calls)[idx].Function.Name = name
			}
			if args != "{}" {
				(*calls)[idx].Function.Arguments = args
			}
			return
		}
	}
	if id == "" {
		id = "call_" + fmt.Sprint(len(*calls))
	}
	byID[id] = len(*calls)
	*calls = append(*calls, chatcompletions.ToolCall{
		ID:    id,
		Type:  "function",
		Index: len(*calls),
		Function: chatcompletions.ToolFunction{
			Name:      name,
			Arguments: args,
		},
	})
}

func messageTexts(item map[string]any) []string {
	var out []string
	content, _ := item["content"].([]any)
	for _, p := range content {
		pm, ok := p.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := pm["type"].(string)
		if typ == "refusal" {
			if s, ok := pm["refusal"].(string); ok && s != "" {
				out = append(out, s)
			}
			continue
		}
		if typ == "output_text" || typ == "text" || typ == "" {
			if s, ok := pm["text"].(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func translateResponse(resp map[string]any) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	status, _ := resp["status"].(string)
	var incomplete map[string]any
	if d, ok := resp["incomplete_details"].(map[string]any); ok {
		incomplete = d
	}
	output, _ := resp["output"].([]any)
	var textParts []string
	var calls []chatcompletions.ToolCall
	byID := map[string]int{}
	for _, raw := range output {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := item["type"].(string)
		switch typ {
		case "message":
			textParts = append(textParts, messageTexts(item)...)
		case "function_call", "custom_tool_call":
			upsertCall(item, byID, &calls)
		}
	}
	if len(textParts) == 0 {
		if s, ok := resp["output_text"].(string); ok && strings.TrimSpace(s) != "" {
			textParts = append(textParts, s)
		}
	}
	mapped := mapFinish(status, incomplete)
	if len(calls) > 0 && mapped == "stop" {
		mapped = "tool_calls"
	}
	if (status == "failed" || status == "cancelled") && len(output) == 0 && len(calls) == 0 && len(textParts) == 0 {
		return zero, fmt.Errorf("responses: status %q", status)
	}
	return chatcompletions.Result{
		Content:      strings.Join(textParts, "\n"),
		ToolCalls:    calls,
		FinishReason: mapped,
	}, nil
}

func mapFinish(status string, incomplete map[string]any) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "incomplete":
		if incomplete != nil {
			if r, _ := incomplete["reason"].(string); strings.EqualFold(r, "content_filter") {
				return "content_filter"
			}
		}
		return "length"
	case "failed", "cancelled", "completed", "":
		return "stop"
	default:
		return "stop"
	}
}
