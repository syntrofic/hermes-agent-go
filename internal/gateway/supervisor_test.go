package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func testSupervisor(t *testing.T, platform string) (*Supervisor, *[]string) {
	t.Helper()
	root := isolateHome(t)
	account := filepath.Join(root, "account")
	var calls []string
	s := &Supervisor{Platform: platform, ProfileHome: filepath.Join(account, ".hermes", "profiles", "work"), AccountHome: account, UnitDir: filepath.Join(root, "units"), Executable: filepath.Join(root, "bin & share", "hermes"), UID: 501}
	s.Runner = func(ctx context.Context, program string, args ...string) (string, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("manager query needs deadline")
		}
		line := program + " " + strings.Join(args, " ")
		calls = append(calls, line)
		switch {
		case strings.Contains(line, "launchctl list"):
			return `"PID" = 123; "TOKEN" = "TESTONLY_manager";`, nil
		case strings.Contains(line, "systemctl --user show"):
			return "MainPID=123\nActiveState=active\nLoadState=loaded\n", nil
		case program == "journalctl":
			return "Authorization: Bearer TESTONLY_header\npublic diagnostic TESTONLY_api\n", nil
		}
		return "", nil
	}
	return s, &calls
}

func TestSupervisorLifecycleOffline(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			s, calls := testSupervisor(t, platform)
			t.Setenv("OPENROUTER_API_KEY", "TESTONLY_api")
			var out strings.Builder
			if err := s.Command(&out, "install", InstallOptions{StartNow: true, StartOnLogin: true}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(s.Name(), "-work") {
				t.Fatal("profile missing from service name")
			}
			data, err := os.ReadFile(s.Path())
			if err != nil || !strings.Contains(string(data), "HERMES_HOME") || strings.Contains(string(data), "TESTONLY") {
				t.Fatal("service definition lost profile or embedded secret")
			}
			if platform == "darwin" && !strings.Contains(string(data), "&amp;") {
				t.Fatal("unescaped launchd path")
			}
			n := len(*calls)
			if err := s.Command(&out, "install", InstallOptions{IfMissing: true}); err != nil || len(*calls) != n {
				t.Fatal("non-idempotent --if-missing")
			}
			st := s.Inspect()
			if !st.Installed || !st.Running || st.PID != 123 {
				t.Fatalf("bad supervisor snapshot %+v", st)
			}
			if err := os.WriteFile(filepath.Join(s.ProfileHome, "logs", "gateway.log"), []byte("Authorization: Bearer TESTONLY_header\npublic diagnostic TESTONLY_api\n"), 0600); err != nil {
				t.Fatal(err)
			}
			s.Status(&out, st, true, true)
			if !strings.Contains(out.String(), "public diagnostic") || strings.Contains(out.String(), "TESTONLY") {
				t.Fatal("secret leaked or diagnostic missing")
			}
			for _, verb := range []string{"start", "restart", "stop", "uninstall"} {
				if err := s.Command(&out, verb, InstallOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(s.Path()); !os.IsNotExist(err) {
				t.Fatal("left service definition behind")
			}
			traffic := strings.Join(*calls, "\n")
			expected := []string{"systemctl --user daemon-reload", "systemctl --user enable hermes-gateway-work", "systemctl --user restart hermes-gateway-work", "systemctl --user disable hermes-gateway-work"}
			if platform == "darwin" {
				expected = []string{"launchctl bootstrap gui/501", "launchctl kickstart -k gui/501/ai.hermes.gateway-work", "launchctl bootout gui/501/ai.hermes.gateway-work"}
			}
			for _, want := range expected {
				if !strings.Contains(traffic, want) {
					t.Errorf("missing %s", want)
				}
			}
		})
	}
}

func TestSupervisorRejectsForeignFiles(t *testing.T) {
	s, calls := testSupervisor(t, "darwin")
	s.ProfileHome = filepath.Join(s.AccountHome, "sandbox")
	if s.Name() == "ai.hermes.gateway" {
		t.Fatal("temporary profile shares production service label")
	}
	if err := os.MkdirAll(s.UnitDir, 0700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(s.UnitDir, "foreign")
	if err := os.WriteFile(foreign, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, s.Path()); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"install", "stop", "restart", "uninstall"} {
		if err := s.Command(&strings.Builder{}, verb, InstallOptions{Force: true, ForceUnitPath: true}); err == nil {
			t.Fatalf("accepted foreign file for %s", verb)
		}
	}
	if len(*calls) != 0 {
		t.Fatal("foreign unit changed")
	}
	if err := os.Remove(s.Path()); err != nil {
		t.Fatal(err)
	}
	if err := s.Command(&strings.Builder{}, "install", InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	s.Runner = func(context.Context, string, ...string) (string, error) { return "", fmt.Errorf("TESTONLY_provider") }
	err := s.Command(&strings.Builder{}, "stop", InstallOptions{})
	if err == nil || strings.Contains(err.Error(), "TESTONLY") || errors.Is(err, ErrNotInstalled) {
		t.Fatal("manager failure swallowed or leaked")
	}
}

type fakeLaunchExit int

func (e fakeLaunchExit) ExitCode() int { return int(e) }
func (e fakeLaunchExit) Error() string { return "TESTONLY_private_manager_data" }

func TestGatewayServiceMatchOfficial(t *testing.T) {
	var cases []struct {
		Platform, Verb, State, Stdout string
		System, Installed             bool
		Calls                         []string
	}
	b, err := os.ReadFile("testdata/service_lifecycle.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 11 {
		t.Fatal("incomplete service oracle")
	}
	for _, tc := range cases {
		name := fmt.Sprintf("%s/system=%t/%s/%s", tc.Platform, tc.System, tc.Verb, tc.State)
		t.Run(name, func(t *testing.T) {
			s, _ := testSupervisor(t, tc.Platform)
			if tc.State != "missing" {
				// The oracle starts with an existing definition in a private directory.
				data, err := s.definition("")
				if err != nil {
					t.Fatal(err)
				}
				if err := s.writeDefinition(data, false); err != nil {
					t.Fatal(err)
				}
			}
			s.System = tc.System
			normalize := func(text string) string { return strings.ReplaceAll(text, s.Path(), "<UNIT>") }
			var calls []string
			s.Runner = func(ctx context.Context, program string, args ...string) (string, error) {
				calls = append(calls, normalize(program+" "+strings.Join(args, " ")))
				if tc.State == "unloaded" && len(calls) == 1 {
					return "", fakeLaunchExit(113)
				}
				return "", nil
			}
			var out strings.Builder
			if err := s.Command(&out, tc.Verb, InstallOptions{}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, tc.Calls) || normalize(out.String()) != tc.Stdout || fileExists(s.Path()) != tc.Installed {
				t.Fatalf("got %q %q, want %q %q", calls, normalize(out.String()), tc.Calls, tc.Stdout)
			}
		})
	}
}
