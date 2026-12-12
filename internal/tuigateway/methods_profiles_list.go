package tuigateway

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/profiledesc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

func hermesHomeDir() string {
	if hh := os.Getenv("HERMES_HOME"); hh != "" {
		return hh
	}
	if dir := os.Getenv("HOME"); dir != "" {
		return filepath.Join(dir, ".hermes")
	}
	return ""
}

func resolveProfileDir(id any, p map[string]any) (string, string, any) {
	name := StrParam(p, "name", "")
	if name == "" {
		return "", "", Err(id, 4063, "name required")
	}
	dir, ok := projectHome(name)
	if ok && name != "default" {
		st, e := os.Lstat(filepath.Dir(dir))
		if e != nil || !st.IsDir() {
			ok = false
		}
	}
	if !ok {
		return name, "", Err(id, 4064, fmt.Sprintf("profile '%s' not found", name))
	}
	return name, dir, nil
}
func profileFile(path string) bool {
	st, e := os.Lstat(path)
	return os.IsNotExist(e) || e == nil && st.Mode().IsRegular()
}

func init() {
	Register("profiles.describe", profilesDescribe)
	Register("profiles.configure", profilesConfigure)
	Register("profiles.get_asset", profileAsset(false))
	Register("profiles.set_asset", profileAsset(true))
}

var avatarPrefix = regexp.MustCompile(`^data:image/(?:png|jpeg|webp);base64,`)

func profileAsset(save bool) Handler {
	return func(c Conn, id any, p map[string]any) any {
		if c.OwnerCapabilities != nil {
			return refused(id, "permission_denied", "")
		}
		asset := strings.ToLower(StrParam(p, "asset", "avatar"))
		if StrParam(p, "name", "") == "" {
			return Err(id, 4063, "name required")
		}
		if asset != "avatar" && save {
			return Err(id, 4066, fmt.Sprintf("unknown asset '%s' (supported: avatar)", asset))
		}
		_, dir, bad := resolveProfileDir(id, p)
		if bad != nil {
			return bad
		}
		if !save {
			if asset != "avatar" {
				return OK(id, map[string]any{"found": false})
			}
			mime, data, e := profiledesc.ReadAvatar(dir)
			if e != nil {
				return Err(id, 5066, e.Error())
			}
			if mime == "" {
				return OK(id, map[string]any{"found": false})
			}
			return OK(id, map[string]any{"found": true, "mime": mime, "size": len(data), "data": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)})
		}
		clear := TruthyDefault(p["clear"], false)
		var data []byte
		if !clear {
			raw := strOrEmpty(p["data"])
			if raw == "" {
				return Err(id, 4067, "data required (data URL or base64)")
			}
			text := avatarPrefix.ReplaceAllString(raw, "")
			var e error
			if strings.ContainsAny(text, "\r\n") {
				return Err(id, 4068, "data is not valid base64")
			}
			data, e = base64.StdEncoding.DecodeString(text)
			if e != nil {
				return Err(id, 4068, "data is not valid base64")
			}
			if len(data) > 2000000 {
				return Err(id, 4069, fmt.Sprintf("asset too large (%d bytes; max 2MB)", len(data)))
			}
			if profiledesc.AvatarExt(data) == "" {
				return Err(id, 4070, "unsupported image format (PNG/JPEG/WebP only)")
			}
		}
		removed, e := profiledesc.SaveAvatar(dir, data)
		if e != nil {
			return Err(id, 5065, e.Error())
		}
		out := map[string]any{"ok": true, "asset": "avatar", "size": len(data)}
		if clear {
			out["removed"] = removed
		}
		return OK(id, out)
	}
}

func profileString(cfg *pyval.Map, path ...string) string {
	if cfg == nil {
		return ""
	}
	raw, _ := config.GetNested(cfg, path)
	s, _ := raw.(string)
	return s
}
func profileSet(list []string) toolsets.Set {
	result := toolsets.Set{}
	for _, name := range list {
		if name = strings.TrimSpace(name); name != "" {
			result[name] = true
		}
	}
	return result
}
func profileToolsets(cfg *pyval.Map) ([]map[string]any, bool) {
	view := toolsets.NewView(cfg)
	raw, _ := config.GetNested(cfg, []string{"platform_toolsets", "cli"})
	pinned, ok := toolsets.ParsePlatformToolsetsValue(raw)
	enabled := profileSet(pinned)
	if !ok {
		enabled = view.PlatformTools(cfg, "cli", false)
	}
	result := []map[string]any{}
	for _, entry := range view.EffectiveConfigurable() {
		k := entry[0]
		if !toolsets.AllowedForPlatform(k, "cli") || slices.Contains(toolsets.Data.DefaultOff, k) && !enabled[k] {
			continue
		}
		result = append(result, map[string]any{"name": k, "label": entry[1], "description": entry[2], "enabled": enabled[k], "tool_count": len(view.Resolve(k))})
	}
	return result, ok
}

