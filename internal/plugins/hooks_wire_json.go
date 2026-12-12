package plugins

import "github.com/syntrofic/hermes-agent-go/internal/pyval"

func dumpsParsedWire(parsed map[string]any) string {
	m := pyval.NewMap()
	for _, k := range []string{"action", "message", "args", "context", "rule_key"} {
		if v, ok := parsed[k]; ok {
			m.Set(k, v)
		}
	}
	for k, v := range parsed {
		if _, ok := m.M[k]; !ok {
			m.Set(k, v)
		}
	}
	return pyval.JSONDumps(m)
}
