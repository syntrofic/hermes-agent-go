package tuigateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

func TestCLIExecBlocksInteractiveArgv(t *testing.T) {
	original := cliExecRunner
	t.Cleanup(func() { cliExecRunner = original })
	cliExecRunner = func(context.Context, []string, time.Duration, string) (cliExecResult, error) {
		t.Fatal("blocked command reached the runner")
		return cliExecResult{}, nil
	}
	for _, argv := range [][]any{{}, {"setup"}, {"gateway", "run"}, {"sessions", "browse"}, {"config", "edit"}} {
		response := cliExec(Conn{}, 1, map[string]any{"argv": argv}).(rpcResponse)
		result := response.Result.(map[string]any)
		if result["blocked"] != true || result["code"] != -1 || result["hint"] == "" || result["output"] != "" {
			t.Fatalf("blocked argv %v = %#v", argv, result)
		}
	}
}

func TestCLIExecWireNumberTimeoutAndOutput(t *testing.T) {
	original := cliExecRunner
	t.Cleanup(func() { cliExecRunner = original })
	var gotArgv []string
	var gotTimeout time.Duration
	cliExecRunner = func(_ context.Context, argv []string, timeout time.Duration, _ string) (cliExecResult, error) {
		gotArgv = append([]string(nil), argv...)
		gotTimeout = timeout
		return cliExecResult{Stdout: []byte("  first line  \n"), Stderr: []byte(" second line \n"), ExitCode: 7}, nil
	}
	response := HandleLine(`{"jsonrpc":"2.0","id":9,"method":"cli.exec","params":{"argv":["models","list"],"timeout":900}}`)
	result := rpcResult(t, response)
	if result["blocked"] != false || result["code"] != float64(7) || result["output"] != "first line\nsecond line" {
		t.Fatalf("cli result = %#v", result)
	}
	if strings.Join(gotArgv, " ") != "models list" || gotTimeout != 600*time.Second {
		t.Fatalf("runner argv=%v timeout=%v", gotArgv, gotTimeout)
	}
}

func TestCLIExecErrorsAndEmptyOutput(t *testing.T) {
	original := cliExecRunner
	t.Cleanup(func() { cliExecRunner = original })
	cliExecRunner = func(context.Context, []string, time.Duration, string) (cliExecResult, error) {
		return cliExecResult{}, context.DeadlineExceeded
	}
	if got := cliExec(Conn{}, 1, map[string]any{"argv": []any{"models"}}).(rpcResponse); got.Error == nil || got.Error.Code != 5016 {
		t.Fatalf("timeout response = %#v", got)
	}
	cliExecRunner = func(context.Context, []string, time.Duration, string) (cliExecResult, error) {
		return cliExecResult{}, errors.New("start failed")
	}
	if got := cliExec(Conn{}, 1, map[string]any{"argv": []any{"models"}}).(rpcResponse); got.Error == nil || got.Error.Code != 5017 {
		t.Fatalf("start response = %#v", got)
	}
	cliExecRunner = func(context.Context, []string, time.Duration, string) (cliExecResult, error) {
		return cliExecResult{}, nil
	}
	if got := rpcResult(t, cliExec(Conn{}, 1, map[string]any{"argv": []any{"models"}})); got["output"] != "(no output)" {
		t.Fatalf("empty output = %#v", got)
	}
}

func TestCLIExecRedactsAndTruncatesOutput(t *testing.T) {
	original := cliExecRunner
	t.Cleanup(func() { cliExecRunner = original })
	redact.SetVaultValues([]string{"cli-secret-value"})
	t.Cleanup(func() { redact.SetVaultValues(nil) })
	cliExecRunner = func(context.Context, []string, time.Duration, string) (cliExecResult, error) {
		return cliExecResult{Stdout: []byte("cli-secret-value " + strings.Repeat("界", 50000))}, nil
	}
	response := cliExec(Conn{}, 1, map[string]any{"argv": []any{"models"}}).(rpcResponse)
	raw, _ := json.Marshal(response)
	if strings.Contains(string(raw), "cli-secret-value") {
		t.Fatalf("secret reached cli.exec response: %s", raw)
	}
	output := response.Result.(map[string]any)["output"].(string)
	if len([]rune(output)) != 48000 {
		t.Fatalf("output length = %d", len([]rune(output)))
	}
}
