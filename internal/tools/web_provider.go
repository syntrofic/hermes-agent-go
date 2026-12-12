package tools

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

type webVendor struct {
	label, credential, address, endpoint string
	extract                              bool
}

var webVendors = map[string]webVendor{
	"tavily":        {"Tavily", "TAVILY_API_KEY", "TAVILY_BASE_URL", "https://api.tavily.com", true},
	"perplexity":    {"Perplexity", "PERPLEXITY_API_KEY", "PERPLEXITY_BASE_URL", "https://api.perplexity.ai", true},
	"exa":           {"Exa", "EXA_API_KEY", "", "https://api.exa.ai", true},
	"parallel":      {"Parallel", "PARALLEL_API_KEY", "", "https://api.parallel.ai", true},
	"keenable":      {"Keenable", "KEENABLE_API_KEY", "", "https://api.keenable.ai", true},
	"firecrawl":     {"Firecrawl", "FIRECRAWL_API_KEY", "FIRECRAWL_API_URL", "https://api.firecrawl.dev", true},
	"searxng":       {"SearXNG", "", "SEARXNG_URL", "", false},
	"brave-free":    {"Brave Search (Free)", "BRAVE_SEARCH_API_KEY", "", "https://api.search.brave.com", false},
	"xai":           {"xAI Web Search (Grok)", "XAI_API_KEY", "XAI_BASE_URL", "https://api.x.ai/v1", false},
	"openai-native": {"OpenAI Native Web Search (Codex Responses)", "", "", "", false},
}
var freeWebOrder = []string{"exa", "parallel", "firecrawl", "keenable"}
var webSessionNonce = func() string { var b [16]byte; rand.Read(b[:]); return fmt.Sprintf("%x", b) }()
var webCursor = func() *atomic.Uint32 {
	v := new(atomic.Uint32)
	v.Store(uint32(webSessionNonce[len(webSessionNonce)-1]))
	return v
}()

type webOptions struct {
	dir                     string
	ttl, timeout            time.Duration
	cache, fallback, rescue bool
	exempt                  []string
	limit                   int
	disabled, tier          map[string]string
	pin                     string
	mode                    string
	xaiTool                 map[string]any
	xaiModel                string
	xaiTimeout              time.Duration
	// Set only by in-process callers. Tool arguments never control the transport,
	// endpoint, credentials, anonymous fallbacks, or cache directory.
	transport http.RoundTripper
}

type webProvider struct {
	webOptions
	name, base, key    string
	anonymous, managed bool
}

func webFloat(x any, def float64) float64 {
	n, err := strconv.ParseFloat(fmt.Sprint(x), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return def
	}
	return n
}
func webString(x any) string { s, _ := x.(string); return strings.TrimSpace(s) }

func resolveWebProvider(env Env, capability string) (webProvider, string) {
	return webProviderFor(env, capability, true)
}

