package tuigateway

import (
	"errors"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

// Official methods_vault.py vault.add + vault.preview.fill. Secret fields
// never enter an RPC result.
func init() {
	Register("vault.add", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		secret, ok := params["secret"].(map[string]any)
		if !ok || len(secret) == 0 {
			return Err(rid, 5095, "secret payload is required")
		}
		meta, err := vault.StoreFor(profile).AddItem(strOrEmpty(params["kind"]), strOrEmpty(params["label"]), strOrEmpty(params["origin"]), secret)
		if err != nil {
			message := err.Error()
			for _, value := range secret {
				if text, ok := value.(string); ok && text != "" {
					message = strings.ReplaceAll(message, text, "[REDACTED]")
				}
			}
			return Err(rid, 5095, message)
		}
		return OK(rid, map[string]any{"id": meta["id"]})
	})

	Register("vault.preview.fill", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		handle := strings.TrimSpace(strOrEmpty(params["handle"]))
		target := strings.TrimSpace(strOrEmpty(params["target"]))
		if handle == "" || target == "" {
			return Err(rid, 5095, "handle and target are required")
		}
		backend := vault.BackendForHandle(profile, handle)
		if backend == nil {
			return Err(rid, 5095, "no saved login with this handle")
		}
		if c.transport == nil {
			return OK(rid, map[string]any{"success": false, "error_type": "preview_unavailable", "error": tools.VaultPreviewUnavailable})
		}
		meta, err := backend.GetMeta(handle)
		if err != nil || meta == nil || meta["kind"] != "login" {
			if errors.Is(err, vault.ErrUnlockRequired) {
				return OK(rid, map[string]any{"success": false, "error_type": "unlock_required", "error": "Unlock " + backend.DisplayName + " first."})
			}
			return Err(rid, 5095, "no saved login with this handle")
		}
		sid := strOrEmpty(params["session_id"])
		session := &liveSession{RuntimeID: sid, SessionKey: sid, Source: "desktop", ProfileHome: profile}
		bridge := newDesktopBridge(c, session)
		env := tools.Env{HermesHome: profile, TaskID: sid, Desktop: bridge, VaultPrompt: bridge.VaultPrompt}
		return OK(rid, tools.VaultPreviewFill(handle, target, env))
	})
}
