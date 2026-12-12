package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func clearWebTestCredentials(t *testing.T, env Env) {
	t.Helper()
	for _, vendor := range webVendors {
		for _, key := range []string{vendor.credential, vendor.address} {
			if key != "" {
				t.Setenv(key, "")
			}
		}
	}
	for _, key := range []string{"TOOL_GATEWAY_USER_TOKEN", "TOOL_GATEWAY_DOMAIN", "TOOL_GATEWAY_SCHEME", "PERPLEXITY_GATEWAY_URL", "FIRECRAWL_GATEWAY_URL", "PARALLEL_SEARCH_MODE"} {
		t.Setenv(key, "")
	}
	webTestConfig(t, env, "web:\n  keyless_fallback: false\n")
}
func webTestConfig(t *testing.T, env Env, s string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
}
