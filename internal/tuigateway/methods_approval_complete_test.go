package tuigateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
)

func TestOracleTUIApprovalComplete(t *testing.T) {
	replayOracleTUISuite(t, "tui_approval_complete", nil)
}

func rpcResult(t *testing.T, response any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Error != nil {
		t.Fatalf("rpc error: %#v", frame.Error)
	}
	return frame.Result
}

func TestApprovalRPCPendingReceiptAndResponse(t *testing.T) {
	conn, _, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	entry := approvals.Enqueue(session.ProfileHome, session.SessionKey, approvals.Request{
		RequestID: "approval-rpc", Command: "sudo id", PatternKey: "sudo",
		AllowSession: true, AllowPermanent: true,
	})
	t.Cleanup(func() { approvals.ReleaseSession(session.ProfileHome, session.SessionKey) })
	pendingLine, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "approval.pending",
		"params": map[string]any{"session_id": session.RuntimeID},
	})
	pending := rpcResult(t, conn.HandleLine(string(pendingLine)))
	items, ok := pending["approvals"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("pending = %#v", pending)
	}
	item := items[0].(map[string]any)
	if item["request_id"] != "approval-rpc" || len(item["choices"].([]any)) != 4 {
		t.Fatalf("pending card = %#v", item)
	}
	receivedLine, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "approval.received",
		"params": map[string]any{"session_id": session.RuntimeID, "request_id": "approval-rpc"},
	})
	if got := rpcResult(t, conn.HandleLine(string(receivedLine))); got["acknowledged"] != true {
		t.Fatalf("received = %#v", got)
	}
	respondLine, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "approval.respond",
		"params": map[string]any{
			"session_id": "stale-runtime", "request_id": "approval-rpc", "choice": "deny", "reason": "not now",
		},
	})
	if got := rpcResult(t, conn.HandleLine(string(respondLine))); got["resolved"] != float64(1) {
		t.Fatalf("respond = %#v", got)
	}
	if decision, err := entry.Wait(nil, time.Second); err != nil || decision.Choice != "deny" || decision.Reason != "not now" {
		t.Fatalf("decision = %#v, %v", decision, err)
	}
}

func TestApprovalRPCUnansweredIsNotDeny(t *testing.T) {
	conn, _, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	entry := approvals.Enqueue(session.ProfileHome, session.SessionKey, approvals.Request{
		RequestID: "approval-timeout", Command: "sudo id", PatternKey: "sudo",
	})
	t.Cleanup(func() { approvals.ReleaseSession(session.ProfileHome, session.SessionKey) })
	if n := approvals.Withdraw(session.ProfileHome, session.SessionKey, "approval-timeout"); n != 1 {
		t.Fatalf("withdrawn = %d", n)
	}
	decision, err := entry.Wait(nil, time.Second)
	if err != nil || decision.Answered || decision.Choice != "" {
		t.Fatalf("withdrawal = %#v, %v", decision, err)
	}
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "approval.respond",
		"params": map[string]any{"session_id": session.RuntimeID, "request_id": "approval-timeout", "choice": "once"},
	})
	response := conn.HandleLine(string(raw)).(rpcResponse)
	if response.Error != nil || response.Result.(map[string]any)["resolved"] != 0 {
		t.Fatalf("late response = %#v", response)
	}
}

func TestOwnerApprovalResponseIsGenerationFenced(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HERMES_HOME", profile)
	t.Setenv("HOME", profile)
	authority, err := NewAuthority(t.Context(), profile, "approval-owner")
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	conn := Conn{Authority: authority, peer: &ownerPeer{}}
	key := ownerRPC(t, conn, "session.create", ownerParams{"request_id": "create", "source": "gui"}, "")["session_id"].(string)
	// Model an active execution generation. The approval queue itself is
	// independent of the agent turn and can be exercised without a provider.
	authority.mu.Lock()
	authority.sessions[key].generation = 1
	authority.mu.Unlock()
	entry := approvals.Enqueue(profile, key, approvals.Request{
		RequestID: "owner-prompt", Command: "sudo id", PatternKey: "sudo",
	})
	t.Cleanup(func() { approvals.ReleaseSession(profile, key) })
	params := ownerParams{"session_id": key, "prompt_id": "owner-prompt", "choice": "once", "execution_generation": 0}
	ownerRPC(t, conn, "approval.respond", params, "stale_execution")
	params["execution_generation"] = 1
	response := ownerRPC(t, conn, "approval.respond", params, "")
	if response["status"] != "resolved" {
		t.Fatalf("response = %#v", response)
	}
	if response = ownerRPC(t, conn, "approval.respond", params, ""); response["status"] != "already_resolved" {
		t.Fatalf("replay = %#v", response)
	}
	decision, err := entry.Wait(nil, time.Second)
	if err != nil || !decision.Answered || decision.Choice != "once" {
		t.Fatalf("decision = %#v, %v", decision, err)
	}
}
