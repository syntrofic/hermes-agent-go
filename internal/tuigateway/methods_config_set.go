package tuigateway

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Official methods_config_set.py config.set — word/toggle display setters +
// sessionless model refuse. Live model/fast/yolo/reasoning switch is follow-up.

const modelNeedsSessionMsg = "config.set model requires a live session; to change the " +
	"profile default run /setup, or use the Models page (dashboard) / " +
	"Settings -> Models (Desktop)"

var sessionScopedSetKeys = map[string]struct{}{
	"model": {}, "fast": {}, "yolo": {}, "reasoning": {},
}

func init() {
	Register("config.set", func(c Conn, rid any, params map[string]any) any {
		key := strOrEmpty(params["key"])
		value := params["value"]
		if value == nil {
			if _, ok := params["value"]; !ok {
				value = ""
			}
		}
		sid := params["session_id"]
		scope := configSetWord(params["scope"])
		if _, scoped := sessionScopedSetKeys[key]; scoped && PyTruthy(sid) && scope != "global" {
			if findLive(fmt.Sprint(sid)) == nil {
				return Err(rid, 4001, "session not found")
			}
		}
		switch key {
		case "busy", "approvals.mode", "details_mode", "thinking_mode", "theme", "indicator", "voice.voice_chat_mode":
			return configSetWordKey(rid, key, value)
		case "density", "battery", "timestamps", "statusbar", "mouse":
			return configSetToggleKey(rid, key, value)
		case "model":
			if findLive(strOrEmpty(sid)) == nil {
				return Err(rid, 4001, modelNeedsSessionMsg)
			}
			// Live switch follow-up once agent wiring lands.
			return Err(rid, 4001, modelNeedsSessionMsg)
		case "fast", "yolo", "reasoning":
			if findLive(strOrEmpty(sid)) == nil {
				return Err(rid, 4001, "session not found")
			}
			return Err(rid, 4001, "session not found")
		case "approval_mode":
			return configSetWordKey(rid, "approvals.mode", value)
		default:
			if strings.HasPrefix(key, "details_mode.") {
				return Err(rid, 4002, "unknown section: "+strings.TrimPrefix(key, "details_mode."))
			}
			return Err(rid, 4002, fmt.Sprintf("unknown config key: %s", key))
		}
	})
}

func configSetWord(value any) string {
	return strings.ToLower(strings.TrimSpace(fmt.Sprint(nilToEmpty(value))))
}

func configSetRawWord(value any) string {
	if value == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
}

func nilToEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func configSetKV(rid any, key string, value any) any {
	return OK(rid, map[string]any{"key": key, "value": value})
}

func writeConfigKey(dotted string, value any) error {
	return config.WriteConfigKeys(home.ConfigPath(), config.KV{Key: dotted, Value: value})
}

func writeConfigKeys(edits ...config.KV) error {
	return config.WriteConfigKeys(home.ConfigPath(), edits...)
}

