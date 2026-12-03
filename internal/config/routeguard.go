package config

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// StaleRouteNotice is stale_route_notice: may mutate user_config in place by
// dropping a previous provider's base_url/api_mode, and returns the notice
// (empty when there is nothing to say). Ownership of an unrecognized host is
// treated as unverified (kept + warned), matching a custom 127.0.0.1 endpoint
// pointed at a named provider. Official host lookup is intentionally incomplete
// until a provider catalog is ported (see DECISIONS.md).
func StaleRouteNotice(user *pyval.Map, dotted string, value any) string {
	parts := SplitKeyPath(strings.TrimSpace(dotted))
	var block *pyval.Map
	if len(parts) == 2 && strings.EqualFold(parts[0], "model") && strings.EqualFold(parts[1], "provider") {
		if m, ok := user.M["model"].(*pyval.Map); ok {
			block = m
		}
	} else if len(parts) == 3 && strings.EqualFold(parts[0], "auxiliary") && strings.EqualFold(parts[2], "provider") {
		if aux, ok := user.M["auxiliary"].(*pyval.Map); ok {
			if m, ok := aux.M[parts[1]].(*pyval.Map); ok {
				block = m
			}
		}
	} else {
		return ""
	}
	if block == nil {
		return ""
	}
	rawOld := strings.TrimSpace(asString(block.M["provider"]))
	oldProvider := rawOld
	if oldProvider == "" {
		oldProvider = "the previous provider"
	}
	newVal := strings.TrimSpace(fmt.Sprint(value))
	if strings.EqualFold(rawOld, newVal) {
		return ""
	}
	popped, unverified := dropStaleModelRoute(block, newVal)
	prefix := strings.Join(parts[:len(parts)-1], ".")
	if len(popped) > 0 {
		var cleared []string
		for _, k := range []string{"base_url", "api_mode"} {
			if v, ok := popped[k]; ok {
				cleared = append(cleared, fmt.Sprintf("%s.%s (%s)", prefix, k, safeRoute(v)))
			}
		}
		return "  Cleared " + strings.Join(cleared, ", ") +
			fmt.Sprintf(" — that route belonged to %s, not %s. %s's endpoint resolves automatically; set %s.base_url again if you meant a custom endpoint.", oldProvider, newVal, newVal, prefix)
	}
	if unverified {
		return Color(fmt.Sprintf("⚠ %s.base_url (%s) was set under %s and still applies to %s — requests go there. If it is not %s's endpoint: `hermes config unset %s.base_url` (and %s.api_mode).",
			prefix, safeRoute(block.M["base_url"]), oldProvider, newVal, newVal, prefix, prefix), ColorYellow)
	}
	return ""
}

func dropStaleModelRoute(block *pyval.Map, provider string) (popped map[string]any, unverified bool) {
	baseURL := strings.TrimSpace(asString(block.M["base_url"]))
	owned := providerOwnsRoute(provider, baseURL)
	if owned == ownedYes {
		return map[string]any{}, false
	}
	if owned == ownedUnknown {
		return map[string]any{}, true
	}
	popped = map[string]any{}
	for _, k := range []string{"base_url", "api_mode"} {
		if v, ok := block.Get(k); ok && !isEmpty(v) {
			popped[k] = v
			block.Delete(k)
		}
	}
	return popped, false
}

type owned int

const (
	ownedNo owned = iota
	ownedYes
	ownedUnknown
)

func providerOwnsRoute(provider, baseURL string) owned {
	if strings.TrimSpace(baseURL) == "" {
		return ownedNo
	}
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "custom" || p == "local" {
		return ownedYes
	}
	host := routeHostname(baseURL)
	if host == "" {
		return ownedUnknown
	}
	// Without the models.dev catalog: a host we cannot attribute stays unverified
	// so a custom endpoint is never silently dropped.
	return ownedUnknown
}

func routeHostname(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func safeRoute(v any) string {
	// Upstream redacts userinfo / credential query params; our seed URLs have none.
	return strings.TrimSpace(asString(v))
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}
