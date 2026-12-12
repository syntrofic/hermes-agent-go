package tools

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const missingWebPage = "Extract backend returned no result for this URL"

type webPage struct {
	URL     string         `json:"url"`
	Title   string         `json:"title"`
	Content string         `json:"content"`
	Error   string         `json:"error,omitzero"`
	Policy  map[string]any `json:"blocked_by_policy,omitempty"`
	source  string
}

func (page webPage) model() map[string]any {
	row := map[string]any{"url": page.URL, "title": page.Title, "content": page.Content, "error": nil}
	if page.Error != "" {
		row["error"] = page.Error
	}
	if page.Policy != nil {
		row["blocked_by_policy"] = page.Policy
	}
	return row
}
func refusedWebPages(urls []string, msg string) []webPage {
	out := make([]webPage, len(urls))
	for i, u := range urls {
		out[i] = webPage{URL: u, Error: msg}
	}
	return out
}
func webURLRefusal(u string, env Env) (webPage, bool) {
	if urlCarriesSecret(u) {
		return webPage{Error: webSecretURLError}, true
	}
	if reason, policy := websitePolicyBlock(u, env); reason != "" {
		return webPage{URL: u, Error: reason, Policy: policy}, true
	}
	if !isSafeURL(u) {
		return webPage{URL: u, Error: webSSRFError}, true
	}
	return webPage{}, false
}

func (p webProvider) extract(env Env, urls []string, format string, limit int) []webPage {
	out := refusedWebPages(urls, missingWebPage)
	var pending []string
	var positions []int
	for i, raw := range urls {
		if reason, meta := websitePolicyBlock(raw, env); reason != "" {
			out[i] = webPage{URL: raw, Error: reason, Policy: meta}
			continue
		}
		if hit, final, ok := p.cacheGet(raw, format); ok {
			// A newly blocked destination invalidates the hit. A live refresh may
			// legitimately redirect somewhere else, so gate that answer again.
			if final == raw {
				out[i] = hit
				continue
			}
			if _, blocked := webURLRefusal(final, env); !blocked {
				out[i] = hit
				continue
			}
		}
		positions = append(positions, i)
		pending = append(pending, raw)
	}
	if len(pending) == 0 {
		return out
	}
	var rows []webPage
	rescued := false
	if webExtractHook != nil {
		for _, r := range webExtractHook(pending, limit) {
			rows = append(rows, webPage{URL: webFirst(r, "url"), Title: webFirst(r, "title"), Content: webFirst(r, "raw_content", "content"), Error: webFirst(r, "error")})
		}
	} else {
		rows, rescued = p.fetchBatch(pending, format)
	}
	// Associate successful pages by the URL the provider reported. A provider
	// can omit pages, reorder rows, or return a different final URL.
	byURL := map[string][]webPage{}
	for _, page := range rows {
		original := page.source
		if !slices.Contains(pending, original) {
			original = page.URL
		}
		if !slices.Contains(pending, original) {
			// A lone redirect can be attributed to its one input for display, but
			// never index an unverified provider URL against a guessed source.
			if len(pending) != 1 {
				continue
			}
			original = pending[0]
		}
		cacheable := page.URL == original || page.source == original
		if page.URL != "" && page.URL != original {
			if denied, blocked := webURLRefusal(page.URL, env); blocked {
				page = denied
			}
		}
		if page.URL == "" && page.Error != webSecretURLError {
			page.URL = original
		}
		if !rescued && webExtractHook == nil && cacheable && page.Error == "" && page.Content != "" && webBinaryKind(page.Content) == "" {
			p.cachePut(original, format, page)
		}
		byURL[original] = append(byURL[original], page)
	}
	for i, u := range pending {
		if r := byURL[u]; len(r) > 0 {
			out[positions[i]] = r[0]
			if len(r) > 1 {
				byURL[u] = r[1:]
			}
		}
	}
	return out
}

