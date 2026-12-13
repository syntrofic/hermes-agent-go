package tuigateway

import (
	"testing"
	"time"
)

func TestDesktopComputerApprovalContractAndChoices(t *testing.T) {
	for _, tc := range []struct {
		name     string
		choice   string
		answered bool
		approved bool
		nested   bool
	}{
		{name: "once", choice: "once", answered: true, approved: true},
		{name: "session", choice: "session", answered: true, approved: true},
		{name: "always", choice: "always", answered: true, approved: true},
		{name: "deny", choice: "deny", answered: true, approved: false},
		{name: "nested accept", choice: "accept", answered: true, approved: true, nested: true},
		{name: "unknown", choice: "later", answered: false, approved: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, capture, stop := newRequestConn(t)
			defer stop()
			session := liveSessionForTransport(t, conn)
			conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
			bridge := newDesktopBridge(conn, session)
			type answer struct {
				choice   string
				answered bool
			}
			done := make(chan answer, 1)
			go func() {
				choice, answered := bridge.ComputerApproval("cua:click:foreground", "Click Submit", "Allow computer_use to perform `click`?")
				done <- answer{choice, answered}
			}()
			frame := capture.waitFrame(t, "approval")
			params := frame["params"].(map[string]any)
			if params["session_id"] != session.RuntimeID || params["command"] != "Click Submit" ||
				params["description"] != "Allow computer_use to perform `click`?" || params["pattern_key"] != "cua:click:foreground" ||
				params["surface"] != "computer-use" || params["allow_session"] != true || params["allow_permanent"] != true {
				t.Fatalf("approval contract: %#v", params)
			}
			keys, ok := params["pattern_keys"].([]string)
			if !ok || len(keys) != 1 || keys[0] != "cua:click:foreground" {
				t.Fatalf("pattern keys: %#v", params["pattern_keys"])
			}
			value := any(tc.choice)
			if tc.nested {
				value = map[string]any{"choice": tc.choice}
			}
			ResolveResponseFrame(frame["id"].(string), map[string]any{"value": value}, nil, conn.transport)
			select {
			case got := <-done:
				if got.answered != tc.answered || (got.choice != "" && got.choice != "deny") != tc.approved {
					t.Fatalf("decision = %#v", got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("approval did not resolve")
			}
		})
	}
}

func TestDesktopComputerApprovalUnansweredIsNotDenied(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	bridge := newDesktopBridge(conn, session)
	type decision struct {
		choice   string
		answered bool
	}
	done := make(chan decision, 1)
	go func() {
		choice, answered := bridge.ComputerApproval("cua:type:background", "Type text", "Allow computer_use to perform `type`?")
		done <- decision{choice, answered}
	}()
	frame := capture.waitFrame(t, "approval")
	if count := CancelServerRequests(session.RuntimeID, "approval", "interrupted"); count != 1 {
		t.Fatalf("cancelled %d requests", count)
	}
	select {
	case got := <-done:
		if got.choice != "" || got.answered {
			t.Fatalf("unanswered decision = %#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled approval did not resolve")
	}
	if ResolveResponseFrame(frame["id"].(string), map[string]any{"choice": "once"}, nil, conn.transport) {
		t.Fatal("late approval was accepted")
	}
}

func TestDesktopComputerApprovalWithoutRendererFailsClosed(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	bridge := newDesktopBridge(conn, session)
	if choice, answered := bridge.ComputerApproval("cua:click:background", "Click", "Click"); answered || choice != "" {
		t.Fatalf("missing renderer decision = %q %v", choice, answered)
	}
	if len(capture.snapshot()) != 0 {
		t.Fatalf("unadvertised approval was sent: %#v", capture.snapshot())
	}
	if choice, answered := bridge.ComputerApproval("", "Click", "Click"); answered || choice != "" {
		t.Fatalf("empty pattern decision = %q %v", choice, answered)
	}
}

func TestDesktopVaultApprovalRemainsOneShot(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	bridge := newDesktopBridge(conn, session)
	done := make(chan [2]bool, 1)
	go func() {
		answered, approved := bridge.VaultApproval("Fill card", "Approve this payment")
		done <- [2]bool{answered, approved}
	}()
	frame := capture.waitFrame(t, "approval")
	params := frame["params"].(map[string]any)
	if params["pattern_key"] != "mcp_elicitation" || params["surface"] != "vault-payment" ||
		params["allow_session"] != false || params["allow_permanent"] != false {
		t.Fatalf("vault approval changed: %#v", params)
	}
	ResolveResponseFrame(frame["id"].(string), map[string]any{"choice": "once"}, nil, conn.transport)
	if got := <-done; got != [2]bool{true, true} {
		t.Fatalf("vault decision = %#v", got)
	}
}
