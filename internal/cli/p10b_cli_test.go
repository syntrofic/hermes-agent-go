package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/server"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

const p10bToken = "TESTONLY-p10b-session-token"

func startLoopbackServeCLI(t *testing.T) (base string, port int, wait func() (int, string, string)) {
	t.Helper()
	p9aHome(t)
	t.Setenv(server.EnvSessionToken, p10bToken)
	ready := filepath.Join(t.TempDir(), "ready.json")
	t.Setenv("HERMES_DESKTOP_READY_FILE", ready)

	stop := make(chan struct{})
	serveInterrupt = stop
	var so, se bytes.Buffer
	done := make(chan int, 1)
	var waited atomic.Bool
	var exitCode int
	go func() {
		done <- Run([]string{"serve", "--host", "127.0.0.1", "--port", "0"}, &so, &se)
	}()
	waitDone := func() int {
		if waited.CompareAndSwap(false, true) {
			select {
			case exitCode = <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("serve did not exit after interrupt")
			}
		}
		return exitCode
	}
	t.Cleanup(func() {
		serveInterrupt = nil
		select {
		case <-stop:
		default:
			close(stop)
		}
		_ = waitDone()
	})

	deadline := time.Now().Add(5 * time.Second)
	var portN int
	for time.Now().Before(deadline) {
		select {
		case code := <-done:
			t.Fatalf("serve exited early %d stdout=%q stderr=%q", code, so.String(), se.String())
		default:
		}
		raw, err := os.ReadFile(ready)
		if err == nil && len(raw) > 0 {
			var payload struct {
				Port int `json:"port"`
			}
			if json.Unmarshal(raw, &payload) == nil && payload.Port > 0 {
				portN = payload.Port
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if portN == 0 {
		t.Fatalf("ready file was not written; stderr=%q stdout=%q", se.String(), so.String())
	}
	base = "http://127.0.0.1:" + itoa(portN)
	// Confirm the listener answers before returning.
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(base + "/api/health")
	if err != nil {
		t.Fatalf("health after start: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("health status %d", resp.StatusCode)
	}
	wait = func() (int, string, string) {
		select {
		case <-stop:
		default:
			close(stop)
		}
		code := waitDone()
		return code, so.String(), se.String()
	}
	return base, portN, wait
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestServeCLILoopbackHealthIdentityStatus(t *testing.T) {
	base, port, wait := startLoopbackServeCLI(t)
	client := &http.Client{Timeout: 2 * time.Second}

	resp, err := client.Get(base + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("health %d %s", resp.StatusCode, body)
	}

	req, _ := http.NewRequest(http.MethodGet, base+"/api/host/identity", nil)
	req.Header.Set(server.SessionHeaderName, p10bToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("identity %d %s", resp.StatusCode, body)
	}
	var ident server.Identity
	if err := json.Unmarshal(body, &ident); err != nil {
		t.Fatal(err)
	}
	if !ident.OK || ident.Role != "serve" || ident.ServesSpa || ident.ProtocolVersion != 1 {
		t.Fatalf("identity %+v", ident)
	}

	resp, err = client.Get(base + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var st map[string]any
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if st["version"] != version.Version || st["auth_required"] != false {
		t.Fatalf("status %s", body)
	}

	code, so, se := run("serve", "--status")
	if code != 0 {
		t.Fatalf("status exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "1 hermes dashboard/serve process(es) running:") || !strings.Contains(so, "[serve]") {
		t.Fatalf("status typography %q", so)
	}

	// Second start attaches to the running backend instead of binding again.
	code, so, se = run("serve", "--host", "127.0.0.1", "--port", "0")
	if code != 0 || se != "" {
		t.Fatalf("second start exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Hermes backend already running on this host:") || !strings.Contains(so, "port "+itoa(port)) {
		t.Fatalf("already-running typography %q", so)
	}

	code, so, se = run("serve", "--stop")
	if code != 0 {
		t.Fatalf("stop exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "⟲ Stopping 1 dashboard process(es) (requested via --stop)") || !strings.Contains(so, "✓ stopped PID") {
		t.Fatalf("stop typography %q", so)
	}

	exit, stdout, stderr := wait()
	if exit != 0 {
		t.Fatalf("serve exit %d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	if strings.Contains(stdout, p10bToken) || strings.Contains(stderr, p10bToken) {
		t.Fatal("session token leaked on serve output")
	}
	if !strings.Contains(stdout, "HERMES_BACKEND_READY port="+itoa(port)) {
		t.Fatalf("missing backend sentinel in %q", stdout)
	}
	if !strings.Contains(stdout, "HERMES_DASHBOARD_READY port="+itoa(port)) {
		t.Fatalf("missing dashboard sentinel in %q", stdout)
	}
	if !strings.Contains(stdout, "  Hermes backend listening on 127.0.0.1:"+itoa(port)+"\n") {
		t.Fatalf("missing listening typography in %q", stdout)
	}

	// Listener is gone.
	_, err = client.Get(base + "/api/health")
	if err == nil {
		t.Fatal("listener still accepting after stop")
	}
	code, so, se = run("serve", "--status")
	if code != 0 || so != "No hermes dashboard or serve processes running.\n" {
		t.Fatalf("status after stop exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestNonLoopbackServeRefusedDoesNotListen(t *testing.T) {
	p9aHome(t)
	code, so, se := run("serve", "--host", "0.0.0.0", "--port", "0")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(se, "non-loopback") || !strings.Contains(se, "auth provider") {
		t.Fatalf("stderr %q", se)
	}
}
