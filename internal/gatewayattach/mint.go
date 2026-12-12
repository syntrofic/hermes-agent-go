package gatewayattach

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

const mintTimeout = 5 * time.Second

// MintTicket is official mint_ticket (interactive purpose omits purpose override).
func MintTicket(home string, endpoint *Endpoint, purpose, scope string) (string, error) {
	if purpose == "" {
		purpose = "interactive"
	}
	if endpoint == nil {
		return "", &TicketUnavailable{Reason: "ValueError"}
	}
	controlHome := home
	if endpoint.ControlHome != "" {
		controlHome = endpoint.ControlHome
	}
	// Use discovery's resolved path for the long Unix socket fallback hash.
	// On Darwin callers commonly pass /var/... for a /private/var/... home.
	controlHome, err := gatewayProfileHome(controlHome)
	if err != nil {
		return "", mintUnavailable(err)
	}
	params := map[string]any{
		"profile_id":  endpoint.ProfileID,
		"instance_id": endpoint.InstanceID,
		"purpose":     purpose,
	}
	if scope != "" {
		params["scope"] = scope
	}
	reqObj := map[string]any{"protocol": 1, "id": 1, "verb": "session-ticket", "params": params}
	req, _ := json.Marshal(reqObj)
	req = append(req, '\n')

	answer, err := privateControlQuery(controlHome, req, mintTimeout)
	if err != nil {
		return "", mintUnavailable(err)
	}
	grant, err := identifyResponse(answer)
	if err != nil {
		return "", mintUnavailable(err)
	}
	ticket, _ := grant["ticket"].(string)
	gPID, _ := grant["profile_id"].(string)
	gInst, _ := grant["instance_id"].(string)
	gProt, _ := asInt(grant["runtime_protocol"])
	if ticket == "" || gPID != endpoint.ProfileID || gInst != endpoint.InstanceID || gProt != 1 {
		return "", &TicketUnavailable{Reason: "ValueError"}
	}
	return ticket, nil
}

func mintUnavailable(err error) error {
	var de *DiscoveryError
	if errors.As(err, &de) {
		return &TicketUnavailable{Reason: de.Reason, Detail: de.BoundedDetail(500)}
	}
	var ce *GatewayClientError
	if errors.As(err, &ce) {
		return &TicketUnavailable{Reason: "ValueError"}
	}
	if errors.Is(err, os.ErrNotExist) || isConnRefused(err) || isTimeout(err) {
		return &TicketUnavailable{Reason: "OSError"}
	}
	// OSError / ValueError → type name only
	switch err.(type) {
	case *os.PathError, *os.LinkError, *os.SyscallError:
		return &TicketUnavailable{Reason: "OSError"}
	default:
		return &TicketUnavailable{Reason: "ValueError"}
	}
}
