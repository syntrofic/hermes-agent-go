package gatewayattach

import (
	"fmt"
	"strings"
	"time"
)

// Official DEFAULT_ENSURE_TIMEOUT, DISCOVER_TIMEOUT, drain_control.RESTART_WAIT_REASON,
// session_contract.CANONICAL_GATEWAY_PROTOCOL, and GATEWAY_WS_TICKET_PREFIX.
const (
	DefaultEnsureTimeout = 60 * time.Second
	DiscoverTimeout      = 5 * time.Second
	RestartWaitReason    = "restart_wait"
	WSProtocol           = "hermes-gateway-v1"
	WSTicketPrefix       = "hermes-gateway-ticket."
)

// State is official gateway.runtime_contract.RuntimeState.
type State string

const (
	StateAbsent       State = "absent"
	StateStarting     State = "starting"
	StateReady        State = "ready"
	StateDraining     State = "draining"
	StateIncompatible State = "incompatible"
	StateInaccessible State = "inaccessible"
	StateConflict     State = "conflict"
)

// Endpoint is official hermes_cli.gateway_runtime.GatewayEndpoint.
// ControlHome and CodeSHA are empty when official would use None.
type Endpoint struct {
	ProfileID       string
	InstanceID      string
	AuthorityEpoch  int
	RuntimeProtocol int
	APIOrigin       string
	Supervisor      string
	Capabilities    []string
	ControlHome     string
	CodeSHA         string
}

// Discovery is official GatewayDiscovery. Empty ReasonCode/Detail mean official None.
type Discovery struct {
	State      State
	Endpoint   *Endpoint
	ReasonCode string
	Detail     string
}

// Result is official GatewayAttach. Ticket is omitted from String and GoString.
type Result struct {
	Receipt Discovery
	Ticket  string
}

// String reports the receipt only (official ticket field has repr=False).
func (r Result) String() string {
	return fmt.Sprintf("gatewayattach.Result{Receipt:%+v}", r.Receipt)
}

// GoString reports the receipt only.
func (r Result) GoString() string { return r.String() }

// TicketUnavailable is official TicketUnavailable. Error is
// "ticket_unavailable: " + Reason; Detail is a local repair hint when present.
type TicketUnavailable struct {
	Reason string
	Detail string
}

func (e *TicketUnavailable) Error() string {
	if e == nil {
		return "ticket_unavailable: "
	}
	return "ticket_unavailable: " + e.Reason
}

// Attachable is official attachable(): a client may attach when the endpoint is
// present and the owner is ready, or draining for a restart's after-turn wait.
func Attachable(d Discovery) bool {
	if d.Endpoint == nil {
		return false
	}
	return d.State == StateReady || (d.State == StateDraining && d.ReasonCode == RestartWaitReason)
}

// FailureMessage is official failure_message: the verdict a client shows when
// there is no owner to attach. Every line is itself a verdict.
func FailureMessage(d Discovery) string {
	reason := d.ReasonCode
	if reason == "" {
		reason = "not ready"
	}
	head := "gateway " + string(d.State) + ": " + reason
	if d.Detail == "" {
		return head
	}
	if d.ReasonCode == "runtime_exited" {
		return head + "\n" + d.Detail
	}
	lines := []string{head}
	for _, line := range strings.Split(d.Detail, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines = append(lines, "gateway "+string(d.State)+": "+line)
	}
	return strings.Join(lines, "\n")
}

// WSTarget is official gateway_ws_target: the WebSocket URL and subprotocols
// for dialing the owner's canonical socket with a session ticket.
// The returned protocols slice contains the ticket; do not log it.
func WSTarget(endpoint Endpoint, ticket string) (url string, protocols []string) {
	origin := endpoint.APIOrigin
	origin = strings.Replace(origin, "https:", "wss:", 1)
	origin = strings.Replace(origin, "http:", "ws:", 1)
	return origin + "/api/ws", []string{WSProtocol, WSTicketPrefix + ticket}
}

// Bootstrap is official gateway_bootstrap.bootstrap's success object
// (stdout JSON keys url, protocols, profile_id, instance_id).
type Bootstrap struct {
	URL        string   `json:"url"`
	Protocols  []string `json:"protocols"`
	ProfileID  string   `json:"profile_id"`
	InstanceID string   `json:"instance_id"`
}

// BootstrapFrom maps an Attach result (or *TicketUnavailable) the same way
// official gateway_bootstrap.py does after attach_gateway returns.
func BootstrapFrom(attached Result, err error) (Bootstrap, error) {
	if tu, ok := err.(*TicketUnavailable); ok {
		detail := tu.Detail
		if detail == "" {
			detail = tu.Reason
		}
		attached = Result{Receipt: Discovery{
			State:      StateInaccessible,
			ReasonCode: "ticket_unavailable",
			Detail:     detail,
		}}
	} else if err != nil {
		return Bootstrap{}, err
	}
	if attached.Ticket == "" || attached.Receipt.Endpoint == nil {
		return Bootstrap{}, fmt.Errorf("%s", FailureMessage(attached.Receipt))
	}
	ep := attached.Receipt.Endpoint
	url, protocols := WSTarget(*ep, attached.Ticket)
	return Bootstrap{
		URL:        url,
		Protocols:  protocols,
		ProfileID:  ep.ProfileID,
		InstanceID: ep.InstanceID,
	}, nil
}