func profilesDescribe(c Conn, id any, p map[string]any) any {
	if c.OwnerCapabilities != nil {
		return refused(id, "permission_denied", "")
	}
	name, dir, bad := resolveProfileDir(id, p)
	if bad != nil {
		return bad
	}
	path := filepath.Join(dir, "config.yaml")
	if !profileFile(path) {
		return Err(id, 5063, "unsafe profile configuration")
	}
	cfg, e := config.Load(path)
	if e != nil {
		return Err(id, 5063, e.Error())
	}
	disabled, _ := config.GetNested(cfg, []string{"skills", "disabled"})
	off := toolsets.Set{}
	for _, s := range toolsets.ParseConfigStringList(disabled) {
		off[strings.ToLower(s)] = true
	}
	installed := []map[string]any{}
	for _, skill := range profiledesc.SkillNames(dir) {
		k := filepath.Base(skill)
		installed = append(installed, map[string]any{"name": k, "enabled": !off[strings.ToLower(k)]})
	}
	choices, pinned := profileToolsets(cfg)
	servers := []map[string]any{}
	if entries, ok := cfg.M["mcp_servers"].(*pyval.Map); ok {
		names := slices.Clone(entries.Keys)
		slices.Sort(names)
		for _, k := range names {
			entry, ok := entries.M[k].(*pyval.Map)
			if !ok {
				continue
			}
			transport := "stdio"
			if profileString(entry, "url") != "" {
				transport = profileString(entry, "transport")
				if transport == "" {
					transport = "http"
				}
			}
			enabled := mcp.ParseBoolish(entry.M["enabled"], true) && !mcp.ParseBoolish(entry.M["disabled"], false)
			servers = append(servers, map[string]any{"name": k, "transport": transport, "enabled": enabled})
		}
	}
	soul := ""
	if p := filepath.Join(dir, "SOUL.md"); profileFile(p) {
		if data, e := os.ReadFile(p); e == nil {
			soul = strings.ToValidUTF8(string(data), "�")
		}
	}
	description, _ := profiledesc.ReadInfo(dir)["description"].(string)
	return OK(id, map[string]any{"name": name, "description": description, "soul": soul, "skills": installed, "toolsets": choices, "toolsets_pinned": pinned, "mcp_servers": servers, "model": map[string]string{"provider": profileString(cfg, "model", "provider"), "default": profileString(cfg, "model", "default")}})
}

func profilesConfigure(c Conn, id any, p map[string]any) any {
	if c.OwnerCapabilities != nil {
		return refused(id, "permission_denied", "")
	}
	_, dir, bad := resolveProfileDir(id, p)
	if bad != nil {
		return bad
	}
	applied := map[string]any{}
	if changes, ok := p["ui_meta"].(map[string]any); ok {
		profiledesc.ConfigureUI(dir, changes, p["ui_meta_expected_revisions"], applied)
	}
	if soul, ok := p["soul"].(string); ok {
		applied["soul"] = profiledesc.SaveSoul(dir, soul) == nil
	}
	if d, ok := p["description"].(string); ok {
		applied["description"] = profiledesc.Save(dir, d, false, true) == nil
	}
	out := map[string]any{"applied": applied}
	model, provider := StrParam(p, "model", ""), StrParam(p, "provider", "")
	if model != "" && provider != "" {
		warn := modelpicker.SelectionWarning(provider, model, "")
		if warn != "" && !TruthyDefault(p["confirm_expensive_model"], false) {
			out["confirm_required"], out["confirm_message"] = true, warn
		} else {
			applied["model"] = modelpicker.WriteProfileModel(dir, provider, model, "", "") == nil
		}
	}
	for _, pair := range [][2]string{{"disabled_skills", "skills"}, {"enabled_toolsets", "toolsets"}, {"enabled_mcp_servers", "mcp_servers"}} {
		if values, ok := p[pair[0]].([]any); ok {
			names := profileSet(toolsets.ParseConfigStringList(values))
			applied[pair[1]] = saveProfileSection(dir, pair[1], names)
		}
	}
	out["ok"] = true
	for _, v := range applied {
		if !PyTruthy(v) {
			out["ok"] = false
		}
	}
	return OK(id, out)
}

func saveProfileSection(dir, key string, names toolsets.Set) bool {
	modelpicker.ConfigLock.Lock()
	defer modelpicker.ConfigLock.Unlock()
	path := filepath.Join(dir, "config.yaml")
	if !profileFile(path) || home.Managed(dir) {
		return false
	}
	cfg, e := config.LoadUser(path)
	if e != nil {
		return false
	}
	if cfg == nil {
		cfg = pyval.NewMap()
	}
	edits := []config.KV{}
	switch key {
	case "skills":
		items := []any{}
		for _, s := range names.Sorted() {
			items = append(items, s)
		}
		edits = append(edits, config.KV{Key: "skills.disabled", Value: items})
	case "toolsets":
		if len(names) == 0 {
			edits = append(edits, config.KV{Key: "platform_toolsets.cli", Delete: true})
		} else {
			toolsets.NewView(cfg).SavePlatformTools(cfg, "cli", names)
			v, _ := config.GetNested(cfg, []string{"platform_toolsets", "cli"})
			edits = append(edits, config.KV{Key: "platform_toolsets.cli", Value: v})
			if disabled, ok := config.GetNested(cfg, []string{"agent", "disabled_toolsets"}); ok {
				edits = append(edits, config.KV{Key: "agent.disabled_toolsets", Value: disabled})
			}
		}
	case "mcp_servers":
		entries, _ := cfg.M[key].(*pyval.Map)
		if entries == nil {
			entries = pyval.NewMap()
		}
		src := filepath.Join(hermesHomeDir(), "config.yaml")
		if profileFile(src) {
			if launch, e := config.LoadUser(src); e == nil && launch != nil {
				if catalog, ok := launch.M[key].(*pyval.Map); ok {
					for _, name := range names.Sorted() {
						if server, ok := catalog.M[name].(*pyval.Map); ok && entries.M[name] == nil {
							entries.Set(name, server)
						}
					}
				}
			}
		}
		if len(entries.Keys) == 0 {
			return true
		}
		for k, v := range entries.M {
			if block, ok := v.(*pyval.Map); ok {
				block.Delete("disabled")
				block.Set("enabled", names[k])
			}
		}
		edits = append(edits, config.KV{Key: key, Value: entries})
	}
	for _, edit := range edits {
		if config.IsKeyManaged(edit.Key) {
			return false
		}
	}
	return config.WriteConfigKeys(path, edits...) == nil
}
