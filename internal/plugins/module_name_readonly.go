package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// PluginNamespaceParent is official plugins_loader._NS_PARENT.
const PluginNamespaceParent = "hermes_plugins"

// ManifestSlug is the directory-module slug from manifest_key:
// "/" → "__", "-" → "_".
func ManifestSlug(key, name string) string {
	base := ManifestKey(key, name)
	base = strings.ReplaceAll(base, "/", "__")
	base = strings.ReplaceAll(base, "-", "_")
	return base
}

// BarePluginModuleName is hermes_plugins.<slug> before scope disambiguation.
func BarePluginModuleName(key, name string) string {
	return PluginNamespaceParent + "." + ManifestSlug(key, name)
}

// ScopeKeyDigest is the first 12 hex chars of sha256(scope_key) used when
// another profile already claimed the bare module name.
func ScopeKeyDigest(scopeKey string) string {
	sum := sha256.Sum256([]byte(scopeKey))
	return hex.EncodeToString(sum[:])[:12]
}

// DirectoryModuleName is official _directory_module_name over a fixture claim
// map (bare → first scope). First claimant keeps the bare name; later scopes
// get "__home_<digest>". Does not import/exec modules or mutate sys.modules.
// claims may be updated when firstClaim is empty for this bare name.
func DirectoryModuleName(key, name, scopeKey string, claims map[string]string) string {
	bare := BarePluginModuleName(key, name)
	if claims == nil {
		return bare
	}
	holder, ok := claims[bare]
	if !ok {
		claims[bare] = scopeKey
		return bare
	}
	if holder == scopeKey {
		return bare
	}
	return fmt.Sprintf("%s__home_%s", bare, ScopeKeyDigest(scopeKey))
}

// PolicyModuleName is official _policy_module_name without loading.
// Entrypoint with path "module:attr" → module; else DirectoryModuleName.
func PolicyModuleName(source, path, key, name, scopeKey string, claims map[string]string) string {
	if source == "entrypoint" && strings.TrimSpace(path) != "" {
		mod, _, _ := strings.Cut(path, ":")
		mod = strings.TrimSpace(mod)
		if mod != "" {
			return mod
		}
	}
	return DirectoryModuleName(key, name, scopeKey, claims)
}

// AgentPluginDisabledWarning is the loader warning typography after a load error.
func AgentPluginDisabledWarning(lookupKey, errText string) string {
	return fmt.Sprintf("Agent Plugin '%s' disabled: %s", lookupKey, errText)
}
