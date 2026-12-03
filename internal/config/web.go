package config

import (
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// NormalizeForWeb is official _normalize_config_for_web: flatten a dict-form
// model to its string form and surface model_context_length as a top-level
// field (0 = auto-detect). The virtual key is appended if it was not already
// present, matching official dict assignment typography.
func NormalizeForWeb(cfg *pyval.Map) *pyval.Map {
	if cfg == nil {
		cfg = pyval.NewMap()
	}
	out := deepCopy(cfg).(*pyval.Map)
	model, _ := out.Get("model")
	if m, ok := model.(*pyval.Map); ok {
		var name any = ""
		if v, ok := m.Get("default"); ok {
			name = v
		} else if v, ok := m.Get("name"); ok {
			name = v
		}
		out.Set("model", name)
		out.Set("model_context_length", officialContextLength(m.M["context_length"]))
		return out
	}
	out.Set("model_context_length", int64(0))
	return out
}

func officialContextLength(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case int32:
		return int64(n)
	default:
		return 0
	}
}

// StripInternalKeys is the official GET /api/config filter: drop top-level
// keys that start with "_". Nested keys are left as stored.
func StripInternalKeys(cfg *pyval.Map) *pyval.Map {
	if cfg == nil {
		return pyval.NewMap()
	}
	out := pyval.NewMap()
	for _, k := range cfg.Keys {
		if len(k) > 0 && k[0] == '_' {
			continue
		}
		out.Set(k, cfg.M[k])
	}
	return out
}
