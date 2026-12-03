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

// Test hooks. Production stays nil (no network, official no-provider typography).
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

// WebSearch validates official arguments and then uses a configured hook or
// returns the official no-provider typography. It never dials a vendor API.
func WebSearch(args map[string]any, env Env) string {
	_ = env
	q, _ := args["query"].(string)
	if strings.TrimSpace(q) == "" {
		return officialJSON(map[string]any{"error": webSearchEmptyQuery, "success": false})
	}
	limit := clampSearchLimit(args)
	if webSearchHook != nil {
		return officialJSONIndent(webSearchHook(strings.TrimSpace(q), limit))
	}
	return officialJSONIndent(map[string]any{"success": false, "error": webNoSearchProvider})
}

// WebExtract validates official URL policy (secrets, schemes, SSRF) before any
// hook. It never fetches an untrusted address and never uses a live API key.
func WebExtract(args map[string]any, env Env) string {
	_ = env
	raw := args["urls"]
	var items []any
	if list, ok := raw.([]any); ok {
		items = list
	}
	if len(items) > webExtractMaxURLs {
		items = items[:webExtractMaxURLs]
	}
	type entry struct {
		index int
		url   string
		err   string
		ok    bool
	}
	var total []entry
	var fetch []string
	var fetchIdx []int
	for i, item := range items {
		u, ok := webExtractItemURL(item)
		if !ok {
			total = append(total, entry{index: i, err: fmt.Sprintf(webInvalidItemTpl, i)})
			continue
		}
		norm := normalizeURLForRequest(u)
		if urlCarriesSecret(u) || urlCarriesSecret(norm) {
			return officialJSON(map[string]any{"success": false, "error": webSecretURLError})
		}
		if !isSafeURL(norm) {
			total = append(total, entry{index: i, url: norm, err: webSSRFError})
			continue
		}
		total = append(total, entry{index: i, url: norm, ok: true})
		fetch = append(fetch, norm)
		fetchIdx = append(fetchIdx, i)
	}

	charLimit := clampExtractChars(args)
	fetched := map[int]map[string]any{}
	if len(fetch) > 0 {
		if webExtractHook == nil {
			return officialJSON(map[string]any{"success": false, "error": webNoExtractProvider})
		}
		rows := webExtractHook(fetch, charLimit)
		for i, url := range fetch {
			row := map[string]any{"url": url, "title": "", "content": "", "error": nil}
			if i < len(rows) && rows[i] != nil {
				for k, v := range rows[i] {
					row[k] = v
				}
			}
			if c, ok := row["content"].(string); ok && len(c) > charLimit {
				row["content"] = c[:charLimit/2] + "\n\n…\n\n" + c[len(c)-charLimit/2:]
			}
			fetched[fetchIdx[i]] = row
		}
	}

	var results []map[string]any
	for _, e := range total {
		if !e.ok {
			results = append(results, map[string]any{
				"url": e.url, "title": "", "content": "", "error": e.err,
			})
			continue
		}
		if row, ok := fetched[e.index]; ok {
			results = append(results, row)
		}
	}
	if len(results) == 0 {
		return officialJSON(map[string]any{"error": webEmptyExtract})
	}
	// trim to official keys
	var trimmed []map[string]any
	for _, r := range results {
		row := map[string]any{
			"url": r["url"], "title": r["title"], "content": r["content"], "error": r["error"],
		}
		trimmed = append(trimmed, row)
	}
	return officialJSONIndent(map[string]any{"results": trimmed})
}
