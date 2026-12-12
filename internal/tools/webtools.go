package tools

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	webSearchEmptyQuery  = "web_search needs a non-empty 'query' string."
	webNoSearchProvider  = "No web search provider configured. Run `hermes tools` to set one up."
	webNoExtractProvider = "No web extract provider configured. Set web.extract_backend to firecrawl, tavily, keenable, exa, or parallel."
	webSecretURLError    = "Blocked: URL contains what appears to be an API key or token. Secrets must not be sent in URLs."
	webSSRFError         = "Blocked: URL targets a private or internal network address"
	webInvalidItemTpl    = "Invalid URL item at index %d: expected a URL string or an object with a string 'url' or 'href' field"
	webEmptyExtract      = "Content was inaccessible or not found"
	defaultExtractChars  = 15000
	extractCharFloor     = 2000
	extractCharCeil      = 500_000
	webExtractMaxURLs    = 5
)

// Optional test hooks.
// Hooks run only after official validation and URL policy.
var (
	webSearchHook  func(query string, limit int) map[string]any
	webExtractHook func(urls []string, charLimit int) []map[string]any
)

func officialJSONIndent(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func clampSearchLimit(args map[string]any) int {
	if _, ok := args["limit"]; !ok {
		return 5
	}
	n := argInt(args, "limit", 5)
	if n < 1 {
		return 1
	}
	if n > 100 {
		return 100
	}
	return n
}

func clampExtractChars(args map[string]any) int {
	if _, ok := args["char_limit"]; !ok || args["char_limit"] == nil {
		return defaultExtractChars
	}
	n := argInt(args, "char_limit", defaultExtractChars)
	if n < extractCharFloor {
		return extractCharFloor
	}
	if n > extractCharCeil {
		return extractCharCeil
	}
	return n
}

func webExtractItemURL(item any) (string, bool) {
	switch t := item.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return "", false
		}
		return s, true
	case map[string]any:
		for _, k := range []string{"url", "href"} {
			if v, ok := t[k]; ok {
				if s, ok := v.(string); ok {
					s = strings.TrimSpace(s)
					if s != "" {
						return s, true
					}
				}
			}
		}
	}
	return "", false
}

// WebSearch resolves the search provider independently of web.extract_backend.
func WebSearch(args map[string]any, env Env) string {
	q, _ := args["query"].(string)
	if strings.TrimSpace(q) == "" {
		return officialJSON(map[string]any{"error": webSearchEmptyQuery, "success": false})
	}
	limit := clampSearchLimit(args)
	if webSearchHook != nil {
		return officialJSONIndent(webSearchHook(strings.TrimSpace(q), limit))
	}
	provider, msg := resolveWebProvider(env, "search")
	if msg != "" {
		return officialJSONIndent(map[string]any{"success": false, "error": msg})
	}
	data, err := provider.search(strings.TrimSpace(q), limit)
	if err != nil {
		return officialJSONIndent(map[string]any{"success": false, "error": provider.fail(err.Error())})
	}
	return officialJSONIndent(map[string]any{"success": true, "data": data})
}

// WebExtract checks all inputs for secrets before DNS, cache, or vendor calls.
// Local addresses and malformed items remain per-entry failures.
func WebExtract(args map[string]any, env Env) string {
	items, _ := args["urls"].([]any)
	if urls, ok := args["urls"].([]string); ok {
		for _, u := range urls {
			items = append(items, u)
		}
	}
	if len(items) == 0 {
		return officialJSON(map[string]any{"error": webEmptyExtract})
	}
	rows := make([]webPage, min(len(items), webExtractMaxURLs))
	for i, item := range items {
		raw, ok := webExtractItemURL(item)
		if ok && urlCarriesSecret(raw) {
			return officialJSON(map[string]any{"success": false, "error": webSecretURLError})
		}
		if i >= len(rows) {
			continue
		}
		if !ok {
			rows[i].Error = fmt.Sprintf(webInvalidItemTpl, i)
			continue
		}
		rows[i].URL = normalizeURLForRequest(raw)
	}
	var urls []string
	var positions []int
	for i, page := range rows {
		if page.Error != "" {
			continue
		}
		if !isSafeURL(page.URL) {
			rows[i].Error = webSSRFError
			continue
		}
		urls = append(urls, page.URL)
		positions = append(positions, i)
	}
	if len(urls) > 0 {
		provider, msg := resolveWebProvider(env, "extract")
		if msg != "" && webExtractHook == nil {
			return officialJSON(map[string]any{"success": false, "error": msg})
		}
		if webExtractHook != nil {
			provider.cache = false
		}
		limit := provider.limit
		if args["char_limit"] != nil || limit <= 0 {
			limit = clampExtractChars(args)
		}
		format, _ := args["format"].(string)
		for i, page := range provider.extract(env, urls, format, limit) {
			rows[positions[i]] = webBudget(page, provider.dir, limit)
		}
	}
	results := make([]map[string]any, len(rows))
	for i, page := range rows {
		results[i] = page.model()
	}
	return officialJSONIndent(map[string]any{"results": results})
}
