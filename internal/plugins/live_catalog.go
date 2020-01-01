package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

// Official plugin_catalog.py live-catalog constants.
const (
	LiveCatalogURL             = "https://hermes-agent.nousresearch.com/docs/api/plugin-catalog.json"
	LiveCatalogTTL             = 6 * time.Hour
	LiveCatalogMaxStale        = 24 * time.Hour
	LiveCatalogFailureTTL      = 60 * time.Second
	liveCatalogRequestTimeout  = 5 * time.Second
	maxLiveCatalogBytes        = 16 * 1024 * 1024
	maxLiveCatalogRedirects    = 5
)

var liveCatalogHosts = map[string]struct{}{
	"hermes-agent.nousresearch.com": {},
	"nousresearch.github.io":        {},
}

// Test / local-mock hooks (nil / empty = production behaviour).
var (
	liveCatalogURLOverride   string
	liveCatalogExtraHosts    map[string]struct{}
	liveCatalogHTTPTransport http.RoundTripper
	liveNow                  = time.Now
)

var (
	liveFetchMu           sync.Mutex
	liveFetchFailedUntil  time.Time
)

// SetLiveCatalogURLForTest points FetchLiveCatalog at a loopback mock (httpxtest).
// Empty restores the official URL. Allowed hosts for the override URL's host are
// added automatically so http://127.0.0.1 redirects stay on loopback.
func SetLiveCatalogURLForTest(raw string) {
	liveCatalogURLOverride = strings.TrimSpace(raw)
	liveCatalogExtraHosts = nil
	if liveCatalogURLOverride == "" {
		return
	}
	if u, err := url.Parse(liveCatalogURLOverride); err == nil && u.Host != "" {
		host := strings.ToLower(u.Hostname())
		liveCatalogExtraHosts = map[string]struct{}{host: {}}
	}
}

// SetLiveCatalogTransportForTest injects a RoundTripper (usually nil outside tests).
func SetLiveCatalogTransportForTest(rt http.RoundTripper) { liveCatalogHTTPTransport = rt }

// ResetLiveFetchFailureForTest clears the failure-TTL window.
func ResetLiveFetchFailureForTest() {
	liveFetchMu.Lock()
	liveFetchFailedUntil = time.Time{}
	liveFetchMu.Unlock()
}

func liveCatalogURL() string {
	if liveCatalogURLOverride != "" {
		return liveCatalogURLOverride
	}
	return LiveCatalogURL
}

func liveHostAllowed(host string) bool {
	host = strings.ToLower(host)
	if _, ok := liveCatalogHosts[host]; ok {
		return true
	}
	if liveCatalogExtraHosts != nil {
		if _, ok := liveCatalogExtraHosts[host]; ok {
			return true
		}
	}
	return false
}

// LiveCachePath is $HERMES_HOME/cache/plugin-catalog.json.
func LiveCachePath(home string) string {
	return filepath.Join(filepath.Clean(home), "cache", "plugin-catalog.json")
}

// InvalidateLiveCache removes the cached live catalog under home (best-effort).
func InvalidateLiveCache(home string) {
	if strings.TrimSpace(home) == "" {
		return
	}
	_ = os.Remove(LiveCachePath(home))
}

// LiveFetchRecentlyFailed is official live_fetch_recently_failed.
func LiveFetchRecentlyFailed() bool {
	liveFetchMu.Lock()
	defer liveFetchMu.Unlock()
	return liveNow().Before(liveFetchFailedUntil)
}

