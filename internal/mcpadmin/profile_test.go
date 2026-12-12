package mcpadmin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

func isolatedScope(t *testing.T) Scope {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HERMES_SAFE_MODE", "")
	t.Setenv("HERMES_IGNORE_USER_CONFIG", "")
	pool := &Pool{}
	t.Cleanup(pool.Close)
	return Scope{Home: root, Pool: pool}
}

type scriptedServer struct {
	url       string
	inits     atomic.Int32
	exchanges atomic.Int32
	challenge atomic.Value
	secret    atomic.Value
}

func mockService(t *testing.T) *scriptedServer {
	t.Helper()
	s := &scriptedServer{}
	s.secret.Store("TESTONLY-access")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		send := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			send(Response{"authorization_servers": []string{base}, "resource": base + "/mcp"})
		case "/.well-known/oauth-authorization-server":
			send(Response{"issuer": base, "authorization_endpoint": base + "/authorize", "registration_endpoint": base + "/register", "token_endpoint": base + "/token", "code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true})
		case "/register":
			var in Response
			if json.NewDecoder(r.Body).Decode(&in) != nil || in["token_endpoint_auth_method"] != "none" {
				t.Error("bad DCR")
				w.WriteHeader(400)
				return
			}
			send(Response{"client_id": "TESTONLY-id"})
		case "/token":
			if e := r.ParseForm(); e != nil {
				t.Error(e)
				return
			}
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("client_id") != "TESTONLY-id" || r.Form.Get("code") != "TESTONLY-code" || r.Form.Get("resource") != base+"/mcp" || s.challenge.Load() != base64.RawURLEncoding.EncodeToString(sum[:]) {
				t.Error("PKCE verification failed")
				w.WriteHeader(400)
				return
			}
			s.exchanges.Add(1)
			send(Response{"access_token": "TESTONLY-access", "expires_in": 3600, "token_type": "Bearer"})
		case "/mcp":
			if r.Header.Get("Authorization") != "Bearer "+s.secret.Load().(string) {
				w.WriteHeader(401)
				return
			}
			var req struct {
				ID     any
				Method string
				Params map[string]any
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				w.WriteHeader(400)
				return
			}
			var result Response
			switch req.Method {
			case "initialize":
				s.inits.Add(1)
				w.Header().Set("Mcp-Session-Id", "TESTONLY-sess")
				result = Response{"capabilities": Response{"tools": Response{}, "prompts": Response{}, "resources": Response{}}}
			case "notifications/initialized":
				w.WriteHeader(202)
				return
			case "tools/list":
				if req.Params["cursor"] == "next" {
					result = Response{"tools": []Response{{"name": "other"}}}
				} else {
					result = Response{"tools": []Response{{"name": "echo", "description": strings.Repeat("x", 100), "inputSchema": Response{"type": "object"}}}, "nextCursor": "next"}
				}
			case "prompts/list":
				result = Response{"prompts": []Response{{"name": "one"}}}
			case "resources/list":
				result = Response{"resources": []Response{{"name": "one"}, {"name": "two"}}}
			case "tools/call":
				result = Response{"content": []Response{{"type": "text", "text": "pong"}}}
			default:
				w.WriteHeader(400)
				return
			}
			send(Response{"jsonrpc": "2.0", "id": req.ID, "result": result})
		default:
			w.WriteHeader(404)
		}
	}))
	s.url = server.URL
	t.Cleanup(server.Close)
	return s
}

