package plugins

import (
	"fmt"
	"strings"
)

// Official login / browser-page backend provenance rules (typography only).
const (
	LoginBackendRule = "password-manager login backends are accepted only from plugins bundled with Hermes or " +
		"installed from the Hermes plugin catalog at tier verified or official (published by the " +
		"password-manager vendor itself or by Nous)"
	BrowserPageBackendRule = "browser page backends (which carry browser_vault fill scripts) are accepted only from " +
		"plugins bundled with Hermes or installed from the Hermes plugin catalog at tier " +
		"verified or official"
)

var nonCatalogSources = map[string]string{
	"project":    "a project .hermes/plugins directory",
	"entrypoint": "a pip entry point",
}

var loginBackendTiers = map[string]bool{"official": true, "verified": true}

// LoginBackendProvenanceError is official login_backend_provenance_error as a
// pure helper: pass source + optional catalog block from fixture metadata.
// Does not read ~/.hermes, does not install, does not run git.
// Returns "" when the plugin may register a login backend.
func LoginBackendProvenanceError(source string, catalogBlock map[string]any, allowRemoved bool, rule string) string {
	if rule == "" {
		rule = LoginBackendRule
	}
	if source == "bundled" {
		return ""
	}
	if where, ok := nonCatalogSources[source]; ok {
		return rule + "; this plugin was loaded from " + where
	}
	if source != "user" || catalogBlock == nil || strings.TrimSpace(asString(catalogBlock["name"])) == "" {
		return rule + "; this plugin was not installed from the Hermes plugin catalog " +
			"(a local directory or Git URL install)"
	}
	if allowRemoved {
		return rule + "; this plugin was installed with --allow-removed"
	}
	tier := strings.TrimSpace(asString(catalogBlock["tier"]))
	if tier == "" {
		tier = "community"
	}
	name := strings.TrimSpace(asString(catalogBlock["name"]))
	if !loginBackendTiers[tier] {
		return fmt.Sprintf("%s; catalog entry '%s' is tier %s", rule, name, tier)
	}
	if strings.TrimSpace(asString(catalogBlock["pin"])) == "" {
		return rule + "; this install is not at the catalog's reviewed pin (installed with --ref)"
	}
	return ""
}

// BrowserPageBackendProvenanceError is official browser_page_backend_provenance_error.
func BrowserPageBackendProvenanceError(source string, catalogBlock map[string]any, allowRemoved bool) string {
	return LoginBackendProvenanceError(source, catalogBlock, allowRemoved, BrowserPageBackendRule)
}
