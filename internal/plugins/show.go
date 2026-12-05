package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FindUser resolves a plugin name or key against DiscoverUser (official
// _find_plugin_entry subset): exact manifest name or registry key, else a
// unique key leaf. Legacy left-core aliases and catalog install-dir lookup
// stay leftover. Nil when missing or ambiguous.
func FindUser(home, name string) *Entry {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	entries := DiscoverUser(home)
	for i := range entries {
		e := &entries[i]
		if e.Name == name || e.Key == name {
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
	return nil
}

// ManifestMeta is the show subset read from plugin.yaml / plugin.json.
type ManifestMeta struct {
	Emits   []string
	Listens []string
}

// ReadManifestMeta loads emits/listens (and nothing else) without importing
// plugin code. Missing/unreadable → empty slices.
func ReadManifestMeta(dir string) ManifestMeta {
	var m map[string]any
	if p := nativeManifestFile(dir); p != "" {
		m = loadYAMLManifest(p)
	} else if hasPortableManifest(dir) {
		jm, ok := loadJSONManifest(filepath.Join(dir, "plugin.json"))
		if !ok {
			return ManifestMeta{}
		}
		m = jm
	} else {
		return ManifestMeta{}
	}
	return ManifestMeta{
		Emits:   stringList(m["emits"]),
		Listens: stringList(m["listens"]),
	}
}

func stringList(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(x))
		for _, s := range x {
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
// Runs-in / Sign-in / Settings lines stay leftover this cut (full AST isolation
// audit, OAuth notices, and settings field collection).
func FormatShow(e Entry, meta ManifestMeta, status string) string {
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
	fmt.Fprintf(&b, "Emits: %s\n", joinOrNone(meta.Emits))
	fmt.Fprintf(&b, "Listens: %s\n", joinOrNone(meta.Listens))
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
// portable-vs-native gate for isolation audit). Unused by FormatShow this cut;
// kept for callers that want the portable check without importing plugin code.
func HasPythonPackage(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "__init__.py"))
	return err == nil && st.Mode().IsRegular()
}
