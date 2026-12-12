package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

func TestWebappOfflineOracle(t *testing.T) {
	data, err := os.ReadFile("../../testdata/golden/oracle/webapp.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Args           []string
		Config, Stdout string
		Built          bool
		Code           int
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for i, tc := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			home := oneshotHome(t)
			dist := filepath.Join(home, "dist")
			t.Setenv("HERMES_WEBAPP_DIST", dist)
			t.Setenv("BROWSER", filepath.Join(home, "no-browser"))
			if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(tc.Config), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.Built {
				if err := os.Mkdir(dist, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<html><head></head></html>"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			code, out, stderr := run(append([]string{"webapp"}, tc.Args...)...)
			got := strings.ReplaceAll(out, home, "<HOME>")
			if code != tc.Code || got != tc.Stdout || stderr != "" {
				t.Fatalf("got %d %q %q want %d %q", code, got, stderr, tc.Code, tc.Stdout)
			}
			if _, err := os.Stat(filepath.Join(home, "gateway.sock")); !os.IsNotExist(err) {
				t.Fatal("offline probe started the gateway")
			}
		})
	}
}

func TestWebappControlAndPrivateLaunch(t *testing.T) {
	home := oneshotHome(t)
	dist := t.TempDir()
	t.Setenv("HERMES_WEBAPP_DIST", dist)
	t.Setenv("BROWSER", filepath.Join(home, "no-browser"))
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	config := fmt.Sprintf("webapp:\n  enabled: true\n  port: %d\n", port)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	owner, err := gatewayattach.StartRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Stop()
	code, out, stderr := run("webapp", "--status")
	if code != 0 || !strings.Contains(out, "Unavailable: The Webapp is not built (") || stderr != "" {
		t.Fatalf("missing bundle: %d %q %q", code, out, stderr)
	}
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<html><head></head></html>"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = run("webapp", "--status")
	origin := fmt.Sprintf("http://127.0.0.1:%d", port)
	if code != 0 || out != "Serving at "+origin+"\n" || stderr != "" {
		t.Fatalf("status: %d %q %q", code, out, stderr)
	}
	code, out, stderr = run("webapp", "--no-open")
	if code != 0 || stderr != "" || !strings.Contains(out, "within 60 seconds.") {
		t.Fatal("missing private link")
	}
	fields := strings.Fields(out)
	link := fields[len(fields)-1]
	u, err := url.Parse(link)
	if err != nil || !localWebappLink(link) || !strings.HasPrefix(link, origin+"/webapp/launch#ticket=") || u.RawQuery != "" {
		t.Fatal("invalid private link")
	}
	tokenFile := filepath.Join(home, "webapp", "session-token")
	token, err := os.ReadFile(tokenFile)
	if err != nil || strings.Contains(out, strings.TrimSpace(string(token))) {
		t.Fatal("credential missing or leaked")
	}
	if err := gatewayattach.RotateWebappOffline(home); err == nil {
		t.Fatal("offline rotation while online")
	}
	code, out, stderr = run("webapp", "--sign-out")
	if code != 0 || stderr != "" || out != "Signed out of every Webapp tab: closed 0 browser connections. Run hermes webapp to open it again.\n" {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	rotated, err := os.ReadFile(tokenFile)
	if err != nil || string(rotated) == string(token) {
		t.Fatal("did not rotate")
	}
	if err := os.WriteFile(filepath.Join(dist, ".hermes-stale"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = run("webapp", "--status")
	if code != 0 || !strings.Contains(out, "not built for this version") || strings.Contains(out, webappRestart) {
		t.Fatal("stale bundle status")
	}
	if err := os.Remove(filepath.Join(dist, ".hermes-stale")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = run("webapp", "--no-open")
	if code != 1 || !strings.Contains(out, "running gateway still serves it") {
		t.Fatalf("disabled config: %s", out)
	}
}

func TestWebappLazyInstallPolicy(t *testing.T) {
	dir := oneshotHome(t)
	t.Setenv("HERMES_DISABLE_LAZY_INSTALLS", "true")
	if webappLazyBuildAllowed() {
		t.Fatal("overrode explicit lazy install policy")
	}
	t.Setenv("HERMES_DISABLE_LAZY_INSTALLS", "")
	for _, s := range []string{"security:\n  allow_lazy_installs: false\n", "security: [", "security:\n  allow_lazy_installs: 'true'\n"} {
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if webappLazyBuildAllowed() {
			t.Fatalf("accepted %q", s)
		}
	}
}
