package plugins

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// RemovedEntry is official plugin_catalog.RemovedEntry.
type RemovedEntry struct {
	Name   string
	Repo   string
	Reason string
	Date   string
}

// CatalogDir is the fixture plugin-catalog directory via HERMES_PLUGIN_CATALOG
// (official get_catalog_dir is the checkout's plugin-catalog/; hermes-agent-go
// has none by default). Unset → no in-tree removed.yaml. Never reads ~/.hermes.
func CatalogDir() string {
	return strings.TrimSpace(os.Getenv("HERMES_PLUGIN_CATALOG"))
}

// LoadRemovedEntries is the fixture-only kill list: HERMES_PLUGIN_CATALOG/
// removed.yaml UNION $HERMES_HOME/cache/plugin-catalog.json "removed"
// (stale cache, no network). Mirrors cached_removed_entries without
// live_removed_list(). Symlink escape refused.
func LoadRemovedEntries(home string) []RemovedEntry {
	var out []RemovedEntry
	if dir := CatalogDir(); dir != "" {
		out = append(out, loadRemovedYAML(dir)...)
	}
	out = append(out, loadCachedRemoved(home)...)
	return out
}

func loadRemovedYAML(catalogDir string) []RemovedEntry {
	root := filepath.Clean(catalogDir)
	st, err := os.Lstat(root)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	path := filepath.Join(root, "removed.yaml")
	st, err = os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return nil
	}
	if !underDir(root, path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	return removedFromList(doc["removed"])
}

func loadCachedRemoved(home string) []RemovedEntry {
	if strings.TrimSpace(home) == "" {
		return nil
	}
	root := filepath.Clean(home)
	st, err := os.Lstat(root)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	path := filepath.Join(root, "cache", "plugin-catalog.json")
	st, err = os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return nil
	}
	if !underDir(root, path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil
	}
	return removedFromList(doc["removed"])
}

func removedFromList(raw any) []RemovedEntry {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	var out []RemovedEntry
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := strings.TrimSpace(asString(m["name"]))
		if name == "" {
			continue
		}
		out = append(out, RemovedEntry{
			Name:   name,
			Repo:   asString(m["repo"]),
			Reason: asString(m["reason"]),
			Date:   asString(m["date"]),
		})
	}
	return out
}

// normalizeRepo is official _normalize_repo: host/path without scheme/user/.git.
// SCP forms (git@host:path) are detected without RE2 lookahead (Go regexp lacks (?!)).
func normalizeRepo(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	var host, path string
	switch {
	case strings.Contains(text, "://"):
		u, err := url.Parse(text)
		if err != nil {
			path = text
		} else {
			host = u.Hostname()
			path = u.Path
		}
	default:
		if i := strings.Index(text, ":"); i > 0 {
			left, right := text[:i], text[i+1:]
			if !strings.HasPrefix(right, "//") && !strings.Contains(left, "/") && !strings.Contains(left, " ") {
				host = left
				if at := strings.LastIndex(left, "@"); at >= 0 {
					host = left[at+1:]
				}
				path = right
				break
			}
		}
		path = text
	}
	host = strings.ToLower(strings.TrimPrefix(host, "www."))
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.TrimRight(path, "/")
	path = strings.ToLower(path)
	if host == "" {
		return path
	}
	return host + "/" + path
}

// MatchRemoved is official match_removed: exact name or normalized repo URL.
func MatchRemoved(candidate string, entries []RemovedEntry) *RemovedEntry {
	text := strings.TrimSpace(candidate)
	if text == "" {
		return nil
	}
	textRepo := normalizeRepo(text)
	for i := range entries {
		e := &entries[i]
		if text == e.Name {
			cp := *e
			return &cp
		}
		if e.Repo != "" && textRepo == normalizeRepo(e.Repo) {
			cp := *e
			return &cp
		}
	}
	return nil
}

// RemovedAnnotation is official removed_annotation for an installed plugin:
// match discovery name, catalog_name, or repo from install metadata.
func RemovedAnnotation(e Entry, pluginsRoot string, meta InstallMetadata, entries []RemovedEntry) string {
	if len(entries) == 0 {
		return ""
	}
	fields := catalogSidecarFields(e.Dir, pluginsRoot, meta)
	for _, candidate := range []string{e.Name, fields.catalogName, fields.repo} {
		if rem := MatchRemoved(candidate, entries); rem != nil {
			if rem.Reason != "" {
				return rem.Reason
			}
			return "no reason recorded"
		}
	}
	return ""
}

type catalogFields struct {
	catalogName, repo string
}

// catalogSidecarFields is the read-only name/repo slice of official
// catalog_install_record / read_catalog_sidecar (no writes, no live adopt).
func catalogSidecarFields(dir, pluginsRoot string, meta InstallMetadata) catalogFields {
	if dir == "" || !IsPluginDir(dir) || meta == nil {
		return catalogFields{}
	}
	parent := filepath.Clean(filepath.Dir(dir))
	root := filepath.Clean(pluginsRoot)
	if parent != root {
		return catalogFields{}
	}
	rec, ok := meta[filepath.Base(dir)]
	if !ok || rec == nil {
		return catalogFields{}
	}
	if block, ok := rec["catalog"].(map[string]any); ok {
		name := strings.TrimSpace(asString(block["name"]))
		if name == "" {
			return catalogFields{}
		}
		return catalogFields{
			catalogName: name,
			repo:        strings.TrimSpace(asString(block["repo"])),
		}
	}
	legacyName := strings.TrimSpace(asString(rec["catalog_name"]))
	if legacyName == "" {
		return catalogFields{}
	}
	repo := asString(rec["source"])
	if i := strings.Index(repo, "#"); i >= 0 {
		repo = repo[:i]
	}
	return catalogFields{catalogName: legacyName, repo: repo}
}

// FormatRemovedFooters is official post-table removed lines with Rich markup stripped.
func FormatRemovedFooters(rows []Row) string {
	var b strings.Builder
	for _, r := range rows {
		if r.Removed == "" {
			continue
		}
		b.WriteString("✗ ")
		b.WriteString(r.Name)
		b.WriteString(" was removed from the plugin catalog: ")
		b.WriteString(r.Removed)
		b.WriteByte('\n')
	}
	return b.String()
}

// homeFromPluginsRoot recovers $HERMES_HOME when pluginsRoot is …/plugins.
func homeFromPluginsRoot(pluginsRoot string) string {
	if pluginsRoot == "" {
		return ""
	}
	clean := filepath.Clean(pluginsRoot)
	if filepath.Base(clean) != "plugins" {
		return ""
	}
	return filepath.Dir(clean)
}
