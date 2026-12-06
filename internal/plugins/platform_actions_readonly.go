package plugins

import (
	"fmt"
	"strings"
)

// ActionsContractVersion is official ACTIONS_CONTRACT_VERSION.
const ActionsContractVersion = 1

// PlatformActionsCapabilityID is official CAPABILITY_ID.
const PlatformActionsCapabilityID = "gateway.platform_actions"

// PlatformActionErr builds {"ok": false, "error": code, optional detail}.
func PlatformActionErr(code, detail string) map[string]any {
	out := map[string]any{"ok": false, "error": code}
	if detail != "" {
		out["detail"] = detail
	}
	return out
}

// PlatformActionOK builds {"ok": true, ...fields}.
func PlatformActionOK(fields map[string]any) map[string]any {
	out := map[string]any{"ok": true}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

// PlatformActionsCapabilityNotGrantedDetail is _gate's capability_not_granted detail.
func PlatformActionsCapabilityNotGrantedDetail(pluginID string) string {
	return fmt.Sprintf(
		"plugin %s lacks the %s capability (grant via consent flow or plugins.entries.%s.allow_platform_actions)",
		pyQuote(pluginID), pyQuote(PlatformActionsCapabilityID), pluginID)
}

// PlatformActionsCapabilityNotGrantedErr is the structured capability refusal.
func PlatformActionsCapabilityNotGrantedErr(pluginID string) map[string]any {
	return PlatformActionErr("capability_not_granted", PlatformActionsCapabilityNotGrantedDetail(pluginID))
}

// PlatformActionsInvalidArgumentErr is _gate's invalid_argument for empty required fields.
func PlatformActionsInvalidArgumentErr(field string) map[string]any {
	return PlatformActionErr("invalid_argument", field+" must be a non-empty string")
}

// PlatformActionsUnsupportedErr is unsupported_platform_action typography.
func PlatformActionsUnsupportedErr(verb, platform string) map[string]any {
	return PlatformActionErr("unsupported_platform_action",
		fmt.Sprintf("%s is not implemented for %s", verb, platform))
}

// PlatformActionsGatewayUnavailableErr is gateway_unavailable with detail.
func PlatformActionsGatewayUnavailableErr() map[string]any {
	return PlatformActionErr("gateway_unavailable", "no gateway runner is active in this process")
}

// PlatformActionsUnknownPlatformErr is unknown_platform typography.
func PlatformActionsUnknownPlatformErr(platform string) map[string]any {
	return PlatformActionErr("unknown_platform",
		fmt.Sprintf("unknown platform %s", pyQuote(platform)))
}

// PlatformActionsAdapterNotRegisteredErr is adapter_not_registered typography.
func PlatformActionsAdapterNotRegisteredErr(platform string) map[string]any {
	return PlatformActionErr("adapter_not_registered",
		fmt.Sprintf("no %s adapter is registered", platform))
}

// PlatformActionsAdapterDisconnectedErr is adapter_disconnected typography.
func PlatformActionsAdapterDisconnectedErr(platform string) map[string]any {
	return PlatformActionErr("adapter_disconnected",
		fmt.Sprintf("the %s adapter is not connected", platform))
}

// PlatformActionRequiredArgs lists the required string kwargs for a verb (fixture).
func PlatformActionRequiredArgs(verb string) []string {
	switch verb {
	case "add_reaction":
		return []string{"chat_id", "message_id", "emoji"}
	case "set_thread_title":
		return []string{"chat_id", "thread_id", "title"}
	default:
		return nil
	}
}

// PlatformActionsKnownPlatforms is the fixture set of Platform enum values used
// by the gate (telegram/discord for v1 verbs). Unknown names fail closed.
func PlatformActionsKnownPlatforms() []string {
	return []string{"telegram", "discord"}
}

// PlatformActionsSupportedPlatforms lists v1 platforms per verb.
func PlatformActionsSupportedPlatforms(verb string) []string {
	switch verb {
	case "add_reaction", "set_thread_title":
		return []string{"telegram", "discord"}
	default:
		return nil
	}
}

// PlanPlatformActionsGate mirrors PlatformActions._gate over fixtures:
// capability → required non-empty strings. Does not resolve adapters / gateway.
// Returns nil error map when the gate would proceed to adapter resolve.
func PlanPlatformActionsGate(pluginID string, capabilityGranted bool, required map[string]string) map[string]any {
	if !capabilityGranted {
		return PlatformActionsCapabilityNotGrantedErr(pluginID)
	}
	for name, value := range required {
		if strings.TrimSpace(value) == "" {
			return PlatformActionsInvalidArgumentErr(name)
		}
	}
	return nil
}

// PlanPlatformActionsVerb selects gate → resolve-shaped refuses without calling
// adapters. Fixture flags stand in for gateway/adapter state.
func PlanPlatformActionsVerb(
	pluginID, verb, platform string,
	capabilityGranted bool,
	required map[string]string,
	gatewayAvailable, adapterRegistered, adapterConnected bool,
) map[string]any {
	if err := PlanPlatformActionsGate(pluginID, capabilityGranted, required); err != nil {
		return err
	}
	if !gatewayAvailable {
		return PlatformActionsGatewayUnavailableErr()
	}
	plat := strings.ToLower(strings.TrimSpace(platform))
	known := false
	for _, p := range PlatformActionsKnownPlatforms() {
		if p == plat {
			known = true
			break
		}
	}
	if !known {
		return PlatformActionsUnknownPlatformErr(platform)
	}
	if !adapterRegistered {
		return PlatformActionsAdapterNotRegisteredErr(plat)
	}
	if !adapterConnected {
		return PlatformActionsAdapterDisconnectedErr(plat)
	}
	supported := false
	for _, p := range PlatformActionsSupportedPlatforms(verb) {
		if p == plat {
			supported = true
			break
		}
	}
	if !supported {
		return PlatformActionsUnsupportedErr(verb, platform)
	}
	// Would dispatch — success-shaped placeholder without invoking.
	return PlatformActionOK(map[string]any{"action": verb, "would_dispatch": true})
}

// PlatformActionAuditLine is _audit's info typography (no I/O).
func PlatformActionAuditLine(pluginID, verb, platform string, ok bool, errCode string) string {
	extra := ""
	if !ok && errCode != "" {
		extra = " error=" + errCode
	}
	return fmt.Sprintf("platform_action plugin=%s verb=%s platform=%s ok=%v%s",
		pluginID, verb, platform, ok, extra)
}

// PlatformActionsActionFailedErr is action_failed typography (detail clipped to 512).
func PlatformActionsActionFailedErr(detail string) map[string]any {
	if len(detail) > 512 {
		detail = detail[:512]
	}
	return PlatformActionErr("action_failed", detail)
}

// PlatformActionsProfileUnresolvedErr is adapter_not_registered when profile resolve fails.
func PlatformActionsProfileUnresolvedErr(platform string) map[string]any {
	return PlatformActionErr("adapter_not_registered",
		fmt.Sprintf("no %s adapter is registered (active profile could not be resolved)", platform))
}

// PlatformActionsNotRoutedErr is adapter_not_registered when shared-bot routing refuses.
func PlatformActionsNotRoutedErr(platform, chatID, profileName string) map[string]any {
	return PlatformActionErr("adapter_not_registered",
		fmt.Sprintf("%s:%s is not routed to profile %s", platform, chatID, profileName))
}

// PlatformActionsDiscordClientUnavailableErr is discord client's adapter_disconnected.
func PlatformActionsDiscordClientUnavailableErr() map[string]any {
	return PlatformActionErr("adapter_disconnected", "discord client unavailable")
}

// PlatformActionsDiscordIDsMustBeNumericErr is discord invalid_argument for non-numeric ids.
func PlatformActionsDiscordIDsMustBeNumericErr() map[string]any {
	return PlatformActionErr("invalid_argument", "discord ids must be numeric")
}

// PlatformActionAuditFromResult builds the audit line from a result envelope (no I/O).
func PlatformActionAuditFromResult(pluginID, verb, platform string, result map[string]any) string {
	ok, _ := result["ok"].(bool)
	errCode := ""
	if !ok {
		if e, ok := result["error"].(string); ok {
			errCode = e
		}
	}
	return PlatformActionAuditLine(pluginID, verb, platform, ok, errCode)
}
