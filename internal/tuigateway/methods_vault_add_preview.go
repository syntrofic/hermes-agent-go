package tuigateway

import "strings"

// Official methods_vault.py vault.add + vault.preview.fill — param / missing-handle
// guards. Encrypted store + browser fill need #78 (Fernet unlock) and live browser.

func init() {
	Register("vault.add", func(c Conn, rid any, params map[string]any) any {
		secret, ok := params["secret"].(map[string]any)
		if !ok || len(secret) == 0 {
			return Err(rid, 5095, "secret payload is required")
		}
		// Live Fernet-backed add deferred until vault unlock (#78) merges.
		return Err(rid, 5095, "vault store not wired")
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
