package plugins

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const (
	agentPluginSchemaV1 = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	agentMCPSchemaV1    = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"
	hermesExtensionKey  = "com.nousresearch.hermes"
)

var serverDeclarationKeys = map[string]bool{
	"app": true, "requires": true, "liveness": true, "trust": true,
	"timeout": true, "costs": true, "spend_limit": true, "cost_unit": true,
}

var serverPolicyKeys = map[string]bool{
	"trust": true, "timeout": true, "costs": true, "spend_limit": true, "cost_unit": true,
}

// portableMCPError is official AgentPluginError (fatal portable admission).
type portableMCPError struct{ msg string }

func (e *portableMCPError) Error() string { return e.msg }

func portableFail(msg string) error { return &portableMCPError{msg: msg} }

func hermesExtension(manifest map[string]any) map[string]any {
	ext, _ := manifest["extensions"].(map[string]any)
	if ext == nil {
		return map[string]any{}
	}
	hermes, _ := ext[hermesExtensionKey].(map[string]any)
	if hermes == nil {
		return map[string]any{}
	}
	return hermes
}

func hermesServers(manifest map[string]any) (map[string]any, error) {
	raw := hermesExtension(manifest)["servers"]
	if raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, portableFail(fmt.Sprintf("extension '%s'.servers must be an object", hermesExtensionKey))
	}
	return m, nil
}

func readMCPServerNames(pluginDir string) (map[string]bool, []string, error) {
	names := map[string]bool{}
	var diags []string
	path := filepath.Join(pluginDir, "mcp.json")
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return names, diags, nil
		}
		return names, diags, nil
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		diags = append(diags, "mcp: mcp.json must be a regular in-root file")
		return names, diags, nil
	}
	if !underDir(pluginDir, path) {
		diags = append(diags, "mcp: mcp.json must be a regular in-root file")
		return names, diags, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		diags = append(diags, "mcp: mcp.json is not valid readable JSON: "+err.Error())
		return names, diags, nil
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		diags = append(diags, "mcp: mcp.json is not valid readable JSON: "+err.Error())
		return names, diags, nil
	}
	if len(cfg) != 2 || cfg["$schema"] == nil || cfg["mcpServers"] == nil {
		diags = append(diags, "mcp: mcp.json has an invalid top-level shape")
		return names, diags, nil
	}
	if asString(cfg["$schema"]) != agentMCPSchemaV1 {
		diags = append(diags, "mcp: mcp.json declares an unsupported schema")
		return names, diags, nil
	}
	servers, ok := cfg["mcpServers"].(map[string]any)
	if !ok {
		diags = append(diags, "mcp: mcpServers must be an object")
		return names, diags, nil
	}
	for name, raw := range servers {
		if name == "" {
			diags = append(diags, "mcp:"+name+": invalid server entry")
			continue
		}
		srv, ok := raw.(map[string]any)
		if !ok {
			diags = append(diags, "mcp:"+name+": invalid server entry")
			continue
		}
		typ := asString(srv["type"])
		switch typ {
		case "stdio":
			if err := validateStdioShape(pluginDir, srv); err != nil {
				diags = append(diags, "mcp:"+name+": "+err.Error())
				continue
			}
			// Read-only: admit without PLUGIN_DATA mkdir / path expansion side effects.
			names[name] = true
		case "streamable-http":
			// Full remote URL/header translate leftover; type alone admits for orphan/trust.
			names[name] = true
		case "sse":
			diags = append(diags, "mcp:"+name+": portable sse transport is not supported")
		default:
			diags = append(diags, "mcp:"+name+": unknown MCP server type")
		}
	}
	return names, diags, nil
}

func costNumber(v any, where string) (float64, error) {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return 0, fmt.Errorf("%s must be a non-negative number, not %v", where, v)
		}
		return n, nil
	case int:
		if n < 0 {
			return 0, fmt.Errorf("%s must be a non-negative number, not %v", where, v)
		}
		return float64(n), nil
	case json.Number:
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return 0, fmt.Errorf("%s must be a non-negative number, not %v", where, v)
		}
		return f, nil
	case bool:
		return 0, fmt.Errorf("%s must be a non-negative number, not %v", where, v)
	default:
		return 0, fmt.Errorf("%s must be a non-negative number, not %v", where, v)
	}
}

