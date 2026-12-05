package plugins

import (
	"fmt"
	"sort"
)

// PluginDep is one requires_plugins item (id + optional version_range).
type PluginDep struct {
	ID           string
	VersionRange string // unused by load order; kept for parity shape
}

// LoadOrderEntry is the minimal manifest surface resolve_plugin_load_order needs.
type LoadOrderEntry struct {
	Key             string
	Name            string
	RequiresPlugins []PluginDep
}

// ResolvePluginLoadOrder is official resolve_plugin_load_order: dependency
// order (B before A when A requires B), alphabetical ties; cycle → alphabetical
// for all. Missing deps are advisory (skipped). Pure / read-only.
func ResolvePluginLoadOrder(entries []LoadOrderEntry) []string {
	byKey := map[string]LoadOrderEntry{}
	for _, e := range entries {
		byKey[e.Key] = e
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	byName := map[string]string{}
	for _, k := range keys {
		if n := byKey[k].Name; n != "" {
			if _, ok := byName[n]; !ok {
				byName[n] = k
			}
		}
	}

	pred := map[string]map[string]struct{}{}
	succ := map[string]map[string]struct{}{}
	for _, k := range keys {
		pred[k] = map[string]struct{}{}
		succ[k] = map[string]struct{}{}
	}
	for _, k := range keys {
		for _, dep := range byKey[k].RequiresPlugins {
			if dep.ID == "" {
				continue
			}
			resolved := dep.ID
			if _, ok := byKey[resolved]; !ok {
				resolved = byName[dep.ID]
			}
			if resolved == "" || resolved == k {
				continue
			}
			if _, ok := pred[k][resolved]; ok {
				continue
			}
			pred[k][resolved] = struct{}{}
			succ[resolved][k] = struct{}{}
		}
	}

	indeg := map[string]int{}
	for _, k := range keys {
		indeg[k] = len(pred[k])
	}
	var ready []string
	for _, k := range keys {
		if indeg[k] == 0 {
			ready = append(ready, k)
		}
	}
	sort.Strings(ready)
	var ordered []string
	seen := 0
	for len(ready) > 0 {
		wave := append([]string(nil), ready...)
		ready = nil
		for _, n := range wave {
			ordered = append(ordered, n)
			seen++
			var nxt []string
			for m := range succ[n] {
				indeg[m]--
				if indeg[m] == 0 {
					nxt = append(nxt, m)
				}
			}
			sort.Strings(nxt)
			ready = append(ready, nxt...)
		}
		ready = uniqueSorted(ready)
	}
	if seen != len(keys) {
		return keys // cycle → alphabetical
	}
	return ordered
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return in
	}
	sort.Strings(in)
	out := make([]string, 0, len(in))
	var prev string
	first := true
	for _, s := range in {
		if first || s != prev {
			out = append(out, s)
			prev = s
			first = false
		}
	}
	return out
}

// ParsePluginDep is official _dependency_entry (malformed → ok=false).
func ParsePluginDep(item any) (PluginDep, bool) {
	switch v := item.(type) {
	case string:
		if v == "" {
			return PluginDep{}, false
		}
		return PluginDep{ID: v}, true
	case map[string]any:
		id, _ := v["id"].(string)
		if id == "" {
			return PluginDep{}, false
		}
		dep := PluginDep{ID: id}
		if vr, ok := v["version_range"]; ok && vr != nil {
			dep.VersionRange = fmt.Sprint(vr)
		}
		return dep, true
	default:
		return PluginDep{}, false
	}
}
