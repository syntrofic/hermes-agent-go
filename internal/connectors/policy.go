package connectors

import "fmt"

func policyBody(body map[string]any) map[string]any {
	mode, _ := body["mode"].(string)
	out := map[string]any{"mode": mode}
	switch mode {
	case "allow":
		out["connectors"] = stringSlice(body["connectors"])
		out["tools"] = toolRules(body["tools"])
		if tags, ok := body["tags"]; ok && tags != nil {
			out["tags"] = tags
		}
	case "deny":
		out["disabled_connectors"] = stringSlice(body["disabledConnectors"])
		out["tools"] = toolRules(body["tools"])
		if tags, ok := body["tags"]; ok && tags != nil {
			out["tags"] = tags
		}
	}
	return out
}

func policyEffective(body map[string]any) map[string]any {
	out := policyBody(body)
	out["version"] = int64(1)
	out["revision"], _ = body["revision"].(string)
	out["issued_at_ms"] = body["issuedAtMs"]
	return out
}

func stringSlice(v any) []string {
	out := []string{}
	if rows, ok := v.([]any); ok {
		for _, row := range rows {
			if s, ok := row.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func toolRules(v any) map[string][]string {
	out := map[string][]string{}
	rules, _ := v.(map[string]any)
	for connector, raw := range rules {
		rule, _ := raw.(map[string]any)
		out[connector] = stringSlice(rule["disable"])
	}
	return out
}

func ComposePolicy(member map[string]any, change map[string]any) (map[string]any, error) {
	kind, _ := change["type"].(string)
	connector, _ := change["connector"].(string)
	if !SlugRe.MatchString(connector) {
		return nil, fmt.Errorf("invalid connector")
	}
	mode, _ := member["mode"].(string)
	if mode == "" {
		mode = "unrestricted"
	}
	allow := mode == "allow"
	key, values := "disabledConnectors", []string{}
	if allow {
		key, values = "connectors", stringSlice(member["connectors"])
	} else if mode == "deny" {
		values = stringSlice(member["disabledConnectors"])
	}
	retained := []string{}
	for _, item := range values {
		if item != connector {
			retained = append(retained, item)
		}
	}
	body := map[string]any{"scope": "member", key: retained}
	if kind == "connector" {
		on, ok := change["enabled"].(bool)
		if !ok {
			return nil, fmt.Errorf("enabled must be a boolean")
		}
		if on == allow {
			body[key] = append(retained, connector)
		}
		return body, nil
	}
	if kind != "tools" {
		return nil, fmt.Errorf("invalid change type")
	}
	present := false
	for _, item := range values {
		present = present || item == connector
	}
	if present != allow {
		return nil, fmt.Errorf("connector is off in member policy")
	}
	rawTools, ok := change["disabled_tools"].([]any)
	if !ok || len(rawTools) > 2000 {
		return nil, fmt.Errorf("invalid disabled tools")
	}
	disabled := []string{}
	for _, raw := range rawTools {
		tool, ok := raw.(string)
		if !ok || tool == "" || len(tool) > 256 {
			return nil, fmt.Errorf("invalid disabled tool")
		}
		disabled = append(disabled, tool)
	}
	body["tools"] = map[string]any{connector: map[string]any{"disable": disabled}}
	return body, nil
}
