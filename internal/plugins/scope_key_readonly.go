package plugins

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var (
	homeKeyMu    sync.Mutex
	homeKeyCache = map[string]string{}
)

// HermesHomeKey is official hermes_home_key: stable registry key for a Hermes
// home/profile dir. Existing paths are resolved and cached by raw input;
// missing paths use a lenient abs/clean and are not cached. Fixture/temp dirs
// only in tests — no profile mutation.
func HermesHomeKey(path string) string {
	raw := path
	homeKeyMu.Lock()
	if cached, ok := homeKeyCache[raw]; ok {
		homeKeyMu.Unlock()
		return cached
	}
	homeKeyMu.Unlock()

	expanded := expandUserish(path)
	if st, err := os.Stat(expanded); err == nil && st.IsDir() {
		resolved := resolveExisting(expanded)
		key := normCase(resolved)
		homeKeyMu.Lock()
		homeKeyCache[raw] = key
		homeKeyMu.Unlock()
		return key
	}
	// Not on disk yet: lenient, not stored.
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return normCase(filepath.Clean(expanded))
	}
	return normCase(abs)
}

// ResetHermesHomeKeyCache is official reset_hermes_home_key_cache (tests).
func ResetHermesHomeKeyCache() {
	homeKeyMu.Lock()
	homeKeyCache = map[string]string{}
	homeKeyMu.Unlock()
}

func expandUserish(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return path
	}
	if strings.HasPrefix(path, "~"+string(os.PathSeparator)) || path == "~" {
		home, err := os.UserHomeDir()
		if err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func resolveExisting(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func normCase(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// ManifestKeyFromParts is an alias retained for call-site clarity; ManifestKey
// already ports official manifest_key.
func ManifestKeyFromParts(key, name string) string {
	return ManifestKey(key, name)
}
