package codexruntime

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

var exposed = strings.Fields("web_search web_extract vision_analyze image_generate skill_view skills_list text_to_speech kanban_complete kanban_block kanban_schedule kanban_request_review kanban_request_changes kanban_comment kanban_heartbeat kanban_show kanban_list kanban_create kanban_unblock kanban_link")

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params object          `json:"params"`
}

// Serve exposes only the upstream Codex allowlist, never terminal operations,
// file writes, arbitrary MCP bridges or context-bound parent-agent tools.
func Serve(in io.Reader, out, stderr io.Writer) int {
	allowed := map[string]bool{}
	defs := make([]object, 0, len(exposed))
	for _, name := range exposed {
		spec, e := tools.RegistryFunction(name)
		if e != nil {
			continue
		}
		allowed[name] = true
		defs = append(defs, object{"name": name, "description": spec["description"], "inputSchema": spec["parameters"]})
	}
	user, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	state := tools.NewFiniteSessionState()
	defer state.ReleaseProcesses()
	env := tools.Env{Home: user, Cwd: cwd, HermesHome: home.Dir(), ValidNames: exposed, State: state}
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 65536), 16<<20)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	ready := false
	for scan.Scan() {
		var req message
		var result any
		code, detail := 0, ""
		if e := json.Unmarshal(scan.Bytes(), &req); e != nil {
			code, detail = -32700, "Parse error"
		} else if len(req.ID) == 0 {
			continue
		} else {
			switch req.Method {
			case "initialize":
				version, _ := req.Params["protocolVersion"].(string)
				switch version {
				case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
				default:
					version = "2025-06-18"
				}
				result = object{"protocolVersion": version, "capabilities": object{"tools": object{"listChanged": false}}, "serverInfo": object{"name": toolServer, "version": "1.0"}}
				ready = true
			case "ping":
				result = object{}
			case "tools/list":
				if !ready {
					code, detail = -32600, "Server not initialized"
				} else {
					result = object{"tools": defs}
				}
			case "tools/call":
				name, _ := req.Params["name"].(string)
				if !ready {
					code, detail = -32600, "Server not initialized"
					break
				}
				if !allowed[name] {
					code, detail = -32602, "Unknown tool"
					break
				}
				args, ok := req.Params["arguments"].(object)
				if !ok && req.Params["arguments"] != nil {
					code, detail = -32602, "Invalid arguments"
					break
				}
				if args == nil {
					args = object{}
				}
				for k, v := range args {
					if v == nil {
						delete(args, k)
					}
				}
				data, _ := json.Marshal(args)
				text := tools.Dispatch(name, string(data), env)
				result = object{"content": []object{{"type": "text", "text": text}}, "isError": false}
			default:
				code, detail = -32601, "Method not found"
			}
		}
		reply := object{"jsonrpc": "2.0", "id": req.ID}
		if code != 0 {
			reply["error"] = object{"code": code, "message": detail}
		} else {
			reply["result"] = result
		}
		if err := enc.Encode(reply); err != nil {
			return 1
		}
	}
	if e := scan.Err(); e != nil {
		fmt.Fprintln(stderr, e)
		return 1
	}
	return 0
}
