package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// The probe uses only the credential supplied for this request. No stored
// key, ambient cookie, redirect or HTTP proxy can change the recipient.
func endpointProbeClient() *http.Client {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	dialer.Control = func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("invalid provider address")
		}
		return nil
	}
	return &http.Client{
		Timeout:       8 * time.Second,
		Transport:     &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 5 * time.Second, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Server) handleProviderProbe(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	body, ok := dashboardRequest(w, r)
	if !ok {
		return
	}
	custom := r.URL.Path == customEndpointPath+"/validate"
	if custom {
		if !validateEndpointForm(w, body) {
			return
		}
	} else {
		for _, key := range []string{"key", "value"} {
			if _, ok := dashboardString(w, body, key); !ok {
				return
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, checkDashboardProvider(r.Context(), endpointProbeClient(), body, custom))
}

type endpointProbeResponse struct {
	code        int
	contentType string
	json        any
}

func (p endpointProbeResponse) success() bool { return p.code >= 200 && p.code < 300 }

func dashboardProbeRequest(ctx context.Context, client *http.Client, target string, headers http.Header, payload any) endpointProbeResponse {
	method := http.MethodGet
	var reader io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		reader = bytes.NewReader(b)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return endpointProbeResponse{}
	}
	req.Header = headers.Clone()
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return endpointProbeResponse{}
	}
	defer resp.Body.Close()
	p := endpointProbeResponse{code: resp.StatusCode}
	p.contentType, _, _ = strings.Cut(resp.Header.Get("Content-Type"), ";")
	if p.success() && payload == nil {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err == nil {
			_ = json.Unmarshal(data, &p.json)
		}
	}
	return p
}

func dashboardProbeModels(ctx context.Context, client *http.Client, base string, headers http.Header) (string, endpointProbeResponse) {
	base = strings.TrimRight(base, "/")
	u, err := url.Parse(base)
	if err != nil || u.User != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" || u.RawQuery != "" || u.Fragment != "" {
		return "", endpointProbeResponse{}
	}
	alt := base + "/v1"
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		alt = strings.TrimRight(base[:len(base)-3], "/")
	}
	resolved := base
	var selected endpointProbeResponse
	for _, candidate := range []string{base, alt} {
		resp := dashboardProbeRequest(ctx, client, candidate+"/models", headers, nil)
		if resp.code == 0 {
			continue
		}
		if selected.code == 0 || resp.success() || selected.code == 404 {
			selected = resp
			resolved = candidate
		}
		if resp.success() {
			break
		}
	}
	return resolved, selected
}

func dashboardProbeModelList(base string, p endpointProbeResponse) ([]string, []map[string]string, string) {
	ids := []string{}
	details := []map[string]string{}
	target := base + "/models"
	data := p.json
	if payload, ok := data.(map[string]any); ok {
		data = payload["data"]
	} else if _, ok := data.([]any); !ok {
		kind := strings.TrimSpace(p.contentType)
		if kind == "" {
			kind = "a non-JSON body"
		}
		return ids, details, fmt.Sprintf("Connected to %s, but it returned %s instead of a JSON model list — the URL may be an SPA catch-all or a wrong base URL, not an OpenAI-compatible API.", target, kind)
	}
	items, ok := data.([]any)
	if !ok {
		return ids, details, "Connected to " + target + ", but its response is not an OpenAI-compatible model list."
	}
	for _, item := range items {
		id, _ := item.(string)
		m, _ := item.(map[string]any)
		if m != nil {
			id, _ = m["id"].(string)
		}
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		row := map[string]string{"id": id}
		for _, k := range []string{"canonical_model", "reasoning_effort"} {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				row[k] = strings.TrimSpace(v)
			}
		}
		ids = append(ids, id)
		details = append(details, row)
	}
	if len(ids) == 0 {
		return ids, details, "Connected to " + target + ", but it advertised no models. Start a model on that endpoint and try again."
	}
	return ids, details, ""
}

func dashboardAutoMode(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return "chat_completions"
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "api.x.ai", "api.meta.ai", "api.router.com", "api.openai.com", "us.api.openai.com", "eu.api.openai.com":
		return "codex_responses"
	case "api.anthropic.com":
		return "anthropic_messages"
	case "api.actual.inc":
		return "chat_completions"
	}
	path := strings.ToLower(strings.TrimRight(u.Path, "/"))
	if strings.HasSuffix(path, "/anthropic") || strings.HasSuffix(path, "/anthropic/v1") || host == "api.kimi.com" && strings.Contains(path, "/coding") {
		return "anthropic_messages"
	}
	return "chat_completions"
}

