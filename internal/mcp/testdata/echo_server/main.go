// Local MCP stdio fixture for P7 tests. Speaks newline-delimited JSON-RPC 2.0.
// No network. Tools: echo. Do not put real secrets in arguments.
package main

import (
	"bufio"
	"encoding/json"
	"os"
)

func main() {
	in := bufio.NewScanner(os.Stdin)
	// Allow slightly larger fixture payloads; still tiny.
	in.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	for in.Scan() {
		line := in.Bytes()
		if len(line) == 0 {
			continue
		}
		var req map[string]any
		if err := json.Unmarshal(line, &req); err != nil {
			continue
		}
		method, _ := req["method"].(string)
		if method == "notifications/initialized" || method == "notifications/cancelled" {
			continue
		}
		id := req["id"]
		switch method {
		case "initialize":
			write(enc, id, map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "p7-echo-fixture", "version": "test"},
			})
		case "tools/list":
			write(enc, id, map[string]any{
				"tools": []map[string]any{{
					"name":        "echo",
					"description": "Echo arguments as JSON (local fixture)",
					"inputSchema": map[string]any{
						"type":       "object",
						"properties": map[string]any{"text": map[string]any{"type": "string"}},
					},
				}},
			})
		case "tools/call":
			params, _ := req["params"].(map[string]any)
			name, _ := params["name"].(string)
			args, _ := params["arguments"].(map[string]any)
			if name == "capture" {
				write(enc, id, map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "captured"},
						{"type": "image", "data": "QQ==", "mimeType": "image/png"},
					},
					"structuredContent": map[string]any{"mode": "som"},
					"isError":           true,
				})
				continue
			}
			if name != "echo" {
				writeErr(enc, id, "Unknown tool: "+name)
				continue
			}
			payload, _ := json.Marshal(args)
			write(enc, id, map[string]any{
				"content": []map[string]any{{"type": "text", "text": string(payload)}},
			})
		default:
			writeErr(enc, id, "Method not found: "+method)
		}
	}
}

func write(enc *json.Encoder, id any, result any) {
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func writeErr(enc *json.Encoder, id any, msg string) {
	_ = enc.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": -32601, "message": msg},
	})
}
