// Package acp implements a subset of the Agent Client Protocol (ACP)
// stdio JSON-RPC surface from upstream hermes-agent v0.23.6
// (agent-client-protocol 0.9.0).
package acp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// ProtocolVersion is official acp.PROTOCOL_VERSION for agent-client-protocol 0.9.0.
const ProtocolVersion = 1

// AgentName is official initialize agentInfo.name.
const AgentName = "hermes-agent"

// TerminalSetupMethodID is official TERMINAL_SETUP_AUTH_METHOD_ID.
const TerminalSetupMethodID = "hermes-setup"

const terminalSetupDescription = "Open Hermes' interactive model/provider setup in a terminal. Use this when Hermes has not been configured on this machine yet."

// Implementation is official acp.schema.Implementation (name + version only when set).
type Implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// PromptCapabilities is official PromptCapabilities with only explicitly set fields.
type PromptCapabilities struct {
	Image bool `json:"image"`
}

// SessionCapabilities is official SessionCapabilities. Empty objects advertise
// fork / list / resume the way official Session*Capabilities() dumps with
// exclude_unset=True.
type SessionCapabilities struct {
	Fork   map[string]any `json:"fork"`
	List   map[string]any `json:"list"`
	Resume map[string]any `json:"resume"`
}

// AgentCapabilities is the official initialize typography subset.
type AgentCapabilities struct {
	LoadSession         bool                `json:"loadSession"`
	PromptCapabilities  PromptCapabilities  `json:"promptCapabilities"`
	SessionCapabilities SessionCapabilities `json:"sessionCapabilities"`
}

// AuthMethod is an official authMethods entry (terminal setup, and later a
// provider method when credentials resolve).
type AuthMethod struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Type        string   `json:"type,omitempty"`
	Args        []string `json:"args,omitempty"`
	Description string   `json:"description,omitempty"`
}

// InitializeResult is official InitializeResponse after model_dump(
// mode="json", by_alias=True, exclude_none=True, exclude_unset=True).
type InitializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
	AgentInfo         Implementation    `json:"agentInfo"`
	AuthMethods       []AuthMethod      `json:"authMethods"`
}

// TerminalSetupMethod is the official always-advertised terminal auth method.
func TerminalSetupMethod() AuthMethod {
	return AuthMethod{
		ID:          TerminalSetupMethodID,
		Name:        "Configure Hermes provider",
		Type:        "terminal",
		Args:        []string{"--setup"},
		Description: terminalSetupDescription,
	}
}

// NewInitializeResult returns official initialize typography. When a runtime
// provider is resolved, official auth_methods lists it first, then the
// always-advertised terminal setup method.
func NewInitializeResult() InitializeResult {
	return InitializeResult{
		ProtocolVersion: ProtocolVersion,
		AgentCapabilities: AgentCapabilities{
			LoadSession:        true,
			PromptCapabilities: PromptCapabilities{Image: true},
			SessionCapabilities: SessionCapabilities{
				Fork:   map[string]any{},
				List:   map[string]any{},
				Resume: map[string]any{},
			},
		},
		AgentInfo: Implementation{
			Name:    AgentName,
			Version: version.Version,
		},
		AuthMethods: authMethods(),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// stdioServer is one hermes acp process: in-memory ACP sessions live only
// for this Serve call (official SessionManager._sessions).
type stdioServer struct {
	mem memory
}

// Serve reads official newline-delimited JSON-RPC 2.0 frames from r and
// writes responses to w until EOF. Stdout must stay reserved for JSON-RPC
// (callers must not log to w).
func Serve(r io.Reader, w io.Writer) error {
	return (&stdioServer{}).Serve(r, w)
}

func (s *stdioServer) Serve(r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	// Official ACP stdio default is much larger; 4MiB is enough for initialize.
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 4*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytesTrimSpace(line)) == 0 {
			continue
		}
		if err := s.handleLine(line, w); err != nil {
			return err
		}
	}
	return sc.Err()
}

func bytesTrimSpace(b []byte) []byte {
	i, j := 0, len(b)
	for i < j && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r') {
		i++
	}
	for j > i && (b[j-1] == ' ' || b[j-1] == '\t' || b[j-1] == '\r') {
		j--
	}
	return b[i:j]
}

func (s *stdioServer) handleLine(line []byte, w io.Writer) error {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return writeRPC(w, json.RawMessage("null"), nil, &rpcError{
			Code:    -32700,
			Message: "Parse error",
			Data:    nil,
		})
	}
	if len(req.ID) == 0 {
		// Official notifications have no id and no response.
		// session/cancel is registered only as a notification in ACP 0.9.0.
		if req.Method == "session/cancel" {
			s.handleCancelNotification(req)
		}
		return nil
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return writeRPC(w, req.ID, nil, &rpcError{
			Code:    -32600,
			Message: "Invalid request",
			Data:    nil,
		})
	}
	if req.Method == "initialize" {
		return writeRPC(w, req.ID, NewInitializeResult(), nil)
	}
	if req.Method == "session/list" {
		cwd, cursor := parseListParams(req.Params)
		return writeRPC(w, req.ID, s.mem.listSessions(cwd, cursor), nil)
	}
	if req.Method == "session/new" {
		return writeRPC(w, req.ID, s.mem.newSession(parseNewParams(req.Params)), nil)
	}
	if req.Method == "session/load" {
		return s.handleLoad(req, w)
	}
	if req.Method == "authenticate" {
		return s.handleAuthenticate(req, w)
	}
	if req.Method == "session/set_mode" {
		return s.handleSetMode(req, w)
	}
	if req.Method == "session/set_model" {
		return s.handleSetModel(req, w)
	}
	if req.Method == "session/prompt" {
		return s.handlePrompt(req, w)
	}
	if req.Method == "session/resume" {
		return s.handleResume(req, w)
	}
	if req.Method == "session/fork" {
		return s.handleFork(req, w)
	}
	// Official unknown methods (including liveness probes ping/health/healthcheck).
	// session/cancel is a notification (handled above when id is missing); a
	// request with an id is method-not-found.
	return writeRPC(w, req.ID, nil, &rpcError{
		Code:    -32601,
		Message: "Method not found",
		Data:    map[string]string{"method": req.Method},
	})
}

func (s *stdioServer) handleLoad(req rpcRequest, w io.Writer) error {
	sid, cwd := parseLoadParams(req.Params)
	result, updates, ok := s.mem.loadSession(sid, cwd)
	if !ok {
		// Official load_session returns None; agent-client-protocol 0.9.0
		// normalizes that to an empty success object, not -32002 / -32601.
		return writeRPC(w, req.ID, map[string]any{}, nil)
	}
	for _, u := range updates {
		if err := writeNotify(w, "session/update", sessionUpdateParams{SessionID: sid, Update: u}); err != nil {
			return err
		}
	}
	return writeRPC(w, req.ID, result, nil)
}

func writeNotify(w io.Writer, method string, params any) error {
	payload := struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{JSONRPC: "2.0", Method: method, Params: params}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func writeRPC(w io.Writer, id json.RawMessage, result any, errObj *rpcError) error {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: id}
	if errObj != nil {
		resp.Error = errObj
	} else {
		resp.Result = result
	}
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}
