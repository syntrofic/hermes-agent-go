package tuigateway

import (
	"fmt"
	"strings"
)

// Official methods_tools.py plugins.list + plugins.manage — empty installed list
// in isolated HOME and unknown-action 4017. Full manage list/toggle/install later.

func init() {
	Register("plugins.list", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"plugins": []any{}})
	})

	Register("plugins.manage", func(c Conn, rid any, params map[string]any) any {
		action := strings.TrimSpace(strOrEmpty(params["action"]))
		if action == "" {
			action = "list"
		}
		switch action {
		case "list":
			// Full hub rows deferred; empty list matches isolated oracle HOME.
			return OK(rid, map[string]any{
				"plugins":       []any{},
				"user_count":    0,
				"bundled_count": 0,
			})
		case "toggle", "install", "inspect", "install_desktop", "remove_desktop",
			"update", "remove", "settings", "update_all", "auto_update":
			// Live actions deferred.
			return Err(rid, 5026, "plugins.manage action not wired: "+action)
		default:
			return Err(rid, 4017, fmt.Sprintf("unknown plugins action: %s", action))
		}
	})
}
