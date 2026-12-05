package server

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Official plugins.memory ENTRY_POINTS_GROUP. Listing names reads distribution
// metadata only (importlib.metadata.entry_points) — never imports the target.
const memoryProvidersEntryPointGroup = "hermes_agent.memory_providers"

// listMemoryEntryPointNames is official _iter_entry_points name enumeration for
// schema memory.provider options: scan local *.dist-info / *.egg-info
// entry_points.txt under PYTHONPATH and an active VIRTUAL_ENV site-packages,
// without loading packages or executing plugin code. Missing roots fail soft.
//
// Official TTS/STT schema overlay does not use a pip entry-point group; it
// reads the in-process voice registries after discover_plugins(), which this
// cut still skips.
func listMemoryEntryPointNames() []string {
	seen := map[string]bool{}
	var names []string
	for _, root := range entryPointScanRoots() {
		for _, name := range entryPointNamesInRoot(root, memoryProvidersEntryPointGroup) {
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func entryPointScanRoots() []string {
	var roots []string
	seen := map[string]bool{}
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		info, err := os.Lstat(clean)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			// Refuse a symlink root so discovery cannot be redirected out of the
			// declared scan path.
			return
		}
		if seen[clean] {
			return
		}
		seen[clean] = true
		roots = append(roots, clean)
	}
	// PYTHONPATH mirrors the importlib search path operators/tests inject.
	for _, p := range filepath.SplitList(os.Getenv("PYTHONPATH")) {
		add(p)
	}
	// Active venv site-packages (read-only metadata) when VIRTUAL_ENV is set.
	if venv := strings.TrimSpace(os.Getenv("VIRTUAL_ENV")); venv != "" {
		lib := filepath.Join(venv, "lib")
		entries, err := os.ReadDir(lib)
		if err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if !strings.HasPrefix(name, "python") {
					continue
				}
				add(filepath.Join(lib, name, "site-packages"))
			}
		}
	}
	return roots
}

func entryPointNamesInRoot(root, group string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	seen := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".dist-info") && !strings.HasSuffix(name, ".egg-info") {
			continue
		}
		metaDir := filepath.Join(root, name)
		if filepath.Base(metaDir) != name || !withinRoot(root, metaDir) {
			continue
		}
		resolved, ok := resolveRegularDirUnderRoot(root, metaDir)
		if !ok {
			continue
		}
		epFile := filepath.Join(resolved, "entry_points.txt")
		if !withinRoot(root, epFile) {
			continue
		}
		for _, n := range parseEntryPointGroupNames(epFile, root, group) {
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

func resolveRegularDirUnderRoot(root, path string) (string, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", false
	}
	resolved := path
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := filepath.EvalSymlinks(path)
		if err != nil || !withinRoot(root, link) {
			return "", false
		}
		resolved = link
		info, err = os.Stat(resolved)
		if err != nil {
			return "", false
		}
	}
	if !info.IsDir() || !withinRoot(root, resolved) {
		return "", false
	}
	return resolved, true
}

func parseEntryPointGroupNames(path, root, group string) []string {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return nil
	}
	if !withinRoot(root, path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	want := "[" + group + "]"
	var names []string
	inGroup := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inGroup = trimmed == want
			continue
		}
		if !inGroup {
			continue
		}
		name, _, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		names = append(names, name)
	}
	return names
}
