package acp

import (
	"context"
	"encoding/json"
	"io"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// PromptResponse is official acp.schema.PromptResponse after model_dump
// (by_alias, exclude_none). usage / userMessageId / _meta stay omitted when unset.
type PromptResponse struct {
	StopReason string `json:"stopReason"`
}

type promptParams struct {
	SessionID string        `json:"sessionId"`
	Prompt    []promptBlock `json:"prompt"`
}

type promptBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// promptTurn runs one agent turn. Tests replace it to avoid a live dial while
// still exercising the JSON-RPC envelope; the default path uses agent.RunLoop
// + chat_completions against the resolved provider (mock via scripts/mock_openai.py
// or httptest in tests).
var promptTurn = defaultPromptTurn

func parsePromptParams(raw json.RawMessage) (sessionID, text string, ok bool) {
	if len(raw) == 0 {
		return "", "", false
	}
	var p promptParams
	if json.Unmarshal(raw, &p) != nil {
		return "", "", false
	}
	sid := strings.TrimSpace(p.SessionID)
	if sid == "" {
		return "", "", false
	}
	var b strings.Builder
	for _, block := range p.Prompt {
		if strings.EqualFold(block.Type, "text") || block.Type == "" {
			b.WriteString(block.Text)
		}
	}
	return sid, b.String(), true
}

func (s *stdioServer) handlePrompt(req rpcRequest, w io.Writer) error {
	sid, text, ok := parsePromptParams(req.Params)
	if !ok {
		return writeRPC(w, req.ID, nil, invalidParamsMissing(map[string]any{}, "sessionId"))
	}
	state, found := s.mem.getOrRestore(sid)
	if !found {
		return writeRPC(w, req.ID, PromptResponse{StopReason: "refusal"}, nil)
	}
	userText := strings.TrimSpace(text)
	if userText == "" {
		return writeRPC(w, req.ID, PromptResponse{StopReason: "end_turn"}, nil)
	}

	s.mem.mu.Lock()
	if state.CancelRequested && state.InterruptedPrompt != "" && userText == state.InterruptedPrompt {
		// Official interrupt rewrite path is richer; the cancel flag alone still ends as cancelled.
	}
	state.Running = true
	state.CurrentPrompt = userText
	state.CancelRequested = false
	s.mem.sessions[sid] = state
	s.mem.mu.Unlock()

	final, cancelled, err := promptTurn(context.Background(), &s.mem, sid, userText)

	s.mem.mu.Lock()
	state = s.mem.sessions[sid]
	state.Running = false
	state.CurrentPrompt = ""
	if cancelled || state.CancelRequested {
		state.CancelRequested = false
		s.mem.sessions[sid] = state
		s.mem.mu.Unlock()
		return writeRPC(w, req.ID, PromptResponse{StopReason: "cancelled"}, nil)
	}
	if err == nil && final != "" {
		state.Messages = append(state.Messages,
			store.Message{Role: "user", Content: userText},
			store.Message{Role: "assistant", Content: final},
		)
		state.History = len(state.Messages)
		s.mem.sessions[sid] = state
		s.mem.mu.Unlock()
		_ = writeNotify(w, "session/update", sessionUpdateParams{
			SessionID: sid,
			Update: sessionUpdateEvent{
				SessionUpdate: "agent_message_chunk",
				Content:       textBlock{Type: "text", Text: final},
			},
		})
		return writeRPC(w, req.ID, PromptResponse{StopReason: "end_turn"}, nil)
	}
	s.mem.sessions[sid] = state
	s.mem.mu.Unlock()
	// Official executor error path still returns end_turn.
	return writeRPC(w, req.ID, PromptResponse{StopReason: "end_turn"}, nil)
}

func defaultPromptTurn(ctx context.Context, mem *memory, sessionID, userText string) (final string, cancelled bool, err error) {
	mem.mu.Lock()
	state := mem.sessions[sessionID]
	model := state.Model
	cancel := state.CancelRequested
	mem.mu.Unlock()
	if cancel {
		return "", true, nil
	}
	rt, rerr := provider.Resolve(provider.Input{Model: model})
	if rerr != nil {
		return "", false, rerr
	}
	client := &chatcompletions.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	req := chatcompletions.Request{
		Model:    rt.Model,
		Messages: []chatcompletions.Message{{Role: "user", Content: userText}},
		Stream:   false,
	}
	res, lerr := agent.RunLoop(ctx, agent.LoopOpts{Client: client, Request: req, MaxTurns: 8})
	if lerr != nil {
		return "", false, lerr
	}
	mem.mu.Lock()
	cancelled = mem.sessions[sessionID].CancelRequested
	if model == "" && rt.Model != "" {
		st := mem.sessions[sessionID]
		st.Model = rt.Model
		st.Provider = rt.Provider
		mem.sessions[sessionID] = st
	}
	mem.mu.Unlock()
	return res.Final, cancelled, nil
}
