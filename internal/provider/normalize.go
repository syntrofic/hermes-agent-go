package provider

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed official_aliases.json
var officialAliasesJSON []byte

var (
	aliasOnce sync.Once
	aliasMap  map[string]string
)

// NormalizeProvider is official hermes_cli.providers.normalize_provider (v0.23.6) for a home
// without provider-overlay profiles: strip, lowercase, then the static ALIASES table.
func NormalizeProvider(name string) string {
	aliasOnce.Do(func() { _ = json.Unmarshal(officialAliasesJSON, &aliasMap) })
	key := strings.ToLower(strings.TrimSpace(name))
	if v, ok := aliasMap[key]; ok {
		return v
	}
	return key
}
