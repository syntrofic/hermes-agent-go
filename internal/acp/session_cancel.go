package acp

// handleCancelNotification is official HermesACPAgent.cancel: a missing
// session is a no-op; an in-memory or restored session records a cancel
// so a later turn (session/prompt, held for the shared registry) can stop.
// Official has no JSON-RPC response (notification).
func (s *stdioServer) handleCancelNotification(req rpcRequest) {
	params, errObj := parseParamsObject(req.Params)
	if errObj != nil {
		return
	}
	sessionID, _, ok := stringField(params, "sessionId")
	if !ok {
		return
	}
	s.mem.cancel(sessionID)
}

func (m *memory) cancel(sessionID string) {
	state, ok := m.getOrRestore(sessionID)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if state.Running && state.CurrentPrompt != "" {
		state.InterruptedPrompt = state.CurrentPrompt
	}
	state.CancelRequested = true
	m.sessions[sessionID] = state
}
