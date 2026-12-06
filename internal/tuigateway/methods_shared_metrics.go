package tuigateway

import (
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/observability"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official methods_shared_metrics.py: status is a pure raw-config read;
// set writes both opt-ins (+ offer_version) through write_config_keys.

func init() {
	Register("shared_metrics.status", func(c Conn, rid any, params map[string]any) any {
		raw, err := loadRawConfigMap()
		if err != nil {
			return Err(rid, 5095, err.Error())
		}
		cs := observability.ConsentState(raw)
		return OK(rid, map[string]any{
			"enabled": cs.Enabled,
			"send":    cs.Send,
			"decided": cs.Decided,
			"reask":   cs.Reask,
		})
	})

	Register("shared_metrics.set", func(c Conn, rid any, params map[string]any) any {
		enabled := params["enabled"] == true
		send := enabled && params["send"] == true
		path := home.ConfigPath()
		if err := config.WriteConfigKeys(path,
			config.KV{Key: "telemetry.shared_metrics.enabled", Value: enabled},
			config.KV{Key: "telemetry.shared_metrics.send", Value: send},
			config.KV{Key: "telemetry.shared_metrics.offer_version", Value: observability.OfferVersion},
		); err != nil {
			return Err(rid, 4002, err.Error())
		}
		raw, err := loadRawConfigMap()
		if err != nil {
			return Err(rid, 5096, err.Error())
		}
		cs := observability.ConsentState(raw)
		_ = params["first_run"] // setup_completed metric: no-op until events port lands
		return OK(rid, map[string]any{
			"enabled": cs.Enabled,
			"send":    cs.Send,
			"decided": cs.Decided,
			"reask":   cs.Reask,
		})
	})
}

func loadRawConfigMap() (map[string]any, error) {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return nil, err
	}
	if user == nil {
		return map[string]any{}, nil
	}
	return pyvalMapToPlain(user), nil
}

func pyvalMapToPlain(m *pyval.Map) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m.M))
	for k, v := range m.M {
		out[k] = pyvalToPlain(v)
	}
	return out
}

func pyvalToPlain(v any) any {
	switch t := v.(type) {
	case *pyval.Map:
		return pyvalMapToPlain(t)
	case []any:
		items := make([]any, len(t))
		for i, e := range t {
			items[i] = pyvalToPlain(e)
		}
		return items
	default:
		return v
	}
}
