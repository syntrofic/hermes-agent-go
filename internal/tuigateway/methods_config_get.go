package tuigateway

import (
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official methods_config.py config.get — display / agent getters used by the TUI.
// Unknown key → 4002. Live provider/project/mtime/profile follow-ups.

const defaultIndicatorStyle = "kaomoji"

var (
	indicatorStyles = map[string]struct{}{"ascii": {}, "emoji": {}, "kaomoji": {}, "unicode": {}}
	detailModes     = map[string]struct{}{"collapsed": {}, "expanded": {}}
	thinkingModes   = map[string]struct{}{"collapsed": {}, "truncated": {}, "full": {}}
	themeModes      = map[string]struct{}{"auto": {}, "light": {}, "dark": {}}
	statusbarModes  = map[string]struct{}{"top": {}, "bottom": {}, "off": {}}
	busyModes       = map[string]struct{}{"queue": {}, "steer": {}, "interrupt": {}}
	approvalModes   = map[string]struct{}{"manual": {}, "smart": {}, "off": {}}
	toolProgressModes = map[string]struct{}{"off": {}, "new": {}, "all": {}, "verbose": {}}
	mouseAliases    = map[string]string{
		"0": "off", "1": "all", "all": "all", "any": "all", "button": "buttons", "buttons": "buttons",
		"click": "buttons", "false": "off", "full": "all", "no": "off", "off": "off", "on": "all",
		"scroll": "wheel", "true": "all", "wheel": "wheel", "yes": "all",
	}
)

func init() {
	Register("config.get", func(c Conn, rid any, params map[string]any) any {
		key := strOrEmpty(params["key"])
		cfg := loadTUIConfig()
		display := mapSection(cfg, "display")
		agent := mapSection(cfg, "agent")

		switch key {
		case "skin":
			return OK(rid, map[string]any{"value": displayStr(display, "skin", "default")})
		case "indicator":
			return OK(rid, map[string]any{"value": displayWord(display, "tui_status_indicator", defaultIndicatorStyle, indicatorStyles)})
		case "personality":
			return OK(rid, map[string]any{"value": "none"})
		case "reasoning":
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
			return OK(rid, map[string]any{"value": "normal"})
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
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return config.Defaults()
	}
	return cfg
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
