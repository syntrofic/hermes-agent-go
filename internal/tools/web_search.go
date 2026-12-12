package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cache immutable result rows. A reader only takes a subslice and marshals
// it; fields are never passed to user code or shared across profiles.
type webSearchData struct {
	Rows         []map[string]any `json:"web"`
	ServedBy     string           `json:"served_by,omitempty"`
	RescuedFrom  string           `json:"rescued_from,omitempty"`
	BackendError string           `json:"backend_error,omitempty"`
}

type webMemoEntry struct {
	ready   chan struct{}
	data    webSearchData
	err     error
	expires time.Time
}

var webMemo = struct {
	sync.Mutex
	byKey map[[32]byte]*webMemoEntry
}{byKey: map[[32]byte]*webMemoEntry{}}

func (p webProvider) search(query string, limit int) (webSearchData, error) {
	bucket := 100
	for _, n := range []int{10, 20, 50, 100} {
		if limit <= n {
			bucket = n
			break
		}
	}
	data, err := p.searchBucket(query, bucket)
	if len(data.Rows) > limit {
		data.Rows = data.Rows[:limit]
	}
	return data, err
}

func (p webProvider) searchBucket(query string, bucket int) (webSearchData, error) {
	if !p.cache {
		return p.runSearch(query, bucket)
	}
	attrs, _ := json.Marshal([]any{p.dir, p.name, p.base, p.key, p.mode, p.anonymous, p.managed, p.xaiModel, p.xaiTool, p.disabled, p.tier, p.rescue, bucket, strings.ToLower(strings.Join(strings.Fields(query), " "))})
	key := sha256.Sum256(attrs)
	webMemo.Lock()
	now := time.Now()
	for k, m := range webMemo.byKey {
		if !m.expires.IsZero() && !now.Before(m.expires) {
			delete(webMemo.byKey, k)
		}
	}
	if m := webMemo.byKey[key]; m != nil {
		webMemo.Unlock()
		<-m.ready
		return m.data, m.err
	}
	m := &webMemoEntry{ready: make(chan struct{})}
	webMemo.byKey[key] = m
	webMemo.Unlock()
	m.data, m.err = p.runSearch(query, bucket)
	webMemo.Lock()
	m.expires = time.Now().Add(p.ttl)
	if m.err != nil || m.data.RescuedFrom != "" || len(webMemo.byKey) > 256 {
		delete(webMemo.byKey, key)
	}
	close(m.ready)
	webMemo.Unlock()
	return m.data, m.err
}

func (p webProvider) runSearch(query string, bucket int) (webSearchData, error) {
	if p.anonymous && p.name != "tavily" {
		return p.freeSearch(query, bucket)
	}
	rows, err := p.searchVendor(query, bucket)
	if err == nil {
		return webSearchData{Rows: rows}, nil
	}
	if !p.rescue {
		return webSearchData{}, err
	}
	data, rescueErr := p.freeSearch(query, bucket)
	if rescueErr != nil {
		return data, fmt.Errorf("%s (keyless rescue also failed: %s)", err, rescueErr)
	}
	data.RescuedFrom = p.name
	data.BackendError = fmt.Sprintf("Configured backend '%s' failed this call (%s); result served by the keyless free tier. The next call will use '%s' again.", p.name, webCut(err.Error(), 300), p.name)
	return data, nil
}

func rateLimitedWeb(msg string) bool {
	msg = strings.ToLower(msg)
	for _, term := range []string{"rate limit", "rate-limit", "ratelimit", "too many requests", "429", "quota exceeded", "slow down"} {
		if strings.Contains(msg, term) {
			return true
		}
	}
	return false
}