// FetchLiveCatalog is official fetch_live_catalog: TTL cache, then HTTPS GET via
// httpx with redirect host allowlist and 16 MiB body cap. nil on any failure
// (callers fall back to the in-tree / fixture catalog). force bypasses TTL and
// the failure window.
func FetchLiveCatalog(home string, force bool) map[string]any {
	cache := LiveCachePath(home)
	if !force {
		if data := readFreshLiveCache(cache, LiveCatalogTTL); data != nil {
			liveFetchMu.Lock()
			liveFetchFailedUntil = time.Time{}
			liveFetchMu.Unlock()
			return data
		}
		liveFetchMu.Lock()
		failed := liveNow().Before(liveFetchFailedUntil)
		liveFetchMu.Unlock()
		if failed {
			return staleLiveCache(cache)
		}
	}
	body, err := downloadLiveCatalog(context.Background())
	if err != nil {
		liveFetchMu.Lock()
		liveFetchFailedUntil = liveNow().Add(LiveCatalogFailureTTL)
		liveFetchMu.Unlock()
		return staleLiveCache(cache)
	}
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil || data == nil {
		liveFetchMu.Lock()
		liveFetchFailedUntil = liveNow().Add(LiveCatalogFailureTTL)
		liveFetchMu.Unlock()
		return staleLiveCache(cache)
	}
	if _, ok := data["entries"].([]any); !ok {
		liveFetchMu.Lock()
		liveFetchFailedUntil = liveNow().Add(LiveCatalogFailureTTL)
		liveFetchMu.Unlock()
		return staleLiveCache(cache)
	}
	if err := writeLiveCache(cache, body); err != nil {
		// Still return the parsed payload; next call may re-fetch.
	}
	liveFetchMu.Lock()
	liveFetchFailedUntil = time.Time{}
	liveFetchMu.Unlock()
	return data
}

func readFreshLiveCache(cache string, ttl time.Duration) map[string]any {
	st, err := os.Stat(cache)
	if err != nil || st.IsDir() {
		return nil
	}
	if liveNow().Sub(st.ModTime()) >= ttl {
		return nil
	}
	raw, err := os.ReadFile(cache)
	if err != nil {
		return nil
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return nil
	}
	return data
}

func staleLiveCache(cache string) map[string]any {
	st, err := os.Stat(cache)
	if err != nil || st.IsDir() {
		return nil
	}
	raw, err := os.ReadFile(cache)
	if err != nil {
		return nil
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return nil
	}
	if liveNow().Sub(st.ModTime()) > LiveCatalogMaxStale {
		// Offline pins expire; keep removals only.
		data = map[string]any{"entries": []any{}, "removed": data["removed"]}
	}
	return data
}

func writeLiveCache(cache string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return err
	}
	// Pretty-stable bytes: store the wire JSON as fetched (official dumps dict).
	// Re-encode to ensure valid UTF-8 object form.
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil {
		return err
	}
	out, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return atomicWriteFile(cache, out)
}

func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o644)
	return os.Rename(tmp, path)
}

