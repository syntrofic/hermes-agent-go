package plugins

import (
	"os"
	"path/filepath"
	"sort"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// RemoveResult is the outcome of RemoveUserPlugin.
type RemoveResult struct {
	ClearedMemoryProvider bool
}

// RemoveUserPlugin is official _remove_user_plugin: delete the installed tree (or
// unlink a top-level symlink), drop install-metadata, and forget config traces
// (enabled/disabled/entries + memory.provider).
func RemoveUserPlugin(home, name, target string) (RemoveResult, error) {
	root := UserPluginsDir(home)
	var res RemoveResult
	link := filepath.Join(root, stringsTrimSlash(name))
	if st, err := os.Lstat(link); err == nil && st.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(link); err != nil {
			return res, err
		}
		res = forgetPluginConfig(home, map[string]struct{}{filepath.Base(link): {}})
		return res, nil
	}
	entry := FindUser(home, name)
	key := filepath.Base(target)
	if entry != nil && entry.Key != "" {
		key = entry.Key
	}
	aliases := PluginAliases(key, "")
	aliases[filepath.Base(target)] = struct{}{}
	if entry != nil && entry.Name != "" {
		aliases[entry.Name] = struct{}{}
	}
	// D10: no toolset toggle (Python registration never runs).
	if err := os.RemoveAll(target); err != nil {
		return res, err
	}
	meta := ReadInstallMetadata(home)
	delete(meta, filepath.Base(target))
	if err := WriteInstallMetadata(home, meta); err != nil {
		return res, err
	}
	res = forgetPluginConfig(home, aliases)
	return res, nil
}

func forgetPluginConfig(home string, aliases map[string]struct{}) RemoveResult {
	var res RemoveResult
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil || cfg == nil {
		return res
	}
	changed := false
	if p, ok := cfg.M["plugins"].(*pyval.Map); ok {
		for _, listKey := range []string{"enabled", "disabled"} {
			raw, ok := p.M[listKey]
			if !ok {
				continue
			}
			var names []string
			switch t := raw.(type) {
			case []any:
				for _, x := range t {
					if s, ok := x.(string); ok {
						if _, drop := aliases[s]; !drop {
							names = append(names, s)
						} else {
							changed = true
						}
					}
				}
			}
			if changed {
				sort.Strings(names)
				anyNames := make([]any, len(names))
				for i, n := range names {
					anyNames[i] = n
				}
				p.Set(listKey, anyNames)
			}
		}
		if entries, ok := p.M["entries"].(*pyval.Map); ok {
			for a := range aliases {
				if _, has := entries.M[a]; has {
					entries.Delete(a)
					changed = true
				}
			}
		}
	}
	if mem, ok := cfg.M["memory"].(*pyval.Map); ok {
		prov := asString(mem.M["provider"])
		if _, drop := aliases[stringsTrimSpace(prov)]; drop {
			mem.Set("provider", "")
			changed = true
			res.ClearedMemoryProvider = true
		}
	}
	if changed {
		_ = config.SaveConfig(path, cfg)
	}
	return res
}

func stringsTrimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}
