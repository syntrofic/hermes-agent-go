package acp

import (
	"fmt"
	"io"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider"
)

// DetectProvider is official acp_adapter.auth.detect_provider: the active
// runtime provider when resolve_runtime_provider returns a named provider
// with a usable credential. Failures (including a missing model or key)
// map to official's bare except: no provider.
func DetectProvider() string {
	rt, err := provider.Resolve(provider.Input{})
	if err != nil {
		return ""
	}
	p := strings.ToLower(strings.TrimSpace(rt.Provider))
	if p == "" || !provider.HasUsableSecret(rt.APIKey) {
		return ""
	}
	return p
}

// ProviderAuthMethod is official AuthMethodAgent typography when credentials
// resolve (id, name, description only; type/args stay unset).
func ProviderAuthMethod(providerID string) AuthMethod {
	p := strings.ToLower(strings.TrimSpace(providerID))
	return AuthMethod{
		ID:          p,
		Name:        p + " runtime credentials",
		Description: fmt.Sprintf("Authenticate Hermes using the currently configured %s runtime credentials.", p),
	}
}

// Authenticate is official HermesACPAgent.authenticate: true when official
// would return AuthenticateResponse(), false when it would return None.
// Both outcomes are normalize_result'd to {} on the wire.
func Authenticate(methodID string) bool {
	normalized := strings.ToLower(strings.TrimSpace(methodID))
	providerID := DetectProvider()
	if normalized == TerminalSetupMethodID {
		return providerID != ""
	}
	if providerID == "" || normalized != providerID {
		return false
	}
	return true
}

func authMethods() []AuthMethod {
	var methods []AuthMethod
	if p := DetectProvider(); p != "" {
		methods = append(methods, ProviderAuthMethod(p))
	}
	return append(methods, TerminalSetupMethod())
}

func (s *stdioServer) handleAuthenticate(req rpcRequest, w io.Writer) error {
	params, errObj := parseParamsObject(req.Params)
	if errObj != nil {
		return writeRPC(w, req.ID, nil, errObj)
	}
	if miss := missingFields(params, "methodId"); len(miss) > 0 {
		return writeRPC(w, req.ID, nil, invalidParamsMissing(params, miss...))
	}
	methodID, _, isString := stringField(params, "methodId")
	if !isString {
		// Official pydantic rejects a non-string methodId before the handler.
		// Treat as no successful authenticate (handler also returns None for
		// a non-str); the request still needs a string to be valid.
		return writeRPC(w, req.ID, nil, invalidParamsMissing(params, "methodId"))
	}
	_ = Authenticate(methodID)
	return writeRPC(w, req.ID, emptyResult, nil)
}
