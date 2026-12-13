package vault

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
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
	return SourcesFor("")
}

// SourcesFor reads one profile's manager configuration and unlock state.
func SourcesFor(profile string) []SourceRow {
	rows := []SourceRow{{
		Name: "local", DisplayName: "Hermes vault",
		Enabled: true, NeedsUnlock: false, Unlocked: true, Installed: true,
	}}
	cfg := vaultCfgSectionFor(profile)
	for _, m := range externalManagers {
		installed := IsInstalled(m.Name, cfg)
		enabled := installed && !optedOut(cfg, m.Name)
		unlocked := enabled && NewLoginBackend(profile, m.Name).IsUnlocked()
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
	return IsProfileEnabled("", name)
}

// IsProfileEnabled is is_enabled under one profile's own config.
func IsProfileEnabled(profile, name string) bool {
	cfg := vaultCfgSectionFor(profile)
	return IsInstalled(name, cfg) && !optedOut(cfg, name)
}

func IsProfileInstalled(profile, name string) bool {
	return IsInstalled(name, vaultCfgSectionFor(profile))
}

func vaultCfgSectionFor(profile string) map[string]any {
	if profile == "" {
		user, err := config.LoadUser(home.ConfigPath())
		if err != nil || user == nil {
			return map[string]any{}
		}
		return pyValStringMap(user.M["vault"])
	}
	path := filepath.Join(ProfileHome(profile), "config.yaml")
	user, err := config.LoadUser(path)
	if err != nil || user == nil {
		return map[string]any{}
	}
	return pyValStringMap(user.M["vault"])
}

func pyValStringMap(value any) map[string]any {
	m, ok := value.(*pyval.Map)
	if !ok || m == nil {
		return map[string]any{}
	}
	out := map[string]any{}
	for key, value := range m.M {
		if nested, ok := value.(*pyval.Map); ok && nested != nil {
			inner := map[string]any{}
			for nestedKey, nestedValue := range nested.M {
				inner[nestedKey] = nestedValue
			}
			out[key] = inner
		} else {
			out[key] = value
		}
	}
	return out
}

func vaultCfgSection() map[string]any {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil || user == nil {
		return map[string]any{}
	}
	return pyValStringMap(user.M["vault"])
}

// ProfileHome is the canonical profile directory used by vault state.
func ProfileHome(profile string) string {
	if profile == "" {
		return DirParent()
	}
	if abs, err := filepath.Abs(profile); err == nil {
		profile = abs
	}
	return filepath.Clean(profile)
}

func DirParent() string {
	return filepath.Dir(Dir())
}

func SetSourceEnabledFor(profile, name string, enabled bool) error {
	path := filepath.Join(ProfileHome(profile), "config.yaml")
	if enabled {
		return config.WriteConfigKeys(path, config.KV{Key: "vault." + name + ".enabled", Delete: true})
	}
	return config.WriteConfigKeys(path, config.KV{Key: "vault." + name + ".enabled", Value: false})
}

func SetSourceEnabled(name string, enabled bool) error {
	return SetSourceEnabledFor("", name, enabled)
}

func managerSection(profile, name string) map[string]any {
	section, _ := vaultCfgSectionFor(profile)[name].(map[string]any)
	if section == nil {
		return map[string]any{}
	}
	return section
}

func managerString(profile, name, key string) string {
	value, _ := managerSection(profile, name)[key].(string)
	return strings.TrimSpace(value)
}

func managerBinary(profile, name string) string {
	path := managerString(profile, name, "binary_path")
	if path != "" {
		return path
	}
	if name == "onepassword" {
		path, _ = exec.LookPath("op")
		return path
	}
	path, _ = exec.LookPath("bw")
	return path
}

// ProfileSecret resolves a credential from the selected profile's .env and
// then the launch environment. It never reads the active process .env first.
func ProfileSecret(profile, name string) string {
	path := filepath.Join(ProfileHome(profile), ".env")
	raw, err := os.ReadFile(path)
	if err == nil {
		if value := strings.TrimSpace(dotenv.Parse(dotenv.DecodeBytes(raw))[name]); value != "" {
			return value
		}
	}
	return strings.TrimSpace(os.Getenv(name))
}

func SourcesForTest(profile string) []SourceRow {
	return SourcesFor(profile)
}

func LockFor(profile, name string) {
	LockProfile(profile, name)
}

func ReleaseSessionFor(profile, sessionID string) {
	ReleaseProfileSession(profile, sessionID)
}

func LockAll() {
	LockEveryProfile()
}

// Dir is <HERMES_HOME>/vault.
func Dir() string { return filepath.Join(home.Dir(), "vault") }
