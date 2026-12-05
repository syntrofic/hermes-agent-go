package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DiscardKeyAndLeaf is official _discard_key_and_leaf: drop key and bare leaf.
func DiscardKeyAndLeaf(names map[string]struct{}, key string) {
	delete(names, key)
	if i := strings.LastIndex(key, "/"); i >= 0 {
		delete(names, key[i+1:])
	} else {
		delete(names, key)
	}
}

// PluginAliases is official _plugin_aliases without a live discover scan:
// key, bare leaf, and Identity(key, manifestName). Pass manifestName "" to
// use key as the name (same as plugin_identity default).
func PluginAliases(key, manifestName string) map[string]struct{} {
	out := Identity(key, manifestName)
	leaf := key
	if i := strings.LastIndex(key, "/"); i >= 0 {
		leaf = key[i+1:]
	}
	if leaf != "" {
		out[leaf] = struct{}{}
	}
	return out
}

// ApplyActivation is official _apply_activation on in-memory sets (no config write).
func ApplyActivation(enabled, disabled map[string]struct{}, key string, aliases map[string]struct{}, enable bool) {
	removed := disabled
	if !enable {
		removed = enabled
	}
	DiscardKeyAndLeaf(removed, key)
	for a := range aliases {
		delete(removed, a)
	}
	if enable {
		enabled[key] = struct{}{}
	} else {
		disabled[key] = struct{}{}
	}
}

// SortedNameSet returns sorted keys of a name set (for golden compares).
func SortedNameSet(names map[string]struct{}) []string {
	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// NormalizeRequiresEnvSpecs normalizes requires_env entries to {name,...} maps
// (official _missing_env_specs list build, without env lookup).
func NormalizeRequiresEnvSpecs(manifest map[string]any) []map[string]any {
	if manifest == nil {
		return nil
	}
	raw := manifest["requires_env"]
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	var out []map[string]any
	for _, entry := range list {
		switch e := entry.(type) {
		case string:
			if e != "" {
				out = append(out, map[string]any{"name": e})
			}
		case map[string]any:
			if name, _ := e["name"].(string); name != "" {
				out = append(out, e)
			}
		}
	}
	return out
}

// MissingEnvSpecs is official _missing_env_specs against an explicit env map
// (no ~/.hermes/.env read). Values that are non-empty strings count as set.
func MissingEnvSpecs(manifest map[string]any, env map[string]string) []map[string]any {
	var missing []map[string]any
	for _, spec := range NormalizeRequiresEnvSpecs(manifest) {
		name, _ := spec["name"].(string)
		if strings.TrimSpace(env[name]) == "" {
			missing = append(missing, spec)
		}
	}
	return missing
}

// NativeManifestFile is official _native_manifest_file (plugin.yaml / plugin.yml).
func NativeManifestFile(pluginDir string) string {
	for _, n := range []string{"plugin.yaml", "plugin.yml"} {
		p := filepath.Join(pluginDir, n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// HasPortableManifest is official _has_portable_manifest (exists or symlink).
func HasPortableManifest(pluginDir string) bool {
	p := filepath.Join(pluginDir, "plugin.json")
	_, err := os.Lstat(p)
	return err == nil
}

// LooksLikePluginDir is official _looks_like_plugin_dir.
func LooksLikePluginDir(target string) bool {
	if NativeManifestFile(target) != "" {
		return true
	}
	if HasPortableManifest(target) {
		return true
	}
	if st, err := os.Stat(filepath.Join(target, "__init__.py")); err == nil && !st.IsDir() {
		return true
	}
	return false
}

// ResolveSubdirWithin checks official _resolve_subdir_within escape rules over a
// fixture clone root. Returns cleaned path or error with official typography
// (failure_class invalid_source). Does not follow symlinks for escape check.
func ResolveSubdirWithin(cloneRoot, subdir string) (string, error) {
	root := filepath.Clean(cloneRoot)
	candidate := filepath.Clean(filepath.Join(root, subdir))
	rel, err := filepath.Rel(root, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("Plugin subdirectory '%s' escapes the repository.", subdir)
	}
	st, err := os.Stat(candidate)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("Plugin subdirectory '%s' does not exist in the repository.", subdir)
		}
		return "", fmt.Errorf("Plugin subdirectory '%s' does not exist in the repository.", subdir)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("Plugin subdirectory '%s' is not a directory.", subdir)
	}
	return candidate, nil
}

// CatalogRemovedRefuseMessage is official refuse_if_installed_removed typography.
func CatalogRemovedRefuseMessage(name, reason string) string {
	if reason == "" {
		reason = "no reason recorded"
	}
	return fmt.Sprintf("Plugin '%s' was removed from the Hermes plugin catalog: %s. "+
		"Remove it with `hermes plugins remove %s`, or reinstall with "+
		"`hermes plugins install <source> --force --allow-removed` if you trust it.",
		name, reason, name)
}

// PreservedFilesNote is official _preserved_files_note. findings are relative
// file paths (fixture names only); blockMessage is the prior scan-block text.
func PreservedFilesNote(blockMessage string, findingFiles, merged []string) string {
	preserved := map[string]struct{}{}
	for _, m := range merged {
		preserved[m] = struct{}{}
	}
	var hits []string
	seen := map[string]struct{}{}
	for _, f := range findingFiles {
		if _, ok := preserved[f]; ok {
			if _, dup := seen[f]; !dup {
				seen[f] = struct{}{}
				hits = append(hits, f)
			}
		}
	}
	sort.Strings(hits)
	var note string
	if len(hits) > 0 {
		note = "These findings come from user files preserved from the installed copy: " +
			strings.Join(hits, ", ") + ". Move or remove them and retry the update."
	} else {
		note = "The scanned tree included user files preserved from the installed copy."
	}
	return blockMessage + "\n\n" + note
}
