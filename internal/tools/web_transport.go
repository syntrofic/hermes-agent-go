package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

func webObject(v any) map[string]any { m, _ := v.(map[string]any); return m }
func webRows(v any) []map[string]any {
	rows, _ := v.([]any)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		if m := webObject(r); m != nil {
			out = append(out, m)
		}
	}
	return out
}
func webFirst(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}
func webCut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	n := 0
	for i := range s {
		if n == limit {
			return s[:i]
		}
		n++
	}
	return s
}

func (p webProvider) timeoutForRequest() time.Duration {
	switch p.name {
	case "searxng", "brave-free":
		return 15 * time.Second
	case "xai":
		return p.xaiTimeout
	case "keenable":
		return 30 * time.Second
	}
	if p.anonymous && p.name != "tavily" && p.name != "firecrawl" {
		return 30 * time.Second
	}
	return 60 * time.Second
}

func (p webProvider) send(ctx context.Context, method, endpoint string, data []byte) (map[string]any, error) {
	const maxBody = 16 << 20
	client, err := httpx.New(httpx.Options{Timeout: p.timeoutForRequest(), Transport: p.transport, MaxBodyBytes: maxBody, CapLabel: "web"})
	if err != nil {
		return nil, err
	}
	defer client.HTTP.CloseIdleConnections()
	// Some vendors use proprietary API key headers. Never forward any header
	// or the original query to an HTTP redirect returned by an API endpoint.
	client.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var body io.Reader
	if method == http.MethodPost {
		body = bytes.NewReader(data)
	}
	req, err := client.NewRequest(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("Invalid web provider endpoint")
	}
	h := req.Header
	h.Set("Accept", "application/json")
	if body != nil {
		h.Set("Content-Type", "application/json")
	}
	if p.key != "" {
		switch p.name {
		case "exa", "parallel":
			h.Set("x-api-key", p.key)
		case "brave-free":
			h.Set("X-Subscription-Token", p.key)
		default:
			h.Set("Authorization", "Bearer "+p.key)
		}
	}
	switch p.name {
	case "exa", "parallel":
		if p.anonymous {
			h.Set("Accept", "application/json, text/event-stream")
			h.Set("User-Agent", "hermes-agent")
		} else if p.name == "exa" {
			h.Set("x-exa-integration", "hermes-agent")
		} else {
			h.Set("parallel-beta", "search-extract-2025-10-10")
		}
	case "tavily":
		h.Set("X-Client-Name", "hermes-agent")
		if p.anonymous {
			h.Set("X-Tavily-Access-Mode", "keyless")
		}
	case "perplexity":
		h.Set("User-Agent", "HermesAgent")
		if !p.managed {
			h.Set("HTTP-Referer", "https://hermes-agent.nousresearch.com")
			h.Set("X-Title", "Hermes Agent")
			h.Set("X-Pplx-Integration", "hermes-agent")
		}
	case "keenable":
		h.Set("X-Keenable-Title", "hermes-agent")
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			return nil, errWebBodySize
		}
		return nil, fmt.Errorf("%s request failed", webVendors[p.name].label)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if len(raw) > maxBody || errors.Is(err, httpx.ErrBodyTooLarge) {
		return nil, errWebBodySize
	}
	if err != nil {
		return nil, errors.New("Unable to read web provider response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := p.fail(webCut(strings.TrimSpace(string(raw)), 300))
		if p.name == "keenable" {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				reason := p.fail(webCut(webString(m["message"]), 300))
				lower := strings.ToLower(reason)
				if strings.HasPrefix(lower, "the target server") || strings.HasPrefix(lower, "the page does not exist") {
					return nil, fmt.Errorf("HTTP %d from origin: %s", resp.StatusCode, reason)
				}
			}
		}
		if msg != "" {
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if p.anonymous && (p.name == "exa" || p.name == "parallel") {
		text, err := webMCPText(raw)
		if err != nil {
			return nil, err
		}
		if p.name == "exa" {
			return map[string]any{"text": text}, nil
		}
		raw = []byte(text)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return nil, fmt.Errorf("Invalid JSON response from %s", webVendors[p.name].label)
	}
	if out["success"] == false || webString(out["error"]) != "" || webObject(out["error"]) != nil {
		msg := webFirst(out, "error", "message")
		if msg == "" {
			msg = webFirst(webObject(out["error"]), "message", "code")
		}
		if msg == "" {
			msg = "Web provider returned an error"
		}
		return nil, errors.New(p.fail(webCut(msg, 300)))
	}
	return out, nil
}

var errWebBodySize = errors.New("Web provider response exceeds 16 MiB")

func (p webProvider) mcp(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	return p.clientRequest(ctx, "", nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
}

// Exa uses SSE, Parallel uses JSON. Only CR/LF delimit events, so CJK text
// containing U+2028, U+2029 or NEL stays inside its JSON string.
func webMCPText(body []byte) (string, error) {
	seen := false
	parse := func(raw []byte) (string, error) {
		var msg map[string]any
		if json.Unmarshal(raw, &msg) != nil || msg == nil {
			return "", nil
		}
		seen = true
		if msg["error"] != nil {
			reason := webString(webObject(msg["error"])["message"])
			if reason == "" {
				reason = "MCP request failed"
			}
			return "", errors.New(webCut(reason, 300))
		}
		result := webObject(msg["result"])
		var texts []string
		for _, item := range webRows(result["content"]) {
			if text := webFirst(item, "text"); text != "" {
				texts = append(texts, text)
			}
		}
		if result["isError"] == true {
			if len(texts) == 0 {
				return "", errors.New("MCP tool call failed")
			}
			return "", errors.New(webCut(strings.Join(texts, " "), 300))
		}
		if len(texts) > 0 {
			return texts[0], nil
		}
		return "", nil
	}
	body = bytes.TrimSpace(body)
	if bytes.HasPrefix(body, []byte("{")) {
		if s, e := parse(body); s != "" || e != nil {
			return s, e
		}
	}
	for line := range bytes.SplitSeq(bytes.ReplaceAll(body, []byte("\r"), []byte("\n")), []byte("\n")) {
		if payload, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			if s, e := parse(payload); s != "" || e != nil {
				return s, e
			}
		}
	}
	if seen {
		return "", errors.New("MCP response contained no text content")
	}
	return "", errors.New("Unrecognized MCP response shape")
}
