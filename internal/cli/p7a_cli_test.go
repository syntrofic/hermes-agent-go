package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

func runCmdBuildEcho(t *testing.T, bin string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/echo_server")
	cmd.Dir = filepath.Join("..", "mcp")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build echo: %v\n%s", err, out)
	}
}

func TestMcpListEmpty(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("mcp", "list")
	if code != 0 {
		t.Fatalf("exit %d se=%q", code, se)
	}
	if !strings.Contains(so, "No MCP servers configured") {
		t.Fatalf("stdout=%q", so)
	}
}

func TestMcpAddRemoveStdio(t *testing.T) {
	oneshotHome(t)
	hh := os.Getenv("HERMES_HOME")
	bin := filepath.Join(hh, "echo-fixture")
	runCmdBuildEcho(t, bin)
	runStdin = strings.NewReader("\n")
	defer func() { runStdin = nil }()
	code, so, se := run("mcp", "add", "echo", "--command", bin)
	if code != 0 {
		t.Fatalf("add exit %d se=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Saved") {
		t.Fatalf("add so=%q", so)
	}
	code, so, se = run("mcp", "list")
	if code != 0 || !strings.Contains(so, "echo") {
		t.Fatalf("list after add: %d %q %q", code, so, se)
	}
	runStdin = strings.NewReader("\n")
	code, so, se = run("mcp", "remove", "echo")
	if code != 0 || !strings.Contains(so, "Removed") {
		t.Fatalf("remove: %d %q %q", code, so, se)
	}
	code, so, _ = run("mcp", "list")
	if !strings.Contains(so, "No MCP servers configured") {
		t.Fatalf("after remove: %q", so)
	}
}

func TestMcpAddMissingTransport(t *testing.T) {
	oneshotHome(t)
	code, so, _ := run("mcp", "add", "x")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(so, "Must specify --url") {
		t.Fatalf("%q", so)
	}
}

func TestMcpAddInvalidURL(t *testing.T) {
	oneshotHome(t)
	runStdin = strings.NewReader("n\n") // decline auth; fail on connect/URL validate
	defer func() { runStdin = nil }()
	code, so, _ := run("mcp", "add", "bad", "--url", "ftp://mcp.example.test/v1")
	if code != 0 {
		t.Fatalf("exit %d so=%q", code, so)
	}
	if !strings.Contains(so, "scheme must be http or https") && !strings.Contains(so, "Failed to connect") {
		t.Fatalf("%q", so)
	}
}

func TestMcpConfigureRequiresTTY(t *testing.T) {
	oneshotHome(t)
	code, _, se := run("mcp", "configure", "x")
	if code != 1 || !strings.Contains(se, "requires an interactive terminal") {
		t.Fatalf("exit=%d se=%q", code, se)
	}
}

func TestMcpConfigureUpdatesInclude(t *testing.T) {
	oneshotHome(t)
	hh := os.Getenv("HERMES_HOME")
	bin := filepath.Join(hh, "echo-fixture")
	runCmdBuildEcho(t, bin)
	entry := mcp.NewServerEntry("", bin, nil, nil, nil, true)
	if ok, iss := mcp.SaveMCPServer("echo", entry); !ok {
		t.Fatalf("save: %v", iss)
	}
	mcp.SetToolsInclude(entry, []string{"echo"})
	if ok, iss := mcp.SaveMCPServer("echo", entry); !ok {
		t.Fatalf("save2: %v", iss)
	}
	_, servers, err := mcp.LoadMCPServersMap()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := mcp.LookupServer(servers, "echo")
	if !ok {
		t.Fatal("missing")
	}
	s := mcp.ServerFromEntry("echo", e)
	inc, _, present := mcp.ToolFilters(s)
	if !present || len(inc) != 1 || inc[0] != "echo" {
		t.Fatalf("include=%v present=%v", inc, present)
	}
}

func TestMcpAddHTTPLocal(t *testing.T) {
	oneshotHome(t)
	srv := httpxtest.New(t)
	srv.Handle("POST", "/mcp", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(rec.Body, &req)
		if r.Header.Get("Mcp-Session-Id") == "" && req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "TESTONLY-sess-http")
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "http-fixture", "version": "test"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"tools": []map[string]any{
					{"name": "ping", "description": "ping", "inputSchema": map[string]any{"type": "object"}},
				}},
			})
		default:
			w.WriteHeader(400)
		}
	}))
	runStdin = strings.NewReader("n\n\n") // no auth; enable all tools
	defer func() { runStdin = nil }()
	code, so, se := run("mcp", "add", "localhttp", "--url", srv.URL+"/mcp")
	if code != 0 {
		t.Fatalf("exit %d se=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Saved") || !strings.Contains(so, "localhttp") {
		t.Fatalf("stdout=%q", so)
	}
	if !strings.Contains(srv.URL, "127.0.0.1") {
		t.Fatalf("fixture not on loopback: %s", srv.URL)
	}
	code, so, _ = run("mcp", "list")
	if code != 0 || !strings.Contains(so, "localhttp") {
		t.Fatalf("list: %d %q", code, so)
	}
}

