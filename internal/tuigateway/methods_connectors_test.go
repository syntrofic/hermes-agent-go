package tuigateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/connectors"
)

func TestConnectorUIPayloadMasksStructSecretsAndDropsAccountLinks(t *testing.T) {
	payload := connectorUIPayload(connectors.ToolsListing{
		Connector: "gmail", ToolkitVersion: "1", ETag: `"v1"`, Source: "network",
		Tools: []connectors.ToolRow{{Slug: "list", Name: "List", Description: "safe", Facet: "read", Hints: []string{}, Categories: []string{}}},
	})
	if _, ok := payload.(map[string]any); !ok {
		t.Fatalf("tools payload = %#v", payload)
	}
	nestedPayload := connectorUIPayload(map[string]any{"token": "TESTONLY-secret", "nested": map[string]any{"password": "TESTONLY-password"}})
	raw, _ := json.Marshal(nestedPayload)
	if string(raw) == "" || containsAll(string(raw), "TESTONLY-secret", "TESTONLY-password") {
		t.Fatalf("connector payload leaked secrets: %s", raw)
	}
	row := connectorUIPayload(struct {
		ConnectURL string `json:"connect_url"`
		Token      string `json:"token"`
	}{ConnectURL: "https://connect.example/safe", Token: "TESTONLY-secret"})
	encoded, _ := json.Marshal(row)
	var decoded map[string]any
	_ = json.Unmarshal(encoded, &decoded)
	if decoded["connect_url"] != "https://connect.example/safe" || decoded["token"] != "[REDACTED]" {
		t.Fatalf("projected connector payload = %#v", decoded)
	}
}

func TestSessionConnectorUpdateReachesEveryAttachedTransport(t *testing.T) {
	conn, first, stop := newRequestConn(t)
	defer stop()
	secondCapture := &requestCapture{}
	second := Conn{Epoch: conn.Epoch}
	stopSecond := second.bindTransport(context.Background(), secondCapture.write)
	defer stopSecond()
	session := liveSessionForTransport(t, conn)
	attachSessionTransport(session, second.transport)
	operation := connectors.NewOperation(session.ProfileHome, session.SessionKey, connectors.Owner{Type: "session", SessionID: session.RuntimeID}, []*connectors.Target{{Name: "gmail", Kind: "connector", Action: "connect", State: "pending"}}, time.Now())
	if _, err := connectors.Open(operation); err != nil {
		t.Fatal(err)
	}
	defer connectors.Close(operation)
	operation.OnChange(connectorUpdateHook(conn, operation))
	if err := operation.Transition("gmail", "initiated", "backend_watcher", map[string]any{"connect_url": "https://connect.example/gmail"}); err != nil {
		t.Fatal(err)
	}
	firstFrame := waitConnectorFrame(t, first, "connection.update")
	secondFrame := waitConnectorFrame(t, secondCapture, "connection.update")
	for _, frame := range []map[string]any{firstFrame, secondFrame} {
		params := frame["params"].(map[string]any)
		payload := params["payload"].(map[string]any)
		if params["session_id"] != session.RuntimeID || payload["owner"].(map[string]any)["session_id"] != session.RuntimeID || payload["to"] != "initiated" {
			t.Fatalf("connection update = %#v", frame)
		}
	}
	emitConnectorRequest(conn, operation)
	request := waitConnectorFrame(t, first, "connection.request")
	secondRequest := waitConnectorFrame(t, secondCapture, "connection.request")
	payload := request["params"].(map[string]any)["payload"].(map[string]any)
	if payload["op_id"] != operation.ID || payload["timeout_seconds"] != float64(600) {
		t.Fatalf("connection request = %#v", request)
	}
	if secondRequest["params"].(map[string]any)["payload"].(map[string]any)["op_id"] != operation.ID {
		t.Fatalf("second connection request = %#v", secondRequest)
	}
	resumed := resumeLivePayload(session, session.RuntimeID)
	if resumed["pending_connection"].(map[string]any)["op_id"] != operation.ID {
		t.Fatalf("resume payload = %#v", resumed)
	}
}

func waitConnectorFrame(t *testing.T, capture *requestCapture, kind string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, frame := range capture.snapshot() {
			params, _ := frame["params"].(map[string]any)
			if params["type"] == kind {
				return frame
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("connector event %s not received: %#v", kind, capture.snapshot())
	return nil
}
