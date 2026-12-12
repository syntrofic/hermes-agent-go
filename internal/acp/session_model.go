package acp

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider"
)

// SessionBusyMessage is official RequestError typography when session/set_model
// is called mid-turn.
const SessionBusyMessage = "Session is busy; switch models while the session is idle"

func (s *stdioServer) handleSetModel(req rpcRequest, w io.Writer) error {
	params, errObj := parseParamsObject(req.Params)
	if errObj != nil {
		return writeRPC(w, req.ID, nil, errObj)
	}
	if miss := missingFields(params, "modelId", "sessionId"); len(miss) > 0 {
		return writeRPC(w, req.ID, nil, invalidParamsMissing(params, miss...))
	}
	modelID, _, modelStr := stringField(params, "modelId")
	sessionID, _, sidStr := stringField(params, "sessionId")
	if !modelStr || !sidStr {
		miss := make([]string, 0, 2)
		if !modelStr {
			miss = append(miss, "modelId")
		}
		if !sidStr {
			miss = append(miss, "sessionId")
		}
		return writeRPC(w, req.ID, nil, invalidParamsMissing(params, miss...))
	}
	if errObj := s.mem.setModel(sessionID, modelID); errObj != nil {
		return writeRPC(w, req.ID, nil, errObj)
	}
	return writeRPC(w, req.ID, emptyResult, nil)
}

func (m *memory) setModel(sessionID, modelID string) *rpcError {
	state, ok := m.getOrRestore(sessionID)
	if !ok {
		return nil
	}
	m.mu.Lock()
	if state.Running || state.CommandOp {
		m.mu.Unlock()
		return &rpcError{Code: -32603, Message: SessionBusyMessage, Data: nil}
	}
	state.CommandOp = true
	m.sessions[sessionID] = state
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if s, ok := m.sessions[sessionID]; ok {
			s.CommandOp = false
			m.sessions[sessionID] = s
		}
		m.mu.Unlock()
	}()

	providerID, model, err := resolveSessionModel(modelID, state.Model)
	if err != nil {
		return invalidParamsDetails(err.Error())
	}
	m.mu.Lock()
	state = m.sessions[sessionID]
	state.Model = model
	state.Provider = providerID
	m.sessions[sessionID] = state
	m.mu.Unlock()
	return nil
}

// parseModelInput is official hermes_cli.models.parse_model_input:
// "provider:model" splits once; "custom:name:model" keeps name:model as the
// model side (official parse of custom:second:second-model).
func parseModelInput(raw, implicitProvider string) (explicitProvider, model string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return strings.TrimSpace(implicitProvider), ""
	}
	if i := strings.IndexByte(s, ':'); i > 0 {
		left, right := s[:i], s[i+1:]
		return left, right
	}
	return strings.TrimSpace(implicitProvider), s
}

func resolveSessionModel(raw, current string) (providerID, model string, err error) {
	explicit, modelInput := parseModelInput(raw, "")
	modelInput = strings.TrimSpace(modelInput)
	if modelInput == "" {
		return "", "", fmt.Errorf("Model name cannot be empty.")
	}
	// Official switch_model validates against the live OpenAI-compatible /models
	// listing (probe_api_models). Always keep the configured default and the
	// session's current model (declared/current survive a failed discovery).
	known := map[string]struct{}{}
	if cur := strings.TrimSpace(current); cur != "" {
		known[strings.ToLower(cur)] = struct{}{}
	}
	route, routeErr := provider.Resolve(provider.Input{Requested: explicit})
	if routeErr == nil {
		if m := strings.TrimSpace(route.Model); m != "" {
			known[strings.ToLower(m)] = struct{}{}
		}
		if strings.TrimSpace(route.BaseURL) != "" {
			key := ""
			if provider.HasUsableSecret(route.APIKey) {
				key = route.APIKey
			}
			if live := fetchProviderModels(context.Background(), route.BaseURL, key, route.Headers); live != nil {
				for _, id := range live {
					known[strings.ToLower(strings.TrimSpace(id))] = struct{}{}
				}
			}
		}
	}
	if _, ok := known[strings.ToLower(modelInput)]; !ok {
		return "", "", fmt.Errorf("Model `%s` was not found in this provider's model listing.", modelInput)
	}
	rt, resErr := provider.Resolve(provider.Input{Requested: explicit, Model: modelInput})
	if resErr != nil {
		if provider.ErrorCode(resErr) == provider.CodeUnknown {
			return "", "", resErr
		}
		return "", "", fmt.Errorf("Model `%s` was not found in this provider's model listing.", modelInput)
	}
	p := strings.ToLower(strings.TrimSpace(rt.Provider))
	if p == "" || !provider.HasUsableSecret(rt.APIKey) {
		return "", "", fmt.Errorf("Model `%s` was not found in this provider's model listing.", modelInput)
	}
	return p, rt.Model, nil
}
