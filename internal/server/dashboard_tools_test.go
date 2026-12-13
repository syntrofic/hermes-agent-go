package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/nous"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type dashboardToolCase struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Status int             `json:"status"`
	Out    json.RawMessage `json:"out"`
	Body   map[string]any  `json:"body"`
}

func dashboardToolSettingsCall(t *testing.T, srv *Server, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://"+srv.Addr()+target, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:49152"
	if token != "" {
		req.Header.Set(SessionHeaderName, token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resp, req)
	return resp
}

func dashboardJSONDifferences(got, want any, path string) []string {
	differences := []string{}
	switch left := got.(type) {
	case map[string]any:
		right, ok := want.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: got %T, want %T", path, got, want)}
		}
		for key, value := range right {
			actual, exists := left[key]
			if !exists {
				differences = append(differences, path+"."+key+": missing")
				continue
			}
			differences = append(differences, dashboardJSONDifferences(actual, value, path+"."+key)...)
		}
		for key := range left {
			if _, exists := right[key]; !exists {
				differences = append(differences, path+"."+key+": unexpected")
			}
		}
	case []any:
		right, ok := want.([]any)
		if !ok || len(left) != len(right) {
			return []string{fmt.Sprintf("%s: got %v, want %v", path, got, want)}
		}
		for i := range left {
			differences = append(differences, dashboardJSONDifferences(left[i], right[i], fmt.Sprintf("%s[%d]", path, i))...)
		}
	default:
		if !reflect.DeepEqual(got, want) {
			differences = append(differences, fmt.Sprintf("%s: got %#v, want %#v", path, got, want))
		}
	}
	return differences
}

