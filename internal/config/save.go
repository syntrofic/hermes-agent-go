package config

import (
	_ "embed"
	"encoding/json"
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
	created := os.IsNotExist(err)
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
	if created {
		src = append(src, []byte(commentedSectionsForSave(user))...)
	}
	return WriteUserConfig(path, src)
}

//go:embed save_comments.json
var saveCommentsJSON []byte

// commentedSectionsForSave is official _commented_sections_for_save: example blocks appended
// when save_config creates config.yaml, for features that are off/unconfigured.
func commentedSectionsForSave(user *pyval.Map) string {
	var c struct{ Security, Fallback string }
	_ = json.Unmarshal(saveCommentsJSON, &c)
	var out string
	if user == nil {
		user = pyval.NewMap()
	}
	sec, _ := user.M["security"].(*pyval.Map)
	if sec == nil || sec.M["redact_secrets"] == nil {
		out += c.Security
	}
	var entries []any
	switch fb := user.M["fallback_model"].(type) {
	case []any:
		entries = fb
	default:
		entries = []any{fb}
	}
	valid := false
	for _, e := range entries {
		if m, ok := e.(*pyval.Map); ok && pyTruthy(m.M["provider"]) && pyTruthy(m.M["model"]) {
			valid = true
		}
	}
	if !valid {
		out += c.Fallback
	}
	return out
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	}
	return true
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
