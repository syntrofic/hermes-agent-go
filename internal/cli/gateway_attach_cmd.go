package cli

import (
	"encoding/json"
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func init() {
	Register("gateway attach", cmdGatewayAttach)
}

func cmdGatewayAttach(c *Ctx) int {
	serviceSession := gatewayattach.WindowsServiceSession()
	startContext := map[string]any{
		"start_context": map[string]any{"windows_service_session": serviceSession},
	}

	timeoutStr := strArg(c, "timeout")
	if timeoutStr == "" {
		timeoutStr = "60"
	}
	timeout, ok := gatewayattach.ParseTimeoutSeconds(timeoutStr)
	if !ok {
		payload := gatewayattach.InvalidInvocationPayload()
		for k, v := range startContext {
			payload[k] = v
		}
		return emitAttachJSON(c, payload, 2)
	}

	start := boolArg(c, "start")
	recover := boolArg(c, "recover")
	if start && serviceSession {
		fmt.Fprintln(c.Stderr, gatewayattach.ServiceSessionStartWarning)
	}
	gatewayattach.ScrubClientLaunchEnv()

	attached, err := gatewayattach.Attach(home.Dir(), start, recover, timeout)
	if err != nil {
		if tu, ok := err.(*gatewayattach.TicketUnavailable); ok {
			detail := tu.Detail
			if detail == "" {
				detail = tu.Reason
			}
			attached = gatewayattach.Result{Receipt: gatewayattach.Discovery{
				State:      gatewayattach.StateInaccessible,
				ReasonCode: "ticket_unavailable",
				Detail:     detail,
			}}
		} else {
			fmt.Fprintf(c.Stderr, "hermes gateway attach: %v\n", err)
			return 1
		}
	}

	payload := gatewayattach.VerdictPayload(attached.Receipt)
	for k, v := range startContext {
		payload[k] = v
	}

	if attached.Ticket == "" {
		message := gatewayattach.FailureMessage(attached.Receipt)
		fmt.Fprintln(c.Stderr, message)
		payload["message"] = message
		return emitAttachJSON(c, payload, gatewayattach.EnsureExitCode(attached.Receipt))
	}

	url, protocols := gatewayattach.WSTarget(*attached.Receipt.Endpoint, attached.Ticket)
	payload["url"] = url
	payload["protocol"] = gatewayattach.WSProtocol
	payload["protocols"] = protocols
	payload["ticket"] = attached.Ticket
	return emitAttachJSON(c, payload, 0)
}

func emitAttachJSON(c *Ctx, payload map[string]any, code int) int {
	b, err := json.Marshal(payload) // sort_keys via encoder
	if err != nil {
		fmt.Fprintf(c.Stderr, "hermes gateway attach: %v\n", err)
		return 1
	}
	// Official: json.dumps(..., separators=(",", ":"), sort_keys=True)
	var sorted any
	if err := json.Unmarshal(b, &sorted); err != nil {
		fmt.Fprintln(c.Stdout, string(b))
		return code
	}
	enc, err := json.Marshal(sorted) // Go map keys are sorted
	if err != nil {
		fmt.Fprintln(c.Stdout, string(b))
		return code
	}
	fmt.Fprintln(c.Stdout, string(enc))
	return code
}
