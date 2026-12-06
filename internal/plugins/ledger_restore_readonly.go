package plugins

// RestoreMapping is official _restore_mapping over a fixture map copy.
// Restores only when mapping[key] is still current (pointer/value identity via ==).
// previous==nil (ok=false) pops the key. Does not touch a live manager.
func RestoreMapping[V comparable](mapping map[string]V, key string, current V, previous V, previousOK bool) (map[string]V, bool) {
	if mapping == nil {
		return nil, false
	}
	cur, ok := mapping[key]
	if !ok || cur != current {
		return mapping, false
	}
	out := make(map[string]V, len(mapping))
	for k, v := range mapping {
		out[k] = v
	}
	if !previousOK {
		delete(out, key)
	} else {
		out[key] = previous
	}
	return out, true
}

// RemoveNameIfUnowned is official _remove_name_if_unowned: drop name from the
// fixture name set once no active ledger entry owns (kind, name).
func RemoveNameIfUnowned(kind string, names map[string]struct{}, name string, order []*PluginRegistration) map[string]struct{} {
	if names == nil {
		return nil
	}
	for _, r := range order {
		if r != nil && r.Active() && r.Kind == kind && r.Key == name {
			return names
		}
	}
	out := make(map[string]struct{}, len(names))
	for k := range names {
		if k == name {
			continue
		}
		out[k] = struct{}{}
	}
	return out
}
