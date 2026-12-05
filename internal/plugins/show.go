package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FindUser resolves a plugin name or key against DiscoverAll (official
// _find_plugin_entry): left-core legacy alias remap, exact manifest name or
// registry key, unique key leaf, else catalog install-dir via read-only
// .install-metadata.json. Nil when missing or ambiguous.
func FindUser(home, name string) *Entry {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	entries := DiscoverAll(home)
	target := LegacyPluginAlias(name)
	if target == "" {
		target = name
	}
	for i := range entries {
		e := &entries[i]
		if e.Name == target || e.Key == target {
			cp := *e
			return &cp
		}
	}
	var leaf []Entry
	for _, e := range entries {
		k := e.Key
		if i := strings.LastIndex(k, "/"); i >= 0 {
			k = k[i+1:]
		}
		if k == name {
			leaf = append(leaf, e)
		}
	}
	if len(leaf) == 1 {
		cp := leaf[0]
		return &cp
	}
	return findByCatalogName(home, name, entries)
}

// findByCatalogName is official _catalog_installed_dir + entry match: the
// unique user plugin whose install-metadata catalog_name equals name.
func findByCatalogName(home, name string, entries []Entry) *Entry {
	if name == "" || home == "" {
		return nil
	}
	meta := ReadInstallMetadata(home)
	if len(meta) == 0 {
		return nil
	}
	root := UserPluginsDir(home)
	var hit *Entry
	hits := 0
	for i := range entries {
		e := &entries[i]
		if e.Dir == "" || !IsPluginDir(e.Dir) {
			continue
		}
		fields := catalogSidecarFields(e.Dir, root, meta)
		if fields.catalogName != name {
			continue
		}
		hits++
		hit = e
	}
	if hits != 1 {
		return nil
	}
	cp := *hit
	return &cp
}

// ManifestMeta is the show subset read from plugin.yaml / plugin.json.
type ManifestMeta struct {
	Emits        []string
	Listens      []string
	RequiresAuth []string
}

// ReadManifestMeta loads emits/listens/requires_auth without importing plugin
// code. Missing/unreadable → empty slices.
func ReadManifestMeta(dir string) ManifestMeta {
	m := loadManifestMap(dir)
	if len(m) == 0 {
		return ManifestMeta{}
	}
	return ManifestMeta{
		Emits:        stringList(m["emits"]),
		Listens:      stringList(m["listens"]),
		RequiresAuth: DeclaredAuthProviders(m),
	}
}

func stringList(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(x))
		for _, s := range x {
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// FormatShowNotFound is official non-TTY not-found typography (Rich markup stripped).
// Printed then exit 1.
func FormatShowNotFound(name string) string {
	return fmt.Sprintf("Plugin '%s' not found.\nList installed plugins: hermes plugins list\n", name)
}

// FormatShow is official non-TTY show body for a user/git plugin.
// Extra lines follow official order; Sign-in may include oauth_notice (declaration only).
func FormatShow(e Entry, meta ManifestMeta, status string, extra ShowExtra) string {
	var b strings.Builder
	b.WriteByte('\n')
	if e.Version != "" {
		fmt.Fprintf(&b, "%s v%s\n", e.Name, e.Version)
	} else {
		fmt.Fprintf(&b, "%s\n", e.Name)
	}
	if e.Description != "" {
		fmt.Fprintf(&b, "%s\n", e.Description)
	}
	fmt.Fprintf(&b, "Status: %s\n", status)
	fmt.Fprintf(&b, "Source: %s\n", e.Source)
	fmt.Fprintf(&b, "Key: %s\n", e.Key)
	if extra.RunsIn != "" {
		fmt.Fprintf(&b, "%s\n", extra.RunsIn)
	}
	if extra.SignIn != "" {
		fmt.Fprintf(&b, "%s\n", extra.SignIn)
	}
	fmt.Fprintf(&b, "Emits: %s\n", joinOrNone(meta.Emits))
	fmt.Fprintf(&b, "Listens: %s\n", joinOrNone(meta.Listens))
	if extra.Settings != "" {
		fmt.Fprintf(&b, "%s\n", extra.Settings)
	}
	b.WriteByte('\n')
	return b.String()
}

func joinOrNone(xs []string) string {
	if len(xs) == 0 {
		return "(none)"
	}
	return strings.Join(xs, ", ")
}

// HasPythonPackage is true when dir/__init__.py is a regular file (official
// portable-vs-native gate for isolation audit).
func HasPythonPackage(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "__init__.py"))
	return err == nil && st.Mode().IsRegular()
}
