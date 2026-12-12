package gateway

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// bundledPlatforms is a P8b file-only catalog of official bundled messaging
// platforms (name, typography label, required env). Adapters that listen,
// OAuth, or send are not started; this only answers "would official treat
// the local config/env as configured?". Platforms with no required env are
// omitted so an empty catalog cannot silently report them connected.
var bundledPlatforms = []struct {
	Name  string
	Label string
	Env   []string
}{
	{Name: "telegram", Label: "Telegram", Env: []string{"TELEGRAM_BOT_TOKEN"}},
	{Name: "discord", Label: "Discord", Env: []string{"DISCORD_BOT_TOKEN"}},
	{Name: "slack", Label: "Slack", Env: []string{"SLACK_BOT_TOKEN", "SLACK_APP_TOKEN"}},
	{Name: "whatsapp", Label: "WhatsApp", Env: []string{"WHATSAPP_ENABLED"}},
	{Name: "whatsapp_cloud", Label: "WhatsApp Cloud", Env: []string{"WHATSAPP_CLOUD_PHONE_NUMBER_ID", "WHATSAPP_CLOUD_ACCESS_TOKEN"}},
	{Name: "signal", Label: "Signal", Env: []string{"SIGNAL_HTTP_URL", "SIGNAL_ACCOUNT"}},
	{Name: "matrix", Label: "Matrix", Env: []string{"MATRIX_HOMESERVER", "MATRIX_ACCESS_TOKEN"}},
	{Name: "mattermost", Label: "Mattermost", Env: []string{"MATTERMOST_URL", "MATTERMOST_TOKEN"}},
	{Name: "email", Label: "Email", Env: []string{"EMAIL_ADDRESS", "EMAIL_PASSWORD", "EMAIL_SMTP_HOST"}},
	{Name: "sms", Label: "SMS", Env: []string{"TWILIO_ACCOUNT_SID", "TWILIO_AUTH_TOKEN", "TWILIO_PHONE_NUMBER"}},
	{Name: "irc", Label: "IRC", Env: []string{"IRC_SERVER", "IRC_CHANNEL", "IRC_NICKNAME"}},
	{Name: "teams", Label: "Teams", Env: []string{"TEAMS_CLIENT_ID", "TEAMS_CLIENT_SECRET", "TEAMS_TENANT_ID"}},
	{Name: "line", Label: "LINE", Env: []string{"LINE_CHANNEL_ACCESS_TOKEN", "LINE_CHANNEL_SECRET"}},
	{Name: "ntfy", Label: "ntfy", Env: []string{"NTFY_TOPIC"}},
	{Name: "bluebubbles", Label: "BlueBubbles", Env: []string{"BLUEBUBBLES_SERVER_URL", "BLUEBUBBLES_PASSWORD"}},
	{Name: "simplex", Label: "SimpleX", Env: []string{"SIMPLEX_WS_URL"}},
}

// PlatformView is one local configured-or-not row. Secret values are never stored here.
type PlatformView struct {
	Name       string
	Label      string
	Configured bool
	Enabled    bool
}

// ConfiguredPlatforms is official get_connected_platforms for the bundled
// catalog: enabled (unless platforms.<name>.enabled is false) and locally
// configured via required env or a yaml token/api_key. No network.
func ConfiguredPlatforms() []PlatformView {
	var user *pyval.Map
	if m, err := config.LoadUser(configPath()); err == nil {
		user = m
	}
	return ConfiguredPlatformsAt(user, config.GetEnvValue)
}

// ConfiguredPlatformsAt resolves one profile without rebinding process state.
func ConfiguredPlatformsAt(user *pyval.Map, lookup func(string) (string, bool)) []PlatformView {
	out := make([]PlatformView, 0, len(bundledPlatforms))
	for _, p := range bundledPlatforms {
		enabled, explicitOff := platformEnabled(user, p.Name)
		cfg := PlatformView{Name: p.Name, Label: p.Label, Enabled: enabled}
		if enabled && (hasYAMLCreds(user, p.Name) || envConfigured(p.Env, p.Name, lookup)) {
			cfg.Configured = true
		}
		if explicitOff {
			cfg.Configured = false
			cfg.Enabled = false
		}
		out = append(out, cfg)
	}
	return out
}

// ConnectedLabels is official _connected_platform_labels (sorted by platform value).
func ConnectedLabels() []string {
	var labels []string
	for _, p := range ConfiguredPlatforms() {
		if p.Configured {
			labels = append(labels, p.Label)
		}
	}
	return labels
}

func platformEnabled(user *pyval.Map, name string) (enabled bool, explicitOff bool) {
	block := platformBlock(user, name)
	if block == nil {
		return true, false
	}
	v, ok := block.M["enabled"]
	if !ok {
		return true, false
	}
	switch t := v.(type) {
	case bool:
		return t, !t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		if s == "false" || s == "0" || s == "no" || s == "off" {
			return false, true
		}
		return true, false
	default:
		return true, false
	}
}

func hasYAMLCreds(user *pyval.Map, name string) bool {
	block := platformBlock(user, name)
	if block == nil {
		return false
	}
	for _, key := range []string{"token", "api_key", "bot_token"} {
		if s := strings.TrimSpace(strOf(block.M[key])); s != "" {
			return true
		}
	}
	return false
}

func platformBlock(user *pyval.Map, name string) *pyval.Map {
	if user == nil {
		return nil
	}
	raw, ok := user.M["platforms"]
	if !ok {
		return nil
	}
	plats, ok := raw.(*pyval.Map)
	if !ok {
		return nil
	}
	b, ok := plats.M[name]
	if !ok {
		return nil
	}
	m, ok := b.(*pyval.Map)
	if !ok {
		return nil
	}
	return m
}

func envConfigured(keys []string, platform string, lookup func(string) (string, bool)) bool {
	if len(keys) == 0 {
		return false
	}
	if platform == "whatsapp" {
		v, ok := lookup(keys[0])
		return ok && isTruthy(v)
	}
	for _, k := range keys {
		v, ok := lookup(k)
		if !ok || strings.TrimSpace(v) == "" {
			return false
		}
	}
	return true
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func configPath() string {
	return home.ConfigPath()
}
