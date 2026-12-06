package plugins

import (
	"fmt"
	"strings"
)

// MCPServerLiveFixture is one mcp_servers entry for live_now (no connect).
type MCPServerLiveFixture struct {
	Name      string
	Connected bool
	Tools     []string // tool names when connected; unused when not
	Error     string   // when not connected
}

// SkillLiveFixture is one skills entry for live_now.
type SkillLiveFixture struct {
	Name string
}

// PlanGoLiveAttach mirrors _go_live's post-discovery attach step over fixtures:
// sets live_now from provided MCP/skills fixtures and strips mcp_servers from deferred.
// Does not discover, connect MCP, refresh sessions, or write.
func PlanGoLiveAttach(activation map[string]any, servers []MCPServerLiveFixture, skills []SkillLiveFixture) map[string]any {
	if activation == nil {
		return nil
	}
	out := copyStringAnyMap(activation)
	liveServers := make([]any, 0, len(servers))
	for _, s := range servers {
		entry := map[string]any{"name": s.Name, "connected": s.Connected}
		if s.Connected {
			tools := make([]any, len(s.Tools))
			for i, t := range s.Tools {
				tools[i] = t
			}
			entry["tools"] = tools
		} else {
			entry["error"] = s.Error
		}
		liveServers = append(liveServers, entry)
	}
	liveSkills := make([]any, 0, len(skills))
	for _, sk := range skills {
		liveSkills = append(liveSkills, map[string]any{"name": sk.Name})
	}
	out["live_now"] = map[string]any{
		"mcp_servers": liveServers,
		"skills":      liveSkills,
	}
	deferred, _ := out["deferred"].(map[string]any)
	if deferred != nil {
		clean := copyStringAnyMap(deferred)
		delete(clean, "mcp_servers")
		out["deferred"] = clean
	}
	return out
}

// GoLiveOutcome is the fixture shape for go_live_outcome without discovery.
type GoLiveOutcome struct {
	Activation map[string]any // may be blocked summary or nil
	Failed     bool
}

// PlanGoLiveOutcome mirrors go_live_outcome decision over fixtures.
// discoveryRaised → (nil, true); activation non-nil → attach+not failed;
// else return blocked (may be nil) and failed flag. No MCP connect / no discover.
func PlanGoLiveOutcome(
	discoveryRaised bool,
	activation map[string]any,
	blocked map[string]any,
	loadFailed bool,
	servers []MCPServerLiveFixture,
	skills []SkillLiveFixture,
) GoLiveOutcome {
	if discoveryRaised {
		return GoLiveOutcome{Activation: nil, Failed: true}
	}
	if activation != nil {
		return GoLiveOutcome{
			Activation: PlanGoLiveAttach(activation, servers, skills),
			Failed:     false,
		}
	}
	return GoLiveOutcome{Activation: blocked, Failed: loadFailed}
}

// ActivatePluginNowResult builds activate_plugin_now's return shape over fixtures.
// No load_and_go_live / no gateway nudge / no HTTP.
func ActivatePluginNowResult(
	gatewayReloaded bool,
	activation map[string]any,
	restartRequired bool,
	backendError string,
) map[string]any {
	out := map[string]any{
		"gateway_reloaded":  gatewayReloaded,
		"activation":        activation,
		"restart_required":  restartRequired,
	}
	if backendError != "" {
		out["backend_error"] = backendError
	}
	return out
}

// MergeActivateGaps applies activate_plugin_now's missing_dependencies / missing_in
// merge over fixture gateway+backend activation maps (no probes).
func MergeActivateGaps(activation, gatewayActivation map[string]any, gatewayMissing, backendMissing []string) map[string]any {
	base := activation
	if base == nil {
		base = gatewayActivation
	}
	if base == nil {
		base = map[string]any{"name": "", "key": ""}
	}
	out := copyStringAnyMap(base)
	var missingIn []string
	seen := map[string]struct{}{}
	var missing []string
	add := func(src string, deps []string) {
		for _, d := range deps {
			if _, ok := seen[d]; ok {
				continue
			}
			seen[d] = struct{}{}
			missing = append(missing, d)
		}
		if len(deps) > 0 {
			missingIn = append(missingIn, src)
		}
	}
	add("gateway", gatewayMissing)
	add("backend", backendMissing)
	if len(missing) > 0 {
		out["missing_dependencies"] = missing
		out["missing_in"] = missingIn
	}
	return out
}

