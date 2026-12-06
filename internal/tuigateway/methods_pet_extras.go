package tuigateway

import (
	"fmt"
	"strconv"
	"strings"
)

// Official methods_session.py pet.info/gallery/cells/disable/select/remove/
// rename/export/thumb/scale/generate/hatch/generate.status/info.meta —
// disabled-state happy paths + param guards. Live adopt/generate deferred.

func init() {
	Register("pet.info", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"enabled": false})
	})
	Register("pet.info.meta", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"enabled": false})
	})
	Register("pet.gallery", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"enabled": false, "active": "", "pets": []any{}})
	})
	Register("pet.cells", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"enabled": false})
	})
	Register("pet.disable", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"ok": true})
	})
	Register("pet.generate.status", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"available": false, "providers": []any{}})
	})

	slugGuard := func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(StrParam(params, "slug", "")) == "" {
			return Err(rid, 4004, "missing slug")
		}
		// Live store path deferred.
		return Err(rid, 5031, "pet store not wired")
	}
	for _, m := range []string{"pet.select", "pet.remove", "pet.export", "pet.thumb"} {
		name := m
		Register(name, slugGuard)
	}

	Register("pet.rename", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(StrParam(params, "slug", "")) == "" {
			return Err(rid, 4004, "missing slug")
		}
		if strings.TrimSpace(StrParam(params, "name", "")) == "" {
			return Err(rid, 4004, "missing name")
		}
		return Err(rid, 5031, "pet.rename failed")
	})

	Register("pet.scale", func(c Conn, rid any, params map[string]any) any {
		raw, ok := params["scale"]
		if !ok || raw == nil {
			return Err(rid, 4004, "not a number: None — try a value like 0.5")
		}
		switch v := raw.(type) {
		case float64:
			return OK(rid, map[string]any{"ok": true, "scale": v})
		case int:
			return OK(rid, map[string]any{"ok": true, "scale": float64(v)})
		case string:
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				// Match CPython repr for str: quotes around the value.
				return Err(rid, 4004, fmt.Sprintf("not a number: '%s' — try a value like 0.5", v))
			}
			return OK(rid, map[string]any{"ok": true, "scale": f})
		default:
			return Err(rid, 4004, fmt.Sprintf("not a number: %v — try a value like 0.5", raw))
		}
	})

	Register("pet.generate", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(StrParam(params, "prompt", "")) == "" {
			return Err(rid, 4004, "missing prompt")
		}
		return Err(rid, 5031, "pet.generate not wired")
	})

	Register("pet.hatch", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(StrParam(params, "token", "")) == "" {
			return Err(rid, 4004, "missing token")
		}
		return Err(rid, 5031, "pet.hatch not wired")
	})
}
