package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestBrowserSlashNormalizesAndUsesGateway(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		bad  bool
	}{
		{raw: "", want: "http://127.0.0.1:9222"},
		{raw: "localhost:9222/json/version", want: "http://localhost:9222"},
		{raw: "https://example.test/devtools/browser/AbC?token=hidden", want: "https://example.test/devtools/browser/AbC?token=hidden"},
		{raw: "file:///tmp/browser", bad: true},
	} {
		got, problem := normalizeBrowserSlashURL(tc.raw)
		if tc.bad {
			if problem == "" {
				t.Fatalf("accepted %q", tc.raw)
			}
			continue
		}
		if problem != "" || got != tc.want {
			t.Fatalf("normalize %q = %q, %q", tc.raw, got, problem)
		}
	}

	var method, action, endpoint string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, data, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		var request struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(data, &request) != nil {
			return
		}
		method, action = request.Method, request.Params["action"].(string)
		endpoint, _ = request.Params["url"].(string)
		result := map[string]any{"connected": true, "url": endpoint}
		if action == "disconnect" {
			result = map[string]any{"connected": false}
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustCLIJSON(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}))
	}))
	defer server.Close()
	t.Setenv("HERMES_TUI_GATEWAY_URL", "ws"+strings.TrimPrefix(server.URL, "http"))
	var out strings.Builder
	ctx := &Ctx{Stdout: &out, Stderr: &out, Args: map[string]any{}}
	got := slashBrowser(ctx, "connect", "localhost:9333/json/version")
	if method != "browser.manage" || action != "connect" || endpoint != "http://localhost:9333" || !strings.Contains(got, "Browser connected") {
		t.Fatalf("gateway call %s %s %q, output %q", method, action, endpoint, got)
	}
	got = slashBrowser(ctx, "disconnect", "")
	if action != "disconnect" || !strings.Contains(got, "Browser disconnected") {
		t.Fatalf("disconnect %s %q", action, got)
	}
}

func mustCLIJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}
