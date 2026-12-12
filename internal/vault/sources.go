package vault

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// External managers listed by official external_backend_classes (order matters).
var externalManagers = []struct {
	Name, Display string
}{
	{"onepassword", "1Password"},
	{"bitwarden", "Bitwarden"},
}

// SourceRow is one vault.sources entry.
type SourceRow struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Enabled     bool   `json:"enabled"`
	NeedsUnlock bool   `json:"needs_unlock"`
	Unlocked    bool   `json:"unlocked"`
	Installed   bool   `json:"installed"`
}

// Sources is vault.sources result rows (local + external managers).
func Sources() []SourceRow {
	rows := []SourceRow{{
		Name: "local", DisplayName: "Hermes vault",
		Enabled: true, NeedsUnlock: false, Unlocked: true, Installed: true,
	}}
	cfg := vaultCfgSection()
	for _, m := range externalManagers {
		installed := IsInstalled(m.Name, cfg)
		enabled := installed && !optedOut(cfg, m.Name)
		unlocked := enabled && IsUnlocked(m.Name)
		rows = append(rows, SourceRow{
			Name: m.Name, DisplayName: m.Display,
			Enabled: enabled, NeedsUnlock: true, Unlocked: unlocked, Installed: installed,
		})
	}
	return rows
}

// KnownExternal reports whether name is an external manager class name.
func KnownExternal(name string) bool {
	for _, m := range externalManagers {
		if m.Name == name {
			return true
		}
	}
	return false
}

// IsInstalled is official is_installed (binary_path or PATH).
func IsInstalled(name string, cfg map[string]any) bool {
	section, _ := cfg[name].(map[string]any)
	if section != nil {
		if bp, _ := section["binary_path"].(string); bp != "" {
			st, err := os.Stat(bp)
			return err == nil && !st.IsDir()
		}
	}
	if name == "onepassword" {
		_, err := exec.LookPath("op")
		return err == nil
	}
	if name == "bitwarden" {
		_, err := exec.LookPath("bw")
		return err == nil
	}
	return false
}

func optedOut(cfg map[string]any, name string) bool {
	section, _ := cfg[name].(map[string]any)
	if section == nil {
		return false
	}
	return section["enabled"] == false
}

// IsEnabled is official is_enabled.
func IsEnabled(name string) bool {
	cfg := vaultCfgSection()
	return IsInstalled(name, cfg) && !optedOut(cfg, name)
}

func vaultCfgSection() map[string]any {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil || user == nil {
		return map[string]any{}
	}
	v, ok := user.M["vault"]
	if !ok {
		return map[string]any{}
	}
	m, ok := v.(*pyval.Map)
	if !ok || m == nil {
		return map[string]any{}
	}
	out := map[string]any{}
	for k, val := range m.M {
		if nested, ok := val.(*pyval.Map); ok && nested != nil {
			inner := map[string]any{}
			for ik, iv := range nested.M {
				inner[ik] = iv
			}
			out[k] = inner
		} else {
			out[k] = val
		}
	}
	return out
}

// SetSourceEnabled writes vault.<name>.enabled (official vault.source.set).
func SetSourceEnabled(name string, enabled bool) error {
	path := home.ConfigPath()
	if enabled {
		return config.WriteConfigKeys(path, config.KV{Key: "vault." + name + ".enabled", Delete: true})
	}
	return config.WriteConfigKeys(path, config.KV{Key: "vault." + name + ".enabled", Value: false})
}

// Dir is <HERMES_HOME>/vault.
func Dir() string { return filepath.Join(home.Dir(), "vault") }
