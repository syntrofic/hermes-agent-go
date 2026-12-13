package tuigateway

import (
	"errors"
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

// gatewayVaultProfile follows explicit-profile, live-session, launch-profile
// precedence for the official profile-scoped vault RPCs.
func gatewayVaultProfile(c Conn, params map[string]any) (string, error) {
	if c.Authority != nil {
		requested := strings.TrimSpace(strOrEmpty(params["profile"]))
		if requested != "" && requested != "default" && requested != c.Authority.Profile {
			return "", errors.New("profile mismatch")
		}
		return c.Authority.Profile, nil
	}
	sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
	liveMu.Lock()
	session := liveByRuntime[sid]
	if session == nil {
		session = liveByKey[sid]
	}
	var dir string
	if session != nil {
		dir = session.ProfileHome
	}
	liveMu.Unlock()
	if requested := strings.TrimSpace(strOrEmpty(params["profile"])); requested != "" {
		resolved, err := home.ResolveProfileEnv(requested)
		if err != nil {
			return "", err
		}
		return resolved, nil
	}
	if dir != "" {
		return dir, nil
	}
	return home.Dir(), nil
}

func vaultRPCProfileError(rid any, err error) any {
	if err != nil && err.Error() == "profile mismatch" {
		return refused(rid, "profile_mismatch", "profile")
	}
	return Err(rid, 4064, err.Error())
}

func init() {
	Register("vault.sources", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		rows := vault.SourcesFor(profile)
		out := make([]any, len(rows))
		for i, row := range rows {
			out[i] = map[string]any{
				"name": row.Name, "display_name": row.DisplayName, "enabled": row.Enabled,
				"needs_unlock": row.NeedsUnlock, "unlocked": row.Unlocked, "installed": row.Installed,
			}
		}
		return OK(rid, map[string]any{"sources": out})
	})

	Register("vault.source.set", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		name := strOrEmpty(params["name"])
		if !vault.KnownExternal(name) {
			return Err(rid, 5095, "unknown vault source: "+name)
		}
		enabled := params["enabled"] == true
		if err := vault.SetSourceEnabledFor(profile, name, enabled); err != nil {
			return Err(rid, 5095, err.Error())
		}
		if !enabled {
			vault.LockProfile(profile, name)
		}
		return OK(rid, map[string]any{"name": name, "enabled": enabled})
	})

	Register("vault.lock", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		name := ""
		if value := params["name"]; value != nil {
			name = strOrEmpty(value)
		}
		vault.LockProfile(profile, name)
		return OK(rid, map[string]any{"locked": true})
	})

	Register("vault.unlock", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		name := strOrEmpty(params["name"])
		password := strOrEmpty(params["password"])
		if !vault.KnownExternal(name) || !vault.IsProfileEnabled(profile, name) {
			return Err(rid, 5095, name+" is not an enabled password manager")
		}
		if password == "" {
			return Err(rid, 5095, "master password is required")
		}
		defer clear([]byte(password))
		manager := vault.NewLoginBackend(profile, name)
		if err := manager.UnlockSession(password, strOrEmpty(params["session_id"])); err != nil {
			return Err(rid, 5095, strings.ReplaceAll(err.Error(), password, "[REDACTED]"))
		}
		return OK(rid, map[string]any{"name": name, "unlocked": true})
	})

	Register("vault.list", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		items, err := vault.StoreFor(profile).ListItems()
		if err != nil {
			return Err(rid, 5095, err.Error())
		}
		out := make([]any, 0, len(items))
		for _, item := range items {
			row := make(map[string]any, len(item)+1)
			for key, value := range item {
				row[key] = value
			}
			row["backend"] = "local"
			out = append(out, row)
		}
		for _, backend := range vault.EnabledLoginBackends(profile) {
			if !backend.IsUnlocked() {
				continue
			}
			metas, err := backend.ListItems()
			if err != nil {
				return Err(rid, 5095, fmt.Sprintf("%s: %v", backend.Name, err))
			}
			for _, item := range metas {
				row := make(map[string]any, len(item)+1)
				for key, value := range item {
					row[key] = value
				}
				row["backend"] = backend.Name
				out = append(out, row)
			}
		}
		return OK(rid, map[string]any{"items": out})
	})

	Register("vault.remove", func(c Conn, rid any, params map[string]any) any {
		profile, err := gatewayVaultProfile(c, params)
		if err != nil {
			return vaultRPCProfileError(rid, err)
		}
		id := strOrEmpty(params["id"])
		if id == "" {
			return Err(rid, 5095, "id is required")
		}
		removed, err := vault.StoreFor(profile).RemoveItem(id)
		if err != nil {
			return Err(rid, 5095, err.Error())
		}
		return OK(rid, map[string]any{"removed": removed})
	})
}
