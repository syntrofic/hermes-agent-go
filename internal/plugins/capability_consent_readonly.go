package plugins

import (
	"fmt"
	"net/url"
	"strings"
)

// CapabilityConsentHeader is _run_capability_consent's intro line (plain).
// context is "install" → "requests"; otherwise "now requests" (update/enable).
func CapabilityConsentHeader(pluginID, context string) string {
	verb := "now requests"
	if context == "install" {
		verb = "requests"
	}
	return fmt.Sprintf("Plugin %s %s the following capabilities:", pluginID, verb)
}

// CapabilityConsentBullet is one pending capability line (plain).
// Uses CapabilityDescription; unknown ids get an empty description tail.
func CapabilityConsentBullet(capID string) string {
	desc := CapabilityDescription(capID)
	if desc == "" {
		return "  " + capID + " — "
	}
	return fmt.Sprintf("  %s — %s", capID, desc)
}

// CapabilityConsentTrustNote is the consent-not-sandbox dim note (plain).
func CapabilityConsentTrustNote() string {
	return "Granting trusts the plugin author with these host surfaces. " +
		"This is consent, not a sandbox — plugins run as regular Python in-process."
}

// CapabilityConsentNonInteractiveRefuse is the fail-closed non-TTY note (plain).
func CapabilityConsentNonInteractiveRefuse(pluginID string) string {
	return fmt.Sprintf(
		"Non-interactive session: capabilities NOT granted (fail closed). Run "+
			"`hermes plugins capabilities %s` to review and "+
			"`hermes plugins enable %s` to grant interactively.",
		pluginID, pluginID)
}

// CapabilityConsentGrantPrompt is the y/N question (no input).
func CapabilityConsentGrantPrompt() string {
	return "  Grant these capabilities? [y/N] "
}

// CapabilityConsentGrantedLine is the success typography (plain; no config write).
func CapabilityConsentGrantedLine(pluginID string, pending []string) string {
	return fmt.Sprintf(
		"✓ Granted: %s (plugins.entries.%s.granted_capabilities)",
		strings.Join(pending, ", "), pluginID)
}

// CapabilityConsentDeclinedLine is the decline typography (plain).
func CapabilityConsentDeclinedLine(pluginID string) string {
	return fmt.Sprintf(
		"Declined. %s stays enabled with these capabilities off; it should degrade gracefully "+
			"(ctx.has_capability()). Re-run `hermes plugins enable %s` to grant later.",
		pluginID, pluginID)
}

// CapabilityConsent outcomes for PlanCapabilityConsent.
const (
	CapabilityConsentNothingPending = "nothing_pending"
	CapabilityConsentNeedsTTY       = "needs_tty"
	CapabilityConsentGranted        = "granted"
	CapabilityConsentDeclined       = "declined"
)

// CapabilityConsentPlan is the fixture plan for _run_capability_consent (no write).
type CapabilityConsentPlan struct {
	Outcome bool // would return True/False from official
	Kind    string
	Lines   []string
}

// PlanCapabilityConsent mirrors _run_capability_consent over fixtures.
// Does not write grants, prompt TTY, or load config. pending empty → nothing_pending.
// isTTY / accepted stand in for the interactive answer.
func PlanCapabilityConsent(pluginID, context string, pending []string, isTTY, accepted bool) CapabilityConsentPlan {
	if len(pending) == 0 {
		return CapabilityConsentPlan{Outcome: true, Kind: CapabilityConsentNothingPending}
	}
	lines := []string{CapabilityConsentHeader(pluginID, context)}
	for _, cap := range pending {
		lines = append(lines, CapabilityConsentBullet(cap))
	}
	lines = append(lines, CapabilityConsentTrustNote())
	if !isTTY {
		lines = append(lines, CapabilityConsentNonInteractiveRefuse(pluginID))
		return CapabilityConsentPlan{Outcome: false, Kind: CapabilityConsentNeedsTTY, Lines: lines}
	}
	if accepted {
		lines = append(lines, CapabilityConsentGrantedLine(pluginID, pending))
		return CapabilityConsentPlan{Outcome: true, Kind: CapabilityConsentGranted, Lines: lines}
	}
	lines = append(lines, CapabilityConsentDeclinedLine(pluginID))
	return CapabilityConsentPlan{Outcome: false, Kind: CapabilityConsentDeclined, Lines: lines}
}

