// mcpdriver is a local cua-driver fixture used by the real stdio integration test.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var manifest = map[string]any{
	"binary_version": "0.52.0",
	"mcp_invocation": map[string]any{"command": "cua-driver", "args": []string{"mcp"}},
	"subcommands": []map[string]any{
		{"name": "mcp", "args": []map[string]string{{"name": "--grant"}, {"name": "--socket"}}},
		{"name": "serve", "args": []map[string]string{{"name": "--approve-capability-manifest"}, {"name": "--capability-manifest"}, {"name": "--embedded"}, {"name": "--permission-mode"}, {"name": "--socket"}}},
		{"name": "stop", "args": []map[string]string{{"name": "--socket"}}},
	},
}

type event struct {
	Kind string `json:"kind"`
	PID  int    `json:"pid"`
}

type server struct {
	mu       sync.Mutex
	logPath  string
	session  string
	started  bool
	ended    bool
	children sync.Map
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "--help" {
		fmt.Println("--no-overlay")
		return
	}
	if len(args) > 0 && args[0] == "manifest" {
		_ = json.NewEncoder(os.Stdout).Encode(manifest)
		return
	}
	if len(args) > 2 && args[0] == "serve" {
		socket := flagValue(args, "--socket")
		runDaemon(socket)
		return
	}
	if len(args) > 0 && args[0] == "status" {
		socket := flagValue(args, "--socket")
		if _, err := os.Stat(socket); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "stop" {
		socket := flagValue(args, "--socket")
		if data, err := os.ReadFile(socket); err == nil {
			if pid, err := strconv.Atoi(string(data)); err == nil && pid > 0 {
				if process, err := os.FindProcess(pid); err == nil {
					_ = process.Signal(os.Interrupt)
				}
			}
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(socket), "stopped"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(args) == 0 || args[0] != "mcp" {
		fmt.Fprintln(os.Stderr, "unknown fixture command")
		os.Exit(2)
	}
	logPath := os.Getenv("HERMES_TEST_CUA_DRIVER_LOG")
	if logPath == "" {
		fmt.Fprintln(os.Stderr, "missing HERMES_TEST_CUA_DRIVER_LOG")
		os.Exit(2)
	}
	s := &server{logPath: logPath}
	runServer(s)
}

func flagValue(args []string, name string) string {
	for i, arg := range args {
		if arg == name && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(arg, name+"=") {
			return strings.TrimPrefix(arg, name+"=")
		}
	}
	return ""
}

func (s *server) record(kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := os.OpenFile(s.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	_ = json.NewEncoder(file).Encode(event{Kind: kind, PID: os.Getpid()})
}

func runServer(s *server) {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	for scanner.Scan() {
		var req map[string]any
		if json.Unmarshal(scanner.Bytes(), &req) != nil {
			continue
		}
		method, _ := req["method"].(string)
		if method == "notifications/initialized" {
			s.record("initialized")
			continue
		}
		id := req["id"]
		switch method {
		case "initialize":
			s.record("initialize")
			write(encoder, id, map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "hermes-go-cua-fixture", "version": "test"},
			})
		case "tools/list":
			s.record("tools/list")
			write(encoder, id, map[string]any{"tools": []map[string]any{
				{
					"name":         "scroll",
					"inputSchema":  map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "integer"}, "y": map[string]any{"type": "integer"}}},
					"capabilities": []string{"input.scroll.coordinates"},
				},
				{"name": "click", "inputSchema": map[string]any{"type": "object"}, "capabilities": []string{"accessibility.element_tokens"}},
				{"name": "start_session", "inputSchema": map[string]any{"type": "object"}},
				{"name": "end_session", "inputSchema": map[string]any{"type": "object"}},
			}})
		case "tools/call":
			params, _ := req["params"].(map[string]any)
			name, _ := params["name"].(string)
			args, _ := params["arguments"].(map[string]any)
			session, _ := args["session"].(string)
			s.mu.Lock()
			started, ended := s.started, s.ended
			s.mu.Unlock()
			switch name {
			case "start_session":
				s.mu.Lock()
				s.session, s.started, s.ended = session, true, false
				s.mu.Unlock()
				s.record("start_session")
				write(encoder, id, callResult(map[string]any{"ok": true}))
			case "end_session":
				s.mu.Lock()
				s.ended = true
				session = s.session
				s.mu.Unlock()
				s.record("end_session")
				write(encoder, id, callResult(map[string]any{"ok": true, "session": session}))
			default:
				s.record(name)
				if ended || !started {
					write(encoder, id, map[string]any{"content": []map[string]any{{"type": "text", "text": "session is not started"}}, "isError": true})
					continue
				}
				write(encoder, id, callResult(map[string]any{"ok": true, "session": session}))
			}
		default:
			write(encoder, id, map[string]any{"content": []map[string]any{{"type": "text", "text": "unknown method"}}, "isError": true})
		}
	}
	s.record("exit")
}

func callResult(value map[string]any) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": jsonText(value)}}, "structuredContent": value}
}

func jsonText(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func write(encoder *json.Encoder, id any, result any) {
	_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func runDaemon(socket string) {
	recordFile := os.Getenv("HERMES_TEST_CUA_DRIVER_LOG")
	file, err := os.OpenFile(recordFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err == nil {
		_ = json.NewEncoder(file).Encode(event{Kind: "serve", PID: os.Getpid()})
		_ = file.Close()
	}
	if err := os.WriteFile(socket, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		return
	}
	if os.Getenv("HERMES_TEST_CUA_DAEMON_HOLD") == "1" {
		for {
			time.Sleep(time.Hour)
		}
	}
	stopped := filepath.Join(filepath.Dir(socket), "stopped")
	for {
		if _, err := os.Stat(stopped); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
