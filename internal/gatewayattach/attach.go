package gatewayattach

import (
	"fmt"
	"time"
)

// Attach is official attach_gateway.
func Attach(home string, start, recover bool, timeout time.Duration) (Result, error) {
	if refused := RunElsewhereVerdict(home); refused != nil {
		return Result{Receipt: *refused}, nil
	}
	profileHome, err := gatewayProfileHome(home)
	if err != nil {
		profileHome = home
	}
	var receipt Discovery
	if start {
		receipt = EnsureRuntime(profileHome, timeout, true)
	} else {
		discTimeout := timeout
		if discTimeout > DiscoverTimeout {
			discTimeout = DiscoverTimeout
		}
		receipt, err = DiscoverEndpoint(profileHome, discTimeout)
		if err != nil {
			return Result{}, err
		}
	}
	if !start && recover && !Attachable(receipt) {
		receipt = EnsureRuntime(profileHome, timeout, true)
	}
	if !Attachable(receipt) {
		return Result{Receipt: receipt}, nil
	}
	ticket, err := MintTicket(profileHome, receipt.Endpoint, "interactive", "")
	if err != nil {
		return Result{}, err
	}
	return Result{Receipt: receipt, Ticket: ticket}, nil
}

// RunBootstrap is official gateway_bootstrap.bootstrap.
// Named RunBootstrap because Bootstrap is the success struct type (D-06-004).
func RunBootstrap(home string, start, recover bool) (Bootstrap, error) {
	ScrubClientLaunchEnv()
	attached, err := Attach(home, start, recover, DefaultEnsureTimeout)
	return BootstrapFrom(attached, err)
}

// WindowsServiceSession is official windows_service_session (false off Windows).
func WindowsServiceSession() bool {
	return windowsServiceSession()
}

// ServiceSessionStartWarning is official SERVICE_SESSION_START_WARNING.
const ServiceSessionStartWarning = "warning: this is an elevated Windows session-0 login (e.g. an administrator OpenSSH login); unless a " +
	"registered Hermes Scheduled Task starts it, a gateway started here refuses the user's normal Hermes windows " +
	"(gateway_other_session). Start Hermes from a normal (non-administrator) window on this machine's desktop, " +
	"then attach without --start"

// EnsureExitCode is official ensure_exit_code.
func EnsureExitCode(d Discovery) int {
	switch d.ReasonCode {
	case "deadline":
		return 5
	case "authorization", "profile_mismatch", "gateway_elevated", "gateway_other_session":
		return 4
	}
	switch d.State {
	case StateReady:
		return 0
	case StateIncompatible:
		return 3
	case StateDraining:
		return 6
	case StateInaccessible, StateConflict:
		return 7
	case StateStarting, StateAbsent:
		return 5
	default:
		return 5
	}
}

// InvalidInvocationPayload is official INVALID_INVOCATION.
func InvalidInvocationPayload() map[string]any {
	return map[string]any{"state": "inaccessible", "reason_code": "invalid_invocation", "endpoint": nil}
}

// VerdictPayload is official _verdict_payload without mutating secrets.
func VerdictPayload(d Discovery) map[string]any {
	payload := map[string]any{
		"state":       string(d.State),
		"reason_code": nilOr(d.ReasonCode),
		"detail":      nilOr(d.Detail),
		"endpoint":    nil,
	}
	if d.ReasonCode == "" {
		payload["reason_code"] = nil
	}
	if d.Detail == "" {
		payload["detail"] = nil
	}
	if d.Endpoint != nil {
		caps := append([]string{}, d.Endpoint.Capabilities...)
		sortStrings(caps)
		ep := map[string]any{
			"profile_id":       d.Endpoint.ProfileID,
			"instance_id":      d.Endpoint.InstanceID,
			"authority_epoch":  d.Endpoint.AuthorityEpoch,
			"runtime_protocol": d.Endpoint.RuntimeProtocol,
			"api_origin":       d.Endpoint.APIOrigin,
			"supervisor":       d.Endpoint.Supervisor,
			"capabilities":     caps,
			"control_home":     nilOr(d.Endpoint.ControlHome),
			"code_sha":         nilOr(d.Endpoint.CodeSHA),
		}
		if d.Endpoint.ControlHome == "" {
			ep["control_home"] = nil
		}
		if d.Endpoint.CodeSHA == "" {
			ep["code_sha"] = nil
		}
		payload["endpoint"] = ep
	}
	payload["client_code_sha"] = ClientCodeSHA()
	return payload
}

func nilOr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func sortStrings(s []string) {
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

// ClientCodeSHA returns get_code_identity().sha when available (may be nil).
func ClientCodeSHA() any {
	return clientCodeSHA()
}

func formatTicketUnavailable(err error) Discovery {
	tu, ok := err.(*TicketUnavailable)
	if !ok {
		return Discovery{State: StateInaccessible, ReasonCode: "ticket_unavailable", Detail: fmt.Sprint(err)}
	}
	detail := tu.Detail
	if detail == "" {
		detail = tu.Reason
	}
	return Discovery{State: StateInaccessible, ReasonCode: "ticket_unavailable", Detail: detail}
}
