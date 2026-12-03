package config

import "github.com/syntrofic/hermes-agent-go/internal/pyval"

// ApplyUserMoaPresets is apply_user_moa_presets: an explicit user moa.presets map
// is authoritative and is not unioned with the schema's built-in names.
func ApplyUserMoaPresets(merged *pyval.Map, raw any) {
	rawMap, ok := raw.(*pyval.Map)
	if !ok || rawMap == nil {
		return
	}
	rawMoa, ok := rawMap.M["moa"].(*pyval.Map)
	if !ok {
		return
	}
	rawPresets, ok := rawMoa.Get("presets")
	if !ok {
		return
	}
	if _, isMap := rawPresets.(*pyval.Map); !isMap {
		return
	}
	mergedMoa, ok := merged.M["moa"].(*pyval.Map)
	if !ok {
		return
	}
	mergedMoa.Set("presets", deepCopy(rawPresets))
}