// DashboardWebBackend reports routing without using process-level secrets or
// sending any requests. The profile's keys never leave this package.
func DashboardWebBackend(dir, capability string) (string, bool) {
	p, _ := webProviderFor(Env{HermesHome: dir}, capability, false)
	return p.name, p.managed && p.key != ""
}
func webProviderFor(env Env, capability string, ambient bool) (webProvider, string) {
	dir := env.HermesHome
	if dir == "" {
		dir = home.Dir()
	}
	cfg, err := config.LoadUser(filepath.Join(dir, "config.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return webProvider{}, "Unable to load web configuration."
	}
	setting := func(keys ...string) any {
		if cfg == nil {
			return nil
		}
		x, _ := config.GetNested(cfg, keys)
		return x
	}
	web := func(key string) any { return setting("web", key) }
	creds := dotenv.ParseFile(filepath.Join(dir, ".env"))
	get := func(k string) string {
		if k == "" {
			return ""
		}
		if v := strings.TrimSpace(os.Getenv(k)); ambient && v != "" {
			return v
		}
		return strings.TrimSpace(creds[k])
	}
	opt := webOptions{
		dir: dir, cache: web("cache_enabled") != false, exempt: stringList(web("cache_exempt_hosts")),
		ttl:      time.Duration(math.Max(1, math.Min(1440, webFloat(web("cache_ttl_minutes"), 20))) * float64(time.Minute)),
		timeout:  time.Duration(webFloat(web("extract_timeout"), 120) * float64(time.Second)),
		limit:    int(math.Max(extractCharFloor, math.Min(extractCharCeil, webFloat(web("extract_char_limit"), defaultExtractChars)))),
		fallback: web("keyless_fallback") != false, rescue: web("keyless_rescue") != false && web("keyless_fallback") != false,
		tier: map[string]string{}, disabled: map[string]string{},
		pin: strings.ToLower(webString(web(capability + "_backend"))), mode: strings.ToLower(get("PARALLEL_SEARCH_MODE")),
	}
	if opt.pin == "" {
		opt.pin = strings.ToLower(webString(web("backend")))
	}
	if opt.pin == "" && web("use_gateway") == true {
		opt.pin = "nous"
	}
	if !slices.Contains([]string{"agentic", "fast", "one-shot"}, opt.mode) {
		opt.mode = "agentic"
	}
	for _, plugin := range stringList(setting("plugins", "disabled")) {
		norm := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(plugin)), "_", "-")
		if strings.HasPrefix(norm, "web/") || strings.HasPrefix(norm, "web-") {
			opt.disabled[norm[4:]] = plugin
		}
	}
	for name := range webVendors {
		opt.tier[name] = strings.ToLower(webString(setting("web", "provider_tier", name)))
	}
	p := webProvider{webOptions: opt, name: opt.pin}
	if p.name == "" {
		for _, name := range []string{"tavily", "perplexity", "exa", "parallel", "keenable", "firecrawl", "searxng", "brave-free"} {
			v := webVendors[name]
			if opt.disabled[name] == "" && (get(v.credential) != "" || ((name == "firecrawl" || name == "searxng") && get(v.address) != "")) {
				p.name = name
				break
			}
		}
		if p.name == "" && capability == "search" && get("TOOL_GATEWAY_USER_TOKEN") != "" && opt.disabled["perplexity"] == "" {
			p.name = "nous"
		}
		if p.name == "" && opt.fallback {
			if order := opt.freeOrder(false); len(order) > 0 {
				p.name = order[0]
			}
		}
	}
	if p.name == "" {
		if capability == "extract" {
			return p, webNoExtractProvider
		}
		return p, webNoSearchProvider
	}
	if p.name == "nous" {
		p.name = "firecrawl"
		if capability == "search" {
			p.name = "perplexity"
		}
		p.managed = true
	}
	v, ok := webVendors[p.name]
	if plugin := opt.disabled[p.name]; plugin != "" {
		return p, fmt.Sprintf("web.%s_backend is set to '%s', but its plugin ('%s') is disabled in config. Re-enable it with `hermes plugins enable %s` (or remove it from plugins.disabled).", capability, strings.TrimPrefix(plugin, "web/"), plugin, plugin)
	}
	if !ok {
		return p, fmt.Sprintf("web is configured to use '%s' (set via hermes tools), but no registered web %s provider has that name. Run 'hermes tools' to change it.", p.name, capability)
	}
	if capability == "extract" && !v.extract {
		return p, v.label + " is a search-only backend and cannot extract URL content. Set web.extract_backend to firecrawl, tavily, keenable, exa, or parallel."
	}
	p.key, p.base = get(v.credential), get(v.address)
	if p.base == "" {
		p.base = v.endpoint
	}
	if p.managed {
		p.key = get("TOOL_GATEWAY_USER_TOKEN")
		if p.key == "" {
			return p, "web is configured to use nous (set via hermes tools), but there is no usable Nous identity (sign in with `/login`). Run 'hermes tools' to change it."
		}
		gateway := func(name string) string {
			if override := get(strings.ToUpper(name) + "_GATEWAY_URL"); override != "" {
				return override
			}
			scheme, domain := get("TOOL_GATEWAY_SCHEME"), strings.Trim(get("TOOL_GATEWAY_DOMAIN"), "/")
			if scheme == "" {
				scheme = "https"
			}
			if domain == "" {
				domain = "nousresearch.com"
			}
			return scheme + "://" + name + "-gateway." + domain
		}
		p.base = gateway(p.name)

	} else if p.name == "openai-native" {
		return p, "openai-native declares OpenAI's server-side web_search tool; it cannot run as a client-side search and requires the Codex Responses transport (provider openai-codex). For client-side search use firecrawl (default) or another backend."
	} else if p.name == "searxng" {
		if p.base == "" {
			return p, "SEARXNG_URL is not set"
		}
	} else if p.name == "firecrawl" && (get(v.address) != "" || p.key != "") {
		// Self-hosted Firecrawl may intentionally have no API key.
	} else if (slices.Contains(freeWebOrder, p.name) || p.name == "tavily") && (opt.tier[p.name] == "free" || (p.key == "" && opt.tier[p.name] != "paid" && opt.fallback)) {
		p.key = ""
		p.anonymous = true
	} else if p.key == "" {
		return p, v.credential + " is not set"
	}
	if p.name == "xai" {
		p.xaiModel = webString(setting("web", "xai", "model"))
		if p.xaiModel == "" {
			p.xaiModel = "grok-build-0.1"
		}
		p.xaiTimeout = time.Duration(webFloat(setting("web", "xai", "timeout"), 90) * float64(time.Second))
		p.xaiTool = map[string]any{"type": "web_search"}
		for _, k := range []string{"allowed_domains", "excluded_domains"} {
			list := stringList(setting("web", "xai", k))
			if len(list) == 0 {
				continue
			}
			if len(p.xaiTool) > 1 {
				return p, "web.xai.allowed_domains and web.xai.excluded_domains are mutually exclusive."
			}
			p.xaiTool[k] = list[:min(5, len(list))]
		}
	}
	return p, ""
}