func TestDashboardToolsMatchOfficial(t *testing.T) {
	root := dashboardEnvHome(t)
	srv := startLoopback(t)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", filepath.Join(root, "uh"))
	t.Setenv("PATH", filepath.Join(root, "empty-path"))
	for _, key := range []string{
		"PATH", "HERMES_CUA_DRIVER_CMD", "HERMES_DOCKER_BINARY", "VIRTUAL_ENV",
		"MODAL_TOKEN_ID", "MODAL_TOKEN_SECRET", "DAYTONA_API_KEY",
		"TERMINAL_SSH_HOST", "TERMINAL_SSH_USER", "XAI_API_KEY", "FAL_KEY",
		"VOICE_TOOLS_OPENAI_KEY", "ELEVENLABS_API_KEY", "FIRECRAWL_API_KEY",
		"BROWSERBASE_API_KEY", "BROWSERBASE_PROJECT_ID", "OPENAI_API_KEY",
		"OPENROUTER_API_KEY", "ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY",
		"DEEPINFRA_API_KEY", "MISTRAL_API_KEY", "KREA_API_KEY", "META_MODEL_API_KEY",
		"BRAVE_SEARCH_API_KEY", "EXA_API_KEY", "PARALLEL_API_KEY", "PERPLEXITY_API_KEY", "SEARXNG_URL", "TAVILY_API_KEY",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("PATH", filepath.Join(root, "empty-path"))
	dashboardSeed(t, filepath.Join(root, "config.yaml"), "web:\n  backend: exa\n")
	data, err := os.ReadFile("testdata/dashboard_tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []dashboardToolCase
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) != 40 {
		t.Fatalf("incomplete official dashboard tools fixture: %v, %d cases", err, len(cases))
	}
	srv.toolProbes = ToolProbes{
		Installed: func(home, key string) bool { return false },
		LookPath:  func(string) (string, error) { return "", fmt.Errorf("offline") },
		ComputerUse: func(home, backend string) map[string]any {
			return map[string]any{
				"platform": runtime.GOOS, "platform_supported": runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "windows",
				"installed": false, "version": nil, "ready": nil, "can_grant": runtime.GOOS == "darwin",
				"checks": []map[string]string{}, "source": nil, "error": nil,
				"accessibility": nil, "screen_recording": nil, "screen_recording_capturable": nil,
			}
		},
	}
	for i, tc := range cases {
		t.Run(fmt.Sprintf("%02d_%s_%s", i, tc.Method, tc.Path), func(t *testing.T) {
			payload := ""
			if tc.Body != nil {
				encoded, err := json.Marshal(tc.Body)
				if err != nil {
					t.Fatal(err)
				}
				payload = string(encoded)
			}
			resp := dashboardToolSettingsCall(t, srv, tc.Method, tc.Path, fixtureToken, payload)
			if resp.Code != tc.Status {
				t.Fatalf("status %d, want %d: %s", resp.Code, tc.Status, resp.Body.String())
			}
			var got, want any
			if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(tc.Out, &want); err != nil {
				t.Fatal(err)
			}
			if differences := dashboardJSONDifferences(got, want, "$"); len(differences) > 0 {
				for _, difference := range differences[:min(20, len(differences))] {
					t.Error(difference)
				}
			}
		})
	}
	cfg, err := config.LoadUser(filepath.Join(root, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfgGet(cfg, "tts", "provider") != "openai" || cfgGet(cfg, "image_gen", "provider") != "openai" || cfgGet(cfg, "image_gen", "model") != "gpt-image-2-low" || cfgGet(cfg, "web", "search_backend") != "tavily" || cfgGet(cfg, "terminal", "backend") != "ssh" {
		t.Fatal("official fixture did not persist its expected selections")
	}
}

func TestDashboardToolsActionsAndProfileScope(t *testing.T) {
	root := dashboardEnvHome(t)
	srv := startLoopback(t)
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("PATH", filepath.Join(root, "empty-path"))
	other := seedFixtureProfile(t, "office")
	dashboardSeed(t, filepath.Join(other, "config.yaml"), "{}\n")
	started := [][]string{}
	srv.gatewayActions = gatewayActions{start: func(name string, args []string) (*proc.Process, error) {
		started = append(started, append([]string{}, args...))
		child, err := proc.StartWithOutput(context.Background(), proc.Cmd{Argv: []string{"/usr/bin/true"}}, io.Discard, io.Discard)
		if err != nil {
			return nil, err
		}
		return child, nil
	}}
	if got := dashboardToolSettingsCall(t, srv, "GET", "/api/tools/toolsets", "", ""); got.Code != 401 {
		t.Fatalf("anonymous request: %d", got.Code)
	}
	body := `{"profile":"office","enabled":true}`
	if got := dashboardToolSettingsCall(t, srv, "PUT", "/api/tools/toolsets/computer_use", fixtureToken, body); got.Code != 200 {
		t.Fatalf("profile toggle: %d %s", got.Code, got.Body.String())
	}
	if len(started) != 1 || !reflect.DeepEqual(started[0], []string{"-p", "office", "tools", "post-setup", "cua_driver"}) {
		t.Fatalf("scoped install action: %#v", started)
	}
	if got := dashboardToolSettingsCall(t, srv, "POST", "/api/tools/toolsets/tts/post-setup", fixtureToken, `{"profile":"office","key":"invalid"}`); got.Code != 400 {
		t.Fatalf("unknown post-setup: %d", got.Code)
	}
	if got := dashboardToolSettingsCall(t, srv, "POST", "/api/tools/toolsets/tts/post-setup", fixtureToken, `{"profile":"office","key":"xai_grok"}`); got.Code != 200 {
		t.Fatalf("valid post-setup: %d %s", got.Code, got.Body.String())
	}
	if len(started) != 2 || started[1][0] != "-p" || started[1][1] != "office" {
		t.Fatalf("post-setup profile args: %#v", started)
	}
	if got := dashboardToolSettingsCall(t, srv, "PUT", "/api/tools/toolsets/tts/env", fixtureToken, `{"profile":"office","env":{"VOICE_TOOLS_OPENAI_KEY":"TESTONLY-atomic","ELEVENLABS_API_KEY":"TESTONLY-second"}}`); got.Code != 200 {
		t.Fatalf("scoped env write: %d %s", got.Code, got.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".env")); !os.IsNotExist(err) {
		t.Fatal("profile write modified the process profile")
	}
	values := dotenv.ParseFile(filepath.Join(other, ".env"))
	if values["VOICE_TOOLS_OPENAI_KEY"] != "TESTONLY-atomic" || values["ELEVENLABS_API_KEY"] != "TESTONLY-second" {
		t.Fatal("multi-key credential transaction failed")
	}
}

func TestDashboardToolsTerminalReadiness(t *testing.T) {
	root := dashboardEnvHome(t)
	srv := startLoopback(t)
	t.Setenv("PATH", filepath.Join(root, "empty-path"))
	t.Setenv("MODAL_TOKEN_ID", "")
	t.Setenv("MODAL_TOKEN_SECRET", "")
	t.Setenv("DAYTONA_API_KEY", "")
	t.Setenv("TERMINAL_SSH_HOST", "")
	t.Setenv("TERMINAL_SSH_USER", "")
	srv.toolProbes = ToolProbes{
		LookPath: func(name string) (string, error) {
			if name == "docker" {
				return "/fixture/docker", nil
			}
			return "", fmt.Errorf("missing")
		},
		Run: func(timeout time.Duration, path string, env map[string]string, args ...string) (string, int) {
			if timeout != 2*time.Second || !reflect.DeepEqual(args, []string{"version"}) {
				t.Fatalf("docker probe args: %v %v", args, timeout)
			}
			return "", 1
		},
	}
	resp := dashboardToolSettingsCall(t, srv, "GET", "/api/tools/terminal/backends", fixtureToken, "")
	var got struct {
		Active   string           `json:"active"`
		Backends []map[string]any `json:"backends"`
	}
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &got) != nil || len(got.Backends) != 5 {
		t.Fatalf("backend status: %d %s", resp.Code, resp.Body.String())
	}
	if got.Backends[1]["status"] != "needs_setup" || got.Backends[1]["detail"] != "Docker not reachable — start Docker and retry." {
		t.Fatalf("docker readiness: %#v", got.Backends[1])
	}
}

func TestDashboardToolsNousReadinessUsesProfileAccount(t *testing.T) {
	root := dashboardEnvHome(t)
	srv := startLoopback(t)
	t.Setenv("HOME", filepath.Join(root, "uh"))
	profile := seedFixtureProfile(t, "office")
	dashboardSeed(t, filepath.Join(profile, "config.yaml"), "web:\n  backend: nous\n")
	if err := os.WriteFile(filepath.Join(profile, "auth.json"), []byte(`{"version":1,"providers":{"nous":{"access_token":"TESTONLY-profile-token"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	paid := true
	calls := 0
	srv.toolProbes.Account = func(home string) (*nous.AccountInfo, error) {
		calls++
		if home != profile {
			t.Fatalf("account probe used profile %q, want %q", home, profile)
		}
		return &nous.AccountInfo{LoggedIn: true, PaidServiceAccess: &paid}, nil
	}
	resp := dashboardToolSettingsCall(t, srv, "GET", "/api/tools/toolsets/web/config?profile=office", fixtureToken, "")
	if resp.Code != 200 || calls != 1 {
		t.Fatalf("managed provider panel: %d %s calls=%d", resp.Code, resp.Body.String(), calls)
	}
	var panel struct {
		ActiveProvider string           `json:"active_provider"`
		Providers      []map[string]any `json:"providers"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &panel); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, provider := range panel.Providers {
		if provider["managed_nous_feature"] == "web" {
			found = true
			if provider["status"] != "ready" || provider["is_active"] != true {
				t.Fatalf("managed readiness: %#v", provider)
			}
		}
	}
	if !found || panel.ActiveProvider != "Nous Subscription" {
		t.Fatalf("managed provider was not active: %s", resp.Body.String())
	}
}

func TestDashboardComputerUseRejectsUnsupportedBackend(t *testing.T) {
	status := dashboardComputerUseStatus(t.TempDir(), configMapForDashboardTools(t, "computer_use:\n  backend: unavailable\n"))
	if status["ready"] != false || status["can_grant"] != false || status["error"] == nil {
		t.Fatalf("unsupported backend must not claim readiness: %#v", status)
	}
}

func configMapForDashboardTools(t *testing.T, text string) *pyval.Map {
	t.Helper()
	root := dashboardEnvHome(t)
	path := filepath.Join(root, "config.yaml")
	dashboardSeed(t, path, text)
	cfg, err := config.LoadForProfileEdit(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}
