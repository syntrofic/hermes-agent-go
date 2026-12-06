package gatewayattach

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestFailureMessage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		d    Discovery
		want string
	}{
		{
			name: "no detail uses not ready",
			d:    Discovery{State: StateInaccessible},
			want: "gateway inaccessible: not ready",
		},
		{
			name: "reason without detail",
			d:    Discovery{State: StateInaccessible, ReasonCode: "profile_mismatch"},
			want: "gateway inaccessible: profile_mismatch",
		},
		{
			name: "runtime_exited keeps detail raw",
			d:    Discovery{State: StateInaccessible, ReasonCode: "runtime_exited", Detail: "exit 1\n\n  tail  "},
			want: "gateway inaccessible: runtime_exited\nexit 1\n\n  tail  ",
		},
		{
			name: "other detail lines are themselves verdicts",
			d:    Discovery{State: StateInaccessible, ReasonCode: "authorization", Detail: "run hermes pm repair\n\nthen retry\n"},
			want: "gateway inaccessible: authorization\ngateway inaccessible: run hermes pm repair\ngateway inaccessible: then retry",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := FailureMessage(tc.d); got != tc.want {
				t.Fatalf("FailureMessage() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAttachable(t *testing.T) {
	t.Parallel()
	ep := &Endpoint{ProfileID: "p", InstanceID: "i"}
	if Attachable(Discovery{State: StateReady}) {
		t.Fatal("ready without endpoint must not be attachable")
	}
	if !Attachable(Discovery{State: StateReady, Endpoint: ep}) {
		t.Fatal("ready with endpoint must be attachable")
	}
	if !Attachable(Discovery{State: StateDraining, ReasonCode: RestartWaitReason, Endpoint: ep}) {
		t.Fatal("restart_wait must be attachable")
	}
	if Attachable(Discovery{State: StateDraining, ReasonCode: "idle_exit", Endpoint: ep}) {
		t.Fatal("idle_exit draining must not be attachable")
	}
	if Attachable(Discovery{State: StateStarting, Endpoint: ep}) {
		t.Fatal("starting must not be attachable")
	}
}

func TestWSTarget(t *testing.T) {
	t.Parallel()
	url, protos := WSTarget(Endpoint{APIOrigin: "http://127.0.0.1:9"}, "TESTONLY-ticket")
	if url != "ws://127.0.0.1:9/api/ws" {
		t.Fatalf("http origin: got %q", url)
	}
	if len(protos) != 2 || protos[0] != WSProtocol || protos[1] != WSTicketPrefix+"TESTONLY-ticket" {
		t.Fatalf("protocols: %#v", protos)
	}
	url, _ = WSTarget(Endpoint{APIOrigin: "https://127.0.0.1:9"}, "TESTONLY-ticket")
	if url != "wss://127.0.0.1:9/api/ws" {
		t.Fatalf("https origin: got %q", url)
	}
}

func TestTicketHiddenInResultString(t *testing.T) {
	t.Parallel()
	const ticket = "TESTONLY-must-not-appear"
	r := Result{Receipt: Discovery{State: StateReady}, Ticket: ticket}
	if s := r.String(); strings.Contains(s, ticket) {
		t.Fatalf("String leaked ticket: %q", s)
	}
	if s := r.GoString(); strings.Contains(s, ticket) {
		t.Fatalf("GoString leaked ticket: %q", s)
	}
	if s := fmt.Sprintf("%v %#v", r, r); strings.Contains(s, ticket) {
		t.Fatalf("fmt leaked ticket: %q", s)
	}
}

func TestTicketUnavailableError(t *testing.T) {
	t.Parallel()
	err := &TicketUnavailable{Reason: "TimeoutError", Detail: "retry"}
	if err.Error() != "ticket_unavailable: TimeoutError" {
		t.Fatalf("Error() = %q", err.Error())
	}
}

func TestBootstrapFrom(t *testing.T) {
	t.Parallel()
	ep := &Endpoint{ProfileID: "prof", InstanceID: "inst", APIOrigin: "http://127.0.0.1:9"}
	ok, err := BootstrapFrom(Result{Receipt: Discovery{State: StateReady, Endpoint: ep}, Ticket: "TESTONLY-t"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok.URL != "ws://127.0.0.1:9/api/ws" || ok.ProfileID != "prof" || ok.InstanceID != "inst" {
		t.Fatalf("bootstrap: %+v", ok)
	}

	_, err = BootstrapFrom(Result{Receipt: Discovery{State: StateInaccessible, ReasonCode: "authorization", Detail: "repair"}}, nil)
	if err == nil || err.Error() != "gateway inaccessible: authorization\ngateway inaccessible: repair" {
		t.Fatalf("missing ticket: %v", err)
	}

	_, err = BootstrapFrom(Result{}, &TicketUnavailable{Reason: "TimeoutError", Detail: "run hermes pm repair"})
	if err == nil || err.Error() != "gateway inaccessible: ticket_unavailable\ngateway inaccessible: run hermes pm repair" {
		t.Fatalf("TicketUnavailable: %v", err)
	}
	_, err = BootstrapFrom(Result{}, &TicketUnavailable{Reason: "TimeoutError"})
	if err == nil || err.Error() != "gateway inaccessible: ticket_unavailable\ngateway inaccessible: TimeoutError" {
		t.Fatalf("TicketUnavailable reason fallback: %v", err)
	}

	sentinel := errors.New("other")
	if _, err := BootstrapFrom(Result{}, sentinel); !errors.Is(err, sentinel) {
		t.Fatalf("other err: %v", err)
	}
}

func TestScrubClientLaunchEnv(t *testing.T) {
	// Not parallel: mutates process env.
	if err := os.Setenv("HERMES_MODEL", "TESTONLY-model"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Unsetenv("HERMES_MODEL") })
	if err := os.Setenv("HERMES_UNRELATED", "keep"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Unsetenv("HERMES_UNRELATED") })
	ScrubClientLaunchEnv()
	if _, ok := os.LookupEnv("HERMES_MODEL"); ok {
		t.Fatal("HERMES_MODEL still set")
	}
	if os.Getenv("HERMES_UNRELATED") != "keep" {
		t.Fatal("unrelated env was removed")
	}
}
