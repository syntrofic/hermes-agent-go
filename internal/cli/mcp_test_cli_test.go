package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func buildEchoFixture(t *testing.T, bin string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/echo_server")
	cmd.Dir = filepath.Join("..", "mcp")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build echo: %v\n%s", err, out)
	}
}

func writeMCPConfig(t *testing.T, hh string, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(hh, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMcpTestUnknownServer(t *testing.T) {
	hh := oneshotHome(t)
	writeMCPConfig(t, hh, "mcp_servers:\n  echo:\n    command: /usr/bin/true\n")
	code, so, _ := run("mcp", "test", "nosuch")
	if code != 3 {
		t.Fatalf("exit %d so=%q", code, so)
	}
	if !strings.Contains(so, "Server 'nosuch' not found in config.") {
		t.Fatalf("%q", so)
	}
	if !strings.Contains(so, "Available: echo") {
		t.Fatalf("available hint: %q", so)
	}
}

func TestMcpTestStdioSuccess(t *testing.T) {
	hh := oneshotHome(t)
	bin := filepath.Join(hh, "echo-fixture")
	buildEchoFixture(t, bin)
	writeMCPConfig(t, hh, "mcp_servers:\n  echo:\n    command: "+bin+"\n    enabled: true\n")
	code, so, se := run("mcp", "test", "echo")
	if code != 0 {
		t.Fatalf("exit %d se=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Transport: stdio → "+bin) {
		t.Fatalf("transport: %q", so)
	}
	if !strings.Contains(so, "Auth: none") {
		t.Fatalf("auth: %q", so)
	}
	if !strings.Contains(so, "Connected") || !strings.Contains(so, "Tools discovered: 1") {
		t.Fatalf("success: %q", so)
	}
	if !strings.Contains(so, "echo") {
		t.Fatalf("tool list: %q", so)
	}
}

func TestMcpTestStdioMissingExec(t *testing.T) {
	hh := oneshotHome(t)
	writeMCPConfig(t, hh, "mcp_servers:\n  gone:\n    command: "+filepath.Join(hh, "no-such-mcp-bin")+"\n")
	code, so, _ := run("mcp", "test", "gone")
	if code != 1 {
		t.Fatalf("exit %d so=%q", code, so)
	}
	if !strings.Contains(so, "Connection failed") || !strings.Contains(so, "missing executable") {
		t.Fatalf("%q", so)
	}
}

func TestMcpTestHTTPStreamable(t *testing.T) {
	hh := oneshotHome(t)
	srv := httpxtest.New(t)
	srv.Handle("POST", "/mcp", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(rec.Body, &req)
		if r.Header.Get("Mcp-Session-Id") == "" && req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "TESTONLY-sess")
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "http-fixture", "version": "test"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"tools": []map[string]any{
					{"name": "ping", "description": "ping", "inputSchema": map[string]any{"type": "object"}},
				}},
			})
		default:
			w.WriteHeader(400)
		}
	}))
	if !strings.Contains(srv.URL, "127.0.0.1") {
		t.Fatalf("not loopback: %s", srv.URL)
	}
	writeMCPConfig(t, hh, "mcp_servers:\n  localhttp:\n    url: "+srv.URL+"/mcp\n")
	code, so, se := run("mcp", "test", "localhttp")
	if code != 0 {
		t.Fatalf("exit %d se=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Transport: HTTP → "+srv.URL+"/mcp") {
		t.Fatalf("transport: %q", so)
	}
	if !strings.Contains(so, "Tools discovered: 1") || !strings.Contains(so, "ping") {
		t.Fatalf("%q", so)
	}
}

func TestMcpTestHTTPFail(t *testing.T) {
	hh := oneshotHome(t)
	// Closed port on loopback — connection refused.
	writeMCPConfig(t, hh, "mcp_servers:\n  down:\n    url: http://127.0.0.1:1/mcp\n")
	code, so, _ := run("mcp", "test", "down")
	if code != 1 {
		t.Fatalf("exit %d so=%q", code, so)
	}
	if !strings.Contains(so, "Connection failed") {
		t.Fatalf("%q", so)
	}
}

func TestMcpTestURLCredentialRedaction(t *testing.T) {
	hh := oneshotHome(t)
	secret := "OPAQUE" + strings.Repeat("k", 24)
	writeMCPConfig(t, hh, "mcp_servers:\n  penpot:\n    url: http://127.0.0.1:1/mcp/stream?userToken="+secret+"\n")
	code, so, _ := run("mcp", "test", "penpot")
	if code != 1 {
		t.Fatalf("exit %d (expect connect fail) so=%q", code, so)
	}
	if strings.Contains(so, secret) {
		t.Fatalf("leaked secret: %q", so)
	}
	if !strings.Contains(so, "userToken=***") && !strings.Contains(so, "Transport: HTTP →") {
		t.Fatalf("expected redacted transport line: %q", so)
	}
}

func TestMcpTestHTTPSSEFallback(t *testing.T) {
	hh := oneshotHome(t)
	srv := httpxtest.New(t)
	srv.Handle("POST", "/mcp", httpxtest.Text(400, "not streamable"))
	srv.Handle("GET", "/mcp", httpxtest.SSE(false, httpxtest.SSEEvent{Event: "endpoint", Data: srv.URL + "/messages"}))
	srv.Handle("POST", "/messages", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(rec.Body, &req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{},
					"serverInfo":      map[string]any{"name": "sse-fixture", "version": "test"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"tools": []map[string]any{
					{"name": "pong", "description": "sse pong", "inputSchema": map[string]any{"type": "object"}},
				}},
			})
		default:
			w.WriteHeader(202)
		}
	}))
	if !strings.Contains(srv.URL, "127.0.0.1") {
		t.Fatalf("not loopback: %s", srv.URL)
	}
	writeMCPConfig(t, hh, "mcp_servers:\n  legacy:\n    url: "+srv.URL+"/mcp\n")
	code, so, se := run("mcp", "test", "legacy")
	if code != 0 {
		t.Fatalf("exit %d se=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Tools discovered: 1") || !strings.Contains(so, "pong") {
		t.Fatalf("%q", so)
	}
}
