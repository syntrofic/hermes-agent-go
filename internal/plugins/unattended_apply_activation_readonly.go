package plugins

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// GatewayTransformHooks is official _GATEWAY_TRANSFORM_HOOKS.
var GatewayTransformHooks = map[string]struct{}{
	"transform_llm_output":      {},
	"transform_tool_result":     {},
	"transform_terminal_output": {},
	"pre_gateway_dispatch":      {},
	"gateway_platform_event":    {},
	"pre_command":               {},
}

// IsGatewayTransformHook reports whether a hook name is a live gateway transform.
func IsGatewayTransformHook(name string) bool {
	_, ok := GatewayTransformHooks[name]
	return ok
}

// ScanFindingFixture is one scan finding for ScanBlockedResult (TESTONLY fields only).
// Callers/tests must assert pattern_id (and optional category/file/line) — never echo
// description/snippet bodies in reports.
type ScanFindingFixture struct {
	PatternID   string
	Severity    string
	Category    string
	File        string
	Line        int
	Description string
}

// ScanBlockedResult is official scan_blocked_result over fixtures (no scan re-run).
// errorText is str(exc); verdict defaults to "dangerous" when empty.
func ScanBlockedResult(errorText, verdict string, findings []ScanFindingFixture) map[string]any {
	if verdict == "" {
		verdict = "dangerous"
	}
	outFindings := make([]map[string]any, 0, len(findings))
	for _, f := range findings {
		outFindings = append(outFindings, map[string]any{
			"pattern_id":  f.PatternID,
			"severity":    f.Severity,
			"category":    f.Category,
			"file":        f.File,
			"line":        f.Line,
			"description": f.Description,
		})
	}
	return map[string]any{
		"ok":            false,
		"error":         errorText,
		"scan_blocked":  true,
		"scan_verdict":  verdict,
		"scan_findings": outFindings,
	}
}

// ConsentRequiredResult is dashboard_update_user_plugin's widened-pin refuse shape.
func ConsentRequiredResult(errorText, name, sha string, delta map[string][]string) map[string]any {
	out := map[string]any{
		"ok":               false,
		"consent_required": true,
		"error":            errorText,
		"name":             name,
		"sha":              sha,
	}
	if delta != nil {
		out["delta"] = delta
	}
	return out
}

// UnattendedApplyRow is one _apply_one result row.
type UnattendedApplyRow struct {
	Name   string
	Status string // updated / current / failed / needs_review / held
	Detail string
}

// MapUnattendedApplyResult mirrors _apply_one over a dashboard_update response fixture.
// Does not call update, load_and_go_live, or write. exceptionType+exceptionMsg stand in
// for the outer Exception catch when response is nil and exceptionType is set.
func MapUnattendedApplyResult(name string, res map[string]any, exceptionType, exceptionMsg string) UnattendedApplyRow {
	if exceptionType != "" {
		detail := exceptionType + ": " + exceptionMsg
		return UnattendedApplyRow{Name: name, Status: "failed", Detail: detail}
	}
	if res == nil {
		return UnattendedApplyRow{Name: name, Status: "failed", Detail: ""}
	}
	if held, _ := res["held"].(bool); held {
		return UnattendedApplyRow{
			Name: name, Status: "held", Detail: stringOrEmpty(res["error"]),
		}
	}
	consent, _ := res["consent_required"].(bool)
	blocked, _ := res["scan_blocked"].(bool)
	if consent || blocked {
		return UnattendedApplyRow{
			Name: name, Status: "needs_review", Detail: stringOrEmpty(res["error"]),
		}
	}
	ok, _ := res["ok"].(bool)
	if !ok {
		return UnattendedApplyRow{
			Name: name, Status: "failed", Detail: stringOrEmpty(res["error"]),
		}
	}
	status := "updated"
	if unchanged, _ := res["unchanged"].(bool); unchanged {
		status = "current"
	}
	outName := stringOrEmpty(res["name"])
	if outName == "" {
		outName = name
	}
	return UnattendedApplyRow{Name: outName, Status: status, Detail: ""}
}

