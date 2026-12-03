package gemininative

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// Client posts Gemini native generateContent / streamGenerateContent requests.
// API keys are sent as x-goog-api-key and are never placed in the URL or logged.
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

func userAgent() string {
	return "hermes-agent-go/" + version.Version + " (gemini-native)"
}

func apiClientHeader() string {
	return "hermes-agent-go/" + version.Version
}

// Complete implements Completer. Official _should_stream defaults to true, so
// the request is streamGenerateContent?alt=sse; a JSON generateContent body is
// accepted as a fallback when Content-Type is application/json.
func (c *Client) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	if strings.TrimSpace(c.APIKey) == "" {
		return zero, fmt.Errorf("%s", MissingKeyError)
	}
	includeIDs := RequiresToolCallIDs(req.Model)
	contents, system := ConvertMessages(req.Messages, includeIDs)
	payload := BuildRequest(req.Model, req.ReasoningEffort, c.BaseURL, contents, system, req.Tools)
	body, err := json.Marshal(payload)
	if err != nil {
		return zero, err
	}
	url := StreamEndpoint(c.BaseURL, req.Model)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return zero, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("User-Agent", userAgent())
	httpReq.Header.Set("X-Goog-Api-Client", apiClientHeader())
	if k := strings.TrimSpace(c.APIKey); k != "" {
		httpReq.Header.Set("x-goog-api-key", k)
	}
	for k, v := range c.Headers {
		if k == "" || strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "x-goog-api-key") {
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
		return readJSON(resp.Body, req.Model)
	}
	return readSSE(resp.Body, req.Model)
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
			errStatus, _ := errObj["status"].(string)
			errMessage, _ := errObj["message"].(string)
			if k := strings.TrimSpace(c.APIKey); k != "" {
				errMessage = strings.ReplaceAll(errMessage, k, "")
			}
			if strings.TrimSpace(errMessage) != "" {
				if strings.TrimSpace(errStatus) == "" {
					errStatus = "error"
				}
				return fmt.Errorf("Gemini HTTP %d (%s): %s", resp.StatusCode, errStatus, strings.TrimSpace(errMessage))
			}
		}
	}
	if len(text) > 500 {
		text = text[:500]
	}
	return fmt.Errorf("Gemini returned HTTP %d: %s", resp.StatusCode, text)
}

func readJSON(r io.Reader, model string) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	raw, err := io.ReadAll(r)
	if err != nil {
		return zero, err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return zero, fmt.Errorf("Invalid JSON from Gemini native API: %w", err)
	}
	return translateResponse(payload, model)
}

func readSSE(r io.Reader, model string) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	var textParts []string
	var calls []chatcompletions.ToolCall
	callByKey := map[string]int{}
	finish := ""
	saw := false
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := line[6:]
		if data == "[DONE]" {
			break
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			continue
		}
		if err := promptBlock(payload); err != nil {
			return zero, err
		}
		saw = true
		cands, _ := payload["candidates"].([]any)
		if len(cands) == 0 {
			continue
		}
		cand, _ := cands[0].(map[string]any)
		if cand == nil {
			continue
		}
		var parts []any
		if content, ok := cand["content"].(map[string]any); ok {
			parts, _ = content["parts"].([]any)
		}
		for i, p := range parts {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := pm["text"].(string); ok {
				if pm["thought"] == true {
					continue
				}
				textParts = append(textParts, text)
				continue
			}
			fc, _ := pm["functionCall"].(map[string]any)
			if fc == nil {
				continue
			}
			name, _ := fc["name"].(string)
			if name == "" {
				continue
			}
			args := "{}"
			if raw, err := json.Marshal(fc["args"]); err == nil && string(raw) != "null" {
				args = string(raw)
			}
			id := ""
			if s, ok := fc["id"].(string); ok && s != "" {
				id = s
			}
			key := id
			if key == "" {
				key = name + "#" + fmt.Sprint(i)
			}
			if idx, ok := callByKey[key]; ok {
				calls[idx].Function.Arguments = args
				if id != "" {
					calls[idx].ID = id
				}
				continue
			}
			if id == "" {
				id = newCallID()
			}
			callByKey[key] = len(calls)
			calls = append(calls, chatcompletions.ToolCall{
				ID:    id,
				Type:  "function",
				Index: len(calls),
				Function: chatcompletions.ToolFunction{
					Name:      name,
					Arguments: args,
				},
			})
		}
		if fr, ok := cand["finishReason"].(string); ok && fr != "" {
			finish = fr
		}
	}
	if err := sc.Err(); err != nil {
		return zero, err
	}
	if !saw {
		return zero, fmt.Errorf("gemini native: empty stream")
	}
	mapped := "stop"
	if finish != "" {
		if m, ok := finishReasonMap[strings.ToUpper(finish)]; ok {
			mapped = m
		}
	}
	if len(calls) > 0 && mapped == "stop" {
		mapped = "tool_calls"
	}
	return chatcompletions.Result{
		Content:      strings.Join(textParts, ""),
		ToolCalls:    calls,
		FinishReason: mapped,
	}, nil
}

