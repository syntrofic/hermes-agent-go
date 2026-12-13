// Package approvals stores the consent shared by model-facing tools.
package approvals

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

var (
	mu       sync.Mutex
	sessions = map[string]map[string]bool{}
)

func profileDir(profileHome string) string {
	if strings.TrimSpace(profileHome) == "" {
		return home.Dir()
	}
	return profileHome
}

func sessionKey(profileHome, sessionID string) string {
	return profileDir(profileHome) + "\x00" + sessionID
}

// Bypass reports whether the profile explicitly disables approval prompts.
// Hard blocks remain the responsibility of each tool.
func Bypass(profileHome string) bool {
	cfg, err := config.Load(filepath.Join(profileDir(profileHome), "config.yaml"))
	if err != nil || cfg == nil {
		return false
	}
	mode, _ := config.GetNested(cfg, []string{"approvals", "mode"})
	switch value := mode.(type) {
	case bool:
		// YAML 1.1 reads a bare `mode: off` as false.
		return !value
	case string:
		return strings.EqualFold(strings.TrimSpace(value), "off")
	default:
		return false
	}
}

// Approved reports an exact session or permanent grant for a canonical scope.
// Permanent grants are read from the profile on every check so an operator can
// revoke an "always" choice without restarting a long-running gateway.
func Approved(profileHome, sessionID, pattern string) bool {
	if pattern == "" {
		return false
	}
	mu.Lock()
	sessionGranted := sessions[sessionKey(profileHome, sessionID)][pattern]
	mu.Unlock()
	if sessionGranted || permanent(profileHome, pattern) {
		return true
	}
	return false
}

func permanent(profileHome, pattern string) bool {
	cfg, err := config.Load(filepath.Join(profileDir(profileHome), "config.yaml"))
	if err != nil || cfg == nil {
		return false
	}
	raw, ok := cfg.Get("command_allowlist")
	if !ok || raw == nil {
		return false
	}
	values := []string{}
	switch list := raw.(type) {
	case []string:
		values = list
	case []any:
		for _, item := range list {
			if text, ok := item.(string); ok {
				values = append(values, text)
			}
		}
	}
	for _, value := range values {
		if strings.TrimSpace(value) == pattern {
			return true
		}
	}
	return false
}

// Record persists a human decision. Once is deliberately not retained.
func Record(profileHome, sessionID, pattern, choice string) error {
	if pattern == "" {
		return errors.New("approval pattern is empty")
	}
	choice = strings.ToLower(strings.TrimSpace(choice))
	if choice != "session" && choice != "always" {
		return nil
	}
	key := sessionKey(profileHome, sessionID)
	mu.Lock()
	if sessions[key] == nil {
		sessions[key] = map[string]bool{}
	}
	sessions[key][pattern] = true
	mu.Unlock()
	if choice == "session" {
		return nil
	}
	path := filepath.Join(profileDir(profileHome), "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return err
	}
	raw, _ := cfg.Get("command_allowlist")
	values := map[string]bool{}
	switch list := raw.(type) {
	case []string:
		for _, item := range list {
			values[item] = true
		}
	case []any:
		for _, item := range list {
			if text, ok := item.(string); ok {
				values[text] = true
			}
		}
	}
	values[pattern] = true
	merged := make([]string, 0, len(values))
	for value := range values {
		merged = append(merged, value)
	}
	sort.Strings(merged)
	cfg.Set("command_allowlist", merged)
	if err := config.SaveConfig(path, cfg); err != nil {
		return err
	}
	// Keep the private file private even if an older config writer created it.
	return os.Chmod(path, 0600)
}

// Release drops grants that belong to one conversation.
func Release(profileHome, sessionID string) {
	mu.Lock()
	delete(sessions, sessionKey(profileHome, sessionID))
	mu.Unlock()
}