func stringOrEmpty(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// PluginNoLongerInstalledError is apply_unattended's missing-dir refuse.
func PluginNoLongerInstalledError(name string) string {
	return fmt.Sprintf("Plugin '%s' is no longer installed.", name)
}

// ManagedAutoUpdateRefuse is set_auto_update's managed-install refuse (no write).
func ManagedAutoUpdateRefuse() string {
	return "This Hermes install's configuration is managed by a package manager; set plugins.auto_apply there."
}

// OwnershipRegFixture is one ownership-ledger registration for summary building.
type OwnershipRegFixture struct {
	Kind   string
	Key    string
	Active bool
}

// ActivationSummaryInput is the fixture input for BuildPluginActivationSummary.
type ActivationSummaryInput struct {
	PluginKey          string
	ManifestName       string
	ManifestKind       string // e.g. model-provider
	Regs               []OwnershipRegFixture
	ToolsRegistered    []string
	ProvidesTools      []string
	PlatformCallbacks  []string // platforms with a matching factory (already filtered)
	PortableMCPOwned   []string // servers owned by this plugin_key
	LoadError          string   // provider load error fixture
	MissingDeps        []string
}

// BuildPluginActivationSummary mirrors plugin_activation_summary over fixtures.
// No live manager, no import probe, no register write.
func BuildPluginActivationSummary(in ActivationSummaryInput) map[string]any {
	name := in.ManifestName
	if name == "" {
		name = in.PluginKey
	}
	kinds := map[string][]string{}
	for _, r := range in.Regs {
		if !r.Active {
			continue
		}
		kinds[r.Kind] = append(kinds[r.Kind], r.Key)
	}
	now := map[string]any{}
	if cmds := kinds["command"]; len(cmds) > 0 {
		now["gateway_commands"] = sortedCopy(cmds)
	}
	hooks := uniqueStrings(kinds["hook"])
	var transforms, otherHooks []string
	for _, h := range hooks {
		if IsGatewayTransformHook(h) {
			transforms = append(transforms, h)
		} else {
			otherHooks = append(otherHooks, h)
		}
	}
	if len(transforms) > 0 {
		sort.Strings(transforms)
		now["gateway_transforms"] = transforms
	}
	if len(otherHooks) > 0 {
		sort.Strings(otherHooks)
		now["hooks"] = otherHooks
	}
	callbacks := append([]string{}, in.PlatformCallbacks...)
	for _, a := range kinds["slack_action_handler"] {
		callbacks = append(callbacks, "slack:"+a)
	}
	if len(callbacks) > 0 {
		sort.Strings(callbacks)
		now["callbacks"] = callbacks
	}
	if locs := kinds["locale"]; len(locs) > 0 {
		now["locales"] = sortedCopy(locs)
	}
	if in.ManifestKind == "model-provider" {
		if in.LoadError != "" {
			// load_error set below; no provider in activated_now
		} else {
			now["provider"] = []string{name}
		}
	}
	deferred := map[string]any{}
	toolSet := map[string]struct{}{}
	for _, t := range kinds["tool"] {
		toolSet[t] = struct{}{}
	}
	for _, t := range in.ToolsRegistered {
		toolSet[t] = struct{}{}
	}
	for _, t := range in.ProvidesTools {
		toolSet[t] = struct{}{}
	}
	if len(toolSet) > 0 {
		deferred["tools"] = sortedStringSet(toolSet)
	}
	if secs := kinds["system_prompt_section"]; len(secs) > 0 {
		deferred["prompt"] = sortedCopy(secs)
	}
	mcpSet := map[string]struct{}{}
	for _, s := range kinds["portable_mcp"] {
		mcpSet[s] = struct{}{}
	}
	for _, s := range in.PortableMCPOwned {
		mcpSet[s] = struct{}{}
	}
	if len(mcpSet) > 0 {
		deferred["mcp_servers"] = sortedStringSet(mcpSet)
	}
	summary := map[string]any{
		"name":          name,
		"key":           in.PluginKey,
		"activated_now": now,
		"deferred":      deferred,
	}
	if in.LoadError != "" {
		summary["load_error"] = in.LoadError
	}
	if len(in.MissingDeps) > 0 {
		summary["missing_dependencies"] = append([]string{}, in.MissingDeps...)
	}
	return summary
}

// FindActivation is official find_activation over a fixture summary list.
func FindActivation(summaries []map[string]any, name string) map[string]any {
	for _, entry := range summaries {
		key, _ := entry["key"].(string)
		leaf := key
		if i := strings.LastIndex(key, "/"); i >= 0 {
			leaf = key[i+1:]
		}
		entryName, _ := entry["name"].(string)
		if name == entryName || name == key || name == leaf {
			return entry
		}
	}
	return nil
}

// DependencyBlockedSummary builds one dependency_blocked_summaries entry (fixture).
func DependencyBlockedSummary(name, key string, missing []string) map[string]any {
	return map[string]any{
		"name":                 name,
		"key":                  key,
		"activated_now":        map[string]any{},
		"deferred":             map[string]any{},
		"missing_dependencies": append([]string{}, missing...),
	}
}

// ActivationKeyLeaf is the bare leaf of a plugin key (for find_activation matching).
func ActivationKeyLeaf(key string) string {
	return path.Base(strings.ReplaceAll(key, `\`, "/"))
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func sortedStringSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
