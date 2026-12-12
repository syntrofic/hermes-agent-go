package tuigateway

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func init() {
	for _, method := range []string{"process.list", "process.kill", "process.stop", "agents.list"} {
		Register(method, gatewayProcessHandler(method))
	}
	Register("terminal.resize", gatewayTerminalResize)
}

// Snapshot live pointers and owner IDs only. Never hold liveMu while reading
// SQLite, waiting for termination or processing potentially large output.
func gatewayProcessScope(params map[string]any, required bool) (tools.GatewayProcesses, bool) {
	sid := strOrEmpty(params["session_id"])
	dir := home.Dir()
	var keys []string
	liveMu.Lock()
	if required || sid != "" {
		live := liveByRuntime[sid]
		if live == nil {
			liveMu.Unlock()
			return tools.GatewayProcesses{}, false
		}
		if live.ProfileHome != "" {
			dir = live.ProfileHome
		}
		keys = []string{live.SessionKey}
	}
	states := make([]*tools.SessionState, 0, len(liveByRuntime))
	for _, live := range liveByRuntime {
		profile := live.ProfileHome
		if profile == "" {
			profile = home.Dir()
		}
		if profile == dir && live.ToolState != nil {
			states = append(states, live.ToolState)
		}
	}
	liveMu.Unlock()
	return tools.GatewayProcessView(states, dir, keys), true
}

func gatewayProcessHandler(method string) Handler {
	return func(c Conn, rid any, params map[string]any) any {
		view, ok := gatewayProcessScope(params, method == "process.list" || method == "process.kill")
		if !ok {
			return Err(rid, 4001, "session not found")
		}
		switch method {
		case "process.kill":
			id := strOrEmpty(params["process_id"])
			if id == "" {
				return Err(rid, 4012, "process_id required")
			}
			result, found := view.Kill(id)
			if !found {
				return Err(rid, 4044, "no such process: "+id)
			}
			return OK(rid, result)
		case "process.stop":
			return OK(rid, map[string]any{"killed": view.Stop()})
		default:
			return OK(rid, map[string]any{"processes": view.List(method == "agents.list")})
		}
	}
}

func gatewayTerminalResize(c Conn, rid any, params map[string]any) any {
	liveMu.Lock()
	defer liveMu.Unlock()
	live := liveByRuntime[strOrEmpty(params["session_id"])]
	if live == nil {
		return Err(rid, 4001, "session not found")
	}
	cols := 80
	if value, ok := params["cols"]; ok {
		switch v := value.(type) {
		case string:
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return HandlerError(rid, fmt.Sprintf("invalid literal for int() with base 10: '%s'", v))
			}
			cols = n
		case bool:
			cols = 0
			if v {
				cols = 1
			}
		case nil, []any, map[string]any:
			return HandlerError(rid, fmt.Sprintf("int() argument must be a string, a bytes-like object or a real number, not '%s'", PyTypeName(v)))
		default:
			cols = asInt(value, 80)
		}
	}
	live.Cols = cols
	return OK(rid, map[string]any{"cols": cols})
}
