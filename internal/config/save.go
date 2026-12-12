package config

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoadForSave is load_config() as a save_config caller sees it: defaults merged with the user
// file (legacy root max_turns migrated, explicit moa.presets authoritative, root model keys
// canonicalized) and env-expanded. The managed overlay is not applied: save_config strips
// managed keys before writing anyway.
func LoadForSave(path string) (*pyval.Map, error) {
	merged, err := LoadForProfileEdit(path)
	if err != nil {
		return nil, err
	}
	return ExpandEnvVars(merged).(*pyval.Map), nil
}

// LoadForProfileEdit leaves substitutions untouched, so a multi-profile worker
// never copies secrets from the process environment into a different profile.
func LoadForProfileEdit(path string) (*pyval.Map, error) {
	user, err := LoadUser(path)
	if err != nil {
		return nil, err
	}
	migrateRootMaxTurns(user)
	merged := DeepMerge(deepCopy(Defaults()).(*pyval.Map), user)
	ApplyUserMoaPresets(merged, user)
	return Canonicalize(merged), nil
}

// SaveConfig is official hermes_cli.config.save_config for the file backend (v0.23.6):
// ensure_hermes_home, canonicalize, keep ${VAR} templates the user wrote, strip schema defaults
// except paths explicit in the raw file (and _config_version), then the ruamel round-trip merge
// onto the existing text (RoundTripMerge). A newly created file gets the commented example
// sections. The file ends owner-only (0600).
func SaveConfig(path string, cfg *pyval.Map) error {
	if err := home.EnsureSkeleton(); err != nil {
		return err
	}
	return SaveWebConfig(path, cfg, false)
}

// SaveWebConfig uses the editor's selected profile without touching the
// process profile. A deliberate language choice survives default stripping.
func SaveWebConfig(path string, cfg *pyval.Map, preserveLanguage bool) error {
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	creating := os.IsNotExist(err) || strings.TrimSpace(string(src)) == ""
	var raw *pyval.Map
	if !creating {
		v, err := pyval.FromYAML(src)
		if err != nil {
			return err
		}
		if v != nil {
			m, ok := v.(*pyval.Map)
			if !ok {
				return errors.New("top-level YAML must be a mapping")
			}
			raw = m
		}
	}
	normalized := Canonicalize(deepCopy(cfg).(*pyval.Map))
	if raw != nil {
		preserveEnvRefs(normalized, Canonicalize(deepCopy(raw).(*pyval.Map)))
	}
	explicit := map[string]bool{"_config_version": true}
	if preserveLanguage {
		explicit["display"+pathSep+"language"] = true
	}
	if raw != nil {
		explicitPaths(raw, "", explicit)
	}
	stripped, ok := stripDefaults(normalized, Defaults(), "", explicit).(*pyval.Map)
	if !ok {
		stripped = pyval.NewMap()
	}
	out, err := RoundTripMerge(src, stripped)
	if err != nil {
		return err
	}
	if creating {
		out = append(out, []byte(commentedSectionsForSave(stripped))...)
	}
	return WriteUserConfig(path, out)
}

// UpdateUserConfig is the common load_config() → mutate → save_config() round trip.
func UpdateUserConfig(path string, edits ...KV) error {
	cfg, err := LoadForSave(path)
	if err != nil {
		return err
	}
	for _, e := range edits {
		parts := SplitKeyPath(e.Key)
		if e.Delete {
			deletePath(cfg, parts)
		} else {
			setPath(cfg, parts, e.Value)
		}
	}
	return SaveConfig(path, cfg)
}

// KV is one dotted-key edit.
type KV struct {
	Key    string
	Value  any
	Delete bool // remove the key (dict.pop) instead of setting it
}

func setPath(m *pyval.Map, parts []string, v any) {
	for _, p := range parts[:len(parts)-1] {
		next, ok := m.M[p].(*pyval.Map)
		if !ok {
			next = pyval.NewMap()
			m.Set(p, next)
		}
		m = next
	}
	m.Set(parts[len(parts)-1], v)
}

func deletePath(m *pyval.Map, parts []string) {
	for _, p := range parts[:len(parts)-1] {
		next, ok := m.M[p].(*pyval.Map)
		if !ok {
			return
		}
		m = next
	}
	m.Delete(parts[len(parts)-1])
}

const pathSep = "\x00"

// explicitPaths is _explicit_config_paths: every leaf path present in the raw file.
func explicitPaths(v any, prefix string, out map[string]bool) {
	m, ok := v.(*pyval.Map)
	if !ok || m == nil {
		if prefix != "" {
			out[prefix] = true
		}
		return
	}
	for _, k := range m.Keys {
		p := k
		if prefix != "" {
			p = prefix + pathSep + k
		}
		explicitPaths(m.M[k], p, out)
	}
}

type droppedT struct{}

var dropped = droppedT{}

// stripDefaults is _strip_default_values.
func stripDefaults(v, def any, path string, preserve map[string]bool) any {
	if path != "" && preserve[path] {
		return deepCopy(v)
	}
	if m, ok := v.(*pyval.Map); ok && len(m.Keys) > 0 {
		dm, _ := def.(*pyval.Map)
		out := pyval.NewMap()
		for _, k := range m.Keys {
			var dv any
			if dm != nil {
				dv = dm.M[k]
			}
			p := k
			if path != "" {
				p = path + pathSep + k
			}
			if r := stripDefaults(m.M[k], dv, p, preserve); r != dropped {
				out.Set(k, r)
			}
		}
		if len(out.Keys) == 0 {
			return dropped
		}
		return out
	}
	if pyEqual(v, def) && !(v == nil) == !(def == nil) {
		return dropped
	}
	return deepCopy(v)
}

// preserveEnvRefs keeps a raw "${VAR}" template wherever the saved value is still exactly its
// expansion (_preserve_env_ref_templates), so saving never bakes a secret into config.yaml.
func preserveEnvRefs(norm, raw *pyval.Map) {
	for _, k := range raw.Keys {
		rv := raw.M[k]
		nv, ok := norm.M[k]
		if !ok {
			continue
		}
		switch r := rv.(type) {
		case *pyval.Map:
			if n, ok := nv.(*pyval.Map); ok {
				preserveEnvRefs(n, r)
			}
		case []any:
			if n, ok := nv.([]any); ok && len(n) == len(r) {
				for i := range r {
					if rs, ok := r[i].(string); ok && strings.Contains(rs, "${") && ExpandEnvVars(rs) == n[i] {
						n[i] = rs
					} else if rm, ok := r[i].(*pyval.Map); ok {
						if nm, ok := n[i].(*pyval.Map); ok {
							preserveEnvRefs(nm, rm)
						}
					}
				}
			}
		case string:
			if strings.Contains(r, "${") && ExpandEnvVars(r) == nv {
				norm.M[k] = r
			}
		}
	}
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