var finishReasonMap = map[string]string{
	"STOP":         "stop",
	"MAX_TOKENS":   "length",
	"SAFETY":       "content_filter",
	"RECITATION":   "content_filter",
	"OTHER":        "stop",
	"CONTINUATION": "length",
}

func translateResponse(resp map[string]any, model string) (chatcompletions.Result, error) {
	var zero chatcompletions.Result
	if err := promptBlock(resp); err != nil {
		return zero, err
	}
	cands, _ := resp["candidates"].([]any)
	var cand map[string]any
	if len(cands) > 0 {
		cand, _ = cands[0].(map[string]any)
	}
	var parts []any
	if cand != nil {
		if content, ok := cand["content"].(map[string]any); ok {
			parts, _ = content["parts"].([]any)
		}
	}
	var textParts []string
	var calls []chatcompletions.ToolCall
	for i, p := range parts {
		pm, ok := p.(map[string]any)
		if !ok {
			continue
		}
		if text, ok := pm["text"].(string); ok {
			if pm["thought"] == true {
				continue
			}
			textParts = append(textParts, text)
			continue
		}
		fc, _ := pm["functionCall"].(map[string]any)
		if fc == nil {
			continue
		}
		name, _ := fc["name"].(string)
		if name == "" {
			continue
		}
		args := "{}"
		if raw, err := json.Marshal(fc["args"]); err == nil && string(raw) != "null" {
			args = string(raw)
		}
		id := ""
		if s, ok := fc["id"].(string); ok && s != "" {
			id = s
		} else {
			id = newCallID()
		}
		calls = append(calls, chatcompletions.ToolCall{
			ID:    id,
			Type:  "function",
			Index: i,
			Function: chatcompletions.ToolFunction{
				Name:      name,
				Arguments: args,
			},
		})
	}
	mapped := "stop"
	if cand != nil {
		if fr, ok := cand["finishReason"].(string); ok && fr != "" {
			if m, ok := finishReasonMap[strings.ToUpper(fr)]; ok {
				mapped = m
			}
		}
	}
	if len(calls) > 0 && mapped == "stop" {
		mapped = "tool_calls"
	}
	return chatcompletions.Result{
		Content:      strings.Join(textParts, ""),
		ToolCalls:    calls,
		FinishReason: mapped,
	}, nil
}

func promptBlock(payload map[string]any) error {
	fb, _ := payload["promptFeedback"].(map[string]any)
	if fb == nil {
		return nil
	}
	reason, _ := fb["blockReason"].(string)
	if reason == "" {
		return nil
	}
	reason = strings.ToUpper(reason)
	guidance := "The prompt was blocked. Adjust it and try again."
	switch reason {
	case "BLOCKLIST":
		guidance = "The prompt includes blocked terms. Rephrase and try again."
	case "PROHIBITED_CONTENT":
		guidance = "The prompt may contain prohibited content. Adjust it and try again."
	case "SAFETY":
		guidance = "The prompt was blocked by Gemini's safety filters. Adjust it and try again."
	case "IMAGE_SAFETY":
		guidance = "The image was blocked for safety reasons."
	}
	if msg, ok := fb["blockReasonMessage"].(string); ok && strings.TrimSpace(msg) != "" {
		guidance = strings.TrimSpace(msg)
	}
	return fmt.Errorf("Gemini blocked this prompt (blockReason=%s): %s", reason, guidance)
}

func newCallID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "call_fallback"
	}
	return "call_" + hex.EncodeToString(b[:])
}
