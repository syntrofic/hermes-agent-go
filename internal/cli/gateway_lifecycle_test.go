package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
)

func isolateGatewayManager(t *testing.T, platform string) (string, *[]string) {
	t.Helper()
	dir := fullStatusHome(t)
	isolateAuthTestEnvironment(t)
	t.Setenv("HERMES_MANAGED", "")
	t.Setenv("HERMES_GATEWAY", "")
	var calls []string
	prev := gatewayManager
	gatewayManager = func(system bool) *gateway.Supervisor {
		s := gateway.NewSupervisor(system)
		s.Platform = platform
		s.UnitDir = filepath.Join(dir, "isolated-units")
		s.Executable = filepath.Join(dir, "test", "hermes")
		s.Runner = func(ctx context.Context, program string, args ...string) (string, error) {
			cmd := program + " " + strings.Join(args, " ")
			calls = append(calls, cmd)
			if strings.Contains(cmd, "launchctl list") {
				return `"PID" = 418; "Secret" = "TESTONLY_never_reveal";`, nil
			}
			if strings.Contains(cmd, " show ") {
				return "ActiveState=active\nMainPID=418\nLoadState=loaded\n", nil
			}
			return "", nil
		}
		return s
	}
	t.Cleanup(func() { gatewayManager = prev })
	return dir, &calls
}

func TestGatewayServiceCLIMock(t *testing.T) {
	for _, platform := range []string{"linux", "darwin"} {
		t.Run(platform, func(t *testing.T) {
			_, calls := isolateGatewayManager(t, platform)
			for i, tc := range []struct {
				args []string
				want string
			}{
				{[]string{"gateway", "install", "--no-start-now", "--no-start-on-login"}, "installed"},
				{[]string{"gateway", "start"}, "started"},
				{[]string{"gateway", "status", "--deep", "--full"}, "418"},
				{[]string{"gateway", "list"}, "PID 418"},
				{[]string{"status", "--full"}, "PID(s):"},
				{[]string{"gateway", "restart", "--interrupt"}, "restarted"},
				{[]string{"gateway", "stop"}, "stopped"},
				{[]string{"gateway", "uninstall"}, "uninstalled"},
			} {
				rc, out, e := run(tc.args...)
				if rc != 0 || !strings.Contains(out, tc.want) || strings.Contains(out+e, "TESTONLY") {
					t.Fatalf("unexpected verdict for %q rc=%d", tc.args, rc)
				}
				if i == 0 {
					for _, cmd := range *calls {
						if strings.Contains(cmd, " bootstrap ") || strings.Contains(cmd, " start ") || strings.Contains(cmd, " enable ") {
							t.Fatal("explicit install opt-out ignored")
						}
					}
				}
			}
			if _, err := os.Lstat(gatewayManager(false).Path()); !os.IsNotExist(err) {
				t.Fatal("service not uninstalled")
			}
		})
	}
}

func TestGatewaySetupDoesNotInstallWithoutConsent(t *testing.T) {
	dir, calls := isolateGatewayManager(t, "darwin")
	prev := interactive
	interactive = func(*Ctx) bool { return true }
	t.Cleanup(func() { interactive = prev })
	rc, out, e := runWithStdin("y\ntelegram\nTESTONLY_gateway\n123\nn\nn\n", "gateway", "setup")
	if rc != 0 || len(*calls) != 0 || strings.Contains(out+e, "TESTONLY") {
		t.Fatalf("unexpected wizard result %d", rc)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil || !strings.Contains(string(data), "TELEGRAM_BOT_TOKEN=") {
		t.Fatal("gateway setup not persisted")
	}
	if _, err := os.Stat(gatewayManager(false).Path()); !os.IsNotExist(err) {
		t.Fatal("created service despite decline")
	}
}

func TestGatewayManagedAndActiveWorkGuards(t *testing.T) {
	dir, calls := isolateGatewayManager(t, "linux")
	t.Setenv("HERMES_MANAGED", "nix")
	for _, verb := range []string{"install", "setup", "uninstall"} {
		if rc, _, e := run("gateway", verb); rc != 0 || !strings.Contains(e, "managed by nix") {
			t.Fatalf("missed managed guard for %s", verb)
		}
	}
	t.Setenv("HERMES_MANAGED", "")
	if err := os.WriteFile(filepath.Join(dir, "gateway.pid"), []byte(fmt.Sprintf("%d", os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gateway_state.json"), []byte(`{"active_agents":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"stop", "restart"} {
		rc, _, e := runWithStdin("", "gateway", verb)
		if rc != 1 || !strings.Contains(e, "--interrupt") {
			t.Fatalf("missing interrupt guard for %s", verb)
		}
	}
	if len(*calls) != 0 {
		t.Fatal("guard allowed service command")
	}
}

func TestGatewayStatusDeepLoopback(t *testing.T) {
	dir, _ := isolateGatewayManager(t, "darwin")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer TESTONLY_router_secret" {
			t.Error("unexpected request")
		}
		calls.Add(1)
		fmt.Fprint(w, "TESTONLY_untrusted_body")
	}))
	defer srv.Close()
	oldURL, oldProbe := gatewayModelsURL, gatewayPortProbe
	gatewayModelsURL = srv.URL
	gatewayPortProbe = func() bool { return true }
	t.Cleanup(func() { gatewayModelsURL = oldURL; gatewayPortProbe = oldProbe })
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENROUTER_API_KEY=TESTONLY_router_secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"providers":{"openai-codex":{"tokens":{"access_token":"TESTONLY_codex"}}},"version":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if rc, out, _ := run("status", "--full"); rc != 0 || !strings.Contains(out, "OpenAI Codex  ✓ logged in") || calls.Load() != 0 {
		t.Fatal("--full probed network or failed to resolve local OAuth state")
	}
	rc, out, e := run("status", "--deep")
	if rc != 0 || calls.Load() != 1 || !strings.Contains(out, "✓ reachable") || !strings.Contains(out, "in use") || strings.Contains(out+e, "TESTONLY") {
		t.Fatalf("unexpected deep verdict rc=%d calls=%d", rc, calls.Load())
	}
}
