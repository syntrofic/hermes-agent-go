package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

// scriptedMCP is a minimal Streamable-HTTP MCP server for tests.
func scriptedStreamable(t *testing.T) *httpxtest.Server {
	t.Helper()
	s := httpxtest.New(t)
	s.Handle("POST", "/mcp", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.Unmarshal(rec.Body, &req)
		if r.Header.Get("Mcp-Session-Id") == "" && req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "TESTONLY-sess-1")
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"protocolVersion": HandshakeProtocolVersion,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "fixture", "version": "0"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"tools": []map[string]any{
					{"name": "echo", "description": "echo", "inputSchema": map[string]any{"type": "object"}},
				}},
			})
		case "tools/call":
			args, _ := req.Params["arguments"].(map[string]any)
			text, _ := args["text"].(string)
			if text == "raw" {
				json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": req.ID,
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": "capture"},
							{"type": "image", "data": "QQ==", "mimeType": "image/png"},
						},
						"structuredContent": map[string]any{"mode": "som"},
						"isError":           true,
					},
				})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"content": []map[string]any{{"type": "text", "text": "http:" + text}}},
			})
		default:
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"unknown"}`)
		}
	}))
	return s
}

func TestConnectHTTPCallToolRaw(t *testing.T) {
	s := scriptedStreamable(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := ConnectHTTP(ctx, Server{Name: "capture", HasURL: true, URL: s.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	got, err := sess.CallToolRaw(ctx, "echo", map[string]any{"text": "raw"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 2 || got.Content[1].Type != "image" || got.Content[1].Data != "QQ==" || got.Content[1].MIME != "image/png" {
		t.Fatalf("content %#v", got.Content)
	}
	if got.StructuredContent["mode"] != "som" || !got.IsError {
		t.Fatalf("result %#v", got)
	}
	if _, err := sess.CallTool(ctx, "echo", map[string]any{"text": "raw"}); err == nil || err.Error() != "capture" {
		t.Fatalf("rendered error %v", err)
	}
}

func TestConnectHTTPStreamableEcho(t *testing.T) {
	s := scriptedStreamable(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := ConnectHTTP(ctx, Server{Name: "docs", HasURL: true, URL: s.URL + "/mcp",
		Headers: map[string]string{"Authorization": "Bearer TESTONLY-tok"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if len(sess.Tools) != 1 || sess.Tools[0].Name != "echo" {
		t.Fatalf("tools %#v", sess.Tools)
	}
	got, err := sess.CallTool(ctx, "echo", map[string]any{"text": "streamable"})
	if err != nil || got != "http:streamable" {
		t.Fatalf("call: %v %q", err, got)
	}
	reqs := s.RequestsTo("/mcp")
	if len(reqs) < 3 {
		t.Fatalf("requests %d", len(reqs))
	}
	if reqs[0].Header.Get("Authorization") != "Bearer TESTONLY-tok" {
		t.Fatal("header lost")
	}
	if reqs[0].Header.Get("mcp-protocol-version") != HandshakeProtocolVersion &&
		reqs[0].Header.Get("Mcp-Protocol-Version") != HandshakeProtocolVersion {
		// Client Options.Headers are applied by httpx; check any request carries the seed.
		found := false
		for _, r := range reqs {
			if r.Header.Get("mcp-protocol-version") == HandshakeProtocolVersion {
				found = true
			}
		}
		if !found {
			t.Fatalf("protocol header missing: %+v", reqs[0].Header)
		}
	}
}

func TestConnectHTTPFallsBackToSSE(t *testing.T) {
	s := httpxtest.New(t)
	// Streamable POST rejected with 400 → SSE fallback.
	s.Handle("POST", "/mcp", httpxtest.Text(400, "not streamable"))
	s.Handle("GET", "/mcp", httpxtest.SSE(false, httpxtest.SSEEvent{Event: "endpoint", Data: s.URL + "/messages"}))
	s.Handle("POST", "/messages", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(rec.Body, &req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"protocolVersion": HandshakeProtocolVersion, "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "sse"}},
			})
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"tools": []map[string]any{{"name": "ping", "inputSchema": map[string]any{"type": "object"}}}},
			})
		case "tools/call":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}},
			})
		default:
			w.WriteHeader(202)
		}
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := Connect(ctx, Server{Name: "legacy", HasURL: true, URL: s.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	got, err := sess.CallTool(ctx, "ping", nil)
	if err != nil || got != "pong" {
		t.Fatalf("%v %q", err, got)
	}
}

func TestConnectHTTPInvalidURLStillFailClosed(t *testing.T) {
	_, err := ConnectHTTP(context.Background(), Server{Name: "docs", HasURL: true, URL: "ftp://mcp.example.test"}, nil)
	if err == nil || !strings.Contains(err.Error(), "scheme must be http or https") {
		t.Fatalf("%v", err)
	}
}

func TestDiscoverStartsStdioAndHTTP(t *testing.T) {
	bin := buildEchoFixture(t)
	httpSrv := scriptedStreamable(t)
	res := Discover(context.Background(), DiscoverOpts{
		SingleQuery: true,
		Timeout:     DefaultSingleQueryDiscoveryTimeout,
		Servers: []Server{
			{Name: "echo", Command: bin},
			{Name: "docs", HasURL: true, URL: httpSrv.URL + "/mcp"},
			{Name: "off", Command: bin, Enabled: false},
			{Name: "badurl", HasURL: true, URL: "ftp://x"},
		},
	})
	defer res.Close()
	if len(res.Started) != 2 {
		t.Fatalf("started %#v failed %#v skipped %#v", res.Started, res.Failed, res.Skipped)
	}
	names := map[string]bool{}
	for _, n := range res.Runtime.PrefixedNames() {
		names[n] = true
	}
	if !names["mcp__echo__echo"] || !names["mcp__docs__echo"] {
		t.Fatalf("catalog %v", res.Runtime.PrefixedNames())
	}
	var sawOff, sawBad bool
	for _, s := range res.Skipped {
		if s.Name == "off" {
			sawOff = true
		}
	}
	for _, f := range res.Failed {
		if f.Name == "badurl" {
			sawBad = true
		}
	}
	if !sawOff || !sawBad {
		t.Fatalf("skips %#v failed %#q", res.Skipped, res.Failed)
	}
}
