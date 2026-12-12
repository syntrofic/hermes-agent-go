package cli

import (
	"errors"

	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func dashboardSessionEdit(dir string, edit store.GatewayMutation) (map[string]any, error) {
	return gatewayattach.EditSession(dir, edit, func(url string, protocols []string) (map[string]any, error) {
		conn, err := dialSessionGateway(url, protocols, 8<<20)
		if err != nil {
			return nil, err
		}
		defer conn.socket.CloseNow()
		params := map[string]any{"session_id": edit.SessionID, "request_id": edit.RequestID, "operation": edit.Operation, "expected_revision": edit.Revision, "payload": edit.Payload}
		if edit.Generation != nil {
			params["expected_generation"] = *edit.Generation
		}
		result, err := conn.call("session.mutate", params)
		var refusal *sessionRefusal
		if errors.As(err, &refusal) {
			return nil, &store.AuthorityRefusal{Reason: refusal.reason}
		}
		return result, err
	})
}