func downloadLiveCatalog(ctx context.Context) ([]byte, error) {
	cl, err := httpx.New(httpx.Options{
		Timeout:      liveCatalogRequestTimeout,
		MaxBodyBytes: maxLiveCatalogBytes,
		CapLabel:     "live catalog ",
		Transport:    liveCatalogHTTPTransport,
		NoProxyEnv:   liveCatalogURLOverride != "", // loopback mocks must not go through HTTPS_PROXY
	})
	if err != nil {
		return nil, err
	}
	// Manual redirect loop (official follow_redirects=False + host allowlist).
	cl.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	rawURL := liveCatalogURL()
	for hop := 0; hop <= maxLiveCatalogRedirects; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := cl.Do(req)
		if err != nil {
			return nil, err
		}
		if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode < 400 && loc != "" {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			next, err := url.Parse(loc)
			if err != nil {
				return nil, err
			}
			base, _ := url.Parse(rawURL)
			next = base.ResolveReference(next)
			schemeOK := next.Scheme == "https" || (liveCatalogURLOverride != "" && next.Scheme == "http")
			if !schemeOK || !liveHostAllowed(next.Hostname()) {
				return nil, fmt.Errorf("live catalog redirected off the catalog hosts: %s", next)
			}
			rawURL = next.String()
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("live catalog HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(resp.Body)
	}
	return nil, fmt.Errorf("live catalog: too many redirects")
}

// EntriesFromLivePayload parses a live-catalog JSON object into CatalogEntry
// values, merging with the fixture/in-tree LoadCatalog() so a newer in-tree pin
// wins when versions compare (official _prefer_in_tree_entry subset without
// checkout mtime — version label, else live wins).
func EntriesFromLivePayload(data map[string]any) []CatalogEntry {
	if data == nil {
		return nil
	}
	rawEntries, ok := data["entries"].([]any)
	if !ok || len(rawEntries) == 0 {
		return nil
	}
	inTree := map[string]CatalogEntry{}
	for _, e := range LoadCatalog() {
		inTree[e.Name] = e
	}
	var out []CatalogEntry
	for _, raw := range rawEntries {
		m, ok := raw.(map[string]any)
		if !ok || m == nil {
			continue
		}
		e, ok := entryFromMapping(m)
		if !ok {
			continue
		}
		if tree, exists := inTree[e.Name]; exists && preferInTreeEntry(tree, e) {
			out = append(out, tree)
			continue
		}
		out = append(out, withCuratedFields(e, inTree[e.Name], m))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func preferInTreeEntry(tree, live CatalogEntry) bool {
	if tree.SHA == live.SHA {
		return false
	}
	if tree.Version != "" && live.Version != "" {
		// packaging.Version subset: reuse requires_hermes-style compare via versionSatisfies
		// only for ==; for ordering use bare string compare when both look like dotted nums.
		return versionGreater(tree.Version, live.Version)
	}
	return false
}

func versionGreater(a, b string) bool {
	// Prefer tree when versionSatisfies(">"+b, a) — limited; fall back to false (live wins).
	return versionSatisfies(">"+b, a) && !versionSatisfies("=="+b, a)
}

func withCuratedFields(live, tree CatalogEntry, raw map[string]any) CatalogEntry {
	if tree.Name == "" || tree.SHA != live.SHA {
		return live
	}
	if _, ok := raw["onboarding"]; !ok {
		live.Onboarding = tree.Onboarding
	}
	if _, ok := raw["title"]; !ok {
		live.Title = tree.Title
	}
	if _, ok := raw["default"]; !ok {
		live.Default = tree.Default
	}
	return live
}

// LoadCatalogLive is official load_catalog_live: live/cached entries, else fixture LoadCatalog.
func LoadCatalogLive(home string) []CatalogEntry {
	if merged := EntriesFromLivePayload(FetchLiveCatalog(home, false)); merged != nil {
		return merged
	}
	return LoadCatalog()
}

// FindCatalogEntryForUser is official find_catalog_entry_for_user.
func FindCatalogEntryForUser(home, name string) *CatalogEntry {
	alias := LegacyPluginAlias(name)
	entries := LoadCatalogLive(home)
	for i := range entries {
		if entries[i].Name == name {
			e := entries[i]
			return &e
		}
	}
	if alias != "" {
		for i := range entries {
			if entries[i].Name == alias {
				e := entries[i]
				return &e
			}
		}
	}
	return nil
}

// GetLiveCatalogEntry is official get_live_catalog_entry (exact name only).
func GetLiveCatalogEntry(home, name string) *CatalogEntry {
	for _, e := range LoadCatalogLive(home) {
		if e.Name == name {
			e := e
			return &e
		}
	}
	return nil
}

// CatalogAnnounceLine is cmd_install's catalog pin line with Rich tags (richOut strips/renders).
func CatalogAnnounceLine(e CatalogEntry) string {
	sha8 := e.SHA
	if len(sha8) > 8 {
		sha8 = sha8[:8]
	}
	return fmt.Sprintf("[bold]%s[/bold] [cyan]\\[%s][/cyan] [dim]pinned @ %s[/dim]", e.Name, e.Tier, sha8)
}
