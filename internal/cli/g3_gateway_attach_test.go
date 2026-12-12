package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

func TestGatewayAttachAbsent(t *testing.T) {
	home := t.TempDir()
	_ = os.Chmod(home, 0o700)
	t.Setenv("HERMES_HOME", home)
	var out, errb bytes.Buffer
	code := Run([]string{"gateway", "attach", "--json"}, &out, &errb)
	if code != 5 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, errb.String(), out.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["state"] != "absent" || payload["ticket"] != nil {
		t.Fatalf("%v", payload)
	}
	if !strings.Contains(errb.String(), "gateway absent: not ready") {
		t.Fatalf("stderr %q", errb.String())
	}
	sc := payload["start_context"].(map[string]any)
	if sc["windows_service_session"] != false {
		t.Fatalf("start_context %v", sc)
	}
}

func TestGatewayAttachReady(t *testing.T) {
	home := t.TempDir()
	_ = os.Chmod(home, 0o700)
	t.Setenv("HERMES_HOME", home)
	tickets := gatewayattach.NewTicketStore("owner", []string{home})
	o, err := gatewayattach.StartOwner(gatewayattach.OwnerConfig{
		Home: home, ProfileID: home, InstanceID: "owner",
		APIOrigin: "http://127.0.0.1:8765", Tickets: tickets,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Stop()

	var out, errb bytes.Buffer
	code := Run([]string{"gateway", "attach", "--json"}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, errb.String(), out.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	ticket, _ := payload["ticket"].(string)
	if ticket == "" || payload["url"] != "ws://127.0.0.1:8765/api/ws" {
		t.Fatalf("%v", payload)
	}
	if strings.Contains(errb.String(), ticket) {
		t.Fatal("ticket leaked to stderr")
	}
	// ticket must not be written under HERMES_HOME
	_ = filepath.Walk(home, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(path)
		if strings.Contains(string(b), ticket) {
			t.Fatalf("ticket in %s", path)
		}
		return nil
	})
}

func TestGatewayAttachTicketRefused(t *testing.T) {
	home := t.TempDir()
	_ = os.Chmod(home, 0o700)
	t.Setenv("HERMES_HOME", home)
	o, err := gatewayattach.StartOwner(gatewayattach.OwnerConfig{
		Home: home, ProfileID: home, InstanceID: "owner",
		APIOrigin: "http://127.0.0.1:8765",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Stop()
	var out, errb bytes.Buffer
	code := Run([]string{"gateway", "attach", "--json"}, &out, &errb)
	if code != 7 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, errb.String(), out.String())
	}
	var payload map[string]any
	_ = json.Unmarshal(out.Bytes(), &payload)
	if payload["reason_code"] != "ticket_unavailable" || payload["ticket"] != nil {
		t.Fatalf("%v", payload)
	}
	if lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n"); len(lines) != 1 {
		t.Fatalf("want one JSON line, got %q", out.String())
	}
}

func TestGatewayAttachInvalidTimeout(t *testing.T) {
	home := t.TempDir()
	_ = os.Chmod(home, 0o700)
	t.Setenv("HERMES_HOME", home)
	var out, errb bytes.Buffer
	code := Run([]string{"gateway", "attach", "--json", "--timeout", "0"}, &out, &errb)
	if code != 2 {
		t.Fatalf("exit %d", code)
	}
	var payload map[string]any
	_ = json.Unmarshal(out.Bytes(), &payload)
	if payload["reason_code"] != "invalid_invocation" {
		t.Fatalf("%v", payload)
	}
}
