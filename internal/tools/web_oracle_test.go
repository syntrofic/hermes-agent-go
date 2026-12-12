package tools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestWebProviderOracle(t *testing.T) {
	var data struct {
		Search map[string]struct {
			Input  map[string]any
			Result []map[string]any
		}
		URLs  []string
		Query string
		Exa   struct {
			Input  string
			Result []map[string]any
		}
		MCP      []struct{ Input, Result string }
		Excerpts []struct {
			Input, Path, Result string
			Limit               int
		}
		Pages []struct {
			Input  string
			Result map[string]any
		}
		Digests []struct{ URL, Key, Slug string }
		XAI     []struct {
			Input  map[string]any
			Result []map[string]any
		}
	}
	b, err := os.ReadFile("../../testdata/golden/oracle/web.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	compare := func(key string, got, want any) {
		t.Helper()
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("%s: %s want %s", key, g, w)
		}
	}
	for name, tc := range data.Search {
		compare(name, normalizeWebSearch(name, tc.Input, 10), tc.Result)
	}
	compare("query", webSnippetQuery(data.URLs), data.Query)
	compare("exa", parseExaSearch(data.Exa.Input, 10), data.Exa.Result)
	for _, tc := range data.MCP {
		value, err := webMCPText([]byte(tc.Input))
		if err != nil {
			t.Fatal(err)
		}
		compare("mcp", value, tc.Result)
	}
	for _, tc := range data.Excerpts {
		compare("excerpt", webTruncate(tc.Input, tc.Path, tc.Limit), tc.Result)
	}
	for _, tc := range data.Pages {
		compare("page", webBudget(webPage{URL: data.URLs[0], Content: tc.Input}, "", 2000).model(), tc.Result)
	}
	for _, tc := range data.Digests {
		key, _ := webProvider{name: "tavily"}.cacheKey(tc.URL, "")
		compare("digest", key, tc.Key)
		compare("slug", webSlug(tc.URL), tc.Slug)
	}
	for _, tc := range data.XAI {
		p := webProvider{name: "xai", base: "https://example.invalid"}
		p.transport = webTestTransport(func(req *http.Request) (*http.Response, error) {
			raw, _ := json.Marshal(tc.Input)
			return webResponse(200, string(raw)), nil
		})
		rows, err := p.searchVendor("query", 10)
		if err != nil {
			t.Fatal(err)
		}
		compare("xai", rows, tc.Result)
	}
}

