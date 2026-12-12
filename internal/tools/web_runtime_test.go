package tools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type webTestTransport func(*http.Request) (*http.Response, error)

func (tr webTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return tr(req) }
func webResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func webTestRow(t *testing.T, s string, i int) map[string]any {
	t.Helper()
	m := asMap(t, s)
	rows, _ := m["results"].([]any)
	if len(rows) <= i {
		t.Fatalf("missing row %d: %s", i, s)
	}
	return webObject(rows[i])
}

func TestWebProviderSelection(t *testing.T) {
	env := p5env(t)
	clearWebTestCredentials(t, env)
	t.Setenv("EXA_API_KEY", "TESTONLY")
	t.Setenv("PARALLEL_API_KEY", "TESTONLY")
	t.Setenv("TAVILY_API_KEY", "TESTONLY")
	for _, tc := range []struct{ cfg, cap, name, msg string }{
		{"", "search", "tavily", ""},
		{"search_backend: searxng", "extract", "tavily", ""},
		{"backend: exa\n  search_backend: parallel", "search", "parallel", ""},
		{"backend: exa\n  extract_backend: firecrawl", "search", "exa", ""},
		{"extract_backend: brave-free", "extract", "", "search-only backend"},
		{"backend: unknown", "search", "", "no registered web search provider has that name"},
		{"backend: exa\nplugins:\n  disabled: [web/exa]", "extract", "", "plugin ('web/exa') is disabled"},
		{"backend: nous", "search", "", "no usable Nous identity"},
		{"backend: openai-native", "search", "", "requires the Codex Responses transport"},
	} {
		webTestConfig(t, env, "web:\n  keyless_fallback: false\n  "+tc.cfg+"\n")
		p, msg := resolveWebProvider(env, tc.cap)
		if tc.msg != "" && !strings.Contains(msg, tc.msg) || tc.msg == "" && (p.name != tc.name || msg != "") {
			t.Errorf("%q: got %q %q", tc.cfg, p.name, msg)
		}
	}
	clearWebTestCredentials(t, env)
	webTestConfig(t, env, "web: {}\n")
	p, msg := resolveWebProvider(env, "search")
	if msg != "" || !p.anonymous || len(p.freeProviders()) != 4 {
		t.Fatalf("default keyless walk unavailable: %q %s", p.name, msg)
	}
	webTestConfig(t, env, "web:\n  backend: exa\n  provider_tier: {exa: free, parallel: paid}\nplugins:\n  disabled: [web/firecrawl]\n")
	t.Setenv("EXA_API_KEY", "TESTONLY")
	p, msg = resolveWebProvider(env, "search")
	providers := p.freeProviders()
	if msg != "" || p.key != "" || len(providers) != 2 || providers[0].name != "exa" || providers[1].name != "keenable" {
		t.Fatalf("tier pin: %s %+v", msg, providers)
	}
}

func TestWebSearchCoalescesAndSlices(t *testing.T) {
	env := p5env(t)
	clearWebTestCredentials(t, env)
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var payload map[string]any
		if r.Method != "POST" || r.URL.Path != "/search" || r.Header.Get("Authorization") != "Bearer TESTONLY" || r.Header.Get("X-Client-Name") != "hermes-agent" || json.NewDecoder(r.Body).Decode(&payload) != nil || payload["max_results"] != float64(10) || payload["include_images"] != false {
			t.Error("bad request")
		}
		time.Sleep(15 * time.Millisecond)
		fmt.Fprint(w, `{"results":[{"title":"one","url":"https://1.1.1.1/","content":"body"},{"title":"two"}]}`)
	}))
	defer srv.Close()
	t.Setenv("TAVILY_BASE_URL", srv.URL)
	t.Setenv("TAVILY_API_KEY", "TESTONLY")
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			query := []string{"Search DATA", "  search  data "}[i%2]
			result := WebSearch(map[string]any{"query": query, "limit": 1 + i%2}, env)
			var payload struct{ Data webSearchData }
			if json.Unmarshal([]byte(result), &payload) != nil || len(payload.Data.Rows) != 1+i%2 || payload.Data.Rows[0]["description"] != "body" {
				t.Error(result)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	webTestConfig(t, env, "web: {cache_enabled: false, keyless_fallback: false}")
	WebSearch(map[string]any{"query": "Search DATA"}, env)
	if calls.Load() != 2 {
		t.Fatal("cache bypass not honored")
	}
}

func TestWebAPINeverForwardsSecrets(t *testing.T) {
	env := p5env(t)
	clearWebTestCredentials(t, env)
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer target.Close()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Redirect(w, r, target.URL, 307)
			return
		}
		http.Error(w, "TEST-ONLY-SECRET", 403)
	}))
	defer srv.Close()
	t.Setenv("TAVILY_BASE_URL", srv.URL)
	t.Setenv("TAVILY_API_KEY", "TEST-ONLY-SECRET")
	for _, code := range []string{"307", "403"} {
		s := WebSearch(map[string]any{"query": "abc"}, env)
		if !strings.Contains(s, code) || strings.Contains(s, "TEST-ONLY") || leaked.Load() {
			t.Fatalf("bad API error %s", s)
		}
	}
}

