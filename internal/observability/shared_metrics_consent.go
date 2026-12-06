package observability

// Official hermes_cli.observability.shared_metrics_consent (v0.23.6).

const OfferVersion = 2

// Consent is {enabled, send, decided, reask} from a RAW config mapping
// (no DEFAULT_CONFIG merge — missing keys stay unset).
type Consent struct {
	Enabled bool `json:"enabled"`
	Send    bool `json:"send"`
	Decided bool `json:"decided"`
	Reask   bool `json:"reask"`
}

// ConsentState is consent_state(raw_cfg).
func ConsentState(raw map[string]any) Consent {
	section := sharedMetricsSection(raw)
	enabled := section["enabled"] == true
	_, hasEnabled := section["enabled"]
	_, hasSend := section["send"]
	answered := hasEnabled || hasSend
	offer, _ := asInt(section["offer_version"])
	reask := answered && !enabled && offer != OfferVersion
	send := enabled && section["send"] == true
	return Consent{
		Enabled: enabled,
		Send:    send,
		Decided: answered && !reask,
		Reask:   reask,
	}
}

// SetAnswer writes one answer into a config mapping (both opt-ins + offer_version).
func SetAnswer(target map[string]any, enabled, send bool) {
	telemetry, _ := target["telemetry"].(map[string]any)
	if telemetry == nil {
		telemetry = map[string]any{}
		target["telemetry"] = telemetry
	}
	section, _ := telemetry["shared_metrics"].(map[string]any)
	if section == nil {
		section = map[string]any{}
		telemetry["shared_metrics"] = section
	}
	send = enabled && send
	section["enabled"] = enabled
	section["send"] = send
	section["offer_version"] = OfferVersion
}

func sharedMetricsSection(raw map[string]any) map[string]any {
	if raw == nil {
		return map[string]any{}
	}
	telemetry, _ := raw["telemetry"].(map[string]any)
	if telemetry == nil {
		return map[string]any{}
	}
	section, _ := telemetry["shared_metrics"].(map[string]any)
	if section == nil {
		return map[string]any{}
	}
	return section
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}
