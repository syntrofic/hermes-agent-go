package plugins

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Official PluginManager entry-point group (list/show discovery).
const pluginsEntryPointGroup = "hermes_agent.plugins"

// DiscoverEntryPoints reads hermes_agent.plugins names from local
// *.dist-info / *.egg-info entry_points.txt under PYTHONPATH and an active
// VIRTUAL_ENV site-packages. Never imports packages or executes the `=` right-
// hand side. Symlink escape out of a scan root is refused. Missing roots fail soft.
func DiscoverEntryPoints() []Entry {
	seen := map[string]Entry{}
	for _, root := range entryPointScanRoots() {
		for _, e := range entryPointEntriesInRoot(root, pluginsEntryPointGroup) {
			if e.Key == "" {
				continue
			}
			if _, ok := seen[e.Key]; ok {
				continue
			}
			seen[e.Key] = e
		}
	}
	out := make([]Entry, 0, len(seen))
	for _, e := range seen {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Name < out[j].Name
	})
	return out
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
			return
		}
		if seen[clean] {
			return
		}
		seen[clean] = true
		roots = append(roots, clean)
	}
	for _, p := range filepath.SplitList(os.Getenv("PYTHONPATH")) {
		add(p)
	}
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

func entryPointEntriesInRoot(root, group string) []Entry {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Entry
	seen := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".dist-info") && !strings.HasSuffix(name, ".egg-info") {
			continue
		}
		metaDir := filepath.Join(root, name)
		if filepath.Base(metaDir) != name || !underDir(root, metaDir) {
			continue
		}
		resolved, ok := resolveRegularDirUnderRoot(root, metaDir)
		if !ok {
			continue
		}
		version, summary := readDistVersionSummary(resolved, root)
		epFile := filepath.Join(resolved, "entry_points.txt")
		if !underDir(root, epFile) {
			continue
		}
		for _, rec := range parseEntryPointGroupRecords(epFile, root, group) {
			if rec.name == "" || seen[rec.name] {
				continue
			}
			seen[rec.name] = true
			out = append(out, Entry{
				Name:        rec.name,
				Version:     version,
				Description: summary,
				Source:      "entrypoint",
				Dir:         rec.value, // official path slot: module:attr (not a directory)
				Key:         rec.name,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

type epRecord struct {
	name, value string
}

func resolveRegularDirUnderRoot(root, path string) (string, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", false
	}
	resolved := path
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := filepath.EvalSymlinks(path)
		if err != nil || !underDir(root, link) {
			return "", false
		}
		resolved = link
		info, err = os.Stat(resolved)
		if err != nil {
			return "", false
		}
	}
	if !info.IsDir() || !underDir(root, resolved) {
		return "", false
	}
	return resolved, true
}

func parseEntryPointGroupRecords(path, root, group string) []epRecord {
	st, err := os.Lstat(path)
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
	want := "[" + group + "]"
	var out []epRecord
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
		name, value, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" {
			continue
		}
		// Never execute value; store as opaque path slot only.
		out = append(out, epRecord{name: name, value: value})
	}
	return out
}

func readDistVersionSummary(metaDir, root string) (version, summary string) {
	for _, name := range []string{"METADATA", "PKG-INFO"} {
		p := filepath.Join(metaDir, name)
		if !underDir(root, p) {
			continue
		}
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if version == "" {
				if v, ok := strings.CutPrefix(line, "Version:"); ok {
					version = strings.TrimSpace(v)
				}
			}
			if summary == "" {
				if v, ok := strings.CutPrefix(line, "Summary:"); ok {
					summary = strings.TrimSpace(v)
				}
			}
			if version != "" && summary != "" {
				return version, summary
			}
		}
		if version != "" || summary != "" {
			return version, summary
		}
	}
	return "", ""
}
