// Package bedrockconverse is the Bedrock Completer: Mantle chat when BaseURL is
// OpenAI-compatible, otherwise Bedrock Converse HTTP with bearer token
// (AWS_BEARER_TOKEN_BEDROCK) or SigV4 IAM (AWS_ACCESS_KEY_ID + AWS_SECRET_ACCESS_KEY).
package bedrockconverse

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

// Client is Dial's Completer for api_mode=bedrock_converse.
type Client struct {
	BaseURL string
	APIKey  string
	Region  string
	Model   string
	Headers map[string]string
	// Inner overrides Mantle chat (tests).
	Inner interface {
		Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error)
	}
	// HTTP overrides Converse httpx client (tests).
	HTTP *httpx.Client
	// ConverseBase overrides https://bedrock-runtime.{region}.amazonaws.com (tests).
	ConverseBase string
	// Creds overrides env IAM credentials for SigV4 (tests).
	Creds AWSCreds
	// Now overrides wall clock for SigV4 (tests).
	Now time.Time
}

// Complete prefers Mantle chat when BaseURL is set; else Converse bearer HTTP.
func (c *Client) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	base := strings.TrimSpace(c.BaseURL)
	if base != "" {
		inner := c.Inner
		if inner == nil {
			inner = &chatcompletions.Client{BaseURL: base, APIKey: c.APIKey, Headers: c.Headers}
		}
		return inner.Complete(ctx, req)
	}
	return c.converse(ctx, req)
}

func (c *Client) converse(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	token := strings.TrimSpace(c.APIKey)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("AWS_BEARER_TOKEN_BEDROCK"))
	}
	creds := c.Creds
	if creds.AccessKey == "" {
		creds.AccessKey = strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID"))
	}
	if creds.SecretKey == "" {
		creds.SecretKey = strings.TrimSpace(os.Getenv("AWS_SECRET_ACCESS_KEY"))
	}
	if creds.SessionToken == "" {
		creds.SessionToken = strings.TrimSpace(os.Getenv("AWS_SESSION_TOKEN"))
	}
	useBearer := token != ""
	useSigV4 := !useBearer && creds.AccessKey != "" && creds.SecretKey != ""
	if !useBearer && !useSigV4 {
		return chatcompletions.Result{}, fmt.Errorf("bedrock_converse: set AWS_BEARER_TOKEN_BEDROCK or AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY")
	}
	region := strings.TrimSpace(c.Region)
	if region == "" {
		region = strings.TrimSpace(os.Getenv("AWS_REGION"))
	}
	if region == "" {
		region = "us-east-1"
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = strings.TrimSpace(c.Model)
	}
	if model == "" {
		return chatcompletions.Result{}, fmt.Errorf("bedrock_converse: model id is required")
	}
	origin := strings.TrimRight(strings.TrimSpace(c.ConverseBase), "/")
	if origin == "" {
		origin = fmt.Sprintf("https://bedrock-runtime.%s.amazonaws.com", region)
	}
	msgs := make([]map[string]any, 0, len(req.Messages))
	var system []map[string]any
	for _, m := range req.Messages {
		role := m.Role
		text := m.Content
		if role == "system" {
			system = append(system, map[string]any{"text": text})
			continue
		}
		if role != "user" && role != "assistant" {
			role = "user"
		}
		msgs = append(msgs, map[string]any{
			"role":    role,
			"content": []map[string]any{{"text": text}},
		})
	}
	body := map[string]any{"messages": msgs}
	if len(system) > 0 {
		body["system"] = system
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return chatcompletions.Result{}, err
	}
	client := c.HTTP
	if client == nil {
		hc, err := httpx.New(httpx.Options{Timeout: 120 * time.Second})
		if err != nil {
			return chatcompletions.Result{}, err
		}
		client = hc
	}
	url := origin + "/model/" + model + "/converse"
	hreq, err := client.NewRequest(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return chatcompletions.Result{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	for k, v := range c.Headers {
		hreq.Header.Set(k, v)
	}
	if useBearer {
		hreq.Header.Set("Authorization", "Bearer "+token)
	} else if err := SignSigV4(hreq, raw, creds, region, "bedrock", c.Now); err != nil {
		return chatcompletions.Result{}, err
	}
	resp, err := client.Do(hreq)
	if err != nil {
		return chatcompletions.Result{}, fmt.Errorf("bedrock converse: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return chatcompletions.Result{}, fmt.Errorf("bedrock converse: HTTP %d: %s", resp.StatusCode, truncate(string(data), 400))
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return chatcompletions.Result{}, fmt.Errorf("bedrock converse decode: %w", err)
	}
	text := extractConverseText(parsed)
	if text == "" {
		return chatcompletions.Result{}, fmt.Errorf("bedrock converse: empty assistant text")
	}
	return chatcompletions.Result{Content: text}, nil
}

func extractConverseText(parsed map[string]any) string {
	out, _ := parsed["output"].(map[string]any)
	if out == nil {
		return ""
	}
	msg, _ := out["message"].(map[string]any)
	if msg == nil {
		return ""
	}
	content, _ := msg["content"].([]any)
	var b strings.Builder
	for _, part := range content {
		m, _ := part.(map[string]any)
		if m == nil {
			continue
		}
		if t, ok := m["text"].(string); ok {
			b.WriteString(t)
		}
	}
	return b.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
