package plugins

import (
	"fmt"
	"regexp"
	"strings"
)

// --- dashboard / memory / scoped provider typography (no register) ---

// DashboardAuthWrongScopeWarning is register_dashboard_auth_provider's
// non-launch-scope skip typography.
func DashboardAuthWrongScopeWarning(pluginName string, providerName any, profileScope, launchScope string) string {
	return fmt.Sprintf(
		"Plugin '%s' tried to register dashboard-auth provider %s "+
			"from profile scope %s; ignoring it because dashboard auth "+
			"is owned by launch scope %s.",
		pluginName, auxKeyRepr(providerName), profileScope, launchScope)
}

// ShouldIgnoreDashboardAuthWrongScope is true when manager scope ≠ launch scope.
func ShouldIgnoreDashboardAuthWrongScope(managerScope, launchScope string) bool {
	return managerScope != launchScope
}

// RegisteredDashboardAuthInfo is the success info typography (no register).
func RegisteredDashboardAuthInfo(pluginName, registryName, displayName string) string {
	return fmt.Sprintf("Plugin '%s' registered dashboard-auth provider: %s (%s)",
		pluginName, registryName, displayName)
}

// RegisteredMemoryProviderDebug is register_memory_provider's debug typography.
func RegisteredMemoryProviderDebug(pluginName string, providerName any) string {
	return fmt.Sprintf("Plugin '%s' registered memory provider: %s",
		pluginName, fmt.Sprint(providerName))
}

// RegisteredContextReferenceInfo is register_context_reference success typography.
func RegisteredContextReferenceInfo(pluginName, prefix string) string {
	return fmt.Sprintf("Plugin '%s' registered context reference: @%s:", pluginName, prefix)
}

// ScopedProviderRejectWarning formats a scoped-provider reject_message template.
// template is e.g. "Plugin '%s' login backend rejected: %s".
func ScopedProviderRejectWarning(template, pluginName, reason string) string {
	return fmt.Sprintf(template, pluginName, reason)
}

// NormalizeScopedProviderName applies strip / lower / raw name normalizers.
// mode: "strip" (default), "lower", or "" for raw (None).
func NormalizeScopedProviderName(name string, mode string) string {
	switch mode {
	case "lower":
		return strings.ToLower(strings.TrimSpace(name))
	case "":
		return name
	default: // strip
		return strings.TrimSpace(name)
	}
}

// PlanScopedProviderAdmit combines wrong-type + optional provenance refusal
// over fixtures (no registry touch / no register).
type ScopedProviderAdmit struct {
	OK           bool
	WrongType    string // non-empty when wrong type
	RejectWarning string
}

func PlanScopedProviderAdmit(
	pluginName, article, label, baseClassName string,
	typeOK bool,
	rejectTemplate, provenanceRefusal string,
) ScopedProviderAdmit {
	if !typeOK {
		return ScopedProviderAdmit{
			WrongType: WrongTypeRegisterWarning(pluginName, article, label, baseClassName),
		}
	}
	if provenanceRefusal != "" {
		tmpl := rejectTemplate
		if tmpl == "" {
			tmpl = "Plugin '%s' " + label + " rejected: %s"
		}
		return ScopedProviderAdmit{
			RejectWarning: ScopedProviderRejectWarning(tmpl, pluginName, provenanceRefusal),
		}
	}
	return ScopedProviderAdmit{OK: true}
}

// AuxInheritFromIgnoredWarning is build_auxiliary_task_entry's inherit skip typography.
func AuxInheritFromIgnoredWarning(pluginName string, key, inheritFrom any) string {
	return fmt.Sprintf(
		"Plugin '%s' auxiliary task %s: ignoring inherit_from=%s — not an inheritable "+
			"built-in auxiliary task or one already registered by a plugin",
		pluginName, auxKeyRepr(key), auxKeyRepr(inheritFrom))
}

// --- redaction pattern admit (no register / no matcher rebuild) ---

const redactionRegexMeta = `[(\.?*+|{^$`

// ExtractRedactionLiteralPrefix is official _extract_literal_prefix.
func ExtractRedactionLiteralPrefix(pattern string) string {
	for i, ch := range pattern {
		if strings.ContainsRune(redactionRegexMeta, ch) {
			return pattern[:i]
		}
	}
	return pattern
}

func skipRedactionCharClass(pattern string, i int) int {
	if i+1 < len(pattern) && pattern[i+1] == ']' {
		i += 2
	} else {
		i++
	}
	for i < len(pattern) && pattern[i] != ']' {
		if pattern[i] == '\\' {
			i += 2
		} else {
			i++
		}
	}
	return i
}

