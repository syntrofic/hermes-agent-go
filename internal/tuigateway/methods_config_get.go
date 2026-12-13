package tuigateway

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/personality"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// config.get resolves each getter against the request profile. Secrets returned
// by the full getter are structurally masked before they reach the transport.

const defaultIndicatorStyle = "kaomoji"

var (
	indicatorStyles   = map[string]struct{}{"ascii": {}, "emoji": {}, "kaomoji": {}, "unicode": {}}
	detailModes       = map[string]struct{}{"collapsed": {}, "expanded": {}}
	thinkingModes     = map[string]struct{}{"collapsed": {}, "truncated": {}, "full": {}}
	themeModes        = map[string]struct{}{"auto": {}, "light": {}, "dark": {}}
	statusbarModes    = map[string]struct{}{"top": {}, "bottom": {}, "off": {}}
	busyModes         = map[string]struct{}{"queue": {}, "steer": {}, "interrupt": {}}
	approvalModes     = map[string]struct{}{"manual": {}, "smart": {}, "off": {}}
	toolProgressModes = map[string]struct{}{"off": {}, "new": {}, "all": {}, "verbose": {}}
	mouseAliases      = map[string]string{
		"0": "off", "1": "all", "all": "all", "any": "all", "button": "buttons", "buttons": "buttons",
		"click": "buttons", "false": "off", "full": "all", "no": "off", "off": "off", "on": "all",
		"scroll": "wheel", "true": "all", "wheel": "wheel", "yes": "all",
	}
)

func init() {
	Register("config.get", func(c Conn, rid any, params map[string]any) any {
		if bad := RejectExtra(rid, "config.get", params, "profile", "key", "cwd", "session_id"); bad != nil {
			return bad
		}
		key, ok := params["key"].(string)
		if !ok {
			return InvalidParams(rid, "config.get", "key", "Input should be a valid string")
		}
		profile, cfg, err := configForRPCProfile(c, params["profile"])
		if err != nil {
			return Err(rid, 4064, err.Error())
		}
		display := mapSection(cfg, "display")
		agent := mapSection(cfg, "agent")

		switch key {
		case "provider":
			model, provider := configModel(cfg)
			return OK(rid, map[string]any{"model": model, "provider": provider, "providers": availableConfigProviders(profile)})
		case "profile":
			return OK(rid, map[string]any{"home": profile, "display": displayProfileHome(profile)})
		case "project":
			cwd := strings.TrimSpace(strOrEmpty(params["cwd"]))
			if cwd == "" {
				cwd = configTerminalCWD(cfg)
			}
			if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
				cwd, _ = os.Getwd()
			}
			return OK(rid, map[string]any{"cwd": cwd, "branch": gitprobe.Branch(cwd)})
		case "full":
			return OK(rid, map[string]any{"config": config.RedactValue(cfg, 0)})
		case "mtime":
			return OK(rid, configMTime(cfg, profile))
		case "skin":
			return OK(rid, map[string]any{"value": displayStr(display, "skin", "default")})
		case "indicator":
			return OK(rid, map[string]any{"value": displayWord(display, "tui_status_indicator", defaultIndicatorStyle, indicatorStyles)})
		case "personality":
			return OK(rid, map[string]any{"value": personalityWord(cfg)})
		case "reasoning":
			if session := findLive(strOrEmpty(params["session_id"])); session != nil {
				if reasoning, ok := session.options["reasoning"].(map[string]any); ok {
					if asBool(reasoning["enabled"], true) {
						if value := strings.TrimSpace(strOrEmpty(reasoning["effort"])); value != "" {
							return OK(rid, map[string]any{"value": value, "display": displayBoolWord(display, "show_reasoning")})
						}
					} else {
						return OK(rid, map[string]any{"value": "none", "display": displayBoolWord(display, "show_reasoning")})
					}
				}
			}
			effort := "medium"
			if raw, ok := agent["reasoning_effort"]; ok && raw != nil {
				switch v := raw.(type) {
				case bool:
					if !v {
						effort = "none"
					}
				case string:
					if strings.TrimSpace(v) != "" {
						effort = strings.TrimSpace(v)
					}
				case map[string]any:
					if !asBool(v["enabled"], true) {
						effort = "none"
					} else if value := strings.TrimSpace(strOrEmpty(v["effort"])); value != "" {
						effort = value
					}
				case *pyval.Map:
					if !asBool(v.M["enabled"], true) {
						effort = "none"
					} else if value := strings.TrimSpace(strOrEmpty(v.M["effort"])); value != "" {
						effort = value
					}
				}
			}
			show := true
			if v, ok := display["show_reasoning"]; ok {
				show = asBool(v, true)
			}
			disp := "show"
			if !show {
				disp = "hide"
			}
			return OK(rid, map[string]any{"value": effort, "display": disp})
		case "fast":
			tierValue := agent["service_tier"]
			if session := findLive(strOrEmpty(params["session_id"])); session != nil {
				if value := strings.TrimSpace(strOrEmpty(session.options["service_tier"])); value != "" {
					tierValue = value
				}
			}
			tier := strings.ToLower(strings.TrimSpace(strOrEmpty(tierValue)))
			switch tier {
			case "priority", "fast":
				return OK(rid, map[string]any{"value": "fast"})
			case "ultrafast", "ultra_fast":
				return OK(rid, map[string]any{"value": "ultrafast"})
			default:
				return OK(rid, map[string]any{"value": "normal"})
			}
		case "daybreak":
			return OK(rid, map[string]any{"value": asBool(agent["daybreak"], false)})
		case "busy":
			raw := strings.ToLower(strings.TrimSpace(displayStr(display, "busy_input_mode", "")))
			if _, ok := busyModes[raw]; !ok {
				raw = "interrupt"
			}
			return OK(rid, map[string]any{"value": raw})
		case "approval_mode", "approvals.mode":
			mode := "smart"
			if approvals := mapSection(cfg, "approvals"); approvals != nil {
				if m, ok := approvals["mode"].(string); ok && strings.TrimSpace(m) != "" {
					mode = strings.ToLower(strings.TrimSpace(m))
				}
			}
			if _, ok := approvalModes[mode]; !ok {
				mode = "manual"
			}
			return OK(rid, map[string]any{"value": mode})
		case "details_mode":
			return OK(rid, map[string]any{"value": displayWord(display, "details_mode", "collapsed", detailModes)})
		case "thinking_mode":
			raw := displayWord(display, "thinking_mode", "", thinkingModes)
			if raw == "" {
				if displayWord(display, "details_mode", "collapsed", detailModes) == "expanded" {
					raw = "full"
				} else {
					raw = "collapsed"
				}
			}
			return OK(rid, map[string]any{"value": raw})
		case "density":
			v := "off"
			if asBool(display["tui_compact"], false) {
				v = "on"
			}
			return OK(rid, map[string]any{"value": v})
		case "theme":
			return OK(rid, map[string]any{"value": displayWord(display, "tui_theme", "auto", themeModes)})
		case "statusbar":
			return OK(rid, map[string]any{"value": coerceStatusbar(display["tui_statusbar"])})
		case "focus":
			v := "off"
			if asBool(display["focus_view"], false) {
				v = "on"
			}
			return OK(rid, map[string]any{"value": v, "tool_progress": loadToolProgress(display)})
		case "mouse":
			return OK(rid, map[string]any{"value": displayMouseTracking(display)})
		case "prompt":
			prompt := ""
			if p, ok := cfg.Get("custom_prompt"); ok {
				if s, ok := p.(string); ok {
					prompt = s
				}
			}
			return OK(rid, map[string]any{"prompt": prompt})
		default:
			return Err(rid, 4002, "unknown config key: "+key)
		}
	})
}

