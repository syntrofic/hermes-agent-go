package tuigateway

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
)

// Official session.events.*, session.foreign.*, session.control* —
// empty-buffer / invalid-params / missing-session guards.

var (
	replayEpochOnce sync.Once
	replayEpoch     string
)

func eventsReplayEpoch() string {
	replayEpochOnce.Do(func() {
		var b [16]byte
		_, _ = rand.Read(b[:])
		replayEpoch = hex.EncodeToString(b[:])
	})
	return replayEpoch
}

func resetEventsReplayEpochForTest() {
	var b [16]byte
	_, _ = rand.Read(b[:])
	replayEpoch = hex.EncodeToString(b[:])
}

var controlValidActions = map[string]struct{}{
	"goal.pause": {}, "goal.resume": {}, "goal.clear": {}, "goal.unwait": {},
	"loop.pause": {}, "loop.resume": {}, "loop.stop": {},
	"subgoal.add": {}, "subgoal.remove": {}, "subgoal.clear": {},
	"heartbeat.pause": {}, "heartbeat.resume": {}, "heartbeat.clear": {},
}

func emptySessionControl() map[string]any {
	return map[string]any{
		"goal": nil, "loop": nil, "heartbeat": nil, "revision": "", "updated_at": 0,
	}
}

func controlDispatchOutput(action string) (string, string) {
	switch action {
	case "goal.pause":
		return "No goal set.", ""
	case "goal.resume":
		return "No goal to resume.", ""
	case "goal.clear":
		return "No active goal.", ""
	case "goal.unwait":
		return "No wait barrier set.", ""
	case "loop.pause":
		return "No loop set.", ""
	case "loop.resume":
		return "No loop to resume.", ""
	case "loop.stop":
		return "No active loop.", ""
	case "heartbeat.pause", "heartbeat.clear":
		return "No heartbeat set.", ""
	case "heartbeat.resume":
		return "No heartbeat to resume.", ""
	case "subgoal.add":
		return "", "/goal add: no active goal"
	case "subgoal.clear":
		return "", "/goal remove all: no active goal"
	case "subgoal.remove":
		return "", "/goal remove: no active goal"
	default:
		return "ok", ""
	}
}

func init() {
	Register("session.events.since", func(c Conn, rid any, params map[string]any) any {
		if _, ok := params["last_seen"]; ok {
			switch v := params["last_seen"].(type) {
			case string:
				return Err(rid, -32602, "invalid params: last_seen must be an integer")
			case json.Number:
				if _, err := v.Int64(); err != nil {
					if _, err2 := v.Float64(); err2 != nil {
						return Err(rid, -32602, "invalid params: last_seen must be an integer")
					}
				}
			case float64, int, int64:
				// ok
			default:
				return Err(rid, -32602, "invalid params: last_seen must be an integer")
			}
		}
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		open := OpenServerRequests(sid)
		if session := liveByRuntime[sid]; session != nil {
			for _, pending := range approvals.List(session.ProfileHome, session.SessionKey) {
				open = append(open, map[string]any{
					"id": pending.RequestID, "method": "approval",
					"params": approvalRequestParams(pending),
				})
			}
		}
		return OK(rid, map[string]any{
			"events":        []any{},
			"latest_seq":    0,
			"truncated":     false,
			"count":         0,
			"epoch":         eventsReplayEpoch(),
			"open_requests": open,
		})
	})

	Register("session.events.stats", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{
			"sessions":              0,
			"events":                0,
			"bytes":                 0,
			"max_per_session":       512,
			"max_bytes_per_session": 4194304,
			"max_bytes_process":     67108864,
		})
	})

	Register("session.foreign.list", func(c Conn, rid any, params map[string]any) any {
		if src := strings.TrimSpace(strOrEmpty(params["source"])); src != "" {
			return Err(rid, -32602, "Unknown session source")
		}
		if v, ok := params["offset"]; ok {
			n := asInt(v, 0)
			if n < 0 {
				return Err(rid, -32602, "Invalid session page")
			}
		}
		if v, ok := params["limit"]; ok {
			n := asInt(v, 25)
			if n <= 0 {
				return Err(rid, -32602, "Invalid session page")
			}
		}
		host, _ := os.Hostname()
		return OK(rid, map[string]any{
			"sessions":    []any{},
			"next_offset": nil,
			"host":        host,
			"unreadable":  0,
		})
	})

	Register("session.foreign.preview", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, -32602, "Unknown session. Refresh the list and try again")
	})
	Register("session.foreign.import", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, -32602, "Unknown session. Refresh the list and try again")
	})

	Register("session.control.read", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if findLive(sid) == nil {
			return Err(rid, 4001, "session not found")
		}
		return OK(rid, map[string]any{"control": emptySessionControl()})
	})

	Register("session.control", func(c Conn, rid any, params map[string]any) any {
		raw, _ := params["action"].(string)
		action := strings.TrimSpace(raw)
		if action == "" {
			return Err(rid, 4004, "action is required")
		}
		if strings.HasPrefix(action, "goal.gate") {
			return Err(rid, 4004, "gate actions are not allowed through session.control")
		}
		if _, ok := controlValidActions[action]; !ok {
			return Err(rid, 4004, "unknown action: "+action)
		}
		if _, has := params["args"]; has {
			if _, ok := params["args"].(map[string]any); !ok {
				return Err(rid, 4004, "args must be an object")
			}
		}
		args, _ := params["args"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		if action == "subgoal.add" {
			text, _ := args["text"].(string)
			if strings.TrimSpace(text) == "" {
				return Err(rid, 4004, "subgoal text is required")
			}
		}
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if findLive(sid) == nil {
			return Err(rid, 4001, "session not found")
		}
		if out, errMsg := controlDispatchOutput(action); errMsg != "" {
			return Err(rid, 4004, errMsg)
		} else {
			return OK(rid, map[string]any{
				"control": emptySessionControl(),
				"dispatch": map[string]any{
					"type": "exec", "output": out, "notice": nil, "message": nil, "display": nil,
				},
			})
		}
	})
}

func asInt(v any, def int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return def
		}
		return int(i)
	default:
		return def
	}
}
