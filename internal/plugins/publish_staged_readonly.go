package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SelectStagedForPublish returns the subset of staged handles that would be
// published: active and publish != nil. Does not invoke publish.
func SelectStagedForPublish(staged []*PluginRegistration) []*PluginRegistration {
	var out []*PluginRegistration
	for _, r := range staged {
		if r != nil && r.Active() && r.HasPublish() {
			out = append(out, r)
		}
	}
	return out
}

// PublishStagedRegistrations is official _publish_staged_registrations over a
// fixture staged slice: invoke publish on active+publish handles, then clear
// staged. Returns the published handles and an empty staged slice. In-process
// only — no host registry / import / disk write beyond injected callbacks.
func PublishStagedRegistrations(staged []*PluginRegistration) (published []*PluginRegistration, cleared []*PluginRegistration) {
	for _, r := range staged {
		if r == nil || !r.Active() || r.publish == nil {
			continue
		}
		r.publish()
		published = append(published, r)
	}
	return published, nil
}

// MissingInitPyError is official FileNotFoundError typography for a directory
// plugin lacking __init__.py. Callers pass a fixture/TESTONLY path only;
// path-escape refusals must not use this helper to echo untrusted paths.
func MissingInitPyError(pluginDir string) string {
	return fmt.Sprintf("No __init__.py in %s", pluginDir)
}

// RequireInitPy returns "" when __init__.py exists under pluginDir, else the
// official MissingInitPyError text. Does not import the module.
func RequireInitPy(pluginDir string) string {
	pluginDir = strings.TrimSpace(pluginDir)
	if pluginDir == "" {
		return MissingInitPyError(pluginDir)
	}
	initPath := filepath.Join(pluginDir, "__init__.py")
	st, err := os.Stat(initPath)
	if err != nil || st.IsDir() {
		return MissingInitPyError(pluginDir)
	}
	return ""
}
