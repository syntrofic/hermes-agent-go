package gatewayattach

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/webapp"
)

// WebappReply is decoded only from the same-user, private AF_UNIX control
// channel. A launch URL contains a one-use capability; do not log it.
type WebappReply struct {
	State     string `json:"state"`
	Reason    string `json:"reason"`
	URL       string `json:"url"`
	Private   bool   `json:"private"`
	Expires   int    `json:"expires_in_seconds"`
	Serving   bool   `json:"serving"`
	SignedOut bool   `json:"signed_out"`
	Gate      bool   `json:"sign_in_gate"`
	Closed    *int   `json:"connections_closed"`
}

func (r WebappReply) String() string   { return "WebappReply(" + r.State + ")" }
func (r WebappReply) GoString() string { return r.String() }

var ErrNoWebappControl = errors.New("The gateway is not running. Run hermes webapp to start it.")

// RotateWebappOffline also acquires the same exclusive lock as startup,
// closing the race between discovery and replacement of the credential.
func RotateWebappOffline(dir string) error {
	profile, err := gatewayProfileHome(dir)
	if err != nil {
		return err
	}
	lock, err := reserveControl(profile)
	if err != nil {
		return err
	}
	defer lock.Close()
	return webapp.RotateOffline(profile)
}

// WebappQuery cannot start a gateway. CLI read-only and sign-out probes must
// not implicitly create a background process or a browser credential.
func WebappQuery(dir, verb string) (WebappReply, error) {
	var out WebappReply
	switch verb {
	case "webapp-status", "webapp-launch", "webapp-sign-out":
	default:
		return out, errors.New("invalid Webapp control verb")
	}
	home, err := gatewayProfileHome(dir)
	if err != nil {
		return out, err
	}
	b, err := json.Marshal(map[string]any{"protocol": 1, "id": 1, "verb": verb, "params": map[string]any{}})
	if err != nil {
		return out, err
	}
	data, err := privateControlQuery(home, append(b, '\n'), 5*time.Second)
	if err != nil {
		return out, ErrNoWebappControl
	}
	var resp struct {
		Protocol int          `json:"protocol"`
		ID       int          `json:"id"`
		OK       bool         `json:"ok"`
		Result   *WebappReply `json:"result"`
		Error    string       `json:"error"`
	}
	if json.Unmarshal(data, &resp) != nil || resp.Protocol != 1 || resp.ID != 1 || resp.OK && resp.Result == nil {
		return out, errors.New("Invalid gateway control response")
	}
	if !resp.OK {
		message := resp.Error
		if strings.Contains(message, "unknown verb") {
			message = "The running gateway is older than the Webapp and does not know its commands. Restart it onto this version of Hermes: hermes gateway restart"
		}
		if message == "" {
			message = "The gateway refused the request."
		}
		if kind, description, ok := strings.Cut(message, ": "); ok && strings.HasSuffix(kind, "Error") && description != "" {
			message = description
		}
		return out, errors.New(message)
	}
	return *resp.Result, nil
}

func (o *Owner) browserControl(req map[string]any, verb string, uid int, known bool) (map[string]any, error) {
	if o.webappControl == nil {
		return nil, fmt.Errorf("unknown verb: %q", verb)
	}
	if known && uid != os.Getuid() {
		return nil, errors.New("PermissionError: authenticated runtime bootstrap unavailable")
	}
	params, ok := req["params"].(map[string]any)
	if req["protocol"] != float64(1) || !ok {
		return nil, errors.New("PermissionError: invalid Webapp parameters")
	}
	return o.webappControl(verb, params)
}
