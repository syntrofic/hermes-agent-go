package plugins

import (
	"fmt"
	"path/filepath"
	"strings"
)

// InstalledPluginRemoval is official plugins_cmd_catalog.installed_plugin_removal: the kill-list
// verdict for an installed plugin, judged on its manifest name, its install record's source,
// catalog name and repo, and its directory name. A record with allow_removed: true (the user
// bypassed the list at install) is honoured. Offline: the in-tree list plus the cached live copy.
func InstalledPluginRemoval(home, name, pluginDir string) *RemovedEntry {
	var record map[string]any
	if pluginDir != "" && filepath.Clean(filepath.Dir(pluginDir)) == filepath.Clean(UserPluginsDir(home)) {
		record = ReadInstallMetadata(home)[filepath.Base(pluginDir)]
	}
	if b, ok := record["allow_removed"].(bool); ok && b {
		return nil
	}
	block, _ := record["catalog"].(map[string]any)
	source := asString(record["source"])
	if i := strings.Index(source, "#"); i >= 0 {
		source = source[:i]
	}
	candidates := []string{name, source, asString(block["name"]), asString(block["repo"])}
	if pluginDir != "" {
		candidates = append(candidates, filepath.Base(pluginDir))
	}
	entries := LoadRemovedEntries(home)
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if rem := MatchRemoved(c, entries); rem != nil {
			return rem
		}
	}
	return nil
}

// RefuseIfInstalledRemoved is official refuse_if_installed_removed's message ("" = allowed).
func RefuseIfInstalledRemoved(home, name, pluginDir string) string {
	rem := InstalledPluginRemoval(home, name, pluginDir)
	if rem == nil {
		return ""
	}
	reason := rem.Reason
	if reason == "" {
		reason = "no reason recorded"
	}
	return fmt.Sprintf("Plugin '%s' was removed from the Hermes plugin catalog: %s. Remove it with "+
		"`hermes plugins remove %s`, or reinstall with `hermes plugins install <source> --force "+
		"--allow-removed` if you trust it.", name, reason, name)
}