func TestWebVendorHTTP(t *testing.T) {
	for _, tc := range []struct{ name, path, auth, expected, body string }{
		{"exa", "/search", "x-api-key", "alpha beta", `{"results":[{"highlights":["alpha","beta"]}]}`},
		{"parallel", "/v1beta/search", "x-api-key", "alpha beta", `{"results":[{"excerpts":["alpha","beta"]}]}`},
		{"perplexity", "/search", "Authorization", "a", `{"results":[{"snippet":"a"}]}`},
		{"keenable", "/v1/search", "Authorization", "b", `{"results":[{"snippet":"b"}]}`},
		{"searxng", "/search", "", "c", `{"results":[{"score":1,"content":"d"},{"score":"5","content":"c"}]}`},
		{"brave-free", "/res/v1/web/search", "X-Subscription-Token", "e", `{"web":{"results":[{"description":"e"}]}}`},
		{"firecrawl", "/v2/search", "Authorization", "f", `{"data":{"web":[{"description":"f"}]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := webProvider{name: tc.name, base: "https://example.invalid"}
			if tc.auth != "" {
				p.key = "TESTONLY"
			}
			p.transport = webTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != tc.path || tc.auth != "" && !strings.Contains(req.Header.Get(tc.auth), "TESTONLY") {
					t.Errorf("bad request: %s %v", req.URL, req.Header)
				}
				if tc.name == "parallel" && req.Header.Get("parallel-beta") != "search-extract-2025-10-10" {
					t.Fatal("parallel SDK beta header omitted")
				}
				if req.Method == "GET" && req.URL.Query().Get("q") != "demo" {
					t.Error("bad query")
				}
				if req.Method == "POST" {
					data, _ := io.ReadAll(req.Body)
					if !strings.Contains(string(data), "demo") {
						t.Error("missing query")
					}
				}
				return webResponse(200, tc.body), nil
			})
			rows, err := p.search("demo", 1)
			if err != nil || len(rows.Rows) != 1 || rows.Rows[0]["description"] != tc.expected {
				t.Fatalf("rows=%v err=%v", rows, err)
			}
		})
	}
}

func TestWebExtractAdapters(t *testing.T) {
	raw := "https://1.1.1.1/"
	for _, tc := range []struct{ name, path, content, reason, body string }{
		{"exa", "/contents", "", "HTTP 429 from origin", `{"statuses":[{"id":"https://1.1.1.1/","status":"error","error":{"tag":"CRAWL_HTTP_429"}}]}`},
		{"parallel", "/v1beta/extract", "denied", "HTTP 403 from origin", `{"errors":[{"url":"https://1.1.1.1/","content":"denied","http_status_code":403}]}`},
		{"perplexity", "/sdk/content/snippets", "", "no content returned", `{"results":[]}`},
		{"keenable", "/v1/fetch", "body", "", `{"content":"body"}`},
		{"firecrawl", "/v2/scrape", "missing", "HTTP 404 from origin: not found", `{"data":{"markdown":"missing","metadata":{"error":"not found","statusCode":404}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := webProvider{name: tc.name, base: "https://example.invalid", key: "TESTONLY"}
			p.rescue = true
			p.transport = webTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != tc.path {
					t.Errorf("bad path %s", req.URL)
				}
				if tc.name == "keenable" && req.URL.Query().Get("url") != raw {
					t.Error("bad fetch")
				}
				return webResponse(200, tc.body), nil
			})
			if tc.name == "perplexity" {
				p.rescue = false
			}
			rows, rescued := p.fetchBatch([]string{raw}, "")
			if rescued || len(rows) != 1 || rows[0].Content != tc.content || rows[0].Error != tc.reason || rows[0].URL != raw {
				t.Fatalf("rows=%v", rows)
			}
		})
	}
}

func TestWebAnonymousFailoverAndRecovery(t *testing.T) {
	p := webProvider{name: "exa", anonymous: true}
	p.pin = "exa"
	var chain []string
	p.transport = webTestTransport(func(req *http.Request) (*http.Response, error) {
		chain = append(chain, req.URL.Host)
		if req.Header.Get("Authorization") != "" || req.Header.Get("x-api-key") != "" {
			t.Error("credential in keyless call")
		}
		if req.URL.Host == "mcp.exa.ai" {
			return webResponse(429, "slow down"), nil
		}
		b, _ := json.Marshal(`{"results":[{"url":"https://1.1.1.1/","excerpts":["yes"]}]}`)
		return webResponse(200, fmt.Sprintf(`{"result":{"content":[{"text":%s}]}}`, b)), nil
	})
	data, err := p.search("q", 1)
	if err != nil || data.ServedBy != "parallel" || len(data.Rows) != 1 || !reflect.DeepEqual(chain, []string{"mcp.exa.ai", "search.parallel.ai"}) {
		t.Fatalf("chain %v data %v err %v", chain, data, err)
	}
	p.anonymous = false
	p.rescue = true
	p.key = "TESTONLY"
	p.base = "https://example.invalid"
	p.cache = true
	p.dir = t.TempDir()
	direct := 0
	p.transport = webTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "example.invalid" {
			direct++
			if req.Header.Get("x-api-key") != "TESTONLY" {
				t.Error("missing direct key")
			}
			if direct == 1 {
				return webResponse(503, "maintenance"), nil
			}
			return webResponse(200, `{"results":[{"title":"direct"}]}`), nil
		}
		if req.Header.Get("x-api-key") != "" {
			t.Error("leaked credential")
		}
		return webResponse(200, "data: {\"result\":{\"content\":[{\"text\":\"Title: free\\nURL: https://1.1.1.1/\"}]}}\r\n\r\n"), nil
	})
	first, err := p.search("q", 1)
	if err != nil || first.RescuedFrom != "exa" || first.Rows[0]["title"] != "free" {
		t.Fatalf("rescue failed: %v %v", first, err)
	}
	second, err := p.search("q", 1)
	if err != nil || second.RescuedFrom != "" || second.Rows[0]["title"] != "direct" || direct != 2 {
		t.Fatalf("cached rescue: %v %v", second, err)
	}
}
