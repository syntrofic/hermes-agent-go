package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// PortableSlug is official plugins_manifest._portable_slug.
func PortableSlug(key string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(key) {
		if r < 128 && (isalnum(byte(r)) || r == '_' || r == '-') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-_")
	if slug == "" {
		return "plugin"
	}
	return slug
}

func isalnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// PortableDataNamespace is official plugins_manifest._portable_data_namespace:
// agent-plugin-<slug>-<sha256(key)[:8]>. Read-only naming helper (no mkdir).
func PortableDataNamespace(key string) string {
	slug := PortableSlug(key)
	sum := sha256.Sum256([]byte(key))
	digest := hex.EncodeToString(sum[:])[:8]
	return fmt.Sprintf("agent-plugin-%s-%s", slug, digest)
}

// PortableMCPServerName is official portable_mcp_server_name: slug of the
// server name only (plugin key deliberately unused — providers cap tool names).
func PortableMCPServerName(key, server string) string {
	_ = key
	return PortableSlug(server)
}

// DisplayAuthor is official plugins_manifest._display_author.
func DisplayAuthor(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case map[string]any:
		parts := make([]string, 0, 3)
		for _, f := range []string{"name", "email", "url"} {
			if raw, ok := v[f]; ok && raw != nil && fmt.Sprint(raw) != "" {
				parts = append(parts, fmt.Sprint(raw))
			}
		}
		return strings.Join(parts, ", ")
	default:
		return fmt.Sprint(v)
	}
}

// TreeKey is official plugin_identity.tree_key.
func TreeKey(prefix, dirName, manifestName string) string {
	if prefix != "" {
		return prefix + "/" + dirName
	}
	return manifestName
}

// IsSkippedPluginDir is official is_skipped_plugin_dir (exported for tests /
// callers; discover uses the same rules via skippedDir).
func IsSkippedPluginDir(name string) bool {
	return skippedDir(name)
}
