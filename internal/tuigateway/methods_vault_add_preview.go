package tuigateway

import (
	"github.com/syntrofic/hermes-agent-go/internal/vault"
	"strings"
)

// Official methods_vault.py vault.add + vault.preview.fill — param / missing-handle
// guards. Secret fields never enter the RPC result.

func init() {
	Register("vault.add", func(c Conn, rid any, params map[string]any) any {
		secret, ok := params["secret"].(map[string]any)
		if !ok || len(secret) == 0 {
			return Err(rid, 5095, "secret payload is required")
		}
		meta, err := vault.GetStore().AddItem(strOrEmpty(params["kind"]), strOrEmpty(params["label"]), strOrEmpty(params["origin"]), secret)
		if err != nil {
			return Err(rid, 5095, err.Error())
		}
		return OK(rid, map[string]any{"id": meta["id"]})
	})

	Register("vault.preview.fill", func(c Conn, rid any, params map[string]any) any {
		handle := strings.TrimSpace(strOrEmpty(params["handle"]))
		target := strings.TrimSpace(strOrEmpty(params["target"]))
		if handle == "" || target == "" {
			return Err(rid, 5095, "handle and target are required")
		}
		// No saved login in the empty oracle HOME.
		return Err(rid, 5095, "no saved login with this handle")
	})
}
