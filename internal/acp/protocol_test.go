package acp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func TestInitializeResultTypography(t *testing.T) {
	p10cHome(t)
	got := NewInitializeResult()
	if got.ProtocolVersion != ProtocolVersion || ProtocolVersion != 1 {
		t.Fatalf("protocolVersion %d", got.ProtocolVersion)
	}
	if got.AgentInfo.Name != "hermes-agent" || got.AgentInfo.Version != version.Version {
		t.Fatalf("agentInfo %+v", got.AgentInfo)
	}
	if !got.AgentCapabilities.LoadSession || !got.AgentCapabilities.PromptCapabilities.Image {
		t.Fatalf("capabilities %+v", got.AgentCapabilities)
	}
	if got.AgentCapabilities.SessionCapabilities.Fork == nil || got.AgentCapabilities.SessionCapabilities.List == nil || got.AgentCapabilities.SessionCapabilities.Resume == nil {
		t.Fatalf("sessionCapabilities %+v", got.AgentCapabilities.SessionCapabilities)
	}
	if len(got.AuthMethods) != 1 {
		t.Fatalf("authMethods %v", got.AuthMethods)
	}
	m := got.AuthMethods[0]
	if m.ID != TerminalSetupMethodID || m.Type != "terminal" || len(m.Args) != 1 || m.Args[0] != "--setup" {
		t.Fatalf("terminal method %+v", m)
	}
	if m.Name != "Configure Hermes provider" {
		t.Fatalf("name %q", m.Name)
	}
	if !strings.Contains(m.Description, "Open Hermes' interactive model/provider setup in a terminal.") {
		t.Fatalf("description %q", m.Description)
	}
	// Unset official fields must stay absent (exclude_unset typography).
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var as map[string]any
	if err := json.Unmarshal(raw, &as); err != nil {
		t.Fatal(err)
	}
	caps := as["agentCapabilities"].(map[string]any)
	if _, ok := caps["mcpCapabilities"]; ok {
		t.Fatalf("mcpCapabilities should be unset: %s", raw)
	}
	prompt := caps["promptCapabilities"].(map[string]any)
	if _, ok := prompt["audio"]; ok {
		t.Fatalf("audio should be unset: %s", raw)
	}
	if _, ok := prompt["embeddedContext"]; ok {
		t.Fatalf("embeddedContext should be unset: %s", raw)
	}
}

func TestServeInitializeHandshake(t *testing.T) {
	p10cHome(t)
	req := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1,"clientInfo":{"name":"p10a-test","version":"0"}}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSuffix(out.String(), "\n")
	if !strings.HasSuffix(out.String(), "\n") || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("want one NDJSON line, got %q", out.String())
	}
	var resp struct {
		JSONRPC string           `json:"jsonrpc"`
		ID      json.RawMessage  `json:"id"`
		Result  InitializeResult `json:"result"`
		Error   *rpcError        `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.JSONRPC != "2.0" || string(resp.ID) != "0" || resp.Error != nil {
		t.Fatalf("resp %+v", resp)
	}
	if resp.Result.ProtocolVersion != 1 || resp.Result.AgentInfo.Name != AgentName {
		t.Fatalf("result %+v", resp.Result)
	}
	if len(resp.Result.AuthMethods) != 1 || resp.Result.AuthMethods[0].ID != TerminalSetupMethodID {
		t.Fatalf("auth %v", resp.Result.AuthMethods)
	}
}

func TestServeUnknownMethodIsMinus32601(t *testing.T) {
	var out bytes.Buffer
	in := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":"x","prompt":[]}}` + "\n"
	if err := Serve(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines %q", out.String())
	}
	for i, method := range []string{"ping", "session/prompt"} {
		var resp map[string]any
		if err := json.Unmarshal([]byte(lines[i]), &resp); err != nil {
			t.Fatal(err)
		}
		if _, ok := resp["result"]; ok {
			t.Fatalf("unexpected result: %s", lines[i])
		}
		errObj := resp["error"].(map[string]any)
		if errObj["code"].(float64) != -32601 || errObj["message"] != "Method not found" {
			t.Fatalf("error %v", errObj)
		}
		data := errObj["data"].(map[string]any)
		if data["method"] != method {
			t.Fatalf("data %v", data)
		}
	}
}

func TestServeParseError(t *testing.T) {
	var out bytes.Buffer
	if err := Serve(strings.NewReader("not-json\n"), &out); err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp); err != nil {
		t.Fatal(err)
	}
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != -32700 || errObj["message"] != "Parse error" {
		t.Fatalf("error %v", errObj)
	}
}
