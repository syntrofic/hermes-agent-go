package tuigateway

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
)

func TestOracleTUIMCP(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HERMES_OPTIONAL_MCPS", "")
	t.Setenv("HERMES_SAFE_MODE", "")
	t.Setenv("HERMES_IGNORE_USER_CONFIG", "")
	t.Setenv("PATH", t.TempDir())
	data, err := os.ReadFile("../../testdata/golden/oracle/mcp_admin.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		RPC         []struct{ Request, Response map[string]any }
		HTTPRows    []any  `json:"http_rows"`
		HTTPCatalog []any  `json:"http_catalog"`
		Revision    string `json:"empty_revision"`
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	conn := Conn{LocalOperator: true}
	stop := conn.bindTransport(context.Background(), func(any) error { return nil })
	defer stop()
	compare := func(label any, got, want any) {
		t.Helper()
		b, _ := json.Marshal(got)
		var v any
		_ = json.Unmarshal(b, &v)
		if !reflect.DeepEqual(v, want) {
			a, b := fmt.Sprint(v), fmt.Sprint(want)
			n := 0
			for n < len(a) && n < len(b) && a[n] == b[n] {
				n++
			}
			start := n - 50
			if start < 0 {
				start = 0
			}
			t.Errorf("%v mismatch at %d, got %.220s want %.220s", label, n, a[start:], b[start:])
		}
	}
	httpScope := mcpadmin.Scope{Home: root, Dashboard: true}
	rows, f := httpScope.Catalog()
	if f != nil {
		t.Fatal(f)
	}
	compare("HTTP catalog", rows["entries"], fixture.HTTPCatalog)
	for _, c := range fixture.RPC {
		res := conn.HandleRequest(c.Request).(rpcResponse)
		if out, ok := res.Result.(map[string]any); ok {
			delete(out, "checked_at")
		}
		compare(c.Request["id"], res, c.Response)
		if c.Request["id"] == float64(18) {
			rows, f = httpScope.List(false)
			if f != nil {
				t.Fatal(f)
			}
			compare("HTTP rows", rows["servers"], fixture.HTTPRows)
			raw, _ := os.ReadFile(filepath.Join(root, "config.yaml"))
			if strings.Contains(string(raw), "TESTONLY-") {
				t.Fatal("credential persisted in YAML")
			}
		}
	}
	r := conn.HandleRequest(map[string]any{"method": "reload.mcp", "id": 48, "params": map[string]any{"confirm": true, "always": true}}).(rpcResponse)
	if r.Error != nil || r.Result.(map[string]any)["loaded_rev"] != fixture.Revision {
		t.Errorf("revision mismatch %+v, expected %q", r, fixture.Revision)
	}
	if httpScope.NeedsConfirmation() {
		t.Error("reload always was not saved")
	}
}
func TestMCPRPCPermissions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	for _, c := range []Conn{{}, {LocalOperator: true, OwnerCapabilities: map[string]bool{"session:create": true}}} {
		for _, op := range []string{"add", "test", "remove", "oauth.start", "set_api_key"} {
			p := map[string]any{"name": "x"}
			if op == "set_api_key" {
				p["value"] = "TESTONLY-x"
			}
			r := c.HandleRequest(map[string]any{"method": "mcp.servers." + op, "id": 1, "params": p}).(rpcResponse)
			if r.Error == nil || r.Error.Message != "permission_denied" {
				t.Fatalf("untrusted %s: %+v", op, r)
			}
		}
	}
}