func parseToolCost(v any, where string) (low, high float64, err error) {
	if m, ok := v.(map[string]any); ok {
		if _, has := m["credits"]; !has {
			return 0, 0, fmt.Errorf("%s must be a number, [min, max], or {\"credits\": ..., \"note\": \"...\"}", where)
		}
		for k := range m {
			if k != "credits" && k != "note" {
				return 0, 0, fmt.Errorf("%s must be a number, [min, max], or {\"credits\": ..., \"note\": \"...\"}", where)
			}
		}
		if note, ok := m["note"]; ok {
			if _, ok := note.(string); !ok {
				return 0, 0, fmt.Errorf("%s note must be a string", where)
			}
		}
		v = m["credits"]
	}
	if arr, ok := v.([]any); ok {
		if len(arr) != 2 {
			return 0, 0, fmt.Errorf("%s range must be [min, max]", where)
		}
		low, err = costNumber(arr[0], where)
		if err != nil {
			return 0, 0, err
		}
		high, err = costNumber(arr[1], where)
		if err != nil {
			return 0, 0, err
		}
		if low > high {
			return 0, 0, fmt.Errorf("%s range must be [min, max] with min <= max", where)
		}
		return low, high, nil
	}
	amount, err := costNumber(v, where)
	if err != nil {
		return 0, 0, err
	}
	return amount, amount, nil
}

// parseCostPolicyLite is official tools.mcp.costs.parse_cost_policy (validate-only).
// Returns costed tool count and spend limit (0 = none). ok=false when no positive costs.
func parseCostPolicyLite(costs, spendLimit, costUnit any, where string) (nTools int, limit float64, unit string, err error) {
	if costs != nil {
		m, ok := costs.(map[string]any)
		if !ok {
			return 0, 0, "", fmt.Errorf("%s costs must be an object mapping MCP tool names to costs", where)
		}
		for tool, val := range m {
			if strings.TrimSpace(tool) == "" {
				return 0, 0, "", fmt.Errorf("%s costs keys must be non-empty MCP tool names", where)
			}
			_, high, e := parseToolCost(val, fmt.Sprintf("%s cost of '%s'", where, tool))
			if e != nil {
				return 0, 0, "", e
			}
			if high > 0 {
				nTools++
			}
		}
	}
	limit = 0
	if spendLimit != nil {
		limit, err = costNumber(spendLimit, where+" spend_limit")
		if err != nil {
			return 0, 0, "", err
		}
	}
	unit = "credits"
	if costUnit != nil {
		s, ok := costUnit.(string)
		if !ok || strings.TrimSpace(s) == "" || len(s) > 32 {
			return 0, 0, "", fmt.Errorf("%s cost_unit must be a short non-empty label, not %v", where, costUnit)
		}
		unit = strings.TrimSpace(s)
	}
	if nTools == 0 {
		return 0, limit, unit, nil
	}
	return nTools, limit, unit, nil
}

func osFamily() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	default:
		return "linux"
	}
}

func requiresApp(raw map[string]any) bool {
	req, _ := raw["requires"].(map[string]any)
	if req == nil {
		return false
	}
	switch v := req["app"].(type) {
	case bool:
		return v
	default:
		return false
	}
}

func refineAvailability(raw map[string]any) string {
	if !requiresApp(raw) {
		return "no_requirements"
	}
	app, _ := raw["app"].(map[string]any)
	if app == nil {
		return "unsupported_os"
	}
	def, _ := app[osFamily()].(map[string]any)
	if def == nil {
		return "unsupported_os"
	}
	loc := asString(def["location"])
	if loc == "" {
		return "missing_app"
	}
	st, err := os.Lstat(loc)
	if err != nil {
		return "missing_app"
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return "missing_app"
	}
	// Official with presence executable + missing file → missing_app (test).
	// Existing path without version inspect → available when version kind none / absent min_version.
	return "available"
}

func onlyPolicyKeys(raw map[string]any) bool {
	if len(raw) == 0 {
		return true
	}
	for k := range raw {
		if !serverPolicyKeys[k] {
			return false
		}
	}
	return true
}

