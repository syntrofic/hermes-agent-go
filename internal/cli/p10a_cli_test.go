package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/acp"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func TestServeAndDashboardStatusEmpty(t *testing.T) {
	p9aHome(t)
	for _, cmd := range []string{"serve", "dashboard"} {
		code, so, se := run(cmd, "--status")
		if code != 0 || se != "" {
			t.Fatalf("%s --status exit %d stderr=%q stdout=%q", cmd, code, se, so)
		}
		if so != "No hermes dashboard or serve processes running.\n" {
			t.Fatalf("%s --status typography %q", cmd, so)
		}
	}
}

func TestServeAndDashboardStopEmpty(t *testing.T) {
	p9aHome(t)
	for _, cmd := range []string{"serve", "dashboard"} {
		code, so, se := run(cmd, "--stop")
		if code != 0 || se != "" {
			t.Fatalf("%s --stop exit %d stderr=%q stdout=%q", cmd, code, se, so)
		}
		if so != "No hermes dashboard processes running for this profile.\n" {
			t.Fatalf("%s --stop typography %q", cmd, so)
		}
	}
}

func TestServeStatusWinsOverStop(t *testing.T) {
	p9aHome(t)
	code, so, se := run("serve", "--status", "--stop")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if so != "No hermes dashboard or serve processes running.\n" {
		t.Fatalf("stdout %q", so)
	}
}

func TestNonLoopbackServeRequiresAuthProvider(t *testing.T) {
	p9aHome(t)
	code, so, se := run("serve", "--host", "0.0.0.0")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(se, "non-loopback") || !strings.Contains(se, "auth provider") {
		t.Fatalf("stderr %q", se)
	}
}

func TestDashboardStartStaysUnimplemented(t *testing.T) {
	p9aHome(t)
	for _, args := range [][]string{
		{"dashboard"},
		{"dashboard", "--no-open"},
	} {
		code, so, se := run(args...)
		if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}

func TestDashboardPasswordAndRegisterStayUnimplemented(t *testing.T) {
	p9aHome(t)
	code, so, se := run("dashboard", "password")
	if code != 70 || so != "" || !strings.Contains(se, "hermes dashboard password: not implemented yet") {
		t.Fatalf("password exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("dashboard", "register")
	if code != 70 || so != "" || !strings.Contains(se, "hermes dashboard register: not implemented yet") {
		t.Fatalf("register exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestServeSSHTokenConflictsWithStatus(t *testing.T) {
	p9aHome(t)
	code, so, se := run("serve", "--status", "--ssh-session-token-file", "/tmp/TESTONLY-ssh-token")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if se != "--ssh-session-token-file cannot be used with --status or --stop\n" {
		t.Fatalf("stderr %q", se)
	}
}

func TestACPVersionAndCheck(t *testing.T) {
	p9aHome(t)
	code, so, se := run("acp", "--version")
	if code != 0 || se != "" || so != version.Version+"\n" {
		t.Fatalf("--version exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("acp", "--check")
	if code != 0 || se != "" || so != "Hermes ACP check OK\n" {
		t.Fatalf("--check exit %d stdout=%q stderr=%q", code, so, se)
	}
	// Official entry tries --version first when both are set.
	code, so, se = run("acp", "--version", "--check")
	if code != 0 || se != "" || so != version.Version+"\n" {
		t.Fatalf("both flags exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestACPSetupStaysUnimplemented(t *testing.T) {
	p9aHome(t)
	code, so, se := run("acp", "--setup")
	if code != 70 || so != "" || !strings.Contains(se, "hermes acp --setup: not implemented yet") {
		t.Fatalf("setup exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("acp", "--setup-browser")
	if code != 70 || so != "" || !strings.Contains(se, "hermes acp --setup-browser: not implemented yet") {
		t.Fatalf("setup-browser exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestACPInitializeViaStdio(t *testing.T) {
	p9aHome(t)
	req := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1}}` + "\n"
	code, so, se := runWithStdin(req, "acp")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if se != "" {
		t.Fatalf("stderr must stay clean for ACP stdio, got %q", se)
	}
	line := strings.TrimSuffix(so, "\n")
	if !strings.HasSuffix(so, "\n") || strings.Contains(strings.TrimSuffix(so, "\n"), "\n") {
		t.Fatalf("want one NDJSON line, got %q", so)
	}
	var resp struct {
		JSONRPC string               `json:"jsonrpc"`
		ID      json.RawMessage      `json:"id"`
		Result  acp.InitializeResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.JSONRPC != "2.0" || string(resp.ID) != "0" {
		t.Fatalf("resp %+v", resp)
	}
	if resp.Result.ProtocolVersion != acp.ProtocolVersion || resp.Result.AgentInfo.Name != acp.AgentName {
		t.Fatalf("result %+v", resp.Result)
	}
	if resp.Result.AgentInfo.Version != version.Version {
		t.Fatalf("agent version %q", resp.Result.AgentInfo.Version)
	}
	if len(resp.Result.AuthMethods) != 1 || resp.Result.AuthMethods[0].ID != acp.TerminalSetupMethodID {
		t.Fatalf("auth %v", resp.Result.AuthMethods)
	}
}

func TestACPHelpUnchanged(t *testing.T) {
	p9aHome(t)
	code, so, se := run("acp", "--help")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if !strings.HasPrefix(so, "usage: hermes acp") {
		t.Fatalf("help %q", so)
	}
}