func unboundedQuantifierFollows(pattern string, j int) bool {
	if j >= len(pattern) {
		return false
	}
	ch := pattern[j]
	if ch == '*' || ch == '+' {
		return true
	}
	if ch == '{' {
		k := strings.IndexByte(pattern[j:], '}')
		if k < 0 {
			return false
		}
		body := pattern[j+1 : j+k]
		return len(body) > 0 && body[len(body)-1] == ',' && isAllDigits(body[:len(body)-1])
	}
	return false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// RedactionPatternStructure is official _pattern_structure.
func RedactionPatternStructure(pattern string) (topLevelAlt, nestedUnbounded bool) {
	containsUnbounded := []bool{false}
	i := 0
	for i < len(pattern) {
		ch := pattern[i]
		if ch == '\\' {
			i += 2
			continue
		}
		if ch == '[' {
			i = skipRedactionCharClass(pattern, i)
		} else if ch == '(' {
			containsUnbounded = append(containsUnbounded, false)
		} else if ch == ')' {
			inner := false
			if len(containsUnbounded) > 1 {
				inner = containsUnbounded[len(containsUnbounded)-1]
				containsUnbounded = containsUnbounded[:len(containsUnbounded)-1]
			}
			if inner && unboundedQuantifierFollows(pattern, i+1) {
				nestedUnbounded = true
			}
			containsUnbounded[len(containsUnbounded)-1] = containsUnbounded[len(containsUnbounded)-1] || inner
		} else if ch == '|' && len(containsUnbounded) == 1 {
			topLevelAlt = true
		} else if unboundedQuantifierFollows(pattern, i) {
			containsUnbounded[len(containsUnbounded)-1] = true
			if ch == '{' {
				if k := strings.IndexByte(pattern[i:], '}'); k >= 0 {
					i = i + k
				}
			}
		}
		i++
	}
	return topLevelAlt, nestedUnbounded
}

// RedactionPatternSkipEmptyWarning is the empty/non-string skip typography.
func RedactionPatternSkipEmptyWarning(source string) string {
	return fmt.Sprintf("%s: skipping empty/non-string redaction pattern", source)
}

// RedactionPatternSkipInvalidWarning is the compile-failure skip typography.
func RedactionPatternSkipInvalidWarning(source, pattern, errText string) string {
	return fmt.Sprintf("%s: skipping invalid redaction pattern %s (%s)",
		source, pyQuote(pattern), errText)
}

// RedactionPatternSkipTopLevelAltWarning is the top-level | reject typography.
func RedactionPatternSkipTopLevelAltWarning(source, pattern string) string {
	return fmt.Sprintf(
		"%s: skipping redaction pattern %s — top-level alternation escapes the literal-prefix "+
			"guarantee (in 'ab|.*' the prefix binds only the first branch); wrap alternation in "+
			"a group after the prefix, e.g. 'ab(?:x|y)'",
		source, pyQuote(pattern))
}

// RedactionPatternSkipNestedUnboundedWarning is the nested ReDoS-shape reject typography.
func RedactionPatternSkipNestedUnboundedWarning(source, pattern string) string {
	return fmt.Sprintf(
		"%s: skipping redaction pattern %s — nested unbounded quantifiers (e.g. '(a+)+') can "+
			"backtrack catastrophically, and registered patterns run on every log line and tool output",
		source, pyQuote(pattern))
}

// RedactionPatternSkipShortLiteralWarning is the <2 literal prefix reject typography.
func RedactionPatternSkipShortLiteralWarning(source, pattern string) string {
	return fmt.Sprintf(
		"%s: skipping redaction pattern %s — must start with at least 2 literal characters "+
			"(needed for the pre-screen substring gate)",
		source, pyQuote(pattern))
}

// RedactionPatternAlreadyRegisteredDebug is the duplicate skip debug typography.
func RedactionPatternAlreadyRegisteredDebug(source, pattern string) string {
	return fmt.Sprintf("%s: redaction pattern %s already registered", source, pyQuote(pattern))
}

// RedactionPatternsRegisteredInfo is the success info typography.
func RedactionPatternsRegisteredInfo(source string, count int) string {
	return fmt.Sprintf("%s: registered %d redaction pattern(s)", source, count)
}

// AdmitRedactionPatterns mirrors register_redaction_patterns selection without
// mutating the global matcher. Returns would-accept count + warning lines.
// known lists already-registered patterns (builtin ∪ prior plugin); duplicates debug-skip.
func AdmitRedactionPatterns(patterns []any, source string, known map[string]struct{}) (accepted int, warnings []string, debug []string) {
	seen := map[string]struct{}{}
	for k := range known {
		seen[k] = struct{}{}
	}
	for _, raw := range patterns {
		s, ok := raw.(string)
		if !ok || strings.TrimSpace(s) == "" {
			warnings = append(warnings, RedactionPatternSkipEmptyWarning(source))
			continue
		}
		pattern := strings.TrimSpace(s)
		if _, err := regexp.Compile(pattern); err != nil {
			warnings = append(warnings, RedactionPatternSkipInvalidWarning(source, pattern, err.Error()))
			continue
		}
		topAlt, nested := RedactionPatternStructure(pattern)
		if topAlt {
			warnings = append(warnings, RedactionPatternSkipTopLevelAltWarning(source, pattern))
			continue
		}
		if nested {
			warnings = append(warnings, RedactionPatternSkipNestedUnboundedWarning(source, pattern))
			continue
		}
		if len(ExtractRedactionLiteralPrefix(pattern)) < 2 {
			warnings = append(warnings, RedactionPatternSkipShortLiteralWarning(source, pattern))
			continue
		}
		if _, dup := seen[pattern]; dup {
			debug = append(debug, RedactionPatternAlreadyRegisteredDebug(source, pattern))
			continue
		}
		seen[pattern] = struct{}{}
		accepted++
	}
	return accepted, warnings, debug
}

// PluginRedactionSource builds the official source= tag for a plugin.
func PluginRedactionSource(pluginName string) string {
	return "plugin:" + pluginName
}
