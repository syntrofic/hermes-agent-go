package acp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeOpenRouterFixture(t *testing.T, home string) {
	t.Helper()
	body := "model:\n  default: fixture-or-model\n  provider: openrouter\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENROUTER_API_KEY", "TESTONLY-openrouter-key-0001")
}

func rpcFrames(t *testing.T, reqs string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(strings.NewReader(reqs), &out); err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSuffix(out.String(), "\n")
	if raw == "" {
		return nil
	}
	var frames []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		frames = append(frames, m)
	}
	return frames
}

func serveOn(t *testing.T, s *stdioServer, reqs string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(strings.NewReader(reqs), &out); err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSuffix(out.String(), "\n")
	if raw == "" {
		return nil
	}
	var frames []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		frames = append(frames, m)
	}
	return frames
}

func TestDetectProviderNoneWithoutCredentials(t *testing.T) {
	p10cHome(t)
	if got := DetectProvider(); got != "" {
		t.Fatalf("want empty provider, got %q", got)
	}
	if Authenticate("openrouter") || Authenticate(TerminalSetupMethodID) {
		t.Fatal("authenticate must fail without a provider")
	}
}

func TestDetectProviderAndAuthenticateOpenRouter(t *testing.T) {
	home := p10cHome(t)
	writeOpenRouterFixture(t, home)
	if got := DetectProvider(); got != "openrouter" {
		t.Fatalf("provider %q", got)
	}
	if !Authenticate("openrouter") || !Authenticate("OpenRouter") {
		t.Fatal("matching method id (case-insensitive) must succeed")
	}
	if Authenticate("totally-invalid-method") {
		t.Fatal("mismatched method id must fail")
	}
	if !Authenticate(TerminalSetupMethodID) {
		t.Fatal("hermes-setup must succeed once a provider is configured")
	}
}

func TestInitializeAdvertisesProviderThenTerminal(t *testing.T) {
	home := p10cHome(t)
	writeOpenRouterFixture(t, home)
	got := NewInitializeResult()
	if len(got.AuthMethods) != 2 {
		t.Fatalf("authMethods %+v", got.AuthMethods)
	}
	p := got.AuthMethods[0]
	if p.ID != "openrouter" || p.Name != "openrouter runtime credentials" {
		t.Fatalf("provider method %+v", p)
	}
	if p.Type != "" || len(p.Args) != 0 {
		t.Fatalf("provider method must omit type/args: %+v", p)
	}
	if !strings.Contains(p.Description, "currently configured openrouter runtime credentials") {
		t.Fatalf("description %q", p.Description)
	}
	if got.AuthMethods[1].ID != TerminalSetupMethodID {
		t.Fatalf("terminal %+v", got.AuthMethods[1])
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var as map[string]any
	if err := json.Unmarshal(raw, &as); err != nil {
		t.Fatal(err)
	}
	methods := as["authMethods"].([]any)
	first := methods[0].(map[string]any)
	if _, ok := first["type"]; ok {
		t.Fatalf("provider type must be unset: %s", raw)
	}
}

func TestAuthenticateWireTypography(t *testing.T) {
	home := p10cHome(t)
	writeOpenRouterFixture(t, home)
	reqs := `{"jsonrpc":"2.0","id":1,"method":"authenticate","params":{"methodId":"openrouter"}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"authenticate","params":{"methodId":"totally-invalid-method"}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"authenticate","params":{"methodId":"hermes-setup"}}` + "\n"
	frames := rpcFrames(t, reqs)
	if len(frames) != 3 {
		t.Fatalf("frames %d", len(frames))
	}
	for i, f := range frames {
		if _, ok := f["error"]; ok {
			t.Fatalf("frame %d error %#v", i, f)
		}
		res, ok := f["result"].(map[string]any)
		if !ok || len(res) != 0 {
			t.Fatalf("official normalize_result typography is {}, frame %d %#v", i, f)
		}
	}
}

func TestAuthenticateMissingMethodIdTypography(t *testing.T) {
	p10cHome(t)
	frames := rpcFrames(t, `{"jsonrpc":"2.0","id":1,"method":"authenticate","params":{}}`+"\n")
	if len(frames) != 1 {
		t.Fatalf("frames %d", len(frames))
	}
	errObj, _ := frames[0]["error"].(map[string]any)
	if errObj["code"].(float64) != -32602 || errObj["message"] != "Invalid params" {
		t.Fatalf("error %#v", errObj)
	}
	data := errObj["data"].(map[string]any)
	errs := data["errors"].([]any)
	if len(errs) != 1 {
		t.Fatalf("errors %#v", errs)
	}
	e := errs[0].(map[string]any)
	if e["type"] != "missing" || e["msg"] != "Field required" {
		t.Fatalf("entry %#v", e)
	}
	loc := e["loc"].([]any)
	if len(loc) != 1 || loc[0] != "methodId" {
		t.Fatalf("loc %#v", loc)
	}
	if e["url"] != pydanticMissingURL {
		t.Fatalf("url %#v", e["url"])
	}
	in, _ := e["input"].(map[string]any)
	if len(in) != 0 {
		t.Fatalf("input %#v", in)
	}
}
