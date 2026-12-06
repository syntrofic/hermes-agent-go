package tuigateway

import (
	"fmt"
	"os"
	"strings"
)

// Official session.delete/archive/set_hidden/workspace.move/compress/title —
// param and missing-session guards (methods_session.py). Live/DB mutations
// follow after session.create/list land.

func init() {
	Register("session.delete", func(c Conn, rid any, params map[string]any) any {
		target := strOrEmpty(params["session_id"])
		if strings.TrimSpace(target) == "" {
			return Err(rid, 4006, "session_id required")
		}
		return Err(rid, 4007, "session not found")
	})

	Register("session.archive", func(c Conn, rid any, params map[string]any) any {
		target := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if target == "" {
			target = strings.TrimSpace(strOrEmpty(params["session_key"]))
		}
		if target == "" {
			return Err(rid, 4006, "session_id required")
		}
		return Err(rid, 4001, "session not found")
	})

	Register("session.set_hidden", func(c Conn, rid any, params map[string]any) any {
		if _, ok := params["hidden"]; !ok {
			return Err(rid, 4021, "hidden required")
		}
		return Err(rid, 4001, "session not found")
	})

	Register("session.workspace.move", func(c Conn, rid any, params map[string]any) any {
		key := strings.TrimSpace(strOrEmpty(params["session_key"]))
		if key == "" {
			return Err(rid, 4007, "session_key required")
		}
		cwd := strings.TrimSpace(strOrEmpty(params["cwd"]))
		if cwd == "" {
			return Err(rid, 4016, "cwd required")
		}
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			return Err(rid, 4017, fmt.Sprintf("working directory does not exist: %s", cwd))
		}
		return Err(rid, 4007, "session not found")
	})

	Register("session.compress", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})

	Register("session.title", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
}
