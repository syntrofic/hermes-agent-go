package gatewayattach_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

func TestEnsureRuntimeRoundTrip(t *testing.T) {
	for _, length := range []int{1, 120} {
		dir := filepath.Join(t.TempDir(), strings.Repeat("d", length))
		t.Setenv("HERMES_HOME", dir)
		func() {
			defer gatewayattach.StopLiveOwner(dir)
			res, err := gatewayattach.Attach(dir, true, false, 4*time.Second)
			if err != nil || res.Ticket == "" {
				t.Fatalf("attach: %v %s", err, res)
			}
			if o, err := gatewayattach.StartRuntime(dir); err == nil {
				o.Stop()
				t.Fatal("displaced existing owner")
			}
			url, protocols := gatewayattach.WSTarget(*res.Receipt.Endpoint, res.Ticket)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			opts := websocket.DialOptions{Subprotocols: protocols}
			reject := func(target string, code int) {
				sock, response, err := websocket.Dial(ctx, target, &opts)
				if err == nil {
					sock.CloseNow()
					t.Fatal("unexpected upgrade")
				}
				if response == nil || response.StatusCode != code {
					t.Fatalf("expected %d, got %v", code, err)
				}
			}
			opts.HTTPHeader = http.Header{"Origin": {"https://example.invalid"}}
			reject(url, 403)
			opts.HTTPHeader = nil
			opts.Host = "example.invalid"
			reject(url, 403)
			opts.Host = ""
			reject(url+"?x=1", 403)
			conn, _, err := websocket.Dial(ctx, url, &opts)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if conn.Subprotocol() != gatewayattach.WSProtocol {
				t.Fatal("unexpected negotiation")
			}
			read := func() map[string]any {
				_, data, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var m map[string]any
				if err := json.Unmarshal(data, &m); err != nil {
					t.Fatal(err)
				}
				return m
			}
			if m := read(); m["params"].(map[string]any)["type"] != "gateway.ready" {
				t.Fatal(m)
			}
			if err := conn.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{}}`)); err != nil {
				t.Fatal(err)
			}
			if m := read(); m["result"].(map[string]any)["pong"] != true {
				t.Fatal(m)
			}
			reject(url, 401)
		}()
		if _, err := os.Stat(filepath.Join(dir, "gateway.sock.path")); !os.IsNotExist(err) {
			t.Fatal("stale pointer")
		}
		if _, err := os.Stat(filepath.Join(dir, "gateway.sock")); !os.IsNotExist(err) {
			t.Fatal("stale socket")
		}
	}
}

func TestRuntimeRequiresCurrentProfile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", t.TempDir())
	if o, err := gatewayattach.StartRuntime(dir); err == nil {
		o.Stop()
		t.Fatal("different profile")
	}
	t.Setenv("HERMES_HOME", dir)
	path := filepath.Join(dir, "gateway.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if o, err := gatewayattach.StartRuntime(dir); err == nil {
		o.Stop()
		t.Fatal("unexpected replacement")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "keep" {
		t.Fatalf("lost existing file: %v", err)
	}
}

func TestGatewayNativeHTTP(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	owner, err := gatewayattach.StartRuntime(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Stop()
	d, err := gatewayattach.DiscoverEndpoint(dir, time.Second)
	if err != nil || d.Endpoint == nil {
		t.Fatal("discovery", err)
	}
	mint := func(purpose string) string {
		k, e := gatewayattach.MintTicket(dir, d.Endpoint, purpose, "")
		if e != nil {
			t.Fatal(e)
		}
		return k
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	check := func(ticket, path string, status int, extra http.Header) {
		t.Helper()
		r, _ := http.NewRequest(http.MethodGet, d.Endpoint.APIOrigin+path, nil)
		if ticket != "" {
			r.Header.Set("X-Hermes-Gateway-Ticket", ticket)
		}
		for k, vv := range extra {
			for _, v := range vv {
				r.Header.Add(k, v)
			}
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s: status %d, want %d", path, resp.StatusCode, status)
		}
		if status == 200 {
			var body map[string]any
			if json.NewDecoder(resp.Body).Decode(&body) != nil || body["role"] != "gateway" || body["servesSpa"] != false {
				t.Fatal("wrong identity")
			}
		}
	}
	const identity = "/api/host/identity"
	k := mint("native-http")
	check("", identity, 401, nil)
	check(k, identity, 403, http.Header{"Origin": {""}})
	check(k, identity, 401, http.Header{"X-Hermes-Gateway-Ticket": {"second"}})
	check(k, identity, 200, nil)
	check(k, identity, 401, nil)
	check(mint("interactive"), identity, 401, nil)
	check(mint("native-http"), "/api/config?profile=current&profile=unrelated", 403, nil)
}
