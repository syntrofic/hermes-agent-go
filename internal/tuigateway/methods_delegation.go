package tuigateway

import (
	"strings"
	"sync"
)

// Official methods_session.py delegation.status / pause + subagent.steer guards.
// Spawn pause is process-global (agent.subagents.registry).

var (
	spawnPauseMu sync.Mutex
	spawnPaused  bool
)

const (
	defaultMaxSpawnDepth         = 1
	defaultMaxConcurrentChildren = 10
)

func init() {
	Register("delegation.status", func(c Conn, rid any, params map[string]any) any {
		spawnPauseMu.Lock()
		paused := spawnPaused
		spawnPauseMu.Unlock()
		return OK(rid, map[string]any{
			"active":                   []any{},
			"paused":                   paused,
			"max_spawn_depth":          defaultMaxSpawnDepth,
			"max_concurrent_children":  defaultMaxConcurrentChildren,
		})
	})

	Register("delegation.pause", func(c Conn, rid any, params map[string]any) any {
		paused := true
		if v, ok := params["paused"]; ok {
			if b, ok := v.(bool); ok {
				paused = b
			}
		}
		spawnPauseMu.Lock()
		spawnPaused = paused
		spawnPauseMu.Unlock()
		return OK(rid, map[string]any{"paused": paused})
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
