package config

import (
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// UpdateUserConfig applies edits to the user config.yaml the way official save_config persists a
// load_config()/mutate round trip: only user keys are written, plus _config_version when absent.
// Each edit is a dotted key and a value for YAMLSet.
func UpdateUserConfig(path string, edits ...KV) error {
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	before, _ := loadUserBytes(src)
	for _, e := range edits {
		if e.Delete {
			if src, _, err = YAMLUnset(src, e.Key); err != nil {
				return err
			}
			continue
		}
		// Official save_config strips schema defaults unless the path was explicit in the raw file.
		if !explicitPath(before, e.Key) {
			if def, ok := DefaultValueForKey(e.Key); ok && reflectEqualPy(def, e.Value) {
				continue
			}
		}
		if src, err = YAMLSet(src, e.Key, e.Value); err != nil {
			return err
		}
	}
	user, _ := loadUserBytes(src)
	if user == nil || !hasKey(user, "_config_version") {
		if src, err = YAMLSet(src, "_config_version", int64(LatestVersion())); err != nil {
			return err
		}
	}
	return WriteUserConfig(path, src)
}

// KV is one dotted-key edit.
type KV struct {
	Key    string
	Value  any
	Delete bool // remove the key (dict.pop) instead of setting it
}

func explicitPath(m *pyval.Map, dotted string) bool {
	if m == nil {
		return false
	}
	_, ok := GetNested(m, SplitKeyPath(dotted))
	return ok
}

func reflectEqualPy(a, b any) bool { return pyval.JSONDumps(a) == pyval.JSONDumps(b) }

func hasKey(m *pyval.Map, k string) bool { _, ok := m.M[k]; return ok }

func loadUserBytes(src []byte) (*pyval.Map, error) {
	if len(src) == 0 {
		return nil, nil
	}
	v, err := pyval.FromYAML(src)
	if err != nil {
		return nil, err
	}
	m, _ := v.(*pyval.Map)
	return m, nil
}
