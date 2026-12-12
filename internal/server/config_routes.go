package server

import (
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func denormalizeDashboardModel(existing, incoming *pyval.Map) {
	incoming.Delete("_model_meta")
	raw, ctxSent := incoming.Get("model_context_length")
	incoming.Delete("model_context_length")
	name, _ := incoming.M["model"].(string)
	if name == "" && !ctxSent {
		return
	}
	var length int64
	switch v := raw.(type) {
	case int64:
		length = v
	case float64:
		length = int64(v)
	case string:
		length, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	case bool:
		if v {
			length = 1
		}
	}
	// The GET flattens a model mapping into a name. Recover any fields the
	// form never saw before the schema diff is merged over the raw file.
	disk := config.Canonicalize(existing).M["model"]
	if model, ok := disk.(*pyval.Map); ok {
		m := config.DeepMerge(model, pyval.NewMap())
		if name != "" {
			m.Set("default", name)
		}
		if ctxSent {
			if length > 0 {
				m.Set("context_length", length)
			} else {
				m.Delete("context_length")
			}
		}
		incoming.Set("model", m)
	} else if length > 0 {
		if name == "" {
			name, _ = disk.(string)
		}
		m := pyval.NewMap()
		m.Set("default", name)
		m.Set("context_length", length)
		incoming.Set("model", m)
	}
}

func dashboardRouteURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return raw
	}
	u.Host = strings.ToLower(u.Host)
	if u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	u.Fragment = ""
	out := u.String()
	if !u.ForceQuery && u.RawQuery == "" {
		out = strings.TrimSuffix(out, "/")
	}
	return out
}

func dashboardRoute(block *pyval.Map) (string, string) {
	id, _ := cfgGet(block, "provider").(string)
	id = provider.NormalizeProvider(id)
	if id == "auto" {
		id = ""
	}
	base, _ := cfgGet(block, "base_url").(string)
	return id, dashboardRouteURL(base)
}

func dashboardOwnsRoute(cfg *pyval.Map, id, base string) bool {
	if id == "custom" || id == "local" {
		return true
	}
	if spec, ok := provider.Lookup(id); ok && provider.SameOrigin(spec.BaseURL, base) {
		return true
	}
	for _, key := range []string{id, strings.TrimPrefix(id, "custom:")} {
		if u, _ := cfgGet(cfg, "providers", key, "base_url").(string); u != "" && dashboardRouteURL(u) == base {
			return true
		}
	}
	return false
}

func dropCarriedRouteState(existing, merged *pyval.Map) {
	// A merged dashboard form can inadvertently carry credentials and base
	// URLs into a different model, task or delegation endpoint.
	guard := func(delegation bool, keys ...string) {
		old, _ := cfgGet(existing, keys...).(*pyval.Map)
		cur, _ := cfgGet(merged, keys...).(*pyval.Map)
		if old == nil || cur == nil {
			return
		}
		prev, oldURL := dashboardRoute(old)
		next, newURL := dashboardRoute(cur)
		if prev == next && oldURL == newURL {
			return
		}
		if delegation && newURL != "" && (next == "" || next == "custom") {
			return
		}
		if newURL != "" && oldURL == newURL {
			if dashboardOwnsRoute(merged, next, newURL) {
				return
			}
			cur.Delete("base_url")
			newURL = ""
		}
		if next == "custom" && provider.SameOrigin(oldURL, newURL) {
			return
		}
		for _, key := range []string{"api_key", "api", "key_env", "api_key_env", "api_mode"} {
			if prev == "" && oldURL == "" && (key == "api_key" || key == "api") {
				continue
			}
			if v, ok := cur.Get(key); ok && (reflect.DeepEqual(v, old.M[key]) || reflect.DeepEqual(v, config.ExpandEnvVars(old.M[key]))) {
				cur.Delete(key)
			}
		}
	}
	guard(false, "model")
	guard(true, "delegation")
	if aux, ok := cfgGet(merged, "auxiliary").(*pyval.Map); ok {
		for _, key := range aux.Keys {
			guard(false, "auxiliary", key)
		}
	}
}
