package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
)

func modelRPCProfile(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	for _, k := range []string{"HERMES_MANAGED", "HERMES_MANAGED_DIR", "HERMES_MODEL", "HERMES_INFERENCE_MODEL", "OPENROUTER_API_KEY", "OPENAI_API_KEY"} {
		t.Setenv(k, "")
	}
	for key := range modelpicker.EnvCatalog.Providers {
		t.Setenv(key, "")
	}
	return root
}

func TestModelRPCMatchOfficial(t *testing.T) {
	modelRPCProfile(t)
	b, err := os.ReadFile("../modelpicker/testdata/model_rpc.json")
	var cases []struct{ Request, Response map[string]any }
	if err != nil || json.Unmarshal(b, &cases) != nil || len(cases) != 11 {
		t.Fatal("invalid RPC fixture")
	}
	c := Conn{LocalOperator: true}
	for n, tc := range cases {
		resp := c.HandleRequest(tc.Request)
		raw, _ := json.Marshal(resp)
		var got map[string]any
		if strings.Contains(string(raw), "TESTONLY") {
			t.Fatalf("case %d disclosed a credential", n)
		}
		if json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got, tc.Response) {
			code := 0
			if reply, ok := resp.(rpcResponse); ok && reply.Error != nil {
				code = reply.Error.Code
			}
			t.Errorf("RPC case %d differs (code %d)", n, code)
		}
	}
}

func TestModelRPCProfileAuthority(t *testing.T) {
	root := modelRPCProfile(t)
	other := filepath.Join(root, "profiles", "studio")
	if os.MkdirAll(other, 0700) != nil {
		t.Fatal("seed")
	}
	path := filepath.Join(other, ".env")
	call := func(c Conn, method string, params map[string]any) rpcResponse {
		return c.HandleRequest(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}).(rpcResponse)
	}
	const save = "model.save_key"
	const sid = "unit-model-rpc"
	liveMu.Lock()
	liveByRuntime[sid] = &liveSession{RuntimeID: sid, ProfileHome: other, Model: "fixture"}
	liveMu.Unlock()
	t.Cleanup(func() { liveMu.Lock(); delete(liveByRuntime, sid); liveMu.Unlock() })
	key := map[string]any{"slug": "openai-api", "api_key": "TESTONLY-scoped-key", "session_id": sid}
	for _, c := range []Conn{{}, {OwnerCapabilities: map[string]bool{}, LocalOperator: true}} {
		if call(c, save, key).Error == nil {
			t.Fatal("remote credential write")
		}
	}
	operator := Conn{LocalOperator: true}
	if got := call(operator, save, key); got.Error != nil {
		t.Fatal("operator write", got.Error.Code)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "TESTONLY-scoped-key") {
		t.Fatal("missing scoped key")
	}
	if _, err := os.Stat(filepath.Join(root, ".env")); !os.IsNotExist(err) {
		t.Fatal("modified another profile")
	}
	key["api_key"] = "***"
	if call(operator, save, key).Error == nil {
		t.Fatal("redacted preview accepted")
	}
	key["profile"] = "../outside"
	if call(operator, save, key).Error == nil {
		t.Fatal("invalid profile")
	}
	result := call(operator, "model.disconnect", map[string]any{"slug": "openai-api", "session_id": sid})
	if result.Error != nil {
		t.Fatal("disconnect", result.Error.Code)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "TESTONLY") {
		t.Fatal("disconnect retained key")
	}
}
