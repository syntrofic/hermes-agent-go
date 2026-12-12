package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMCPDashboardLocal(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HERMES_OPTIONAL_MCPS", "")
	t.Setenv("HERMES_SAFE_MODE", "")
	t.Setenv("HERMES_IGNORE_USER_CONFIG", "")
	listener, err := Listen(Options{Token: "TESTONLY-mcp", Host: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	base := "http://" + listener.Addr() + "/api/mcp"
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(path, "/oauth/callback/") {
			req.Header.Set(SessionHeaderName, "TESTONLY-mcp")
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want || strings.Contains(string(b), "TESTONLY-secret") {
			t.Fatalf("%s %s %d, response %.160s", method, path, res.StatusCode, b)
		}
		if strings.HasPrefix(path, "/oauth/callback/") {
			return nil
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if rows := call("GET", "/catalog", "", 200)["entries"].([]any); len(rows) != 66 {
		t.Fatal(len(rows))
	}
	call("GET", "/servers?profile=missing", "", 404)
	call("POST", "/catalog/install", `{"name":"missing"}`, 404)
	call("POST", "/catalog/install", `{"name":"airtable","env":{"PATH":"x"}}`, 400)
	call("POST", "/catalog/install", `{"name":"airtable","enable":false}`, 200)
	call("PUT", "/servers/airtable/enabled", `{"enabled":true}`, 200)
	if row := call("POST", "/servers/airtable/test", "", 200); row["ok"] != false || row["error"] != "OAuth authentication required — no token found." {
		t.Fatal(row)
	}
	call("POST", "/servers", `{"name":"x","command":"echo","url":"http://localhost"}`, 400)
	call("POST", "/servers", `{"name":"demo","url":"https://example.invalid/mcp","auth":"header","bearer_token":"Bearer TESTONLY-secret"}`, 200)
	call("POST", "/servers", `{"name":"demo","command":"echo"}`, 409)
	call("POST", "/servers/demo/auth", "", 400)
	call("PUT", "/servers", `{"servers":{"good":{"command":"echo"},"bad":{"command":"env","env":{"PATH":"untrusted"}}}}`, 400)
	if rows := call("GET", "/servers", "", 200)["servers"].([]any); len(rows) != 2 {
		t.Fatal("partial replace")
	}
	yaml, _ := os.ReadFile(filepath.Join(root, "config.yaml"))
	env, _ := os.ReadFile(filepath.Join(root, ".env"))
	if strings.Contains(string(yaml), "TESTONLY-secret") || !strings.Contains(string(env), "MCP_DEMO_API_KEY=TESTONLY-secret") {
		t.Fatal("header secret not isolated")
	}
	call("DELETE", "/servers/demo", "", 200)
	call("DELETE", "/servers/demo", "", 404)
	call("PUT", "/servers", `{"servers":{"demo":{"command":"echo","disabled":true,"env":{"FOO":"TESTONLY-secret"}}}}`, 200)
	call("PUT", "/servers/demo/enabled", `{"enabled":true}`, 200)
	if row := call("GET", "/servers", "", 200)["servers"].([]any)[0].(map[string]any); row["enabled"] != true {
		t.Fatal("legacy disabled retained")
	}
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/oauth-authorization-server" {
			w.WriteHeader(404)
			return
		}
		base := "http://" + r.Host
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token"})
	}))
	defer auth.Close()
	call("PUT", "/servers", fmt.Sprintf(`{"servers":{"demo":{"url":%q,"oauth":{"client_id":"TESTONLY-client"}}}}`, auth.URL+"/mcp"), 200)
	out := call("POST", "/servers/demo/auth", "", 200)
	if out["status"] != "authorization_required" {
		t.Fatal(out)
	}
	id := out["flow_id"].(string)
	link, _ := url.Parse(out["authorization_url"].(string))
	if link.Query().Get("redirect_uri") != base+"/oauth/callback/demo" {
		t.Fatal("wrong redirect")
	}
	call("GET", "/oauth/flows/"+id, "", 200)
	call("POST", "/servers/demo/auth", "", 409)
	call("GET", "/oauth/callback/demo?state=bad", "", 404)
	call("GET", "/oauth/callback/demo?state="+link.Query().Get("state")+"&error=access_denied", "", 400)
	if row := call("GET", "/oauth/flows/"+id, "", 200); row["status"] != "error" {
		t.Fatal("failure not propagated")
	}
	pending := call("POST", "/servers/demo/auth", "", 200)
	if row := call("DELETE", "/oauth/flows/"+pending["flow_id"].(string), "", 200); row["status"] != "error" {
		t.Fatal(row)
	}
	call("DELETE", "/oauth/flows/expired", "", 200)
	call("GET", "/oauth/flows/expired", "", 404)
	call("PUT", "/servers", `{"servers":{}}`, 200)
	if rows := call("GET", "/servers", "", 200)["servers"].([]any); len(rows) != 0 {
		t.Fatal("replace failed")
	}
}

func TestMCPDashboardGuards(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	h := (&Server{token: "TESTONLY-auth", host: "127.0.0.1"}).Handler()
	for _, kind := range []string{"peer", "host", "origin", "proxy", "missing-token"} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8001/api/mcp/servers", strings.NewReader(`{"name":"x","command":"echo"}`))
		r.RemoteAddr = "127.0.0.1:58221"
		r.Header.Set(SessionHeaderName, "TESTONLY-auth")
		switch kind {
		case "peer":
			r.RemoteAddr = "203.0.113.5:58221"
		case "host":
			r.Host = "evil.invalid"
		case "origin":
			r.Header.Set("Origin", "https://evil.invalid")
		case "proxy":
			r.Header.Set("X-Forwarded-For", "127.0.0.1")
		case "missing-token":
			r.Header.Del(SessionHeaderName)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 && w.Code != 401 {
			t.Fatalf("%s admitted %d", kind, w.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "config.yaml")); !os.IsNotExist(err) {
		t.Fatal("unauthorized write")
	}
}
