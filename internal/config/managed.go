package config

import (
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const defaultManagedDir = "/etc/hermes"

// ManagedDir is get_managed_dir: $HERMES_MANAGED_DIR if it names an existing
// directory, else /etc/hermes when that exists, else "".
func ManagedDir() string {
	if override := os.Getenv("HERMES_MANAGED_DIR"); override != "" {
		if st, err := os.Stat(override); err == nil && st.IsDir() {
			return override
		}
		return ""
	}
	if st, err := os.Stat(defaultManagedDir); err == nil && st.IsDir() {
		return defaultManagedDir
	}
	return ""
}

// LoadManagedConfig is load_managed_config (fail-open: missing/malformed → empty).
func LoadManagedConfig() *pyval.Map {
	dir := ManagedDir()
	if dir == "" {
		return nil
	}
	path := filepath.Join(dir, "config.yaml")
	user, err := LoadUser(path)
	if err != nil || user == nil || len(user.Keys) == 0 {
		if err != nil {
			return nil
		}
		return user
	}
	return user
}

// ApplyManagedOverlay deep-merges the managed config on top of an already
// expanded user+defaults map. Managed ${VAR} refs expand against the process
// environment only (ExpandEnvVars already does that).
func ApplyManagedOverlay(expanded *pyval.Map) *pyval.Map {
	managed := LoadManagedConfig()
	if managed == nil || len(managed.Keys) == 0 {
		return expanded
	}
	managed = Canonicalize(managed)
	if s, ok := managed.M["model"].(string); ok {
		m := pyval.NewMap()
		m.Set("default", s)
		managed.Set("model", m)
	}
	managed = ExpandEnvVars(managed).(*pyval.Map)
	return DeepMerge(expanded, managed)
}

// IsKeyManaged is is_key_managed: the exact dotted leaf is pinned by the managed layer.
func IsKeyManaged(dotted string) bool {
	managed := LoadManagedConfig()
	if managed == nil {
		return false
	}
	// Presence of the exact path in the (canonicalized) managed document pins it.
	m := Canonicalize(deepCopy(managed).(*pyval.Map))
	if s, ok := m.M["model"].(string); ok {
		nm := pyval.NewMap()
		nm.Set("default", s)
		m.Set("model", nm)
	}
	_, ok := GetNested(m, SplitKeyPath(dotted))
	return ok
}
