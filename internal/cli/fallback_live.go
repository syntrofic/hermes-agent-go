package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/provider"
)

func (r *fallbackVerdict) failedProbe(class, reason string) {
	r.InferenceReady = new(bool)
	r.ErrorClass = class
	r.Error = reason
}

func probeFallback(r *fallbackVerdict, rt provider.Runtime) {
	base, err := url.Parse(rt.BaseURL)
	if err != nil || base.User != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		r.failedProbe("config", "Invalid provider endpoint.")
		return
	}
	path := "chat/completions"
	prompt := []map[string]string{{"role": "user", "content": "Reply with exactly: OK"}}
	body := map[string]any{"model": rt.Model, "messages": prompt, "max_tokens": 512}
	switch rt.APIMode {
	case provider.APIModeChat:
	case provider.APIModeAnthropic:
		path = "messages"
		if !strings.HasSuffix(strings.TrimRight(base.Path, "/"), "/v1") {
			path = "v1/messages"
		}
	case provider.APIModeResponses:
		path = "responses"
		body = map[string]any{"model": rt.Model, "input": prompt, "max_output_tokens": 512, "store": false}
	default:
		r.failedProbe("config", "Live probe is unavailable for this API mode.")
		return
	}
	payload, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, base.JoinPath(path).String(), bytes.NewReader(payload))
	if err != nil {
		r.failedProbe("config", "Invalid provider endpoint.")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range rt.Headers {
		req.Header.Set(k, v)
	}
	if rt.APIMode == provider.APIModeAnthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	if rt.APIKey != "" && rt.APIKey != provider.NoKeyPlaceholder {
		if rt.APIMode == provider.APIModeAnthropic && !strings.HasPrefix(rt.APIKey, "sk-ant-oat") {
			req.Header.Set("x-api-key", rt.APIKey)
		} else {
			req.Header.Set("Authorization", "Bearer "+rt.APIKey)
		}
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := time.Now()
	defer func() { n := time.Since(start).Milliseconds(); r.LatencyMS = &n }()
	resp, err := client.Do(req)
	if err != nil {
		r.failedProbe("live_connection", "Provider request failed.")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		class := "live_response"
		switch resp.StatusCode {
		case 401, 403:
			class = "live_auth"
		case 429:
			class = "live_rate_limit"
		}
		r.failedProbe(class, fmt.Sprintf("Provider returned HTTP %d.", resp.StatusCode))
		return
	}
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&raw); err != nil {
		r.failedProbe("live_response", "the provider answered without a usable completion")
		return
	}
	judgeFallback(r, rt, raw)
}

func fallbackResponseFailed(m map[string]any) bool {
	switch failure := m["error"].(type) {
	case map[string]any:
		for _, value := range failure {
			if pyTruthy(value) {
				return true
			}
		}
	default:
		if pyTruthy(failure) {
			return true
		}
	}
	return m["status"] == "failed" || m["status"] == "cancelled" || m["finish_reason"] == "error"
}

func fallbackResponseText(value any) bool {
	switch x := value.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		for _, v := range x {
			if fallbackResponseText(v) {
				return true
			}
		}
	case map[string]any:
		for _, key := range []string{"content", "text", "reasoning", "reasoning_content", "output_text"} {
			if fallbackResponseText(x[key]) {
				return true
			}
		}
	}
	return false
}

func judgeFallback(r *fallbackVerdict, rt provider.Runtime, raw map[string]any) {
	r.failedProbe("live_response", "the provider answered without a usable completion")
	if fallbackResponseFailed(raw) {
		return
	}
	if data, ok := raw["data"].(map[string]any); ok {
		raw = data
		if fallbackResponseFailed(raw) {
			return
		}
	}
	if choices, ok := raw["choices"].([]any); ok && len(choices) > 0 {
		choice, _ := choices[0].(map[string]any)
		if fallbackResponseFailed(choice) || !fallbackResponseText(choice["message"]) {
			return
		}
	} else if !fallbackResponseText(raw["output_text"]) && !fallbackResponseText(raw["output"]) && !(rt.APIMode == provider.APIModeAnthropic && fallbackResponseText(raw["content"])) {
		return
	}
	if fallbackUsesModelEvidence(rt) {
		returned, _ := raw["model"].(string)
		r.ModelReturned = fallbackClean(returned, rt.APIKey)
		if !fallbackModelMatches(rt.Model, returned) {
			r.failedProbe("model_mismatch", fmt.Sprintf("requested '%s' but '%s' answered", r.Model, r.ModelReturned))
			return
		}
	}
	*r.InferenceReady = true
	r.ErrorClass = ""
	r.Error = ""
}