// ApplyGatewayLoadErrorOntoActivation mirrors activate_plugin_now when the gateway
// summary carries load_error: drop provider from activated_now (no live load).
func ApplyGatewayLoadErrorOntoActivation(activation, gatewayActivation map[string]any) map[string]any {
	if gatewayActivation == nil {
		return activation
	}
	ge, _ := gatewayActivation["load_error"].(string)
	if ge == "" {
		return activation
	}
	base := activation
	if base == nil {
		base = gatewayActivation
	}
	out := copyStringAnyMap(base)
	now, _ := out["activated_now"].(map[string]any)
	if now != nil {
		clean := copyStringAnyMap(now)
		delete(clean, "provider")
		out["activated_now"] = clean
	}
	out["load_error"] = ge
	return out
}

// DashboardUpdateNotFoundError is dashboard_update_user_plugin's missing-dir refuse.
// pluginsDir is a TESTONLY path fixture (not echoed from real homes in reports).
func DashboardUpdateNotFoundError(name, pluginsDir string) string {
	return fmt.Sprintf("Plugin '%s' was not found under %s.", name, pluginsDir)
}

// DashboardUpdateNotFoundResult is the structured not-found response.
func DashboardUpdateNotFoundResult(name, pluginsDir string) map[string]any {
	return map[string]any{
		"ok":    false,
		"error": DashboardUpdateNotFoundError(name, pluginsDir),
	}
}

// DashboardUpdateHeldResult is the held-with-ref response shape.
func DashboardUpdateHeldResult(name, errorText string) map[string]any {
	return map[string]any{
		"ok":    false,
		"held":  true,
		"error": errorText,
		"name":  name,
	}
}

// DashboardUpdatePinnedRefuse is _dashboard_update_locked's pinned refuse (git path).
// Slightly different wording from PluginsUpdatePinnedRefuse (CLI update_one).
func DashboardUpdatePinnedRefuse(name, revision, source string) string {
	if source == "" {
		source = "<source>"
	}
	return fmt.Sprintf(
		"Plugin '%s' is pinned to %s; run `hermes plugins install %s --force --ref <40-character commit SHA>` to move it.",
		name, revision, source)
}

// DashboardUpdateNotGitRefuse is _dashboard_update_locked's non-git refuse.
func DashboardUpdateNotGitRefuse(name string) string {
	return fmt.Sprintf("Plugin '%s' is not a git checkout; cannot pull updates.", name)
}

// DashboardUpdateCatalogOK is the success shape after a catalog re-pin (no write).
func DashboardUpdateCatalogOK(installedName, sha string, unchanged bool, deps, warnings []string, activated map[string]any) map[string]any {
	out := map[string]any{
		"ok":                  true,
		"name":                installedName,
		"sha":                 sha,
		"unchanged":           unchanged,
		"python_dependencies": append([]string{}, deps...),
		"warnings":            append([]string{}, warnings...),
	}
	for k, v := range activated {
		out[k] = v
	}
	return out
}

// DashboardUpdateGitOK is the success shape after a git pull path (no pull).
func DashboardUpdateGitOK(name, output string, unchanged bool, activated map[string]any) map[string]any {
	out := map[string]any{
		"ok":        true,
		"name":      name,
		"output":    output,
		"unchanged": unchanged,
	}
	for k, v := range activated {
		out[k] = v
	}
	return out
}

// DashboardUpdateAlreadyUpToDate reports whether pull output means unchanged.
func DashboardUpdateAlreadyUpToDate(pullOutput string) bool {
	return containsAlreadyUpToDate(pullOutput)
}

func containsAlreadyUpToDate(msg string) bool {
	return strings.Contains(msg, "Already up to date")
}

// ServeBackendActivationFailed is notify_serve_backend's fail-closed shape.
// errorText must be a safe code like "HTTP 503" or "TimeoutError" — never a body.
func ServeBackendActivationFailed(errorText string) map[string]any {
	return map[string]any{"ok": false, "error": errorText}
}

// InvalidBackendActivationResponse is the typed failure when the backend body is not a dict.
func InvalidBackendActivationResponse() string {
	return "Invalid backend activation response"
}

func copyStringAnyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
