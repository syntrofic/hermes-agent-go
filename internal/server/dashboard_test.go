package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardBundleAndTokenBoundary(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{"index.html": "<html><head></head><body>Dashboard</body></html>", "assets/app.js": "const ready = 1;"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("private file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "assets", "leak.js")); err != nil {
		t.Fatal(err)
	}
	const secret = "test-only-dashboard"
	s, e := Listen(Options{Role: "dashboard", ServesSpa: true, WebDir: dir, Token: secret, InitialProfile: "x</script><script>bad"})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, tc := range []struct {
		path, host, origin string
		status             int
		html               bool
	}{
		{"/", "", "", 200, true}, {"/sessions", "", "", 200, true}, {"/assets/app.js", "", "", 200, false},
		{"/api/unknown", "", "", 404, false}, {"/assets/missing.js", "", "", 404, false},
		{"/assets/leak.js", "", "", 404, false}, {"/hermes-build.json", "", "", 404, false},
		{"/", "attacker.invalid", "", 403, false}, {"/", "", "http://attacker.invalid", 403, false},
		{"/", "", "http://127.0.0.1:1", 403, false}, {"/", "", "null", 403, false},
	} {
		req, _ := http.NewRequest("GET", "http://"+s.Addr()+tc.path, nil)
		if tc.host != "" {
			req.Host = tc.host
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		body := string(b)
		if err != nil || resp.StatusCode != tc.status || strings.Contains(body, secret) != tc.html || strings.Contains(body, "private file") || strings.Contains(body, "<script>bad") {
			t.Errorf("%+v: status=%d token=%t", tc, resp.StatusCode, strings.Contains(body, secret))
		}
		if tc.html && (resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(body, "window.__HERMES_SESSION_TOKEN__=")) {
			t.Error("missing bootstrap")
		}
		if tc.path == "/assets/app.js" && body != "const ready = 1;" {
			t.Error("missing asset")
		}
	}
}
