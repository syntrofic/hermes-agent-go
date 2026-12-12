package webapp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/server"
)

// Exercise the actual Webapp listener, without starting a native gateway or
// reading a private browser credential from the test runner's account.
func TestWebappGatewayConnectionIsolation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	var hits, redirected atomic.Int32
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer trap.Close()
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" || r.Method != "GET" || r.Header.Get(server.SessionHeaderName) != "TESTONLY-remote" || r.Header.Get("X-Test") != "TESTONLY-header" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected outbound request")
		}
		if hits.Add(1) == 1 {
			io.WriteString(w, `{"version":"0.1.0"}`)
			return
		}
		http.Redirect(w, r, trap.URL, 302)
	}))
	defer destination.Close()
	l := &Listener{home: home, profile: "default", token: "TESTONLY-browser"}
	app := httptest.NewUnstartedServer(l)
	l.addr = app.Listener.Addr().String()
	l.origin = "http://" + l.addr
	l.connections = server.NewWebappConnections(home, l.addr, l.authorized)
	app.Start()
	defer app.Close()
	call := func(method, suffix, body, origin, token string, want int) string {
		t.Helper()
		req, err := http.NewRequest(method, app.URL+suffix, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if token != "" {
			req.Header.Set(server.SessionHeaderName, token)
		}
		req.Header.Set("Cookie", "test=TESTONLY-browser")
		resp, err := app.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want || strings.Contains(string(b), "TESTONLY") {
			t.Fatalf("%s %s response %d, want %d", method, suffix, resp.StatusCode, want)
		}
		return string(b)
	}
	const path = server.WebappConnectionsPath
	raw := `{"kind":"remote","label":"Lab","url":"` + destination.URL + `","token":"TESTONLY-remote","headers":{"Cookie":"bad","X-Test":"TESTONLY-header","Authorization":"bad"}}`
	call("GET", path, "", "", "", 401)
	call("POST", path, raw, "", l.token, 403)
	call("POST", path, raw, "https://fixture.invalid", l.token, 403)
	call("POST", path, raw, l.origin, "TESTONLY-other", 401)
	call("POST", path+"?profile=remote", raw, l.origin, l.token, 403)
	call("POST", "/api/webapp/socket-ticket", raw, l.origin, l.token, 400)
	if _, err := os.Stat(filepath.Join(home, "gateway-connections.json")); !os.IsNotExist(err) {
		t.Fatal("unauthorized write")
	}
	call("POST", path, raw, l.origin, l.token, 200)
	if hits.Load() != 0 {
		t.Fatal("save contacted remote")
	}
	if !strings.Contains(call("POST", path+"/lab/test", "", l.origin, l.token, 200), "0.1.0") {
		t.Fatal("probe response")
	}
	call("POST", path+"/lab/test", "", l.origin, l.token, 400)
	if hits.Load() != 2 || redirected.Load() != 0 {
		t.Fatal("probe followed redirect")
	}
	call("GET", server.WebappConnectionCallback+"?state=bogus&code=TESTONLY-code", "", "", "", 400)
}
