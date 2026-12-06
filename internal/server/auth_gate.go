package server

import (
	"fmt"
	"strings"
)

// ListAuthProviders returns registered dashboard auth provider names.
// Tests may set it; production wires dashboard_auth when that package lands.
var ListAuthProviders func() []string

// ShouldRequireAuth is official web_server_boundary.should_require_auth:
// any non-loopback bind engages the auth gate. Legacy allow_public/--insecure
// is ignored (June 2026 hermes-0day hardening).
func ShouldRequireAuth(host string) bool {
	return !IsLoopbackHost(host)
}

// ErrAuthRequired is returned when a gated bind has no auth provider.
type ErrAuthRequired struct {
	Host    string
	Message string
}

func (e *ErrAuthRequired) Error() string { return e.Message }

// NoAuthProviderMessage is the actionable refusal for a gated bind with no providers
// (subset of official _no_auth_provider_message for non-loopback binds).
func NoAuthProviderMessage(host string) string {
	h := strings.TrimSpace(host)
	return fmt.Sprintf(
		"Cannot bind hermes serve to %s: dashboard authentication is required on non-loopback binds, but no auth provider is configured.\n"+
			"Configure an OAuth or password provider, or bind to 127.0.0.1 and reach it over an SSH tunnel / Tailscale.",
		h,
	)
}

func authProviders() []string {
	if ListAuthProviders != nil {
		return ListAuthProviders()
	}
	return nil
}
