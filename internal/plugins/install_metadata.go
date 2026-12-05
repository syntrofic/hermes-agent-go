package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// InstallMetadata is the profile-local plugins/.install-metadata.json map
// (plugin dir basename → record). Read-only; never written by this cut.
type InstallMetadata map[string]map[string]any

// InstallMetadataPath is official _install_metadata_path under home/plugins.
func InstallMetadataPath(home string) string {
	return filepath.Join(UserPluginsDir(home), ".install-metadata.json")
}

// ReadInstallMetadata loads the sidecar under home/plugins. Missing/unreadable
// → empty map (no error). Symlink file or escape out of plugins root refused.
// Never migrates or writes records (official read_catalog_sidecar write paths
// and live-catalog adopt/removed kill-list stay leftover).
func ReadInstallMetadata(home string) InstallMetadata {
	root := UserPluginsDir(home)
	path := InstallMetadataPath(home)
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return InstallMetadata{}
	}
	if !underDir(root, path) {
		return InstallMetadata{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return InstallMetadata{}
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return InstallMetadata{}
	}
	out := InstallMetadata{}
	for k, v := range raw {
		m, ok := v.(map[string]any)
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		out[k] = m
	}
	return out
}

// catalogSidecar is the list Source annotation input (read-only synthesis).
type catalogSidecar struct {
	tier, sha string
}

// catalogSidecarForDir mirrors official catalog_install_record / read_catalog_sidecar
// without writing: nested catalog block, else in-memory legacy top-level fields.
// Live-catalog adopt of in-tree .hermes-catalog.json / handoff repos is skipped.
func catalogSidecarForDir(dir string, pluginsRoot string, meta InstallMetadata) *catalogSidecar {
	if dir == "" || !IsPluginDir(dir) || meta == nil {
		return nil
	}
	parent := filepath.Clean(filepath.Dir(dir))
	root := filepath.Clean(pluginsRoot)
	if parent != root {
		// Official _install_record requires the plugin to sit directly under plugins/.
		return nil
	}
	rec, ok := meta[filepath.Base(dir)]
	if !ok || rec == nil {
		return nil
	}
	return catalogFromRecord(rec)
}

func catalogFromRecord(rec map[string]any) *catalogSidecar {
	if block, ok := rec["catalog"].(map[string]any); ok {
		name := strings.TrimSpace(asString(block["name"]))
		if name == "" {
			return nil
		}
		tier := strings.TrimSpace(asString(block["tier"]))
		if tier == "" {
			tier = "community"
		}
		sha := strings.ToLower(strings.TrimSpace(asString(block["sha"])))
		return &catalogSidecar{tier: tier, sha: sha}
	}
	legacyName := strings.TrimSpace(asString(rec["catalog_name"]))
	if legacyName == "" {
		return nil
	}
	sha := strings.ToLower(strings.TrimSpace(asString(rec["revision"])))
	tier := strings.TrimSpace(asString(rec["catalog_tier"]))
	if tier == "" {
		tier = "community"
	}
	return &catalogSidecar{tier: tier, sha: sha}
}

// CatalogAnnotation is official catalog_annotation: "catalog:<tier>@<sha8>".
func CatalogAnnotation(dir, pluginsRoot string, meta InstallMetadata) string {
	sc := catalogSidecarForDir(dir, pluginsRoot, meta)
	if sc == nil {
		return ""
	}
	sha8 := sc.sha
	if len(sha8) > 8 {
		sha8 = sha8[:8]
	}
	return "catalog:" + sc.tier + "@" + sha8
}

// PinAnnotation is official _pin_annotation: "git pinned@<sha8>" when pinned.
func PinAnnotation(name string, meta InstallMetadata) string {
	if name == "" || meta == nil {
		return ""
	}
	rec, ok := meta[name]
	if !ok || rec == nil {
		return ""
	}
	pinned, _ := rec["pinned"].(bool)
	if !pinned {
		return ""
	}
	rev, _ := rec["revision"].(string)
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return ""
	}
	sha8 := rev
	if len(sha8) > 8 {
		sha8 = sha8[:8]
	}
	return "git pinned@" + sha8
}

// SourceLabel is official list Source column: catalog annotation, else pin
// annotation, else discovery source. Removed kill-list reasons live on Row.Removed
// (fixture-only; see RemovedAnnotation), not in this column.
func SourceLabel(e Entry, pluginsRoot string, meta InstallMetadata) string {
	if ann := CatalogAnnotation(e.Dir, pluginsRoot, meta); ann != "" {
		return ann
	}
	if ann := PinAnnotation(e.Name, meta); ann != "" {
		return ann
	}
	return e.Source
}