func configSetWordKey(rid any, key string, value any) any {
	type spec struct {
		norm    func(any) string
		allowed map[string]struct{}
		err     string
		apply   func(string) error
	}
	wordSpecs := map[string]spec{
		"busy": {
			norm: configSetWord, allowed: busyModes,
			err:   "unknown busy mode: %v",
			apply: func(w string) error { return writeConfigKey("display.busy_input_mode", w) },
		},
		"approvals.mode": {
			norm: configSetWord, allowed: approvalModes,
			err:   "unknown approval mode: %v; pick one of manual|smart|off",
			apply: func(w string) error { return writeConfigKey("approvals.mode", w) },
		},
		"details_mode": {
			norm: configSetWord, allowed: detailModes,
			err:   "unknown details_mode: %v",
			apply: func(w string) error { return writeConfigKey("display.details_mode", w) },
		},
		"thinking_mode": {
			norm: configSetWord, allowed: thinkingModes,
			err: "unknown thinking_mode: %v",
			apply: func(w string) error {
				dm := "collapsed"
				if w == "full" {
					dm = "expanded"
				}
				return writeConfigKeys(
					config.KV{Key: "display.thinking_mode", Value: w},
					config.KV{Key: "display.details_mode", Value: dm},
				)
			},
		},
		"theme": {
			norm: configSetWord, allowed: themeModes,
			err:   "unknown theme value: %v (use auto|light|dark)",
			apply: func(w string) error { return writeConfigKey("display.tui_theme", w) },
		},
		"indicator": {
			norm: configSetRawWord, allowed: indicatorStyles,
			err:   "unknown indicator: '%s'; pick one of ascii|emoji|kaomoji|unicode",
			apply: func(w string) error { return writeConfigKey("display.tui_status_indicator", w) },
		},
		"voice.voice_chat_mode": {
			norm: configSetWord, allowed: map[string]struct{}{"chained": {}, "gpt-live": {}},
			err:   "unknown voice chat mode: %v; pick chained|gpt-live",
			apply: func(w string) error { return writeConfigKey("voice.voice_chat_mode", w) },
		},
	}
	sp, ok := wordSpecs[key]
	if !ok {
		return Err(rid, 4002, "unknown config key: "+key)
	}
	raw := sp.norm(value)
	if _, ok := sp.allowed[raw]; !ok {
		msg := sp.err
		if strings.Contains(msg, "%q") {
			return Err(rid, 4002, fmt.Sprintf(msg, raw))
		}
		return Err(rid, 4002, fmt.Sprintf(msg, value))
	}
	if err := sp.apply(raw); err != nil {
		return Err(rid, 4002, err.Error())
	}
	return configSetKV(rid, key, raw)
}

func configSetToggleKey(rid any, key string, value any) any {
	switch key {
	case "density":
		return configSetOnOffToggle(rid, key, value, "display.tui_compact", false)
	case "battery":
		return configSetOnOffToggle(rid, key, value, "display.battery", false)
	case "timestamps":
		return configSetOnOffToggle(rid, key, value, "display.timestamps", false)
	case "statusbar":
		raw := configSetWord(value)
		var nv string
		if raw == "" || raw == "toggle" {
			cur := readDisplayStatusbar()
			if cur == "off" {
				nv = "top"
			} else {
				nv = "off"
			}
		} else if raw == "on" {
			nv = "top"
		} else if _, ok := statusbarModes[raw]; ok {
			nv = raw
		} else {
			return Err(rid, 4002, fmt.Sprintf("unknown statusbar value: %v", value))
		}
		if err := writeConfigKey("display.tui_statusbar", nv); err != nil {
			return Err(rid, 4002, err.Error())
		}
		return configSetKV(rid, key, nv)
	case "mouse":
		raw := configSetRawWord(value)
		var nv string
		if raw == "" || raw == "toggle" {
			cur := readDisplayMouse()
			if cur == "off" {
				nv = "all"
			} else {
				nv = "off"
			}
		} else if mapped, ok := mouseAliases[raw]; ok {
			nv = mapped
		} else {
			return Err(rid, 4002, fmt.Sprintf("unknown mouse value: %v", value))
		}
		if err := writeConfigKey("display.mouse_tracking", nv); err != nil {
			return Err(rid, 4002, err.Error())
		}
		return configSetKV(rid, key, nv)
	default:
		return Err(rid, 4002, "unknown config key: "+key)
	}
}

func configSetOnOffToggle(rid any, key string, value any, cfgKey string, def bool) any {
	raw := configSetWord(value)
	aliases := map[string]bool{"on": true, "true": true, "yes": true, "off": false, "false": false, "no": false}
	var nv bool
	if raw == "" || raw == "toggle" {
		nv = !readDisplayBool(strings.TrimPrefix(cfgKey, "display."), def)
	} else if b, ok := aliases[raw]; ok {
		nv = b
	} else {
		return Err(rid, 4002, fmt.Sprintf("unknown %s value: %v", key, value))
	}
	if err := writeConfigKey(cfgKey, nv); err != nil {
		return Err(rid, 4002, err.Error())
	}
	report := "off"
	if nv {
		report = "on"
	}
	return configSetKV(rid, key, report)
}

func displayMap() map[string]any {
	return mapSection(loadTUIConfig(), "display")
}

func readDisplayBool(field string, def bool) bool {
	return asBool(displayMap()[field], def)
}

func readDisplayStatusbar() string {
	return coerceStatusbar(displayMap()["tui_statusbar"])
}

func readDisplayMouse() string {
	return displayMouseTracking(displayMap())
}
