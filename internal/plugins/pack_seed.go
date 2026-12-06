package plugins

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// PackSeedAlreadySetLine is official _seed_plugin_config keep-user-value typography.
func PackSeedAlreadySetLine(pluginID, key string) string {
	return fmt.Sprintf("  plugins.entries.%s.%s already set — keeping your value.", pluginID, key)
}

// PackSeedAppliedLine is official _seed_plugin_config wrote typography.
func PackSeedAppliedLine(pluginID string) string {
	return fmt.Sprintf("  Seeded plugins.entries.%s from pack.", pluginID)
}

// PackSeedNotMappingWarning is official when plugins.entries.<id> is not a mapping.
func PackSeedNotMappingWarning(pluginID string) string {
	return fmt.Sprintf("plugins.entries.%s is not a mapping; skipping pack config seed.", pluginID)
}

// SeedPluginConfig is official _seed_plugin_config: write missing plugins.entries.<id>
// keys from a validated seed (user values always win). log receives dim progress lines.
func SeedPluginConfig(home, pluginID string, seed map[string]any, log io.Writer) error {
	if log == nil {
		log = io.Discard
	}
	validated, err := ValidateConfigSeed(pluginID, seed)
	if err != nil {
		return err
	}
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return err
	}
	if raw := rawEntryNode(home, pluginID); raw != nil {
		if _, ok := raw.(map[string]any); !ok {
			fmt.Fprintln(log, PackSeedNotMappingWarning(pluginID))
			return nil
		}
	}
	entry := childMap(childMap(childMap(cfg, "plugins"), "entries"), pluginID)
	wrote := false
	for key, value := range validated {
		if _, exists := entry.M[key]; exists {
			fmt.Fprintln(log, PackSeedAlreadySetLine(pluginID, key))
			continue
		}
		entry.Set(key, toPyval(value))
		wrote = true
	}
	if wrote {
		if err := config.SaveConfig(path, cfg); err != nil {
			return err
		}
		fmt.Fprintln(log, PackSeedAppliedLine(pluginID))
	}
	return nil
}

func rawEntryNode(home, pluginID string) any {
	user, err := config.LoadUser(filepath.Join(home, "config.yaml"))
	if err != nil {
		return nil
	}
	m, _ := plainOf(user).(map[string]any)
	for _, k := range []string{"plugins", "entries"} {
		m, _ = m[k].(map[string]any)
		if m == nil {
			return nil
		}
	}
	return m[pluginID]
}

func toPyval(v any) any {
	switch t := v.(type) {
	case map[string]any:
		m := pyval.NewMap()
		for k, x := range t {
			m.Set(k, toPyval(x))
		}
		return m
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = toPyval(x)
		}
		return out
	default:
		return v
	}
}
