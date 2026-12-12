package toolsets

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ApplyMCPToolChange changes per-server tool exclusions and reports absent servers.
func ApplyMCPToolChange(cfg *pyval.Map, targets []string, action string) map[string]bool {
	failed := map[string]bool{}
	ms, _ := cfg.M["mcp_servers"].(*pyval.Map)
	for _, t := range targets {
		parts := strings.SplitN(t, ":", 2)
		srv, tool := parts[0], parts[1]
		var sc *pyval.Map
		if ms != nil {
			sc, _ = ms.M[srv].(*pyval.Map)
		}
		if sc == nil {
			failed[srv] = true
			continue
		}
		tc, ok := sc.M["tools"].(*pyval.Map)
		if !ok {
			if _, present := sc.M["tools"]; !present {
				tc = pyval.NewMap()
				sc.Set("tools", tc)
			} else {
				tc = pyval.NewMap()
				sc.Set("tools", tc)
			}
		}
		var exclude []any
		if l, ok := tc.M["exclude"].([]any); ok {
			exclude = append(exclude, l...)
		}
		if action != "disable" {
			var kept []any
			for _, e := range exclude {
				if e != tool {
					kept = append(kept, e)
				}
			}
			exclude = kept
		} else {
			found := false
			for _, e := range exclude {
				if e == tool {
					found = true
				}
			}
			if !found {
				exclude = append(exclude, tool)
			}
		}
		if exclude == nil {
			exclude = []any{}
		}
		tc.Set("exclude", exclude)
	}
	return failed
}
