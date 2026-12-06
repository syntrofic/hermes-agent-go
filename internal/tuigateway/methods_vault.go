package tuigateway

import (
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

// Official methods_vault.py subset: sources / source.set / lock / unlock / list / remove.
// vault.add + preview.fill need the full Fernet store (follow-up).

func init() {
	Register("vault.sources", func(c Conn, rid any, params map[string]any) any {
		rows := vault.Sources()
		out := make([]any, len(rows))
		for i, r := range rows {
			out[i] = map[string]any{
				"name": r.Name, "display_name": r.DisplayName, "enabled": r.Enabled,
				"needs_unlock": r.NeedsUnlock, "unlocked": r.Unlocked, "installed": r.Installed,
			}
		}
		return OK(rid, map[string]any{"sources": out})
	})

	Register("vault.source.set", func(c Conn, rid any, params map[string]any) any {
		name := strOrEmpty(params["name"])
		if !vault.KnownExternal(name) {
			return Err(rid, 5095, "unknown vault source: "+name)
		}
		enabled := params["enabled"] == true
		if err := vault.SetSourceEnabled(name, enabled); err != nil {
			return Err(rid, 5095, err.Error())
		}
		if !enabled {
			vault.Lock(name)
		}
		return OK(rid, map[string]any{"name": name, "enabled": enabled})
	})

	Register("vault.lock", func(c Conn, rid any, params map[string]any) any {
		name := ""
		if v, ok := params["name"]; ok && v != nil {
			name = strOrEmpty(v)
		}
		vault.Lock(name)
		return OK(rid, map[string]any{"locked": true})
	})

	Register("vault.unlock", func(c Conn, rid any, params map[string]any) any {
		name := strOrEmpty(params["name"])
		password := strOrEmpty(params["password"])
		if !vault.IsEnabled(name) {
			return Err(rid, 5095, name+" is not an enabled password manager")
		}
		if password == "" {
			return Err(rid, 5095, "master password is required")
		}
		return Err(rid, 5095, "vault unlock for "+name+" is not available in this build")
	})

	Register("vault.list", func(c Conn, rid any, params map[string]any) any {
		items, err := vault.GetStore().ListItems()
		if err != nil {
			return Err(rid, 5095, err.Error())
		}
		out := make([]any, 0, len(items))
		for _, it := range items {
			row := map[string]any{}
			for k, v := range it {
				row[k] = v
			}
			row["backend"] = "local"
			out = append(out, row)
		}
		return OK(rid, map[string]any{"items": out})
	})

	Register("vault.remove", func(c Conn, rid any, params map[string]any) any {
		id := strOrEmpty(params["id"])
		if id == "" {
			return Err(rid, 5095, "id is required")
		}
		removed, err := vault.GetStore().RemoveItem(id)
		if err != nil {
			return Err(rid, 5095, err.Error())
		}
		return OK(rid, map[string]any{"removed": removed})
	})
}
