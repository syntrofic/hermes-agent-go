package tts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func ValidElevenLabsVoiceID(s string) bool { return elevenLabsVoiceIDRe.MatchString(s) }

// ElevenLabsAPIBase accepts both the SDK root and the legacy /v1 base.
func ElevenLabsAPIBase(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		s = DefaultElevenLabsBase
	}
	return strings.TrimSuffix(s, "/v1")
}

func voiceText(v any) string {
	switch v {
	case nil, false, float64(0), int(0):
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func voiceRow(raw map[string]any) map[string]any {
	labels, _ := raw["labels"].(map[string]any)
	row := map[string]any{"voice_id": raw["voice_id"], "name": raw["name"]}
	for _, name := range []string{"gender", "age", "accent", "language", "descriptive", "use_case"} {
		for _, value := range []any{raw[name], labels[name], labels[strings.ReplaceAll(name, "_", " ")]} {
			if voiceText(value) != "" {
				row[name] = value
				break
			}
		}
	}
	for _, name := range []string{"category", "preview_url"} {
		if voiceText(raw[name]) != "" {
			row[name] = raw[name]
		}
	}
	if value := voiceText(raw["description"]); value != "" {
		chars := []rune(strings.Join(strings.Fields(value), " "))
		if len(chars) > 240 {
			chars = append(chars[:239], '…')
		}
		row["description"] = string(chars)
	}
	if rate := raw["rate"]; rate != nil && rate != float64(1) {
		row["credit_rate"] = rate
	}
	return row
}

func voiceSearchQuery(find map[string]any) (string, url.Values, error) {
	lower := func(k string) string { return strings.ToLower(voiceText(find[k])) }
	source := lower("source")
	if source == "" {
		source = "library"
	}
	if source != "library" && source != "account" {
		return "", nil, fmt.Errorf("find_voices.source must be one of library, account")
	}
	size := 20
	if v := voiceText(find["page_size"]); v != "" {
		if value, ok := find["page_size"].(float64); ok {
			size = int(value)
		} else if n, err := strconv.Atoi(v); err == nil {
			size = n
		}
	}
	q := url.Values{"page_size": {strconv.Itoa(max(1, min(100, size)))}}
	for _, key := range []string{"gender", "age", "accent", "language"} {
		if v := lower(key); v != "" {
			q.Set(key, v)
		}
	}
	if value := voiceText(find["query"]); value != "" {
		q.Set("search", value)
	}
	page := voiceText(find["page"])
	if source == "account" {
		if page != "" {
			q.Set("next_page_token", page)
		}
		q.Set("include_total_count", "false")
		return source, q, nil
	}
	if page == "" {
		page = "0"
	}
	if strings.Trim(page, "0123456789") != "" {
		return "", nil, fmt.Errorf("Invalid library page %s: pass next_page from the previous result.", pyval.Repr(page))
	}
	page = strings.TrimLeft(page, "0")
	if page == "" {
		page = "0"
	}
	q.Set("page", page)
	sorts := []string{"usage_character_count_1y", "trending", "cloned_by_count", "created_date"}
	order := lower("sort")
	if order == "" {
		order = sorts[0]
	}
	if !slices.Contains(sorts, order) {
		return "", nil, fmt.Errorf("find_voices.sort must be one of %s", strings.Join(sorts, ", "))
	}
	q.Set("sort", order)
	if value := lower("use_case"); value != "" {
		q.Set("use_cases", value)
	}
	return source, q, nil
}

// FindElevenLabsVoices performs one read-only query against the configured
// endpoint. Preview URLs are metadata and never followed by Hermes.
func FindElevenLabsVoices(ctx context.Context, find map[string]any, opts ElevenLabsOpts) (map[string]any, error) {
	source, query, err := voiceSearchQuery(find)
	if err != nil {
		return nil, err
	}
	path := "/v1/shared-voices"
	if source == "account" {
		path = "/v2/voices"
	}
	client, err := httpx.New(httpx.Options{Timeout: 20 * time.Second, MaxBodyBytes: 8 << 20})
	if err != nil {
		return nil, err
	}
	// httpx.get in the upstream tool does not follow redirects. A custom
	// endpoint must never redirect a request containing xi-api-key.
	client.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	endpoint := ElevenLabsAPIBase(opts.BaseURL) + path + "?" + query.Encode()
	req, err := client.NewRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("ElevenLabs voice search failed: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("xi-api-key", opts.APIKey)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ElevenLabs voice search failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("ElevenLabs voice search failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		message := string(data)
		if opts.APIKey != "" {
			message = strings.ReplaceAll(message, opts.APIKey, "[redacted]")
		}
		chars := []rune(message)
		return nil, fmt.Errorf("ElevenLabs voice search failed (HTTP %d): %s", resp.StatusCode, string(chars[:min(len(chars), 300)]))
	}
	var body map[string]any
	if json.Unmarshal(data, &body) != nil || body == nil {
		return nil, fmt.Errorf("ElevenLabs voice search returned a non-JSON body")
	}
	raw, _ := body["voices"].([]any)
	voices := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if row, ok := item.(map[string]any); ok {
			voices = append(voices, voiceRow(row))
		}
	}
	result := map[string]any{"success": true, "source": source, "count": len(voices), "voices": voices, "next_page": nil, "configured_voice_id": nil}
	if opts.VoiceID != "" {
		result["configured_voice_id"] = opts.VoiceID
	}
	if source == "library" && voiceText(body["total_count"]) != "" {
		result["total"] = body["total_count"]
	}
	if body["has_more"] == true {
		if source == "account" {
			if token := voiceText(body["next_page_token"]); token != "" {
				result["next_page"] = token
			}
		} else {
			n, _ := new(big.Int).SetString(query.Get("page"), 10)
			result["next_page"] = n.Add(n, big.NewInt(1)).String()
		}
	}
	return result, nil
}
