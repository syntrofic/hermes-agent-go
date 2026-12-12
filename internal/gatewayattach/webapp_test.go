package gatewayattach_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

func TestWebappGatewayRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	dist := os.Getenv("HERMES_TEST_WEBAPP_BUILD")
	if dist == "" {
		dist = t.TempDir()
		if err := os.Mkdir(filepath.Join(dist, "assets"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte(`<html><head><script src="./assets/index-x.js"></script></head></html>`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dist, "assets", "index-x.js"), []byte("void 0"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "webapp", "session-token"), filepath.Join(dist, "assets", "private")); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HERMES_WEBAPP_DIST", dist)
	port, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := port.Addr().String()
	config := fmt.Sprintf("webapp:\n  enabled: true\n  port: '%d'\n", port.Addr().(*net.TCPAddr).Port)
	_ = port.Close()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	owner, err := gatewayattach.StartRuntime(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Stop()
	origin := "http://" + addr
	status, err := gatewayattach.WebappQuery(dir, "webapp-status")
	if err != nil || status.State != "serving" || status.URL != origin {
		t.Fatal(status.State, status.Reason, err)
	}
	launch := func() string {
		link, err := gatewayattach.WebappQuery(dir, "webapp-launch")
		if err != nil || link.Expires != 60 || !link.Private {
			t.Fatal("launch refused", err)
		}
		u, err := url.Parse(link.URL)
		if err != nil || u.Path != "/webapp/launch" || u.RawQuery != "" || u.Host != addr {
			t.Fatal("capability in wrong location")
		}
		q, err := url.ParseQuery(u.Fragment)
		if err != nil || len(q.Get("ticket")) != 43 {
			t.Fatal("no ticket")
		}
		return q.Get("ticket")
	}
	tokenBytes, err := os.ReadFile(filepath.Join(dir, "webapp", "session-token"))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(tokenBytes))
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	request := func(path, method, source, session, ticket string, status int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, origin+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if source != "" {
			req.Header.Set("Origin", source)
		}
		if session != "" {
			req.Header.Set("X-Hermes-Session-Token", session)
		}
		if ticket != "" {
			req.Header.Set("X-Hermes-Window-Ticket", ticket)
		}
		if source == "spoof" {
			req.Host = "untrusted.example"
			req.Header.Set("Origin", origin)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s: got %d want %d", path, resp.StatusCode, status)
		}
		if path != "/webapp/window-session" && strings.Contains(string(b), token) {
			t.Fatalf("%s leaked session token", path)
		}
		if status == 200 && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			if resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("Cache-Control") != "no-store" {
				t.Fatal("unsafe Webapp HTML headers")
			}
		}
		return string(b)
	}
	get := func(path string) string { return request(path, "GET", "", "", "", 200) }
	page := get("/")
	if !strings.Contains(page, `__HERMES_UI_SURFACE__="webapp"`) || strings.Contains(page, "__HERMES_SESSION_TOKEN__") {
		t.Fatal("unsafe bootstrap")
	}
	script := regexp.MustCompile(`src="\./(assets/index-[^"]+\.js)"`).FindStringSubmatch(page)
	if len(script) != 2 || get("/"+script[1]) == "" {
		t.Fatal("renderer entrypoint unavailable")
	}
	if !strings.Contains(get("/webapp/window"), "BroadcastChannel") || !strings.Contains(get("/webapp/launch"), "sessionStorage.setItem") {
		t.Fatal("window handoff unavailable")
	}
	request("/assets/private", "GET", "", "", "", 404)
	request("/assets/../webapp/session-token", "GET", "", "", "", 404)
	request("/api/status", "GET", "", "", "", 401)
	request("/api/status", "GET", origin, token, "", 200)
	for _, path := range []string{"/api/profiles", "/api/profiles/sessions", "/api/profiles/sessions/sidebar", "/api/profiles/projects/tree", "/api/ui-preferences"} {
		request(path, "GET", "", "", "", 401)
		request(path, "GET", origin, token, "", 200)
		request(path+"?profile=other", "GET", origin, token, "", 403)
	}
	request("/api/profiles/sessions/sidebar?recents_profile=other", "GET", origin, token, "", 403)
	request("/api/profiles/sessions/sidebar?recents_profile=default&recents_profile=all", "GET", origin, token, "", 403)
	request("/api/env", "GET", origin, token, "", 404)
	request("/api/status?profile=other", "GET", origin, token, "", 403)
	request("/api/status?profile=default&profile=other", "GET", origin, token, "", 400)
	const exchange = "/webapp/window-session"
	const socket = "/api/webapp/socket-ticket?socket=gateway"
	const window = "/api/webapp/window-ticket"
	one := launch()
	for _, source := range []string{"", "https://cross-origin.invalid", "spoof"} {
		request(exchange, "POST", source, "", one, 403)
	}
	field := func(data, key string) string {
		var m map[string]any
		if json.Unmarshal([]byte(data), &m) != nil {
			t.Fatal("invalid JSON")
		}
		v, _ := m[key].(string)
		if len(v) != 43 {
			t.Fatal("invalid ticket or token")
		}
		return v
	}
	if field(request(exchange, "POST", origin, "", one, 200), "token") != token {
		t.Fatal("wrong session token")
	}
	request(exchange, "POST", origin, "", one, 403)
	request(socket, "POST", origin, "", "", 401)
	request(socket, "POST", "https://other.invalid", token, "", 403)
	request(socket+"&profile=other", "POST", origin, token, "", 403)
	request("/api/webapp/socket-ticket?socket=other", "POST", origin, token, "", 400)
	child := field(request(window, "POST", origin, token, "", 200), "ticket")
	grant := field(request(socket, "POST", origin, token, "", 200), "ticket")
	request(exchange, "POST", origin, "", grant, 403)
	pending := launch()
	d, err := gatewayattach.DiscoverEndpoint(dir, time.Second)
	if err != nil || d.Endpoint == nil {
		t.Fatal("native endpoint", err)
	}
	native, err := gatewayattach.MintTicket(dir, d.Endpoint, "interactive", "")
	if err != nil {
		t.Fatal(err)
	}
	browserURL := "ws://" + addr + "/api/ws?native_dial=browser"
	dial := func(url, source, ticket string, status int) *websocket.Conn {
		t.Helper()
		opts := &websocket.DialOptions{Subprotocols: []string{gatewayattach.WSProtocol, gatewayattach.WSTicketPrefix + ticket}}
		if source != "" {
			opts.HTTPHeader = http.Header{"Origin": {source}}
		}
		conn, resp, err := websocket.Dial(ctx, url, opts)
		if status != 101 {
			if err == nil {
				conn.CloseNow()
				t.Fatal("unexpected successful upgrade")
			}
			if resp == nil || resp.StatusCode != status {
				t.Fatalf("expected upgrade status %d: %v", status, err)
			}
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		_, b, err := conn.Read(ctx)
		if err != nil || !strings.Contains(string(b), "gateway.ready") {
			conn.CloseNow()
			t.Fatal("no gateway.ready", err)
		}
		return conn
	}
	nativeURL, _ := gatewayattach.WSTarget(*d.Endpoint, native)
	dial(nativeURL, "", grant, 401)
	dial(browserURL, origin, native, 401)
	dial(browserURL, origin, child, 401)
	dial(browserURL, "", grant, 403)
	dial(browserURL, "https://cross-origin.invalid", grant, 403)
	dial(browserURL+"&ticket=invalid", origin, grant, 403)
	if field(request(exchange, "POST", origin, "", child, 200), "token") != token {
		t.Fatal("child handoff")
	}
	ws := dial(browserURL, origin, grant, 101)
	defer ws.CloseNow()
	dial(browserURL, origin, grant, 401)
	nativeWS := dial(nativeURL, "", native, 101)
	defer nativeWS.CloseNow()
	orphan := field(request(socket, "POST", origin, token, "", 200), "ticket")
	signout, err := gatewayattach.WebappQuery(dir, "webapp-sign-out")
	if err != nil || !signout.SignedOut || signout.Closed == nil || *signout.Closed != 1 {
		t.Fatal("incorrect sign-out", err)
	}
	request(window, "POST", origin, token, "", 401)
	request(exchange, "POST", origin, "", pending, 403)
	dial(browserURL, origin, orphan, 401)
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("Webapp socket not closed")
	}
	if err := nativeWS.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	_, reply, err := nativeWS.Read(ctx)
	if err != nil || !strings.Contains(string(reply), `"pong":true`) {
		t.Fatal("native socket disrupted", err)
	}
	if field(request(exchange, "POST", origin, "", launch(), 200), "token") == token {
		t.Fatal("old credential reused")
	}
}