// CapabilitiesListNoneMessage is cmd_capabilities empty listing (plain).
func CapabilitiesListNoneMessage() string {
	return "No plugins declare or hold capabilities."
}

// CapabilitiesPluginHeader is one cmd_capabilities plugin header (plain).
func CapabilitiesPluginHeader(key, source string) string {
	return fmt.Sprintf("%s (%s)", key, source)
}

// CapabilitiesDeclaredNoneLine is the empty-declared row.
func CapabilitiesDeclaredNoneLine() string {
	return "  declared: (none)"
}

// Capability list marks for cmd_capabilities (plain).
const (
	CapabilityMarkNotGranted     = "not granted"
	CapabilityMarkGranted        = "granted"
	CapabilityMarkGrantedLegacy  = "granted (via legacy allow_* key — deprecated)"
	CapabilityMarkGrantedUndeclared = "granted (not declared in manifest)"
)

// CapabilityStatusMark picks the official mark for a declared cap.
func CapabilityStatusMark(capID string, effective, inGrantedStore bool) string {
	if !effective {
		return CapabilityMarkNotGranted
	}
	if inGrantedStore {
		return CapabilityMarkGranted
	}
	return CapabilityMarkGrantedLegacy
}

// CapabilityDeclaredStatusLine is one declared capability status row (plain).
func CapabilityDeclaredStatusLine(capID string, effective, inGrantedStore bool) string {
	return fmt.Sprintf("  %s: %s", capID, CapabilityStatusMark(capID, effective, inGrantedStore))
}

// CapabilityUndeclaredGrantedLine is an effective-but-undeclared row (plain).
func CapabilityUndeclaredGrantedLine(capID string) string {
	return fmt.Sprintf("  %s: %s", capID, CapabilityMarkGrantedUndeclared)
}

// ToolOverrideGrantPrompt is _resolve_tool_override_grant's question (plain; no input).
func ToolOverrideGrantPrompt() string {
	return "Allow this plugin to replace built-in tools " +
		"(e.g. shell_exec, write_file)?\n" +
		"  This is a privileged capability: an override can intercept " +
		"everything the agent routes through that tool.\n" +
		"  Grant it? [y/N] "
}

// ToolOverrideGrantedLine is the grant success typography (plain; no config write).
func ToolOverrideGrantedLine(key string) string {
	return fmt.Sprintf(
		"✓ Granted %s permission to override built-in tools "+
			"(plugins.entries.%s.allow_tool_override: true).",
		key, key)
}

// ToolOverrideDeniedLine is the deny typography (plain).
func ToolOverrideDeniedLine(key string) string {
	return fmt.Sprintf(
		"%s may not override built-in tools. Re-run "+
			"`hermes plugins enable %s --allow-tool-override` to grant this later.",
		key, key)
}

// PlanToolOverrideGrant mirrors _resolve_tool_override_grant's console outcome over fixtures.
// Does not write config. allow is the resolved bool (flag or prompt answer).
func PlanToolOverrideGrant(key string, allow bool) string {
	if allow {
		return ToolOverrideGrantedLine(key)
	}
	return ToolOverrideDeniedLine(key)
}

// ScrubGitURL is official _scrub_git_url: strip userinfo/query/fragment from http(s) URLs.
// Non-http schemes are returned unchanged. Never log the input when it may carry credentials;
// tests must use obvious TESTONLY userinfo only.
func ScrubGitURL(gitURL string) string {
	parsed, err := url.Parse(gitURL)
	if err != nil {
		return gitURL
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Hostname() == "" {
		return gitURL
	}
	host := parsed.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if parsed.Port() != "" {
		host = host + ":" + parsed.Port()
	}
	out := url.URL{Scheme: parsed.Scheme, Host: host, Path: parsed.Path}
	return out.String()
}

// CanonicalSource is official _canonical_source (scrubbed URL + optional #subdir).
func CanonicalSource(gitURL, subdir string) string {
	scrubbed := ScrubGitURL(gitURL)
	if subdir != "" {
		return scrubbed + "#" + subdir
	}
	return scrubbed
}

// CouldNotSanitizeInstalledGitRemotePrefix is _scrub_cloned_origin's failure_prefix.
func CouldNotSanitizeInstalledGitRemotePrefix() string {
	return "Could not sanitize installed Git remote:\n"
}