func checkDashboardTransport(ctx context.Context, client *http.Client, base, model, mode string, headers http.Header) string {
	path, label := "/chat/completions", "Chat Completions"
	payload := map[string]any{"model": model, "max_tokens": 1, "messages": []map[string]string{{"role": "user", "content": "hi"}}}
	switch mode {
	case "anthropic_messages":
		path, label = "/messages", "Anthropic Messages"
		headers = headers.Clone()
		headers.Set("anthropic-version", "2023-06-01")
		if auth := headers.Get("Authorization"); auth != "" {
			headers.Set("x-api-key", strings.TrimPrefix(auth, "Bearer "))
		}
	case "codex_responses":
		path, label = "/responses", "Responses API"
		payload = map[string]any{"model": model, "input": "hi", "max_output_tokens": 16}
	}
	resp := dashboardProbeRequest(ctx, client, base+path, headers, payload)
	switch resp.code {
	case 404, 405, 501:
		return fmt.Sprintf("%s/models answered, but POST %s returned HTTP %d: this host does not serve the %s API. Pick the API mode it does serve.", base, path, resp.code, label)
	}
	return ""
}

var dashboardCredentialChecks = map[string]string{
	"OPENROUTER_API_KEY": "https://openrouter.ai/api/v1/key",
	"OPENAI_API_KEY":     "https://api.openai.com/v1/models",
	"XAI_API_KEY":        "https://api.x.ai/v1/models",
	"GEMINI_API_KEY":     "https://generativelanguage.googleapis.com/v1beta/models",
}

func checkDashboardProvider(ctx context.Context, client *http.Client, body *pyval.Map, custom bool) map[string]any {
	headers := make(http.Header)
	headers.Set("Accept", "application/json")
	result := func(ok, reachable bool, message string) map[string]any {
		m := map[string]any{"ok": ok, "reachable": reachable, "message": message}
		if custom {
			m["models"] = []string{}
		}
		return m
	}
	key, value := endpointString(body, "key"), endpointString(body, "value")
	if !custom && value == "" {
		return result(false, true, "Enter a value first.")
	}
	if !custom && key != "OPENAI_BASE_URL" {
		target := dashboardCredentialChecks[key]
		if target == "" {
			return result(true, false, "")
		}
		if modelpicker.IsPreview(value) {
			return result(false, true, modelpicker.RejectedPreview)
		}
		if key == "GEMINI_API_KEY" {
			headers.Set("x-goog-api-key", value)
		} else {
			headers.Set("Authorization", "Bearer "+value)
		}
		p := dashboardProbeRequest(ctx, client, target, headers, nil)
		switch {
		case p.code == 0:
			return result(false, false, "Could not reach the provider to verify the key.")
		case p.code == 401 || p.code == 403:
			return result(false, true, "That API key was rejected. Double-check it and try again.")
		case p.success() || p.code == 429:
			return result(true, true, "")
		default:
			return result(false, true, fmt.Sprintf("Provider returned HTTP %d for this key.", p.code))
		}
	}
	base := value
	if custom {
		base = strings.TrimRight(endpointString(body, "base_url"), "/")
		if base == "" {
			return result(false, true, "Enter an endpoint URL first.")
		}
	}
	if secret := endpointString(body, "api_key"); secret != "" {
		if modelpicker.IsPreview(secret) || config.IsEnvReference(secret) {
			return result(false, true, modelpicker.RejectedPreview)
		}
		headers.Set("Authorization", "Bearer "+secret)
	}
	resolved, p := dashboardProbeModels(ctx, client, base, headers)
	if resolved == "" {
		return result(false, false, "Invalid endpoint URL.")
	}
	if p.code == 0 {
		return result(false, false, "Could not reach "+base+"/models.")
	}
	if !p.success() {
		if !custom {
			out := result(false, true, fmt.Sprintf("%s/models answered HTTP %d.", resolved, p.code))
			out["models"] = []string{}
			return out
		}
		if p.code == 401 || p.code == 403 {
			return result(false, true, "The endpoint rejected the API key.")
		}
		return result(false, true, fmt.Sprintf("Endpoint returned HTTP %d.", p.code))
	}
	models, details, msg := dashboardProbeModelList(resolved, p)
	out := result(true, true, "")
	out["resolved_base_url"], out["models"], out["model_details"] = resolved, models, details
	if !custom {
		return out
	}
	if len(models) == 0 {
		out["ok"] = false
		out["message"] = msg
		return out
	}
	mode := endpointMode(body)
	if mode == "" {
		mode = dashboardAutoMode(resolved)
	}
	out["transport_checked"] = mode
	model := endpointString(body, "model")
	if model == "" {
		model = models[0]
	}
	if missing := checkDashboardTransport(ctx, client, resolved, model, mode, headers); missing != "" {
		out["ok"] = false
		out["message"] = missing
	}
	return out
}
