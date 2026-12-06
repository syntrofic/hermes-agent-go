package plugins

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ResolveMappingPrevious mirrors _track_mapping_entry's previous resolution.
// previousUnset → take mapping[key] (ok=false when absent, restore will pop).
// Otherwise use the explicit previous/previousOK pair (including explicit absent).
func ResolveMappingPrevious[T comparable](
	mapping map[string]T,
	key string,
	previousUnset bool,
	previous T,
	previousOK bool,
) (T, bool) {
	if previousUnset {
		if mapping == nil {
			var zero T
			return zero, false
		}
		v, ok := mapping[key]
		return v, ok
	}
	return previous, previousOK
}

// MappingEntryPlan is the fixture result of _track_mapping_entry without a live lease.
type MappingEntryPlan[T comparable] struct {
	Mapping    map[string]T
	Previous   T
	PreviousOK bool
	Key        string
	Entry      T
}

// PlanTrackMappingEntry stores entry under key on a copied fixture map and
// resolves previous for a later RestoreMapping. Does not create leases or dispose.
func PlanTrackMappingEntry[T comparable](
	mapping map[string]T,
	key string,
	entry T,
	previousUnset bool,
	previous T,
	previousOK bool,
) MappingEntryPlan[T] {
	prev, prevOK := ResolveMappingPrevious(mapping, key, previousUnset, previous, previousOK)
	out := make(map[string]T, len(mapping)+1)
	for k, v := range mapping {
		out[k] = v
	}
	out[key] = entry
	return MappingEntryPlan[T]{
		Mapping: out, Previous: prev, PreviousOK: prevOK, Key: key, Entry: entry,
	}
}

// PlanRegisterEntryDebug formats _register_entry's debug log line.
// logFmt must contain exactly one %s for the plugin name followed by args
// (official: logger.debug(log_fmt, self.manifest.name, *log_args)).
func PlanRegisterEntryDebug(logFmt, pluginName string, logArgs ...any) string {
	args := make([]any, 0, 1+len(logArgs))
	args = append(args, pluginName)
	args = append(args, logArgs...)
	return fmt.Sprintf(logFmt, args...)
}

// ApplyMappingEntryRestore applies RestoreMapping for a MappingEntryPlan's
// previous slot (unload side). Returns restored map + whether restore ran.
func ApplyMappingEntryRestore[T comparable](plan MappingEntryPlan[T], currentStill T) (map[string]T, bool) {
	return RestoreMapping(plan.Mapping, plan.Key, currentStill, plan.Previous, plan.PreviousOK)
}

// --- clash / admit typography (no register) ---

// SystemPromptSectionAlreadyRegisteredError is register_system_prompt_section clash.
func SystemPromptSectionAlreadyRegisteredError(id, plugin string) string {
	return fmt.Sprintf("system prompt section %s is already registered by plugin %s",
		pyQuote(id), pyQuote(plugin))
}

// SystemPromptSectionContentTypeError is the content TypeError typography.
func SystemPromptSectionContentTypeError() string {
	return "system prompt section content must be a string or callable"
}

// SystemPromptSectionPositionError lists allowlisted positions (sorted).
func SystemPromptSectionPositionError() string {
	names := make([]string, 0, len(SystemPromptSectionPositions))
	for k := range SystemPromptSectionPositions {
		names = append(names, k)
	}
	sort.Strings(names)
	return "system prompt section position must be one of: " + strings.Join(names, ", ")
}

// SystemPromptSectionMaxCharsError is the max_chars ValueError typography.
func SystemPromptSectionMaxCharsError() string {
	return fmt.Sprintf("system prompt section max_chars must be between 1 and %d",
		MaxSystemPromptSectionChars)
}

// SystemPromptSectionAdmit is register_system_prompt_section admission (no store).
type SystemPromptSectionAdmit struct {
	OK        bool
	ErrorText string
}

// AdmitSystemPromptSection validates id/content/position/max_chars without registering.
// contentOK is true when content is str or callable (fixture bool; no invoke).
func AdmitSystemPromptSection(id any, contentOK bool, position string, maxChars int) SystemPromptSectionAdmit {
	if !IsValidSystemPromptSectionID(id) {
		return SystemPromptSectionAdmit{ErrorText: SystemPromptSectionIDError()}
	}
	if !contentOK {
		return SystemPromptSectionAdmit{ErrorText: SystemPromptSectionContentTypeError()}
	}
	if !IsValidSystemPromptSectionPosition(position) {
		return SystemPromptSectionAdmit{ErrorText: SystemPromptSectionPositionError()}
	}
	// Official: isinstance(max_chars, bool) or not isinstance(max_chars, int) or not 0 < max_chars <= MAX
	// Go int cannot be bool; treat <=0 or >MAX as invalid.
	if maxChars <= 0 || maxChars > MaxSystemPromptSectionChars {
		return SystemPromptSectionAdmit{ErrorText: SystemPromptSectionMaxCharsError()}
	}
	return SystemPromptSectionAdmit{OK: true}
}

var approvalTransportNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// NormalizeApprovalTransportName lowercases and strips the transport name.
func NormalizeApprovalTransportName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// AdmitApprovalTransportName is the name/present_fn gate without registering.
// presentCallable=false → TypeError typography. Returns clean name or errText.
func AdmitApprovalTransportName(name string, presentCallable bool) (clean, errText string) {
	clean = NormalizeApprovalTransportName(name)
	if clean == "builtin" {
		return "", "approval transport name 'builtin' is reserved"
	}
	if !approvalTransportNameRE.MatchString(clean) {
		return "", "approval transport name must match [a-z0-9][a-z0-9_-]{0,63}"
	}
	if !presentCallable {
		return "", "approval transport present_fn must be callable"
	}
	return clean, ""
}

// ApprovalTransportAlreadyRegisteredError is the duplicate-name ValueError typography.
func ApprovalTransportAlreadyRegisteredError(clean, owner string) string {
	return fmt.Sprintf("approval transport %s is already registered by %s",
		pyQuote(clean), pyQuote(owner))
}

// ContextEngineAlreadyRegisteredWarning is register_context_engine's second-engine warning.
func ContextEngineAlreadyRegisteredWarning(pluginName string) string {
	return fmt.Sprintf(
		"Plugin '%s' tried to register a context engine, but one is already registered. Only one context engine plugin is allowed.",
		pluginName)
}

// ShouldRefuseSecondContextEngine is the already-set gate (true → refuse).
func ShouldRefuseSecondContextEngine(alreadySet bool) bool {
	return alreadySet
}
