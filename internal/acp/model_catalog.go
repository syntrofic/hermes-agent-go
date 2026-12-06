package acp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

// fetchProviderModels is the live OpenAI-compatible GET {base}/models probe used by
// session/set_model (official hermes_cli.models.probe_api_models / fetch_api_models).
// Tests replace it; production uses fetchProviderModelsHTTP via httpx.
var fetchProviderModels = fetchProviderModelsHTTP

// fetchProviderModelsHTTP GETs candidate /models URLs (base, then base±/v1) with a short
// timeout, matching official probe_api_models heuristics. Returns nil when unreachable.
func fetchProviderModelsHTTP(ctx context.Context, baseURL, apiKey string, headers map[string]string) []string {
	normalized := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if normalized == "" {
		return nil
	}
	alternate := normalized + "/v1"
	if strings.HasSuffix(normalized, "/v1") {
		alternate = strings.TrimRight(strings.TrimSuffix(normalized, "/v1"), "/")
	}
	candidates := []string{normalized}
	if alternate != "" && alternate != normalized {
		candidates = append(candidates, alternate)
	}
	hdrs := map[string]string{}
	for k, v := range headers {
		if k == "" || strings.EqualFold(k, "Authorization") {
			continue
		}
		hdrs[k] = v
	}
	if k := strings.TrimSpace(apiKey); k != "" {
		hdrs["Authorization"] = "Bearer " + k
	}
	for _, base := range candidates {
		ids := getModelsOnce(ctx, base, hdrs)
		if ids != nil {
			return ids
		}
	}
	return nil
}

func getModelsOnce(ctx context.Context, base string, headers map[string]string) []string {
	cl, err := httpx.New(httpx.Options{
		BaseURL: base,
		Timeout: 2 * time.Second,
		Headers: headers,
	})
	if err != nil {
		return nil
	}
	req, err := cl.NewRequest(ctx, http.MethodGet, "models", nil)
	if err != nil {
		return nil
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		return nil
	}
	var env struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&env); err != nil {
		return nil
	}
	out := make([]string, 0, len(env.Data))
	for _, row := range env.Data {
		id := strings.TrimSpace(row.ID)
		if id == "" {
			continue
		}
		// Gemini OpenAI-compat prefixes "models/"; curated/user input use the bare id.
		if strings.HasPrefix(id, "models/") {
			id = strings.TrimPrefix(id, "models/")
		}
		out = append(out, id)
	}
	return out
}