func loadTUIConfig() *pyval.Map {
	cfg, err := config.Load(filepath.Join(hermesHomeDir(), "config.yaml"))
	if err != nil || cfg == nil {
		return config.Defaults()
	}
	return cfg
}

func configForRPCProfile(c Conn, raw any) (string, *pyval.Map, error) {
	profile := strings.TrimSpace(strOrEmpty(raw))
	if c.Authority != nil {
		if profile != "" && profile != "default" && profile != c.Authority.Profile {
			return "", nil, fmt.Errorf("profile mismatch")
		}
		profile = c.Authority.Profile
	} else {
		dir, ok := projectHome(profile)
		if !ok {
			return "", nil, fmt.Errorf("Profile '%s' does not exist.", profile)
		}
		profile = dir
	}
	cfg, err := config.LoadForProfileEdit(filepath.Join(profile, "config.yaml"))
	if err != nil {
		return "", nil, err
	}
	return profile, cfg, nil
}

func displayProfileHome(profile string) string {
	if user, err := os.UserHomeDir(); err == nil && user != "" && strings.HasPrefix(profile, strings.TrimRight(user, "/")+"/") {
		return "~/" + strings.TrimPrefix(profile, strings.TrimRight(user, "/")+"/")
	}
	return profile
}

func configModel(cfg *pyval.Map) (string, string) {
	model := ""
	provider := "unknown"
	if m, ok := cfg.M["model"].(*pyval.Map); ok {
		model = strings.TrimSpace(strOrEmpty(m.M["default"]))
		p := strings.TrimSpace(strOrEmpty(m.M["provider"]))
		if p != "" {
			provider = modelpickerProvider(p)
		}
	} else {
		model = strings.TrimSpace(strOrEmpty(cfg.M["model"]))
	}
	if model == "" {
		model = preferredSilentDefaultModel
	}
	return model, provider
}

func modelpickerProvider(name string) string {
	return provider.NormalizeProvider(name)
}