func (p webProvider) freeSearch(query string, limit int) (webSearchData, error) {
	var tried []string
	var last error
	for _, provider := range p.freeProviders() {
		tried = append(tried, provider.name)
		rows, err := provider.searchVendor(query, limit)
		if err == nil {
			data := webSearchData{Rows: rows}
			if provider.name != p.name {
				data.ServedBy = provider.name
			}
			return data, nil
		}
		last = err
		msg := err.Error()
		if !rateLimitedWeb(msg) && !strings.HasPrefix(msg, "HTTP 401") && !strings.HasPrefix(msg, "HTTP 402") && !strings.HasPrefix(msg, "HTTP 403") && !strings.HasPrefix(msg, "HTTP 5") {
			return webSearchData{}, err
		}
	}
	if last == nil {
		return webSearchData{}, errors.New("All keyless web providers are pinned to paid tiers.")
	}
	return webSearchData{}, fmt.Errorf("%s (all keyless vendors unavailable: %s)", last, strings.Join(tried, ", "))
}

func (p webProvider) searchVendor(query string, limit int) ([]map[string]any, error) {
	ctx := context.Background()
	count := min(limit, 20)
	var r map[string]any
	var err error
	switch p.name {
	case "tavily":
		r, err = p.clientRequest(ctx, "/search", nil, map[string]any{"query": query, "max_results": count, "include_raw_content": false, "include_images": false})
	case "perplexity":
		body := map[string]any{"query": query, "max_results": count, "search_context_size": "low"}
		if p.managed {
			body["search_type"] = "fast"
		}
		r, err = p.clientRequest(ctx, "/search", nil, body)
	case "exa":
		if p.anonymous {
			r, err = p.mcp(ctx, "web_search_exa", map[string]any{"query": query, "numResults": limit})
			if err == nil {
				return parseExaSearch(webFirst(r, "text"), limit), nil
			}
		} else {
			r, err = p.clientRequest(ctx, "/search", nil, map[string]any{"query": query, "numResults": limit, "contents": map[string]any{"highlights": true}})
		}
	case "parallel":
		body := map[string]any{"objective": query, "search_queries": []string{query}}
		if p.anonymous {
			body["session_id"] = webSessionNonce
			r, err = p.mcp(ctx, "web_search", body)
		} else {
			body["mode"] = p.mode
			body["max_results"] = count
			r, err = p.clientRequest(ctx, "/v1beta/search", nil, body)
		}
	case "keenable":
		suffix := "/v1/search"
		if p.anonymous {
			suffix += "/public"
			count = limit
		}
		r, err = p.clientRequest(ctx, suffix, nil, map[string]any{"query": query, "max_results": count})
	case "firecrawl":
		r, err = p.clientRequest(ctx, "/v2/search", nil, map[string]any{"query": query, "limit": limit})
	case "brave-free":
		r, err = p.clientRequest(ctx, "/res/v1/web/search", url.Values{"q": {query}, "count": {strconv.Itoa(count)}}, nil)
	case "searxng":
		r, err = p.clientRequest(ctx, "/search", url.Values{"q": {query}, "pageno": {"1"}, "format": {"json"}}, nil)
	case "xai":
		return p.xaiSearch(ctx, query, limit)
	default:
		return nil, errors.New(webNoSearchProvider)
	}
	if err != nil {
		return nil, err
	}
	return normalizeWebSearch(p.name, r, limit), nil
}

func webHit(title, u, desc string, pos int) map[string]any {
	return map[string]any{"title": title, "url": u, "description": desc, "position": pos}
}
func normalizeWebSearch(name string, r map[string]any, limit int) []map[string]any {
	raw := webRows(r["results"])
	switch name {
	case "brave-free":
		raw = webRows(webObject(r["web"])["results"])
	case "firecrawl":
		d := webObject(r["data"])
		for _, value := range []any{r["data"], d["web"], d["results"], r["web"], r["results"]} {
			if list := webRows(value); len(list) > 0 {
				raw = list
				break
			}
		}
		return raw[:min(limit, len(raw))]
	case "searxng":
		sort.SliceStable(raw, func(i, j int) bool { return webFloat(raw[i]["score"], 0) > webFloat(raw[j]["score"], 0) })
	}
	out := make([]map[string]any, 0, min(len(raw), limit))
	for _, row := range raw {
		desc := webFirst(row, "description")
		switch name {
		case "tavily", "searxng":
			desc = webFirst(row, "content")
		case "perplexity":
			desc = webFirst(row, "snippet")
		case "keenable":
			desc = webFirst(row, "snippet", "description")
		case "exa":
			desc = strings.Join(stringList(row["highlights"]), " ")
		case "parallel":
			desc = strings.Join(stringList(row["excerpts"]), " ")
		}
		out = append(out, webHit(webFirst(row, "title"), webFirst(row, "url"), desc, len(out)+1))
		if len(out) >= limit {
			break
		}
	}
	return out
}