func TestOAuthFlowProfilePKCE(t *testing.T) {
	p := isolatedScope(t)
	s := mockService(t)
	_, e := p.Mutate("add", "demo", FromMap(Response{"config": Response{"url": s.url + "/mcp"}}))
	if e != nil {
		t.Fatal(e)
	}
	fs := &Flows{}
	defer fs.Close()
	ctx := context.Background()
	foreign := Scope{Home: t.TempDir()}
	for _, redirect := range []string{"http://127.0.0.1:30105/callback", ""} {
		out, err := fs.Start(ctx, p, "demo", redirect)
		if err != nil {
			t.Fatal(err)
		}
		id := txt(out["session_id"])
		target, e := url.Parse(txt(out["auth_url"]))
		if e != nil {
			t.Fatal(e)
		}
		args := target.Query()
		if args.Get("code_challenge_method") != "S256" || len(args.Get("state")) < 32 || args.Get("client_id") != "TESTONLY-id" {
			t.Fatal("missing PKCE parameters")
		}
		s.challenge.Store(args.Get("code_challenge"))
		if _, err := fs.Start(ctx, p, "demo", redirect); err == nil || err.HTTP != 409 {
			t.Fatal("duplicate flow allowed")
		}
		if row := fs.RPC(foreign, "oauth.cancel", "demo", id, nil); row["ok"] != false {
			t.Fatal("cross-profile cancellation")
		}
		if row := fs.RPC(p, "oauth.poll", "other", id, nil); row["status"] != "error" {
			t.Fatal("wrong server")
		}
		for _, in := range []Response{{"code": "TESTONLY-code", "state": "bad", "iss": s.url}, {"code": "TESTONLY-code", "state": args.Get("state"), "iss": "https://invalid.example"}} {
			if row := fs.RPC(p, "oauth.callback", "demo", id, in); row["ok"] != false {
				t.Fatal("invalid callback accepted")
			}
		}
		code := Response{"code": "TESTONLY-code", "state": args.Get("state"), "iss": s.url}
		if redirect == "" {
			cb := args.Get("redirect_uri") + "?" + url.Values{"code": {"TESTONLY-code"}, "state": {args.Get("state")}, "iss": {s.url}}.Encode()
			res, e := http.Get(cb)
			if e != nil {
				t.Fatal(e)
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatal("loopback callback", res.StatusCode)
			}
		} else if row := fs.RPC(p, "oauth.callback", "demo", id, code); row["ok"] != true {
			t.Fatal("relay", row)
		}
		if row := fs.RPC(p, "oauth.callback", "demo", id, code); row["ok"] != false {
			t.Fatal("replay")
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			row := fs.RPC(p, "oauth.poll", "demo", id, nil)
			if row["status"] == "approved" {
				if len(row["tools"].([]Response)) != 2 {
					t.Fatal("missing paginated tools")
				}
				break
			}
			if row["status"] == "error" || time.Now().After(deadline) {
				t.Fatal("poll", row["error_message"])
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if s.exchanges.Load() != 2 {
		t.Fatal("exchanges", s.exchanges.Load())
	}
	store := p.storage("demo")
	info, e2 := os.Stat(store.TokensPath())
	if e2 != nil || info.Mode().Perm() != 0600 {
		t.Fatal("token permissions")
	}
	if store.BoundAccessToken("demo", s.url+"/mcp") != "TESTONLY-access" || store.BoundAccessToken("demo", s.url+"/other") != "" || store.BoundAccessToken("other", s.url+"/mcp") != "" {
		t.Fatal("resource binding")
	}
	if foreign.storage("demo").HasCachedTokens() {
		t.Fatal("foreign token persisted")
	}
	probe, failed := p.Probe(ctx, "demo")
	if failed != nil || probe["ok"] != true || probe["prompts"] != 1 || probe["resources"] != 2 || probe["oauth_tokens_present"] != true {
		t.Fatal(probe, failed)
	}
	if len(probe["tools"].([]Response)[0]["description"].(string)) != 80 {
		t.Fatal("long description")
	}
	out, err := fs.Start(ctx, p, "demo", "http://localhost:34001/callback")
	if err != nil {
		t.Fatal(err)
	}
	id := txt(out["session_id"])
	if fs.RPC(p, "oauth.cancel", "demo", id, nil)["status"] != "error" || fs.RPC(p, "oauth.poll", "demo", id, nil)["error_message"] != "OAuth cancelled by user" {
		t.Fatal("cancel")
	}
	if store.ReadAccessToken() != "TESTONLY-access" {
		t.Fatal("cancel destroyed prior token")
	}
}

func TestPoolReloadLeaseAndCredentials(t *testing.T) {
	p := isolatedScope(t)
	s := mockService(t)
	dir := t.TempDir()
	_, e := p.Mutate("add", "demo", FromMap(Response{"config": Response{"url": s.url + "/mcp", "tools": Response{"include": []string{"echo"}}}, "bearer_token": "TESTONLY-access"}))
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, e = p.Reload(ctx, dir, "", false); e != nil {
		t.Fatal(e)
	}
	view, done := p.OpenTurn(ctx, dir, nil)
	name := mcp.PrefixedToolName("demo", "echo")
	if s.inits.Load() != 1 || fmt.Sprint(view.PrefixedNames()) != "["+name+"]" {
		t.Fatalf("pool not reused or tool filter ignored %d %v", s.inits.Load(), view.PrefixedNames())
	}
	filtered, release := p.OpenTurn(ctx, dir, []string{"other"})
	if len(filtered.PrefixedNames()) != 0 {
		t.Fatal("toolsets ignored")
	}
	release()
	secondary := Scope{Home: t.TempDir(), Pool: p.Pool}
	other, release := secondary.OpenTurn(ctx, dir, nil)
	if len(other.PrefixedNames()) != 0 {
		t.Fatal("cross profile pool")
	}
	release()
	_, release = p.OpenTurn(ctx, t.TempDir(), nil)
	release()
	if s.inits.Load() != 2 {
		t.Fatal("cross cwd pool")
	}
	old := p.Pool.current
	s.secret.Store("TESTONLY-new")
	if _, e = p.Mutate("set_api_key", "demo", FromMap(Response{"value": "TESTONLY-new"})); e != nil {
		t.Fatal(e)
	}
	newest, release := p.OpenTurn(ctx, dir, nil)
	defer release()
	if len(newest.PrefixedNames()) != 1 || s.inits.Load() != 3 || !old.retired {
		t.Fatal("credential rotation failed")
	}
	if len(old.result.Runtime.PrefixedNames()) != 1 {
		t.Fatal("active turn interrupted")
	}
	done()
	done()
	if len(old.result.Runtime.PrefixedNames()) != 0 {
		t.Fatal("retired generation leaked")
	}
	if _, e = p.Reload(ctx, dir, "", false); e != nil {
		t.Fatal(e)
	}
	status, _ := p.List(true)
	if status["servers"].([]Response)[0]["status"] != "connected" {
		t.Fatal(status)
	}
	latest := p.Pool.current
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, release := p.OpenTurn(ctx, dir, nil)
			defer release()
			if got, ok := view.CallMCP(name, nil); !ok || got != "pong" {
				t.Errorf("cached call %v %s", ok, got)
			}
		}()
	}
	wg.Wait()
	p.Pool.Close()
	if len(latest.result.Runtime.StartedServers()) != 0 {
		t.Fatal("connections leaked after close")
	}
}

func TestMCPProfileWritesAndIsolation(t *testing.T) {
	p := isolatedScope(t)
	s := mockService(t)
	key := mcp.EnvKeyForServer("demo")
	t.Setenv(key, "TESTONLY-access")
	p.Home = t.TempDir()
	if _, e := p.Mutate("add", "demo", FromMap(Response{"config": Response{"url": s.url + "/mcp", "headers": Response{"Authorization": "Bearer $" + "{" + key + "}"}}})); e != nil {
		t.Fatal(e)
	}
	if row, e := p.Probe(context.Background(), "demo"); e != nil || row["ok"] != false || s.inits.Load() != 0 {
		t.Fatal("borrowed launch secret")
	}
	if _, e := p.Mutate("set_api_key", "demo", FromMap(Response{"env_var": "PATH", "value": "TESTONLY-value"})); e == nil {
		t.Fatal("denylisted key accepted")
	}
	if _, e := p.Mutate("set_api_key", "demo", FromMap(Response{"value": "TESTONLY-access"})); e != nil {
		t.Fatal(e)
	}
	if row, e := p.Probe(context.Background(), "demo"); e != nil || row["ok"] != true {
		t.Fatal("secondary secret failed", e, row)
	}
	if err := os.Symlink(filepath.Join(p.Home, ".env"), filepath.Join(p.Home, "bad")); err != nil {
		t.Fatal(err)
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := p.Mutate("add", "x", FromMap(Response{"preset": "codex"})); e == nil {
				successes.Add(1)
			} else if e.RPC != 4090 {
				t.Errorf("unexpected duplicate result: %v", e)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("racing writes")
	}
}

func TestMCPBrowserLogin(t *testing.T) {
	p := isolatedScope(t)
	s := mockService(t)
	_, e := p.Mutate("add", "demo", FromMap(Response{"config": Response{"url": s.url + "/mcp"}}))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	login := func(_ context.Context, name string) ([]mcp.Tool, error) {
		return p.BrowserLogin(ctx, name, func(raw string) {
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			q := u.Query()
			s.challenge.Store(q.Get("code_challenge"))
			response, err := http.Get(q.Get("redirect_uri") + "?" + url.Values{"code": {"TESTONLY-code"}, "state": {q.Get("state")}, "iss": {s.url}}.Encode())
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 200 {
				t.Fatal(response.StatusCode)
			}
		})
	}
	var out strings.Builder
	entry := FromMap(Response{"url": s.url + "/mcp"})
	if !mcp.ReauthOAuthServer("demo", entry, "browser", mcp.ReauthPrinter{Out: &out, Browser: login}) || !strings.Contains(out.String(), "2 tool(s) available") {
		t.Fatal(out.String())
	}
	if strings.Contains(out.String(), "TESTONLY") {
		t.Fatal("CLI exposed a credential")
	}
}
