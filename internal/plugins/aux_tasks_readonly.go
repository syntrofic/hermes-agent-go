package plugins

import (
	"fmt"
	"unicode"
)

// BuiltinAuxTaskKeys mirrors hermes_cli.main_provider_setup._AUX_TASKS keys
// (CLI picker built-ins). Fixture/static — no provider setup import.
var BuiltinAuxTaskKeys = map[string]struct{}{
	"vision": {}, "compression": {}, "approval": {}, "mcp": {},
	"title_generation": {}, "review": {}, "memory_query_rewrite": {},
	"tts_audio_tags": {}, "voice_chat": {}, "triage_specifier": {},
	"kanban_decomposer": {}, "profile_describer": {}, "curator": {},
	"group_router": {},
}

// InheritableCoreBlocks mirrors plugins_aux_tasks._INHERITABLE_CORE_BLOCKS.
var InheritableCoreBlocks = map[string]struct{}{
	"background_review": {},
	"curator":           {},
}

// AuxTaskEntry is the registry shape for PluginContext.register_auxiliary_task
// after BuildAuxiliaryTaskEntry validation. Read-only construction only —
// callers do not register/exec.
type AuxTaskEntry struct {
	Key          string
	DisplayName  string
	Description  string
	Defaults     map[string]any
	InheritFrom  any // string or nil (Python None)
	Plugin       string
	PluginKey    string
	// InheritIgnored is set when inherit_from was cleared (bad base / self-ref).
	InheritIgnored bool
	IgnoredFrom    any
}

// BuildAuxiliaryTaskEntry is official build_auxiliary_task_entry validation.
// Returns (entry, "") on success or (zero, ValueError message) on refuse.
// Does not register, write config, or touch a plugin manager.
//
// key may be non-string (fixture) so invalid-key !r typography matches Python.
func BuildAuxiliaryTaskEntry(
	me, ownerID string,
	key any,
	displayName, description string,
	defaults map[string]any,
	inheritFrom any,
	registered map[string]map[string]any,
) (AuxTaskEntry, string) {
	keyStr, keyOK := key.(string)
	if !keyOK || keyStr == "" {
		return AuxTaskEntry{}, fmt.Sprintf(
			"Plugin '%s' tried to register auxiliary task with invalid key %s",
			me, auxKeyRepr(key))
	}
	for _, r := range keyStr {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			return AuxTaskEntry{}, fmt.Sprintf(
				"Plugin '%s' auxiliary task key %s must contain only alphanumeric characters and underscores",
				me, pyQuote(keyStr))
		}
	}
	if _, builtin := BuiltinAuxTaskKeys[keyStr]; builtin {
		return AuxTaskEntry{}, fmt.Sprintf(
			"Plugin '%s' cannot register auxiliary task %s — that key is reserved for a built-in task. Pick a plugin-namespaced key (e.g. '%s_%s').",
			me, pyQuote(keyStr), me, keyStr)
	}
	if existing, ok := registered[keyStr]; ok {
		owner := ""
		if existing != nil {
			if p, ok := existing["plugin"].(string); ok {
				owner = p
			}
		}
		if owner != ownerID {
			return AuxTaskEntry{}, fmt.Sprintf(
				"Plugin '%s' cannot register auxiliary task %s — already registered by plugin '%s'",
				me, pyQuote(keyStr), owner)
		}
	}

	// Inherit: bad base degrades to no inheritance (official warning path).
	var inherit any
	inheritIgnored := false
	var ignoredFrom any
	if inheritFrom != nil {
		inhStr, ok := inheritFrom.(string)
		bad := !ok || inhStr == keyStr
		if !bad {
			_, inBuiltin := BuiltinAuxTaskKeys[inhStr]
			_, inCore := InheritableCoreBlocks[inhStr]
			_, inReg := registered[inhStr]
			if !(inBuiltin || inCore || inReg) {
				bad = true
			}
		}
		if bad {
			inheritIgnored = true
			ignoredFrom = inheritFrom
			inherit = nil
		} else {
			inherit = inhStr
		}
	}

	var taskDefaults map[string]any
	if inherit != nil {
		taskDefaults = map[string]any{}
		for k, v := range defaults {
			taskDefaults[k] = v
		}
	} else {
		taskDefaults = map[string]any{
			"provider":   "auto",
			"model":      "",
			"base_url":   "",
			"api_key":    "",
			"timeout":    60,
			"extra_body": map[string]any{},
		}
		for k, v := range defaults {
			taskDefaults[k] = v
		}
	}

	return AuxTaskEntry{
		Key:            keyStr,
		DisplayName:    displayName,
		Description:    description,
		Defaults:       taskDefaults,
		InheritFrom:    inherit,
		Plugin:         ownerID,
		PluginKey:      ownerID,
		InheritIgnored: inheritIgnored,
		IgnoredFrom:    ignoredFrom,
	}, ""
}

// auxKeyRepr approximates Python !r for the invalid-key message (None / int / str).
func auxKeyRepr(v any) string {
	if v == nil {
		return "None"
	}
	switch x := v.(type) {
	case string:
		return pyQuote(x)
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int, int32, int64, float32, float64:
		return fmt.Sprint(x)
	default:
		return pyQuote(fmt.Sprint(v))
	}
}