func (p webProvider) fetchBatch(urls []string, format string) ([]webPage, bool) {
	ctx := context.Background()
	if p.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.timeout)
		defer cancel()
	}
	if p.anonymous && p.name != "tavily" {
		return p.freeExtract(ctx, urls, format), false
	}
	pages := p.extractVendor(ctx, urls, format)
	if ctx.Err() != nil {
		pages = refusedWebPages(urls, fmt.Sprintf("Extract timed out after %.0fs via %s", p.timeout.Seconds(), p.name))
	}
	if !p.rescue || len(pages) == 0 {
		return pages, false
	}
	for _, page := range pages {
		if page.Error == "" || strings.Contains(page.Error, " from origin") || strings.Contains(strings.ToLower(page.Error), "blocked by website policy") {
			return pages, false
		}
	}
	// A rescue has its own request timeouts and never populates another
	// vendor's cache or downgrades responses carrying an origin status.
	rescue := p.freeExtract(context.Background(), urls, format)
	for _, page := range rescue {
		if page.Error == "" {
			return rescue, true
		}
	}
	return pages, false
}
func (p webProvider) freeExtract(ctx context.Context, urls []string, format string) []webPage {
	var pages []webPage
	for _, provider := range p.freeProviders() {
		pages = provider.extractVendor(ctx, urls, format)
		if ctx.Err() != nil {
			return refusedWebPages(urls, fmt.Sprintf("Extract timed out after %.0fs via %s", p.timeout.Seconds(), p.name))
		}
		for _, page := range pages {
			if page.Error == "" || strings.Contains(page.Error, " from origin") || !rateLimitedWeb(page.Error) {
				return pages
			}
		}
	}
	if pages == nil {
		return refusedWebPages(urls, "All keyless web providers are pinned to paid tiers.")
	}
	return pages
}

func webSnippetQuery(urls []string) string {
	var words []string
	replace := strings.NewReplacer("-", " ", "_", " ", "/", " ")
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		for _, token := range strings.Fields(replace.Replace(u.EscapedPath())) {
			word := strings.ToLower(token)
			if !slices.Contains(words, word) && strings.IndexFunc(word, func(r rune) bool { return !unicode.IsDigit(r) }) >= 0 {
				words = append(words, word)
			}
		}
		if strings.Trim(u.Path, "/") == "" {
			words = append(words, u.Host)
		}
	}
	if len(words) == 0 {
		words = urls
	}
	return webCut(strings.Join(words, " "), 500)
}

func (p webProvider) extractVendor(ctx context.Context, urls []string, format string) []webPage {
	var data map[string]any
	var err error
	switch p.name {
	case "tavily":
		data, err = p.clientRequest(ctx, "/extract", nil, map[string]any{"urls": urls, "include_images": false})
	case "perplexity":
		data, err = p.clientRequest(ctx, "/sdk/content/snippets", nil, map[string]any{"query": webSnippetQuery(urls), "urls": urls, "max_tokens": 16384, "max_tokens_per_page": 4096})
	case "parallel":
		if p.anonymous {
			data, err = p.mcp(ctx, "web_fetch", map[string]any{"urls": urls, "objective": "Full page content", "session_id": webSessionNonce})
		} else {
			data, err = p.clientRequest(ctx, "/v1beta/extract", nil, map[string]any{"urls": urls, "full_content": true})
		}
	case "exa":
		if !p.anonymous {
			data, err = p.clientRequest(ctx, "/contents", nil, map[string]any{"urls": urls, "text": true})
			break
		}
		fallthrough
	case "keenable", "firecrawl":
		var rows []webPage
		for _, raw := range urls {
			if ctx.Err() != nil {
				break
			}
			rows = append(rows, p.extractPage(ctx, raw, format))
		}
		return rows
	default:
		return refusedWebPages(urls, webNoExtractProvider)
	}
	if err != nil {
		return refusedWebPages(urls, p.fail(err.Error()))
	}
	return normalizeWebPages(p.name, data, urls, p.anonymous)
}

var webCrawlStatus = regexp.MustCompile(`\bCRAWL_(?:HTTP_(\d{3})|NOT_FOUND)\s*$`)

func exaError(msg string) string {
	if match := webCrawlStatus.FindStringSubmatch(msg); match != nil {
		code := match[1]
		if code == "" {
			code = "404"
		}
		return "HTTP " + code + " from origin"
	}
	return msg
}

