package store

import (
	_ "embed"
	"encoding/json"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Generated from agent.usage_pricing._OFFICIAL_DOCS_PRICING by
// testdata/store/record_session_views.py. Each row lists input, output,
// cache-read and cache-write USD per million, optional prompt threshold,
// and the four optional whole-request rates above the threshold.
//
//go:embed insight_prices.json
var insightRatesJSON []byte

type insightRate [9]*float64

var insightRates = sync.OnceValue(func() map[string]insightRate {
	var m map[string]insightRate
	if err := json.Unmarshal(insightRatesJSON, &m); err != nil {
		panic(err)
	}
	return m
})

var (
	insightBedrockPrefix  = regexp.MustCompile(`^(?:global|us|eu|apac|ap|au|jp|ca|sa|me|af)\.`)
	insightBedrockTrailer = regexp.MustCompile(`(?:-\d{8})?(?:-v\d+)?(?::\d+)?$`)
	insightDottedVersion  = regexp.MustCompile(`(\d+)\.(\d+)`)
	insightLongContext    = regexp.MustCompile(`^(gpt-5\.4|gpt-daybreak-blue-latest|gpt-6-astra|gpt-6\.1-sol|gpt-(?:5\.6-(?:sol|terra|luna)|6-(?:sol|luna))(?:-\d{4}-\d\d-\d\d)?)-900k$`)
)

type insightPriceEntry struct {
	rates           insightRate
	request         float64
	included, known bool
}

func (p insightPriceEntry) cost(u insightTokens) (float64, string) {
	if p.included {
		return 0, "included"
	}
	if !p.known {
		return 0, "unknown"
	}
	above := p.rates[4] != nil && float64(u.Input+u.Read+u.Write) > *p.rates[4]
	amount := p.request
	for i, count := range [4]int64{u.Input, u.Output, u.Read, u.Write} {
		if count == 0 {
			continue
		}
		rate := p.rates[i]
		if above && p.rates[i+5] != nil {
			rate = p.rates[i+5]
		}
		if rate == nil {
			return 0, "unknown"
		}
		amount += float64(count) * (*rate) / 1e6
	}
	return amount, "estimated"
}

// Reports are read-only. A route stored in an imported session must never
// initiate a network request. Reuse the same private disk caches as Hermes.
type insightCatalog struct {
	dir   string
	cache map[string]map[string]any
}

func (p *insightCatalog) read(name string) map[string]any {
	if p.cache == nil {
		p.cache = make(map[string]map[string]any)
	}
	data, ok := p.cache[name]
	if !ok {
		if raw, err := os.ReadFile(filepath.Join(p.dir, name)); err == nil {
			_ = json.Unmarshal(raw, &data)
		}
		p.cache[name] = data
	}
	return data
}

func insightMeta(root map[string]any, keys ...string) map[string]any {
	for _, key := range keys {
		root, _ = root[key].(map[string]any)
	}
	return root
}

func insightRateField(fields map[string]any, factor float64, keys ...string) (*float64, bool) {
	for _, key := range keys {
		value := fields[key]
		var amount float64
		switch v := value.(type) {
		case string:
			var err error
			amount, err = strconv.ParseFloat(v, 64)
			if err != nil {
				continue
			}
		case float64:
			amount = v
		default:
			continue
		}
		amount *= factor
		if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
			return nil, false
		}
		return &amount, true
	}
	return nil, true
}

func (p *insightCatalog) lookup(model, provider, base string) insightPriceEntry {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.TrimSpace(model)
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if prefix, rest, ok := strings.Cut(model, "/"); provider == "" && ok && (prefix == "anthropic" || prefix == "openai" || prefix == "google") {
		provider, model = prefix, rest
	}
	address, _ := url.Parse(base)
	if address == nil {
		address = &url.URL{}
	}
	host := strings.ToLower(address.Hostname())
	matches := func(domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }
	if provider == "openai-codex" {
		return insightPriceEntry{included: true, known: true}
	}
	bare := model[strings.LastIndex(model, "/")+1:]
	switch {
	case provider == "openrouter" || matches("openrouter.ai"):
		provider = "openrouter"
		bare = model
	case provider == "nous" || matches("inference-api.nousresearch.com"):
		provider = "nous"
		bare = model
		if base == "" {
			base = "https://inference-api.nousresearch.com/v1"
		}
	case provider == "openai" || provider == "openai-api":
		provider = "openai"
		if base == "" || matches("api.openai.com") {
			bare = insightLongContext.ReplaceAllString(bare, "$1")
		}
	case provider == "anthropic" || provider == "minimax" || provider == "minimax-cn":
	case matches("aiplatform.googleapis.com") || matches("generativelanguage.googleapis.com"):
		provider = "google"
	case matches("api.fireworks.ai"):
		provider = "fireworks"
	default:
		switch provider {
		case "google", "gemini", "vertex", "google-gemini", "google-ai-studio", "google-vertex", "vertex-ai":
			provider = "google"
		case "custom", "local":
			bare = model
		}
	}
	name := strings.ToLower(bare)
	rates, ok := insightRates()[provider+"/"+name]
	if !ok && (provider == "anthropic" || provider == "bedrock") {
		if provider == "bedrock" {
			name = insightBedrockPrefix.ReplaceAllString(name, "")
			name = insightBedrockTrailer.ReplaceAllString(name, "")
		}
		name = insightDottedVersion.ReplaceAllString(name, "$1-$2")
		rates, ok = insightRates()[provider+"/"+name]
	}
	if ok {
		return insightPriceEntry{rates: rates, known: true}
	}
	var meta map[string]any
	if provider == "openrouter" {
		meta = insightMeta(p.read("cache/openrouter_model_metadata.json"), bare, "pricing")
	} else if base != "" {
		meta = insightMeta(p.read("cache/endpoint_model_metadata.json"), base, "models", bare, "pricing")
	}
	if meta != nil {
		var e insightPriceEntry
		e.rates[0], _ = insightRateField(meta, 1e6, "prompt")
		e.rates[1], _ = insightRateField(meta, 1e6, "completion")
		e.rates[2], _ = insightRateField(meta, 1e6, "cache_read", "cached_prompt", "input_cache_read")
		e.rates[3], _ = insightRateField(meta, 1e6, "cache_write", "cache_creation", "input_cache_write")
		request, valid := insightRateField(meta, 1, "request")
		if valid && (e.rates[0] != nil || e.rates[1] != nil || request != nil) {
			if request != nil {
				e.request = *request
			}
			e.known = true
			return e
		}
	}
	domain := map[string]string{"openai": "openai.com", "xai": "x.ai", "anthropic": "anthropic.com", "google": "googleapis.com", "deepseek": "deepseek.com", "xiaomi": "xiaomimimo.com"}[provider]
	if domain != "" && bare != "" && (base == "" || (address.Scheme == "https" && (address.Port() == "" || address.Port() == "443") && matches(domain))) {
		cost := insightMeta(p.read("models_dev_cache.json"), provider, "models", bare, "cost")
		var entry insightPriceEntry
		for i, k := range []string{"input", "output", "cache_read", "cache_write"} {
			entry.rates[i], _ = insightRateField(cost, 1, k)
			if entry.rates[i] != nil {
				entry.known = true
			}
		}
		return entry
	}
	return insightPriceEntry{}
}

type insightTokens struct {
	Input, Output, Read, Write int64
}