func TestMcpListTypography(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	code, so, se := run("mcp", "list")
	if code != 0 {
		t.Fatalf("empty exit %d stderr=%q", code, se)
	}
	want, err := os.ReadFile("../../testdata/golden/p7/mcp_list_empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	if so != string(want) {
		t.Fatalf("empty list typography\n got: %q\nwant: %q", so, string(want))
	}

	cfg := "" +
		"mcp_servers:\n" +
		"  echo:\n" +
		"    command: /usr/bin/true\n" +
		"    args: [\"--stdio\"]\n" +
		"    enabled: true\n" +
		"  docs:\n" +
		"    url: https://mcp.example.test/v1\n" +
		"    enabled: false\n" +
		"  picks:\n" +
		"    command: python\n" +
		"    tools:\n" +
		"      include: [a, b]\n" +
		"  minus:\n" +
		"    command: python\n" +
		"    tools:\n" +
		"      exclude: [x]\n" +
		"  legacy:\n" +
		"    command: python\n" +
		"    disabled: true\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	code, so, se = run("mcp", "list")
	if code != 0 {
		t.Fatalf("list exit %d stderr=%q", code, se)
	}
	want, err = os.ReadFile("../../testdata/golden/p7/mcp_list_servers.txt")
	if err != nil {
		t.Fatal(err)
	}
	if so != string(want) {
		t.Fatalf("server list typography\n got: %q\nwant: %q", so, string(want))
	}
	for _, needle := range []string{"sk-live", "xoxb-", "ghp_", "AKIA", "password="} {
		if strings.Contains(so, needle) || strings.Contains(se, needle) {
			t.Fatalf("list typography leaked a credential-shaped token (%s)", needle)
		}
	}
}

func TestMcpAddRemoveMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "mcp_add_remove.json")
}

func TestMcpAddHelp(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("mcp", "add", "--help")
	if code != 0 || !strings.Contains(so, "--command") || se != "" {
		t.Fatalf("help: exit %d stderr=%q stdout=%q", code, se, so)
	}
}

func TestMcpRemoveCleansOnlyConfirmedOAuthState(t *testing.T) {
	oneshotHome(t)
	saved := runStdin
	defer func() { runStdin = saved }()
	entry := mcp.NewServerEntry("https://mcp.example.test", "", nil, nil, nil, true)
	if ok, issues := mcp.SaveMCPServer("echo", entry); !ok {
		t.Fatal(issues)
	}
	st := mcp.NewTokenStorage("echo")
	if err := os.MkdirAll(mcp.TokenDir(), 0700); err != nil {
		t.Fatal(err)
	}
	paths := []string{st.TokensPath(), st.ClientInfoPath(), st.MetaPath(), filepath.Join(mcp.TokenDir(), "echo.cimd-off")}
	keep := []string{filepath.Join(mcp.TokenDir(), "echo.refresh.lock"), mcp.NewTokenStorage("other").TokensPath()}
	for _, p := range append(paths, keep...) {
		if err := os.WriteFile(p, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, confirm := range []bool{false, true} {
		answer := "n\n"
		if confirm {
			answer = "y\n"
		}
		runStdin = strings.NewReader(answer)
		code, so, se := run("mcp", "remove", "echo")
		if code != 0 || se != "" || strings.Contains(so, "Cleaned up OAuth tokens") != confirm {
			t.Fatalf("code=%d %q %q", code, so, se)
		}
		for _, p := range paths {
			_, err := os.Stat(p)
			if confirm && !os.IsNotExist(err) || !confirm && err != nil {
				t.Errorf("confirm=%t %s: %v", confirm, p, err)
			}
		}
		for _, p := range keep {
			if _, err := os.Stat(p); err != nil {
				t.Error(err)
			}
		}
	}
}