func (opt webOptions) freeOrder(advance bool) []string {
	start := slices.Index(freeWebOrder, opt.pin)
	if start < 0 {
		index := webCursor.Load()
		if advance {
			index = webCursor.Add(1) - 1
		}
		start = int(index % uint32(len(freeWebOrder)))
	}
	var order []string
	for i := range freeWebOrder {
		name := freeWebOrder[(start+i)%len(freeWebOrder)]
		if opt.disabled[name] == "" && opt.tier[name] != "paid" {
			order = append(order, name)
		}
	}
	return order
}

func (p webProvider) freeProviders() []webProvider {
	opt := p.webOptions
	if opt.tier[p.name] == "free" || opt.pin != "" {
		opt.pin = p.name
	}
	var result []webProvider
	for _, name := range opt.freeOrder(true) {
		endpoint := webVendors[name].endpoint
		switch name {
		case "parallel":
			endpoint = "https://search.parallel.ai/mcp"
		case "exa":
			endpoint = "https://mcp.exa.ai/mcp"
		}
		result = append(result, webProvider{webOptions: opt, name: name, anonymous: true, base: endpoint})
	}
	return result
}

func (p webProvider) fail(msg string) string {
	if p.key != "" {
		msg = strings.ReplaceAll(msg, p.key, "[REDACTED]")
	}
	return RedactSensitiveTextForce(msg)
}

func (p webProvider) clientRequest(ctx context.Context, endpoint string, query url.Values, body map[string]any) (map[string]any, error) {
	method := http.MethodPost
	if body == nil {
		method = http.MethodGet
	}
	path := strings.TrimRight(p.base, "/") + endpoint
	u, err := url.Parse(path)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("Invalid %s endpoint", webVendors[p.name].label)
	}
	u.RawQuery = query.Encode()
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return p.send(ctx, method, u.String(), data)
}
