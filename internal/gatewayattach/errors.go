package gatewayattach

import "fmt"

// DiscoveryError is official hermes_cli.gateway_runtime_discovery.DiscoveryError.
type DiscoveryError struct {
	Reason string
	Cause  string
	Fix    string
}

func (e *DiscoveryError) Error() string {
	if e == nil {
		return ""
	}
	d := e.Detail()
	if d == "" {
		return e.Reason
	}
	return e.Reason + ": " + d
}

func (e *DiscoveryError) Detail() string {
	if e == nil {
		return ""
	}
	if e.Cause != "" && e.Fix != "" {
		return e.Cause + "; " + e.Fix
	}
	if e.Cause != "" {
		return e.Cause
	}
	return ""
}

// BoundedDetail is DiscoveryError.bounded_detail.
func (e *DiscoveryError) BoundedDetail(limit int) string {
	if e == nil {
		return ""
	}
	d := e.Detail()
	if d == "" || len(d) <= limit {
		return d
	}
	notice := ""
	if e.Fix != "" {
		notice = "; repair command omitted (path too long to print)"
	}
	room := limit - len(notice)
	marker := "… [truncated]"
	cause := e.Cause
	if len(cause) > room {
		if room <= len(marker) {
			cause = marker
		} else {
			cause = cause[:room-len(marker)] + marker
		}
	}
	return cause + notice
}

func discoveryErr(reason string) *DiscoveryError {
	return &DiscoveryError{Reason: reason}
}

func discoveryErrDetail(reason, cause, fix string) *DiscoveryError {
	return &DiscoveryError{Reason: reason, Cause: cause, Fix: fix}
}

// GatewayClientError is official GatewayClientError (ValueError subclass).
type GatewayClientError struct{ Msg string }

func (e *GatewayClientError) Error() string {
	if e == nil {
		return ""
	}
	return e.Msg
}

func clientErr(msg string) error { return &GatewayClientError{Msg: msg} }

// Ensure that TicketUnavailable formatting stays stable.
var _ error = (*TicketUnavailable)(nil)
var _ fmt.Stringer = Result{}
