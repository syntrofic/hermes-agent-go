package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/browser"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

func browserToolCDP(t *testing.T, env Env, targets []map[string]any, handle func(*websocket.Conn, map[string]any)) string {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	ws := "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/test-token"
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"webSocketDebuggerUrl": ws})
	})
	mux.HandleFunc("/devtools/browser/test-token", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var req map[string]any
			if json.Unmarshal(data, &req) != nil {
				return
			}
			method := strMapValue(req["method"])
			if method == "Target.getTargets" {
				rows := make([]any, len(targets))
				for i := range targets {
					rows[i] = targets[i]
				}
				_ = conn.Write(context.Background(), websocket.MessageText, mustBrowserJSON(map[string]any{"id": req["id"], "result": map[string]any{"targetInfos": rows}}))
				continue
			}
			if handle != nil {
				handle(conn, req)
				continue
			}
			_ = conn.Write(context.Background(), websocket.MessageText, mustBrowserJSON(map[string]any{"id": req["id"], "result": map[string]any{}}))
		}
	})
	browser.DefaultManager.SetLive(env.HermesHome, server.URL)
	t.Cleanup(func() { browser.DefaultManager.ClearLive(env.HermesHome) })
	return ws
}

func mustBrowserJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}

func TestBrowserCDPPrivateGuardTargets(t *testing.T) {
	public := map[string]any{"targetId": "public", "type": "page", "url": "https://example.com/"}
	private := map[string]any{"targetId": "private", "type": "page", "url": "http://127.0.0.1:3000/admin"}
	internal := map[string]any{"targetId": "internal", "type": "page", "url": "chrome://newtab/"}
	worker := map[string]any{"targetId": "worker", "type": "worker", "url": "http://127.0.0.1/worker.js"}
	tests := []struct {
		name    string
		targets []map[string]any
		target  string
		method  string
		blocked bool
	}{
		{"public page", []map[string]any{public, private}, "public", "Runtime.evaluate", false},
		{"private page", []map[string]any{public, private}, "private", "Runtime.evaluate", true},
		{"unknown target with private page", []map[string]any{public, private}, "missing", "Runtime.evaluate", true},
		{"unknown target public pages", []map[string]any{public, internal}, "missing", "Runtime.evaluate", false},
		{"browser level private page", []map[string]any{public, private}, "", "Network.getAllCookies", true},
		{"browser level originless", []map[string]any{internal}, "", "Storage.getCookies", false},
		{"worker private", []map[string]any{public, worker}, "worker", "Runtime.evaluate", true},
		{"allowed tab listing", []map[string]any{public, private}, "", "Target.getTargets", false},
		{"metadata literal", []map[string]any{public}, "public", "Network.loadNetworkResource", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := p5env(t)
			ws := browserToolCDP(t, env, tc.targets, nil)
			params := map[string]any{}
			if tc.name == "metadata literal" {
				params["url"] = "http://169.254.169.254/latest/meta-data/"
			}
			got := browserCDPPrivateGuard(tc.method, params, tc.target, ws, env)
			if (got != "") != tc.blocked {
				t.Fatalf("guard = %q, blocked=%v", got, tc.blocked)
			}
		})
	}
}

func TestBrowserCDPSuccessRedactionAndBinary(t *testing.T) {
	env := p5env(t)
	profile := browser.ProfileKey(env.HermesHome)
	redact.RegisterProfileVaultValue(profile, "vault-password")
	t.Cleanup(func() { redact.ClearProfileVaultValues(profile) })
	secretURL := "http://user:password@example.com/devtools/browser/" + strings.Repeat("a", 36) + "?token=secret"
	browserToolCDP(t, env, []map[string]any{{"targetId": "public", "type": "page", "url": "https://example.com/"}}, func(conn *websocket.Conn, req map[string]any) {
		result := map[string]any{"text": "vault-password " + secretURL, "data": "gAAAAopaque-base64==", "base64Encoded": true}
		if strMapValue(req["method"]) == "Page.captureScreenshot" {
			result = map[string]any{"data": "gAAAAopaque-base64=="}
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustBrowserJSON(map[string]any{"id": req["id"], "result": result}))
	})
	got := BrowserCDP(map[string]any{"method": "Network.getResponseBody", "params": map[string]any{}}, env)
	if strings.Contains(got, "vault-password") || strings.Contains(got, "password@") || strings.Contains(got, "token=secret") || strings.Contains(got, strings.Repeat("a", 36)) {
		t.Fatalf("CDP output leaked a secret: %s", got)
	}
	if !strings.Contains(got, "gAAAAopaque-base64==") {
		t.Fatalf("protocol binary was redacted: %s", got)
	}
	got = BrowserCDP(map[string]any{"method": "Page.captureScreenshot"}, env)
	if !strings.Contains(got, "gAAAAopaque-base64==") {
		t.Fatalf("screenshot bytes were redacted: %s", got)
	}
}

func TestBrowserCDPProtocolErrorAndTimeout(t *testing.T) {
	env := p5env(t)
	browserToolCDP(t, env, nil, func(conn *websocket.Conn, req map[string]any) {
		method := strMapValue(req["method"])
		if method == "Runtime.bad" {
			message := "unknown method http://user:password@example.com/devtools/browser/" + strings.Repeat("z", 36) + "?token=secret"
			_ = conn.Write(context.Background(), websocket.MessageText, mustBrowserJSON(map[string]any{"id": req["id"], "error": map[string]any{"code": -32601, "message": message}}))
			return
		}
		if method == "Runtime.slow" {
			time.Sleep(1200 * time.Millisecond)
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustBrowserJSON(map[string]any{"id": req["id"], "result": map[string]any{}}))
	})
	got := BrowserCDP(map[string]any{"method": "Runtime.bad"}, env)
	if !strings.Contains(got, "unknown method") || strings.Contains(got, strings.Repeat("z", 36)) || strings.Contains(got, "password@") || strings.Contains(got, "token=secret") {
		t.Fatalf("protocol error typography/redaction: %s", got)
	}
	got = BrowserCDP(map[string]any{"method": "Runtime.slow", "timeout": 1}, env)
	if !strings.Contains(got, "timed out") {
		t.Fatalf("timeout typography: %s", got)
	}
}

func TestBrowserCDPRejectsUnsafeLiterals(t *testing.T) {
	env := p5env(t)
	ws := browserToolCDP(t, env, nil, nil)
	for _, method := range []string{"Page.navigate", "Target.createTarget", "Runtime.evaluate"} {
		params := map[string]any{"url": "http://127.0.0.1:3000/"}
		if method == "Runtime.evaluate" {
			params = map[string]any{"expression": "fetch('http://127.0.0.1:3000/')"}
		}
		if got := browserCDPPrivateGuard(method, params, "", ws, env); !strings.Contains(got, "private or internal") {
			t.Fatalf("%s private guard = %q", method, got)
		}
	}
	if got := browserCDPPrivateGuard("Page.navigate", map[string]any{"url": "http://169.254.169.254/"}, "", ws, env); !strings.Contains(got, "cloud metadata") {
		t.Fatalf("metadata guard = %q", got)
	}
}