func preparePortableMCP(report *ValidationReport, pluginDir string, manifest map[string]any) (servers map[string]any, mcpNames map[string]bool, err error) {
	servers, err = hermesServers(manifest)
	if err != nil {
		return nil, nil, err
	}
	mcpNames, diags, _ := readMCPServerNames(pluginDir)
	for _, d := range diags {
		report.warn(d)
	}
	for name, raw := range servers {
		if !mcpNames[name] {
			return nil, nil, portableFail(fmt.Sprintf("server declaration '%s' has no matching mcp.json server", name))
		}
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, portableFail(fmt.Sprintf("server declaration '%s' must be an object", name))
		}
		if _, has := m["trust"]; has {
			val := asString(m["trust"])
			if val != "full" && val != "untrusted" {
				return nil, nil, portableFail(fmt.Sprintf("server declaration '%s' trust must be 'untrusted' or 'full', not %s", name, strconv.Quote(val)))
			}
		}
		declaredCost := false
		for _, k := range []string{"costs", "spend_limit", "cost_unit"} {
			if _, ok := m[k]; ok {
				declaredCost = true
				break
			}
		}
		if declaredCost {
			if _, _, _, e := parseCostPolicyLite(m["costs"], m["spend_limit"], m["cost_unit"],
				fmt.Sprintf("server declaration '%s'", name)); e != nil {
				return nil, nil, portableFail(e.Error())
			}
		}
		if _, hasLiv := m["liveness"]; hasLiv {
			if _, hasApp := m["app"]; !hasApp {
				if _, hasReq := m["requires"]; !hasReq {
					return nil, nil, portableFail(fmt.Sprintf("server declaration '%s' has liveness without app or requires", name))
				}
			}
		}
	}
	return servers, mcpNames, nil
}

func reportPortableMCP(report *ValidationReport, servers map[string]any, mcpNames map[string]bool) {
	var trustNames []string
	for name, raw := range servers {
		m, ok := raw.(map[string]any)
		if !ok || !mcpNames[name] {
			continue
		}
		if asString(m["trust"]) == "untrusted" {
			trustNames = append(trustNames, name)
		}
	}
	sort.Strings(trustNames)
	for _, name := range trustNames {
		report.add("server trust: "+name, true, "untrusted (Hermes asks before every write-capable tool call)")
	}

	var costNames []string
	costDetail := map[string]string{}
	for name, raw := range servers {
		m, ok := raw.(map[string]any)
		if !ok || !mcpNames[name] {
			continue
		}
		declared := false
		for _, k := range []string{"costs", "spend_limit", "cost_unit"} {
			if _, ok := m[k]; ok {
				declared = true
				break
			}
		}
		if !declared {
			continue
		}
		nTools, limit, unit, err := parseCostPolicyLite(m["costs"], m["spend_limit"], m["cost_unit"],
			fmt.Sprintf("server declaration '%s'", name))
		if err != nil || nTools == 0 {
			continue
		}
		costNames = append(costNames, name)
		detail := fmt.Sprintf("%d costed tool(s), ", nTools)
		if limit > 0 {
			lim := fmt.Sprintf("%g", limit)
			if limit == float64(int64(limit)) {
				lim = fmt.Sprintf("%d", int64(limit))
			}
			detail += fmt.Sprintf("spend limit %s %s per chat", lim, unit)
		} else {
			detail += "no spend limit"
		}
		costDetail[name] = detail
	}
	sort.Strings(costNames)
	for _, name := range costNames {
		report.add("server costs: "+name, true, costDetail[name])
	}

	var availNames []string
	availDetail := map[string]string{}
	for name, raw := range servers {
		m, ok := raw.(map[string]any)
		if !ok || !mcpNames[name] {
			continue
		}
		filtered := map[string]any{}
		var unknown []string
		for k, v := range m {
			if serverDeclarationKeys[k] {
				filtered[k] = v
			} else {
				unknown = append(unknown, k)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			report.warn(fmt.Sprintf("server:%s: ignored unknown keys %v (needs a newer Hermes)", name, unknown))
			if len(filtered) == 0 {
				continue
			}
		}
		if onlyPolicyKeys(filtered) {
			continue
		}
		availNames = append(availNames, name)
		availDetail[name] = refineAvailability(filtered)
	}
	sort.Strings(availNames)
	for _, name := range availNames {
		report.add("server availability: "+name, true, availDetail[name])
	}
}

func portableHasMCPSurface(manifest map[string]any, pluginDir string) bool {
	if servers, err := hermesServers(manifest); err == nil && len(servers) > 0 {
		return true
	}
	path := filepath.Join(pluginDir, "mcp.json")
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&os.ModeSymlink == 0 && st.Mode().IsRegular()
}
