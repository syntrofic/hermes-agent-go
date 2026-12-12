package tuigateway

import "github.com/syntrofic/hermes-agent-go/internal/learning"

func init() {
	Register("learning.frames", func(c Conn, id any, p map[string]any) any {
		dir, _ := gatewayAppSession(strOrEmpty(p["session_id"]))
		number := func(key string, fallback int) int {
			n := intParam(p, key, fallback)
			if n == 0 {
				return fallback
			}
			return n
		}
		cols, rows, count := number("cols", 80), number("rows", 24), number("frames", 48)
		// Keep untrusted dimensions from multiplying into a multi-gigabyte response.
		if max(20, min(cols, 4096))*max(10, min(rows, 1024))*max(2, min(count, 240)) > 8<<20 {
			return Err(id, 4004, "learning frame dimensions are too large")
		}
		return OK(id, learning.Build(dir).Frames(cols, rows, count))
	})
	for _, action := range []string{"detail", "edit", "delete"} {
		Register("learning."+action, func(c Conn, id any, p map[string]any) any {
			dir, _ := gatewayAppSession(strOrEmpty(p["session_id"]))
			key := strOrEmpty(p["id"])
			if action == "detail" {
				d, err := learning.Lookup(dir, key)
				if err == nil {
					return OK(id, d)
				}
				return OK(id, map[string]any{"ok": false, "message": err.Error()})
			}
			var content *string
			if action == "edit" {
				text := strOrEmpty(p["content"])
				content = &text
			}
			msg, err := learning.Mutate(dir, key, content)
			if err != nil {
				msg = err.Error()
			}
			return OK(id, map[string]any{"ok": err == nil, "message": msg})
		})
	}
}
