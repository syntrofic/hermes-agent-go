package gatewayattach

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesktopTicketBridge(t *testing.T) {
	if IsDesktopBridge([]string{"-P", "-u", "-c", "print(1)"}) {
		t.Fatal("accepted arbitrary script")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", dir)
	owner, err := StartRuntime(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Stop()
	receipt, err := DiscoverEndpoint(dir, time.Second)
	if err != nil || receipt.Endpoint == nil {
		t.Fatal(receipt, err)
	}
	ep := receipt.Endpoint
	var input, output bytes.Buffer
	for i, purpose := range []string{"interactive", "native-http", "bad", "interactive", "interactive", "interactive"} {
		target := map[string]any{"profile_id": dir, "instance_id": ep.InstanceID, "runtime_protocol": 1}
		switch i {
		case 3:
			target["instance_id"] = "retired"
		case 4:
			target["runtime_protocol"] = 2
		case 5:
			target["profile_id"] = dir + "/.."
		}
		if err := json.NewEncoder(&input).Encode(map[string]any{"endpoint": target, "id": i, "purpose": purpose}); err != nil {
			t.Fatal(err)
		}
	}
	if code := DesktopBridge(&input, &output); code != 0 {
		t.Fatal(code)
	}
	dec := json.NewDecoder(&output)
	seen := map[string]bool{}
	for i := 0; i < 6; i++ {
		var v struct {
			ID            int
			Ticket, Error string
		}
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		if v.ID != i || i < 2 && (v.Ticket == "" || v.Error != "" || seen[v.Ticket]) || i >= 2 && (v.Ticket != "" || v.Error == "") {
			t.Fatalf("invalid bridge receipt %d", i)
		}
		seen[v.Ticket] = true
	}
	if code := DesktopBridge(strings.NewReader(strings.Repeat("x", 65536)+"\n"), &output); code != 0 || output.Len() != 0 {
		t.Fatal("unbounded request")
	}
}
