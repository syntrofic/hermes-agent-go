package server

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

const fixtureToken = "TESTONLY-p10b-session-token"

func p10bHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", filepath.Join(dir, "uh"))
	t.Setenv(EnvSessionToken, fixtureToken)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	if err := os.MkdirAll(filepath.Join(dir, "uh"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func startLoopback(t *testing.T) *Server {
	t.Helper()
	p10bHome(t)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	srv, err := Listen(Options{
		Host:      "127.0.0.1",
		Port:      0,
		Token:     fixtureToken,
		Role:      "serve",
		ServesSpa: false,
		Interrupt: stop,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	if host, _, _ := net.SplitHostPort(srv.Addr()); host != "127.0.0.1" {
		t.Fatalf("bound %q", srv.Addr())
	}
	return srv
}

func get(t *testing.T, url string, hdr map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

func TestRejectsNonLoopbackListen(t *testing.T) {
	_, err := Listen(Options{Host: "0.0.0.0", Port: 0, Token: fixtureToken})
	if err == nil {
		t.Fatal("expected refusal")
	}
}

func TestHealthPublicAndStatusPublic(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/health", nil)
	if code != 200 {
		t.Fatalf("health %d %s", code, body)
	}
	var health Health
	if err := json.Unmarshal(body, &health); err != nil {
		t.Fatal(err)
	}
	if !health.OK || health.AuthRequired || health.Version != version.Version {
		t.Fatalf("health %+v", health)
	}

	code, body = get(t, base+"/api/status", nil)
	if code != 200 {
		t.Fatalf("status %d %s", code, body)
	}
	var st map[string]any
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{
		"version", "release_date", "import_keep_host", "config_version", "latest_config_version",
		"can_update_hermes", "gateway_running", "gateway_state", "gateway_platforms",
		"active_agents", "gateway_busy", "gateway_drainable", "restart_drain_timeout",
		"active_sessions", "auth_required", "auth_providers", "auth_flows", "peer_access",
		"nous_session_valid", "components", "overall", "profiles", "gateway_mode",
		"hermes_home", "config_path", "env_path",
	} {
		if _, ok := st[k]; !ok {
			t.Fatalf("missing %s in %s", k, body)
		}
	}
	if st["version"] != version.Version || st["release_date"] != version.ReleaseDate {
		t.Fatalf("version fields %v %v", st["version"], st["release_date"])
	}
	if st["import_keep_host"] != float64(1) {
		t.Fatalf("import_keep_host %v", st["import_keep_host"])
	}
	if st["auth_required"] != false {
		t.Fatalf("auth_required %v", st["auth_required"])
	}
	if st["gateway_running"] != false || st["gateway_state"] != "stopped" {
		t.Fatalf("gateway %v %v", st["gateway_running"], st["gateway_state"])
	}
	if st["gateway_mode"] != "none" || st["overall"] != "degraded" {
		t.Fatalf("mode/overall %v %v", st["gateway_mode"], st["overall"])
	}
	if st["nous_session_valid"] != "unknown" {
		t.Fatalf("nous %v", st["nous_session_valid"])
	}
	comps := st["components"].(map[string]any)
	gw := comps["gateway"].(map[string]any)
	if gw["status"] != "degraded" || gw["state"] != "stopped" {
		t.Fatalf("gateway component %v", gw)
	}
	dash := comps["dashboard"].(map[string]any)
	if dash["status"] != "ok" || dash["selftest"] != "unknown" {
		t.Fatalf("dashboard component %v", dash)
	}
}

func TestIdentityAndIdleRequireToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	for _, path := range []string{"/api/host/identity", "/api/health/idle"} {
		code, body := get(t, base+path, nil)
		if code != 401 {
			t.Fatalf("%s without token: %d %s", path, code, body)
		}
		var errBody map[string]any
		if err := json.Unmarshal(body, &errBody); err != nil || errBody["detail"] != "Unauthorized" {
			t.Fatalf("%s typography %s", path, body)
		}
		if string(body) != "" && (string(body) == fixtureToken || containsToken(body)) {
			t.Fatalf("token leaked in error body")
		}
	}

	hdr := map[string]string{SessionHeaderName: fixtureToken}
	code, body := get(t, base+"/api/host/identity", hdr)
	if code != 200 {
		t.Fatalf("identity %d %s", code, body)
	}
	var ident Identity
	if err := json.Unmarshal(body, &ident); err != nil {
		t.Fatal(err)
	}
	if !ident.OK || ident.ProtocolVersion != 1 || ident.Role != "serve" || ident.ServesSpa {
		t.Fatalf("identity %+v", ident)
	}
	if ident.PID != os.Getpid() {
		t.Fatalf("pid %d want %d", ident.PID, os.Getpid())
	}

	code, body = get(t, base+"/api/health/idle", map[string]string{"Authorization": "Bearer " + fixtureToken})
	if code != 200 {
		t.Fatalf("idle bearer %d %s", code, body)
	}
	var idle IdleProof
	if err := json.Unmarshal(body, &idle); err != nil {
		t.Fatal(err)
	}
	if !idle.OK || idle.Idle != true || idle.Reason != nil {
		t.Fatalf("idle %+v", idle)
	}
}

func TestIdentityRejectsWrongToken(t *testing.T) {
	srv := startLoopback(t)
	code, body := get(t, "http://"+srv.Addr()+"/api/host/identity", map[string]string{
		SessionHeaderName: "TESTONLY-wrong-token",
	})
	if code != 401 {
		t.Fatalf("got %d %s", code, body)
	}
}

func containsToken(body []byte) bool {
	return len(body) > 0 && string(body) == fixtureToken
}
