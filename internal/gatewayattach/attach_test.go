package gatewayattach_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

func TestAttachAbsent(t *testing.T) {
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := gatewayattach.Attach(home, false, false, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ticket != "" || res.Receipt.State != gatewayattach.StateAbsent {
		t.Fatalf("got %+v", res)
	}
	if msg := gatewayattach.FailureMessage(res.Receipt); msg != "gateway absent: not ready" {
		t.Fatalf("message %q", msg)
	}
}

func TestAttachReadyMintsTicket(t *testing.T) {
	home := t.TempDir()
	_ = os.Chmod(home, 0o700)
	tickets := gatewayattach.NewTicketStore("owner", []string{home})
	o, err := gatewayattach.StartOwner(gatewayattach.OwnerConfig{
		Home: home, ProfileID: home, InstanceID: "owner",
		APIOrigin: "http://127.0.0.1:8765", Tickets: tickets,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Stop()

	res, err := gatewayattach.Attach(home, false, false, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ticket == "" || res.Receipt.State != gatewayattach.StateReady {
		t.Fatalf("got %+v err=%v", res, err)
	}
	url, protocols := gatewayattach.WSTarget(*res.Receipt.Endpoint, res.Ticket)
	if url != "ws://127.0.0.1:8765/api/ws" {
		t.Fatalf("url %s", url)
	}
	if protocols[0] != gatewayattach.WSProtocol || !strings.HasPrefix(protocols[1], gatewayattach.WSTicketPrefix) {
		t.Fatalf("protocols %v", protocols)
	}
	grant, err := tickets.Redeem(res.Ticket, home, "interactive")
	if err != nil || grant["profile_id"] != home {
		t.Fatalf("redeem %v %v", grant, err)
	}
	if _, err := tickets.Redeem(res.Ticket, home, "interactive"); err == nil {
		t.Fatal("ticket should be single-use")
	}
}

func TestAttachTicketRefused(t *testing.T) {
	home := t.TempDir()
	_ = os.Chmod(home, 0o700)
	o, err := gatewayattach.StartOwner(gatewayattach.OwnerConfig{
		Home: home, ProfileID: home, InstanceID: "owner",
		APIOrigin: "http://127.0.0.1:8765", Tickets: nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Stop()

	_, err = gatewayattach.Attach(home, false, false, 5*time.Second)
	if _, ok := err.(*gatewayattach.TicketUnavailable); !ok {
		t.Fatalf("want TicketUnavailable, got %T %v", err, err)
	}
}

func TestBootstrapFromTicketUnavailable(t *testing.T) {
	_, err := gatewayattach.BootstrapFrom(gatewayattach.Result{}, &gatewayattach.TicketUnavailable{Reason: "boom"})
	if err == nil || !strings.Contains(err.Error(), "ticket_unavailable") {
		t.Fatalf("got %v", err)
	}
}

func TestEnsureStartSpawnsOwner(t *testing.T) {
	home := t.TempDir()
	_ = os.Chmod(home, 0o700)
	t.Setenv("HERMES_HOME", home)
	defer gatewayattach.StopLiveOwner(home)
	d := gatewayattach.EnsureRuntime(home, 5*time.Second, true)
	if !gatewayattach.Attachable(d) {
		t.Fatalf("not attachable: %+v", d)
	}
}

func TestAttachStringOmitsTicket(t *testing.T) {
	r := gatewayattach.Result{Ticket: "TESTONLY-secret", Receipt: gatewayattach.Discovery{State: gatewayattach.StateReady}}
	if strings.Contains(r.String(), "TESTONLY") || strings.Contains(r.GoString(), "TESTONLY") {
		t.Fatalf("ticket leaked: %s", r.String())
	}
}

func TestVerdictJSONRoundTripShape(t *testing.T) {
	home := filepath.Join(t.TempDir(), "h")
	_ = os.MkdirAll(home, 0o700)
	d := gatewayattach.Discovery{State: gatewayattach.StateAbsent}
	b, _ := json.Marshal(gatewayattach.VerdictPayload(d))
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["state"] != "absent" || m["endpoint"] != nil {
		t.Fatalf("%v", m)
	}
}
