package gatewayattach

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

const maxTicketLine = 64 << 10

var ticketPurposes = []string{"native-http", "native-profile-create", "native-profile-registry", "interactive"}

func gatewayLacks(control string, ep *Endpoint, target string) bool {
	m, err := queryIdentify(control, DiscoverTimeout)
	if err != nil || m["state"] != "ready" || m["instance_id"] != ep.InstanceID {
		return false
	}
	served, ok := m["served_profiles"].([]any)
	if !ok {
		return false
	}
	launch := false
	for _, row := range served {
		profile, _ := row.(map[string]any)
		key, ok := profile["profile_id"].(string)
		if !ok || key == "" || key == target {
			return false
		}
		if key == ep.ProfileID {
			launch = true
		}
	}
	return launch
}

func ticketLine(line []byte, dir string, ep *Endpoint) map[string]any {
	refusal := func(id any, code, msg string) map[string]any {
		return map[string]any{"id": id, "ok": false, "error": map[string]any{"code": code, "message": msg}}
	}
	if line == nil {
		return refusal(nil, "invalid_request", fmt.Sprintf("request line is longer than %d bytes", maxTicketLine))
	}
	var raw any
	d := json.NewDecoder(bytes.NewReader(line))
	d.UseNumber()
	if !json.Valid(line) || d.Decode(&raw) != nil {
		return refusal(nil, "invalid_request", "request line is not JSON")
	}
	req, ok := raw.(map[string]any)
	if !ok {
		return refusal(nil, "invalid_request", "request must be a JSON object")
	}
	id := req["id"]
	switch v := id.(type) {
	case string:
	case json.Number:
		if strings.ContainsAny(string(v), ".eE") {
			return refusal(nil, "invalid_request", "id must be an integer or a string")
		}
	default:
		return refusal(nil, "invalid_request", "id must be an integer or a string")
	}
	purpose, _ := req["purpose"].(string)
	valid := false
	for _, name := range ticketPurposes {
		if name == purpose {
			valid = true
		}
	}
	if !valid {
		return refusal(id, "unsupported_purpose", "purpose must be one of: "+strings.Join(ticketPurposes, ", "))
	}
	scope := ""
	routed := *ep
	if purpose == "interactive" {
		scope = "host"
	}
	if value, present := req["profile"]; present {
		if purpose == "interactive" {
			return refusal(id, "invalid_request", "an interactive ticket takes no profile: it serves every one")
		}
		name, _ := value.(string)
		name = strings.TrimSpace(name)
		if home.ValidateProfileName(name) != nil {
			return refusal(id, "invalid_request", "profile must be a profile name")
		}
		target, err := home.ResolveProfileEnv(name)
		if err != nil {
			return refusal(id, "unknown_profile", "no such profile on this host")
		}
		routed.ProfileID, err = canonicalHome(target)
		if err != nil {
			return refusal(id, "unknown_profile", "no such profile on this host")
		}
	}
	ticket, err := MintTicket(dir, &routed, purpose, scope)
	if err != nil {
		control := ep.ControlHome
		if control == "" {
			control = dir
		}
		if routed.ProfileID != ep.ProfileID && gatewayLacks(control, ep, routed.ProfileID) {
			return refusal(id, "profile_not_served", "the running gateway does not serve this profile")
		}
		var unavailable *TicketUnavailable
		reason := "ValueError"
		if errors.As(err, &unavailable) {
			reason = unavailable.Reason
			if unavailable.Detail != "" {
				reason += " (" + unavailable.Detail + ")"
			}
		}
		return refusal(id, "ticket_unavailable", "gateway refused the ticket: "+reason)
	}
	return map[string]any{"id": id, "ok": true, "ticket": ticket, "expires_in": int(ticketTTL.Seconds())}
}

// TicketChannel serves a credential-only JSONL channel. It never spawns a
// gateway or writes any request, response or ticket to disk or stderr.
func TicketChannel(dir string, probe bool, in io.Reader, out io.Writer) int {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	end := func(err error) int {
		if err == nil || errors.Is(err, syscall.EPIPE) {
			return 0
		}
		return 1
	}
	if probe {
		return end(enc.Encode(map[string]any{"protocol": 1, "purposes": ticketPurposes, "windows_service_session": WindowsServiceSession()}))
	}
	dir, err := gatewayProfileHome(dir)
	if err != nil {
		return 7
	}
	receipt, err := DiscoverEndpoint(dir, DiscoverTimeout)
	if err != nil {
		return 7
	}
	if !Attachable(receipt) {
		fault := map[string]any{"code": receipt.State, "reason_code": nilOr(receipt.ReasonCode), "message": FailureMessage(receipt)}
		if err = enc.Encode(map[string]any{"type": "error", "error": fault}); err != nil {
			return end(err)
		}
		if rc := EnsureExitCode(receipt); rc != 0 {
			return rc
		}
		return 7
	}
	if err = enc.Encode(map[string]any{"type": "hello", "protocol": 1, "endpoint": VerdictPayload(receipt)["endpoint"]}); err != nil {
		return end(err)
	}
	br := bufio.NewReaderSize(in, maxTicketLine+2)
	for {
		b, readErr := br.ReadSlice('\n')
		if len(b) == 0 && readErr == io.EOF {
			return 0
		}
		if readErr == bufio.ErrBufferFull {
			for readErr == bufio.ErrBufferFull {
				_, readErr = br.ReadSlice('\n')
			}
			b = nil
		} else {
			b = bytes.TrimSuffix(bytes.TrimSuffix(b, []byte("\n")), []byte("\r"))
			if len(b) > maxTicketLine {
				b = nil
			}
		}
		if readErr != nil && readErr != io.EOF {
			return 1
		}
		if e := enc.Encode(ticketLine(b, dir, receipt.Endpoint)); e != nil {
			return end(e)
		}
		if readErr == io.EOF {
			return 0
		}
	}
}
