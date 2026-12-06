package plugins

import (
	"fmt"
	"strings"
)

// RejectedConfigPathWarning is PluginContext._segments typography on rejection.
func RejectedConfigPathWarning(key any, pluginID string) string {
	return fmt.Sprintf("Rejected config path %s from plugin %s", auxKeyRepr(key), pluginID)
}

// PlanGetConfig mirrors PluginContext.get_config over a fixture config map.
// Does not load/write config. On invalid key returns (default, warning, errText).
func PlanGetConfig(config map[string]any, pluginID string, key any, def any) (value any, warning, errText string) {
	segs, err := PluginRelativeSegments(key)
	if err != nil {
		return def, RejectedConfigPathWarning(key, pluginID), err.Error()
	}
	entry := PluginSettingsEntry(config, pluginID)
	if entry == nil {
		return def, "", ""
	}
	if settings, ok := entry["settings"].(map[string]any); ok {
		v := NestedPluginValue(settings, segs, unsetSentinel{})
		if _, isUnset := v.(unsetSentinel); !isUnset {
			return v, "", ""
		}
	}
	if legacy, ok := entry["config"].(map[string]any); ok {
		return NestedPluginValue(legacy, segs, def), "", ""
	}
	return def, "", ""
}

// unsetSentinel distinguishes NestedPluginValue miss from a stored nil.
type unsetSentinel struct{}

// LoadedPluginFixture is a minimal enabled/name stand-in for has_plugin.
type LoadedPluginFixture struct {
	Enabled bool
	Name    string
}

// HasPluginEnabled mirrors PluginContext.has_plugin over a fixture registry:
// true when any enabled loaded entry matches key or manifest name.
func HasPluginEnabled(pluginsByKey map[string]LoadedPluginFixture, pluginID string) bool {
	for key, loaded := range pluginsByKey {
		if !loaded.Enabled {
			continue
		}
		if key == pluginID || loaded.Name == pluginID {
			return true
		}
	}
	return false
}

// CoreShipsPlatform reports whether name is in the embedded core_ships_platform set.
func CoreShipsPlatform(name string) bool {
	return coreShipsPlatforms[strings.ToLower(strings.TrimSpace(name))]
}

// ShouldRefuseTrustedInbound is true when trusted_inbound is set, source is not
// bundled, and the platform is core-shipped.
func ShouldRefuseTrustedInbound(trustedInbound, bundled bool, platformName string) bool {
	return trustedInbound && !bundled && CoreShipsPlatform(platformName)
}

// TrustedInboundRefuseError is register_platform's refuse ValueError typography.
func TrustedInboundRefuseError(pluginName, platformName string) string {
	return RefuseRegisterError(pluginName,
		fmt.Sprintf("core platform '%s' with trusted_inbound (it would waive allowlists and pairing)", platformName))
}

// AdmitSlackActionHandler is register_slack_action_handler's gate (no append).
// Returns refuse what-clause via RefuseRegisterError when not ok.
func AdmitSlackActionHandler(pluginName string, actionID any, callbackCallable bool) (ok bool, errText string) {
	if !callbackCallable {
		return false, RefuseRegisterError(pluginName, "a Slack action handler with a non-callable callback")
	}
	if actionID == nil {
		return false, RefuseRegisterError(pluginName, "a Slack action handler with an empty action_id")
	}
	if s, isStr := actionID.(string); isStr && strings.TrimSpace(s) == "" {
		return false, RefuseRegisterError(pluginName, "a Slack action handler with an empty action_id")
	}
	return true, ""
}

// NormalizePlatformHandlerKey lowercases/strips a platform handler name.
func NormalizePlatformHandlerKey(platform string) string {
	return strings.ToLower(strings.TrimSpace(platform))
}

// AdmitPlatformHandlerFactory is register_platform_handler's gate (no append).
func AdmitPlatformHandlerFactory(pluginName, platform string, factoryCallable bool) (key string, ok bool, errText string) {
	if !factoryCallable {
		return "", false, RefuseRegisterError(pluginName, "a platform handler factory with a non-callable factory")
	}
	key = NormalizePlatformHandlerKey(platform)
	if key == "" {
		return "", false, RefuseRegisterError(pluginName, "a platform handler factory with an empty platform name")
	}
	return key, true, ""
}

// Locale surfaces (agent.i18n_layers.SURFACES).
const (
	LocaleSurfaceCore    = "core"
	LocaleSurfaceTUI     = "tui"
	LocaleSurfaceDesktop = "desktop"
)

// LocaleSurfaces mirrors SURFACES order.
var LocaleSurfaces = []string{LocaleSurfaceCore, LocaleSurfaceTUI, LocaleSurfaceDesktop}

// NormalizeLanguageID is official normalize_language_id (any → string).
func NormalizeLanguageID(value any) string {
	s, ok := value.(string)
	if !ok {
		return ""
	}
	return normalizeLanguageID(s)
}

// IsLanguageID is official is_language_id over any.
func IsLanguageID(value any) bool {
	return isLanguageID(NormalizeLanguageID(value))
}

// AdmitRegisterLocale validates lang/surface without loading/registering packs.
func AdmitRegisterLocale(pluginName string, lang any, surface string) (langID string, ok bool, errText string) {
	langID = NormalizeLanguageID(lang)
	if !IsLanguageID(langID) {
		return langID, false, RefuseRegisterError(pluginName,
			fmt.Sprintf("locale with invalid language id %s (expected e.g. 'pl', 'pt-br')", auxKeyRepr(lang)))
	}
	if !surfaces[surface] {
		return langID, false, RefuseRegisterError(pluginName,
			fmt.Sprintf("locale %s for unknown surface %s (one of %s)",
				pyQuote(langID), pyQuote(surface), strings.Join(LocaleSurfaces, ", ")))
	}
	return langID, true, ""
}

// LocaleFileSkippedWarning is register_locale_dir's per-file skip typography.
// path must be a TESTONLY/fixture path; do not echo untrusted escapes.
func LocaleFileSkippedWarning(pluginName, path, errText string) string {
	return fmt.Sprintf("Plugin '%s' locale file %s skipped: %s", pluginName, path, errText)
}

// RedactionPatternRegistrationFailedWarning is register_redaction_patterns failure typography.
func RedactionPatternRegistrationFailedWarning(pluginName, errText string) string {
	return fmt.Sprintf("Plugin '%s' redaction pattern registration failed: %s", pluginName, errText)
}

// ContextReferenceRegistrationFailedWarning is register_context_reference failure typography.
func ContextReferenceRegistrationFailedWarning(pluginName, errText string) string {
	return fmt.Sprintf("Plugin '%s' context reference registration failed: %s", pluginName, errText)
}

// DashboardAuthRegistrationFailedWarning is dashboard-auth register failure typography.
func DashboardAuthRegistrationFailedWarning(pluginName string, providerName any, errText string) string {
	return fmt.Sprintf("Plugin '%s' failed to register dashboard-auth provider %s: %s",
		pluginName, auxKeyRepr(providerName), errText)
}