func availableConfigProviders(profile string) []any {
	inventory, err := modelpicker.Load(profile, modelpicker.Options{IncludeUnconfigured: true, ExplicitOnly: false})
	if err != nil {
		return []any{}
	}
	payload := inventory.Payload(modelpicker.Options{IncludeUnconfigured: true})
	rows, _ := payload["providers"].([]map[string]any)
	out := make([]any, 0, len(rows)+1)
	seenCustom := false
	for _, row := range rows {
		id := strOrEmpty(row["slug"])
		aliases := rowAliases(row["aliases"])
		if aliases == nil {
			aliases = provider.AliasesFor(id)
		}
		out = append(out, map[string]any{"id": id, "label": strOrEmpty(row["name"]), "aliases": aliases, "authenticated": asBool(row["authenticated"], false)})
		seenCustom = seenCustom || id == "custom"
	}
	if !seenCustom {
		out = append(out, map[string]any{"id": "custom", "label": "Custom", "aliases": provider.AliasesFor("custom"), "authenticated": false})
	}
	return out
}

func rowAliases(value any) []string {
	switch values := value.(type) {
	case []string:
		return slices.Clone(values)
	case []any:
		out := []string{}
		for _, raw := range values {
			if text, ok := raw.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func personalityWord(cfg *pyval.Map) string {
	if name := personality.ActiveName(cfg); name != "" {
		return name
	}
	return "none"
}

func configTerminalCWD(cfg *pyval.Map) string {
	if terminal, ok := cfg.M["terminal"].(*pyval.Map); ok {
		if cwd := strings.TrimSpace(strOrEmpty(terminal.M["cwd"])); cwd != "" {
			return cwd
		}
	}
	return ""
}

func configMTime(cfg *pyval.Map, profile string) map[string]any {
	info, err := os.Stat(filepath.Join(profile, "config.yaml"))
	if err != nil {
		source := map[string]any{}
		for _, key := range []string{"mcp", "mcp_servers", "tools"} {
			source[key] = cfg.M[key]
		}
		raw, _ := json.Marshal(source)
		sum := sha1.Sum(raw)
		return map[string]any{"mtime": 0, "mcp_rev": hex.EncodeToString(sum[:])[:12]}
	}
	source := map[string]any{}
	for _, key := range []string{"mcp", "mcp_servers", "tools"} {
		source[key] = cfg.M[key]
	}
	raw, _ := json.Marshal(source)
	sum := sha1.Sum(raw)
	return map[string]any{"mtime": float64(info.ModTime().UnixNano()) / 1e9, "mcp_rev": hex.EncodeToString(sum[:])[:12]}
}

func mapSection(cfg *pyval.Map, key string) map[string]any {
	if cfg == nil {
		return map[string]any{}
	}
	v, ok := cfg.Get(key)
	if !ok {
		return map[string]any{}
	}
	m, ok := v.(*pyval.Map)
	if !ok || m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m.Keys))
	for _, k := range m.Keys {
		out[k] = m.M[k]
	}
	return out
}

func displayStr(display map[string]any, key, fallback string) string {
	if s, ok := display[key].(string); ok && s != "" {
		return s
	}
	return fallback
}

func displayWord(display map[string]any, key, fallback string, allowed map[string]struct{}) string {
	raw := strings.ToLower(strings.TrimSpace(displayStr(display, key, fallback)))
	if raw == "" {
		return fallback
	}
	if _, ok := allowed[raw]; ok {
		return raw
	}
	return fallback
}

func coerceStatusbar(raw any) string {
	if raw == false {
		return "off"
	}
	s, ok := raw.(string)
	if !ok {
		return "top"
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if _, ok := statusbarModes[s]; ok {
		return s
	}
	return "top"
}

func displayMouseTracking(display map[string]any) string {
	if display == nil {
		return "all"
	}
	var raw any
	if _, ok := display["mouse_tracking"]; ok {
		raw = display["mouse_tracking"]
	} else if _, ok := display["tui_mouse"]; ok {
		raw = display["tui_mouse"]
	} else {
		raw = true
	}
	if s, ok := raw.(string); ok {
		if v, ok := mouseAliases[strings.ToLower(strings.TrimSpace(s))]; ok {
			return v
		}
		return "all"
	}
	if raw == false || raw == 0 || raw == int64(0) || raw == float64(0) {
		return "off"
	}
	return "all"
}

func loadToolProgress(display map[string]any) string {
	if env := strings.ToLower(strings.TrimSpace(os.Getenv("HERMES_TUI_TOOL_PROGRESS"))); env != "" {
		if _, ok := toolProgressModes[env]; ok {
			return env
		}
	}
	raw, ok := display["tool_progress"]
	if !ok || raw == nil {
		return "all"
	}
	if b, ok := raw.(bool); ok {
		if b {
			return "all"
		}
		return "off"
	}
	mode := strings.ToLower(strings.TrimSpace(strOrEmpty(raw)))
	if mode == "" {
		mode = "all"
	}
	if _, ok := toolProgressModes[mode]; ok {
		return mode
	}
	return "all"
}

func asBool(v any, fallback bool) bool {
	if v == nil {
		return fallback
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		if s == "true" || s == "yes" || s == "1" || s == "on" {
			return true
		}
		if s == "false" || s == "no" || s == "0" || s == "off" {
			return false
		}
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return fallback
}

func displayBoolWord(display map[string]any, key string) string {
	if asBool(display[key], true) {
		return "show"
	}
	return "hide"
}
