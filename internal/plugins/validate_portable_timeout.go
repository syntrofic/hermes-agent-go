package plugins

import (
	"fmt"
	"math"
)

// platformTimeoutMax matches CPython threading.TIMEOUT_MAX on common 64-bit Unix
// (official agent_plugins._server_timeouts upper bound). No platform wait is started here.
const platformTimeoutMax = 9223372036.0

// validateServerTimeout is official _server_timeouts value gate (declaration typography only).
func validateServerTimeout(serverName string, raw any) error {
	where := fmt.Sprintf("server declaration '%s'", serverName)
	switch v := raw.(type) {
	case bool:
		return fmt.Errorf("%s timeout must be positive seconds within the platform wait limit", where)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || !(v > 0 && v <= platformTimeoutMax) {
			return fmt.Errorf("%s timeout must be positive seconds within the platform wait limit", where)
		}
		return nil
	case int:
		f := float64(v)
		if !(f > 0 && f <= platformTimeoutMax) {
			return fmt.Errorf("%s timeout must be positive seconds within the platform wait limit", where)
		}
		return nil
	case int64:
		f := float64(v)
		if !(f > 0 && f <= platformTimeoutMax) {
			return fmt.Errorf("%s timeout must be positive seconds within the platform wait limit", where)
		}
		return nil
	default:
		return fmt.Errorf("%s timeout must be positive seconds within the platform wait limit", where)
	}
}

// validateSSEReject is official _reject_sse: malformed remote → "invalid remote entry";
// well-formed SSE → "portable sse transport is not supported". No dial.
func validateSSEReject(cfg map[string]any) error {
	for k := range cfg {
		if !remoteFields[k] {
			return fmt.Errorf("invalid remote entry")
		}
	}
	url, ok := cfg["url"].(string)
	if !ok || url == "" {
		return fmt.Errorf("invalid remote entry")
	}
	if !validateHeaders(cfg["headers"]) {
		return fmt.Errorf("invalid remote entry")
	}
	return fmt.Errorf("portable sse transport is not supported")
}