func TestWebExtractCacheIntegrityAndPolicy(t *testing.T) {
	env := p5env(t)
	clearWebTestCredentials(t, env)
	raw := "https://1.1.1.1/start"
	target := "https://8.8.8.8/landing"
	var calls atomic.Int64
	var unsafe atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		if r.URL.Path != "/v2/scrape" || r.Header.Get("Authorization") != "" || json.NewDecoder(r.Body).Decode(&body) != nil || body["url"] != raw || body["timeout"] != float64(60000) {
			t.Errorf("unexpected request: %v", body)
		}
		dest := target
		if unsafe.Load() {
			dest = "http://127.0.0.1/blocked"
		}
		fmt.Fprintf(w, `{"data":{"markdown":"hello\\r\\nworld","html":"<p>hello</p>","metadata":{"sourceURL":%q,"url":%q,"title":"page"}}}`, raw, dest)
	}))
	defer srv.Close()
	t.Setenv("FIRECRAWL_API_URL", srv.URL)
	run := func(format string) map[string]any {
		return webTestRow(t, WebExtract(map[string]any{"urls": []any{raw}, "format": format}, env), 0)
	}
	if row := run("markdown"); row["url"] != target || row["title"] != "page" || row["error"] != nil {
		t.Fatalf("%v", row)
	}
	if row := run("markdown"); row["url"] != raw || calls.Load() != 1 {
		t.Fatalf("cache miss %v", row)
	}
	if row := run("html"); row["content"] != "<p>hello</p>" || calls.Load() != 2 {
		t.Fatalf("format collision %v", row)
	}
	p, msg := resolveWebProvider(env, "extract")
	if msg != "" {
		t.Fatal(msg)
	}
	_, file := p.cacheKey(raw, "markdown")
	path := filepath.Join(env.HermesHome, "cache", "web", file)
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if row := run("markdown"); calls.Load() != 3 || row["content"] == "tampered" {
		t.Fatalf("bad hash %v", row)
	}
	setBlock := func(host string) {
		webTestConfig(t, env, "web: {keyless_fallback: false}\nsecurity:\n  website_blocklist:\n    enabled: true\n    domains: ["+host+"]\n")
	}
	setBlock("8.8.8.8")
	if row := run("markdown"); calls.Load() != 4 || row["content"] != "" || webObject(row["blocked_by_policy"])["host"] != "8.8.8.8" {
		t.Fatal(row)
	}
	setBlock("1.1.1.1")
	if row := run("html"); calls.Load() != 4 || row["content"] != "" || row["error"] == nil {
		t.Fatal(row)
	}
	webTestConfig(t, env, "web: {keyless_fallback: false, cache_exempt_hosts: ['*.1.1.1.1']}")
	unsafe.Store(true)
	if row := run("markdown"); calls.Load() != 5 || row["content"] != "" || row["error"] != webSSRFError {
		t.Fatal(row)
	}
}

func TestWebExtractPreservesURLIdentityAndErrors(t *testing.T) {
	env := p5env(t)
	clearWebTestCredentials(t, env)
	urls := []string{"https://1.1.1.1/first", "https://8.8.8.8/second", "https://9.9.9.9/third"}
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ URLs []string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || r.URL.Path != "/extract" {
			t.Error("request shape")
		}
		if calls.Add(1) == 1 {
			if !reflect.DeepEqual(body.URLs, urls) {
				t.Errorf("filtered URLs %v", body.URLs)
			}
			fmt.Fprintf(w, `{"results":[{"url":%q,"content":"2"},{"url":%q,"raw_content":"1"}],"failed_results":[{"url":%q,"error":"gone"}]}`, urls[1], urls[0], urls[2])
		} else {
			if !reflect.DeepEqual(body.URLs, urls[2:]) {
				t.Errorf("cache misses %v", body.URLs)
			}
			fmt.Fprint(w, `{"results":[]}`)
		}
	}))
	defer srv.Close()
	t.Setenv("TAVILY_API_KEY", "TESTONLY")
	t.Setenv("TAVILY_BASE_URL", srv.URL)
	args := map[string]any{"urls": []any{42, urls[0], "http://127.0.0.1/", map[string]any{"href": urls[1]}, urls[2]}}
	for _, msg := range []string{"gone", missingWebPage} {
		s := WebExtract(args, env)
		for i, want := range []string{"", "1", "", "2", ""} {
			if row := webTestRow(t, s, i); row["content"] != want {
				t.Fatalf("row %d: %s", i, s)
			}
		}
		if webTestRow(t, s, 4)["error"] != msg {
			t.Fatalf("want %q got %s", msg, s)
		}
	}
	args["urls"] = []any{urls[0], "https://1.1.1.1/?q=xoxb%2DTESTONLY%2DFAKE%2DTOKEN"}
	if got := WebExtract(args, env); asMap(t, got)["error"] != webSecretURLError || calls.Load() != 2 {
		t.Fatal(got)
	}
}

func TestWebExtractTruncationAndStorageSafety(t *testing.T) {
	home := t.TempDir()
	raw := "https://1.1.1.1/demo"
	text := "![test](data:image/png;base64,aaa)" + strings.Repeat("正文🙂", 1200)
	page := webBudget(webPage{URL: raw, Content: text}, home, 2000)
	filename := "1.1.1.1-" + webDigest(raw)[:10] + ".md"
	path := filepath.Join(home, "cache", "web", filename)
	content, err := os.ReadFile(path)
	if err != nil || string(content) != webCleanImages(text) || strings.Contains(page.Content, "base64") || !strings.Contains(page.Content, path) || !strings.Contains(page.Content, "[IMAGE: test]") || !strings.Contains(page.Content, "1,500 chars") {
		t.Fatalf("store %v %v", err, page)
	}
	victim := filepath.Join(home, "victim")
	if os.WriteFile(victim, []byte("keep"), 0600) != nil || os.Remove(path) != nil || os.Symlink(victim, path) != nil {
		t.Fatal("fixture creation")
	}
	storeWebText(home, raw, "other")
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatal("followed a symlink")
	}
	other := t.TempDir()
	if err := os.Symlink(home, filepath.Join(other, "cache")); err != nil {
		t.Fatal(err)
	}
	if storeWebText(other, raw, "test") != "" {
		t.Fatal("followed a directory symlink")
	}
}