func normalizeWebPages(name string, data map[string]any, urls []string, anonymous bool) []webPage {
	rows := webRows(data["results"])
	result := make([]webPage, 0, len(rows))
	seen := map[string]bool{}
	for _, r := range rows {
		page := webPage{URL: webFirst(r, "url"), Title: webFirst(r, "title"), Error: webFirst(r, "error")}
		seen[page.URL] = true
		switch name {
		case "tavily":
			page.Content = webFirst(r, "raw_content", "content")
		case "perplexity":
			page.Title = ""
			page.Content = webFirst(r, "text")
			if page.Error == "" && page.Content == "" {
				page.Error = "no content returned"
			}
		case "exa":
			page.Content = webFirst(r, "text")
		case "parallel":
			page.Content = webFirst(r, "full_content", "content")
			if page.Content == "" {
				page.Content = strings.Join(stringList(r["excerpts"]), "\n\n")
			}
		}
		result = append(result, page)
	}
	switch name {
	case "tavily":
		for _, failed := range webRows(data["failed_results"]) {
			msg := webString(failed["error"])
			if msg == "" {
				msg = "extraction failed"
			}
			result = append(result, webPage{URL: webFirst(failed, "url"), Error: msg})
		}
		result = append(result, refusedWebPages(stringList(data["failed_urls"]), "extraction failed")...)
	case "exa":
		for _, status := range webRows(data["statuses"]) {
			if status["status"] != "error" {
				continue
			}
			info := webObject(status["error"])
			msg := exaError(webFirst(info, "tag"))
			if code := int(webFloat(info["httpStatusCode"], webFloat(info["http_status_code"], 0))); code >= 400 {
				msg = fmt.Sprintf("HTTP %d from origin", code)
			}
			if msg == "" {
				msg = "extraction failed"
			}
			result = append(result, webPage{URL: webFirst(status, "id", "url"), Error: msg})
		}
	case "parallel":
		for _, r := range webRows(data["errors"]) {
			page := webPage{URL: webFirst(r, "url"), Error: webFirst(r, "content", "error_type")}
			if code := int(webFloat(r["http_status_code"], 0)); code >= 400 {
				page.Error = fmt.Sprintf("HTTP %d from origin", code)
				page.Content = webFirst(r, "content")
			}
			if page.Error == "" {
				page.Error = "extraction failed"
			}
			seen[page.URL] = true
			result = append(result, page)
		}
	}
	if name == "perplexity" || name == "parallel" && anonymous {
		for _, u := range urls {
			if !seen[u] {
				result = append(result, webPage{URL: u, Error: "no content returned"})
			}
		}
	}
	return result
}

func (p webProvider) extractPage(ctx context.Context, raw, format string) webPage {
	page := webPage{URL: raw, source: raw}
	switch p.name {
	case "exa":
		result, err := p.mcp(ctx, "web_fetch_exa", map[string]any{"urls": []string{raw}})
		if err != nil {
			page.Error = exaError(p.fail(err.Error()))
			return page
		}
		page.Content = webFirst(result, "text")
		for line := range strings.SplitSeq(page.Content, "\n") {
			s := strings.TrimSpace(line)
			if strings.HasPrefix(s, "# ") || strings.HasPrefix(s, "Title:") {
				page.Title = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "# "), "Title:"))
				break
			}
		}
	case "keenable":
		path := "/v1/fetch"
		if p.anonymous {
			path += "/public"
		}
		result, err := p.clientRequest(ctx, path, url.Values{"url": {raw}}, nil)
		if err != nil {
			page.Error = p.fail(err.Error())
			return page
		}
		if u := webFirst(result, "url"); u != "" {
			page.URL = u
		}
		page.Title = webFirst(result, "title")
		page.Content = webFirst(result, "content")
	case "firecrawl":
		formats := []string{"markdown", "html"}
		if format == "html" || format == "markdown" {
			formats = []string{format}
		}
		body := map[string]any{"url": raw, "formats": formats, "timeout": 60000}
		if p.anonymous {
			body = map[string]any{"url": raw, "formats": []string{"markdown"}}
		}
		payload, err := p.clientRequest(ctx, "/v2/scrape", nil, body)
		if err != nil {
			page.Error = p.fail(err.Error())
			return page
		}
		if data := webObject(payload["data"]); data != nil {
			payload = data
		}
		metadata := webObject(payload["metadata"])
		if target := webFirst(metadata, "url"); target != "" {
			page.URL = target
		}
		page.Title = webFirst(metadata, "title")
		page.Content = webFirst(payload, "markdown")
		if format == "html" || page.Content == "" && format != "markdown" {
			page.Content = webFirst(payload, "html", "markdown")
		}
		if code := int(webFloat(metadata["statusCode"], webFloat(metadata["status_code"], 0))); code >= 400 {
			page.Error = fmt.Sprintf("HTTP %d from origin", code)
			if detail := webString(metadata["error"]); detail != "" {
				page.Error += ": " + detail
			}
		}
	}
	return page
}