func parseExaSearch(text string, limit int) []map[string]any {
	result := []map[string]any{}
	for block := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n---\n") {
		title, u := "", ""
		var lines []string
		highlights := false
		for s := range strings.SplitSeq(block, "\n") {
			s = strings.TrimSpace(s)
			key, value, _ := strings.Cut(s, ":")
			switch key {
			case "Title":
				title = strings.TrimSpace(value)
				highlights = false
			case "URL":
				u = strings.TrimSpace(value)
				highlights = false
			case "Published", "Author":
				highlights = false
			case "Highlights":
				highlights = true
			default:
				if highlights && s != "" {
					lines = append(lines, s)
				}
			}
		}
		if u != "" {
			result = append(result, webHit(title, u, strings.Join(lines, " "), len(result)+1))
		}
		if len(result) >= limit {
			break
		}
	}
	return result
}

func (p webProvider) xaiSearch(ctx context.Context, query string, limit int) ([]map[string]any, error) {
	prompt := fmt.Sprintf(`Use the web_search tool to find current information for the query below, then respond with ONLY a single JSON object — no prose, no markdown fences, no inline citation links — matching this exact schema:

{"results": [{"title": "string", "url": "string", "description": "1-2 sentence summary"}]}

Return at most %d results, ordered by relevance, with absolute https:// URLs. If no usable results exist, return {"results": []}.

Query: %s`, limit, query)
	r, err := p.clientRequest(ctx, "/responses", nil, map[string]any{"model": p.xaiModel, "tools": []any{p.xaiTool}, "input": []any{map[string]any{"role": "user", "content": prompt}}, "include": []string{"no_inline_citations"}})
	if err != nil {
		return nil, err
	}
	var texts []string
	var citations []map[string]any
	out := []map[string]any{}
	for _, message := range webRows(r["output"]) {
		if message["type"] != "message" {
			continue
		}
		for _, item := range webRows(message["content"]) {
			if item["type"] != "output_text" {
				continue
			}
			citations = append(citations, webRows(item["annotations"])...)
			s := webString(item["text"])
			if s == "" {
				continue
			}
			texts = append(texts, s)
			i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
			if i < 0 || j <= i {
				continue
			}
			var parsed map[string]any
			if json.Unmarshal([]byte(s[i:j+1]), &parsed) != nil {
				continue
			}
			for _, row := range webRows(parsed["results"]) {
				if u := webString(row["url"]); u != "" {
					out = append(out, webHit(webString(row["title"]), u, webString(row["description"]), len(out)+1))
				}
				if len(out) >= limit {
					break
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	joined := []rune(strings.Join(texts, "\n"))
	seen := map[string]bool{}
	for _, a := range citations {
		u := webString(a["url"])
		if a["type"] != "url_citation" || u == "" || seen[u] {
			continue
		}
		seen[u] = true
		desc := ""
		i, j := argInt(a, "start_index", -1), argInt(a, "end_index", -1)
		if i >= 0 && j > i && j <= len(joined) {
			desc = strings.TrimSpace(string(joined[max(0, i-200):i]))
		}
		out = append(out, webHit("", u, desc, len(out)+1))
		if len(out) >= limit {
			break
		}
	}
	if len(out) == 0 {
		for _, u := range stringList(r["citations"]) {
			if u != "" {
				out = append(out, webHit("", u, "", len(out)+1))
			}
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
