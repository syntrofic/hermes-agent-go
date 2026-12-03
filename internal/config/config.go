// Package config loads hermes config.yaml (DEFAULT_CONFIG deep-merged with the
// user file) and implements dotted-key access.
package config

import (
	_ "embed"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

//go:embed default_config.json
var defaultJSON []byte

var (
	defOnce sync.Once
	defCfg  *pyval.Map
)

// Defaults returns DEFAULT_CONFIG (do not mutate).
func Defaults() *pyval.Map {
	defOnce.Do(func() {
		v, err := pyval.FromJSON(defaultJSON)
		if err != nil {
			panic(err)
		}
		defCfg = v.(*pyval.Map)
	})
	return defCfg
}

func deepCopy(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		m := pyval.NewMap()
		for _, k := range x.Keys {
			m.Set(k, deepCopy(x.M[k]))
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopy(e)
		}
		return out
	}
	return v
}

// DeepMerge is hermes_cli.config._deep_merge.
func DeepMerge(base, override *pyval.Map) *pyval.Map {
	res := pyval.NewMap()
	for _, k := range base.Keys {
		res.Set(k, base.M[k])
	}
	for _, k := range override.Keys {
		v := override.M[k]
		cur, _ := res.Get(k)
		curMap, overDict := cur.(*pyval.Map)
		if vm, ok := v.(*pyval.Map); ok && overDict {
			res.Set(k, DeepMerge(curMap, vm))
		} else if !(overDict && v == nil) {
			res.Set(k, v)
		}
	}
	return res
}

// LoadUser reads the raw user config.yaml ({} if missing/empty).
func LoadUser(path string) (*pyval.Map, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return pyval.NewMap(), nil
	}
	if err != nil {
		return nil, err
	}
	v, err := pyval.FromYAML(data)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return pyval.NewMap(), nil
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		return nil, errors.New("config.yaml must contain a mapping")
	}
	return m, nil
}

// Load is load_config() for the supported subset: defaults + user file, with the
// legacy root `max_turns` migrated into agent.max_turns.
func Load(path string) (*pyval.Map, error) {
	user, err := LoadUser(path)
	if err != nil {
		return nil, err
	}
	migrateRootMaxTurns(user)
	merged := DeepMerge(deepCopy(Defaults()).(*pyval.Map), user)
	ApplyUserMoaPresets(merged, user)
	merged = Canonicalize(merged)
	expanded := ExpandEnvVars(merged).(*pyval.Map)
	return ApplyManagedOverlay(expanded), nil
}

// migrateRootMaxTurns is the pre-merge half of _normalize_max_turns_config.
func migrateRootMaxTurns(user *pyval.Map) {
	mt, ok := user.Get("max_turns")
	if !ok {
		return
	}
	agent := pyval.NewMap()
	if a, ok := user.M["agent"].(*pyval.Map); ok {
		for _, k := range a.Keys {
			agent.Set(k, a.M[k])
		}
	}
	if agent.M["max_turns"] == nil {
		agent.Set("max_turns", mt)
	}
	user.Set("agent", agent)
	user.Delete("max_turns")
}

// SplitKeyPath is _split_key_path (backslash-escaped dots).
func SplitKeyPath(key string) []string {
	var parts []string
	var cur strings.Builder
	rs := []rune(key)
	for i := 0; i < len(rs); i++ {
		ch := rs[i]
		if ch == '\\' && i+1 < len(rs) && rs[i+1] == '.' {
			cur.WriteRune('.')
			i++
			continue
		}
		if ch == '.' {
			parts = append(parts, cur.String())
			cur.Reset()
		} else {
			cur.WriteRune(ch)
		}
	}
	parts = append(parts, cur.String())
	return parts
}

// GetNested is _get_nested: greedy literal dotted-key matching, list indexes.
func GetNested(cfg any, parts []string) (any, bool) {
	current := cfg
	i := 0
	for {
		remaining := parts[i:]
		var key any
		consumed := 1
		switch c := current.(type) {
		case []any:
			n, err := pyIntIndex(remaining[0])
			if err != nil || n >= len(c) || n < -len(c) {
				return nil, false
			}
			if n < 0 {
				n += len(c)
			}
			key = n
		case *pyval.Map:
			found := false
			for n := len(remaining); n > 0; n-- {
				cand := strings.Join(remaining[:n], ".")
				if _, ok := c.M[cand]; ok {
					key, consumed, found = cand, n, true
					break
				}
			}
			if !found {
				return nil, false
			}
		default:
			return nil, false
		}
		i += consumed
		var next any
		switch c := current.(type) {
		case []any:
			next = c[key.(int)]
		case *pyval.Map:
			next = c.M[key.(string)]
		}
		if i == len(parts) {
			return next, true
		}
		current = next
	}
}

func pyIntIndex(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(strings.ReplaceAll(s, "_", "")))
}
