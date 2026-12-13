package tuigateway

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/delegation"
)

func init() {
	Register("delegation.status", func(c Conn, rid any, params map[string]any) any {
		if bad := RejectExtra(rid, "delegation.status", params, "profile"); bad != nil {
			return bad
		}
		home := delegationHome(c, params)
		if home == "" {
			return Err(rid, 4064, "profile not found")
		}
		limits := delegation.Config(home)
		return OK(rid, map[string]any{
			"active":                  []any{},
			"paused":                  delegation.IsPaused(home),
			"max_spawn_depth":         limits.MaxSpawnDepth,
			"max_concurrent_children": limits.MaxConcurrentChildren,
		})
	})

	Register("delegation.pause", func(c Conn, rid any, params map[string]any) any {
		if bad := RejectExtra(rid, "delegation.pause", params, "profile", "paused"); bad != nil {
			return bad
		}
		paused := true
		if value, present := params["paused"]; present {
			boolean, ok := value.(bool)
			if !ok {
				return InvalidParams(rid, "delegation.pause", "paused", "Input should be a valid boolean")
			}
			paused = boolean
		}
		home := delegationHome(c, params)
		if home == "" {
			return Err(rid, 4064, "profile not found")
		}
		return OK(rid, map[string]any{"paused": delegation.SetPaused(home, paused)})
	})

	Register("subagent.steer", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["subagent_id"]))
		if sid == "" {
			return Err(rid, 4000, "subagent_id required")
		}
		text := strings.TrimSpace(strOrEmpty(params["text"]))
		if text == "" {
			return Err(rid, 4002, "text is required")
		}
		// Live queue needs a live session; missing → 4001.
		return Err(rid, 4001, "session not found")
	})
}

func delegationHome(c Conn, params map[string]any) string {
	profile := strings.TrimSpace(strOrEmpty(params["profile"]))
	if c.Authority != nil {
		if profile != "" && profile != "default" && profile != c.Authority.Profile {
			return ""
		}
		return c.Authority.Profile
	}
	if profile == "" {
		return hermesHomeDir()
	}
	if dir, ok := projectHome(profile); ok {
		return dir
	}
	return ""
}
