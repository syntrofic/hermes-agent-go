package webhook

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Config is cfg_get(load_config(), "platforms", "webhook", default={}).
func Config() *pyval.Map {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		return pyval.NewMap()
	}
	p, ok := cfg.M["platforms"].(*pyval.Map)
	if !ok {
		return pyval.NewMap()
	}
	w, ok := p.M["webhook"].(*pyval.Map)
	if !ok {
		return pyval.NewMap()
	}
	return w
}

// Truthy is Python bool(v) for decoded JSON/YAML values.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	}
	return true
}

// Enabled is _is_webhook_enabled.
func Enabled() bool { return Truthy(Config().M["enabled"]) }

// BaseURL is _get_webhook_base_url.
func BaseURL() string {
	extra, _ := Config().M["extra"].(*pyval.Map)
	if extra == nil {
		extra = pyval.NewMap()
	}
	host := extra.M["host"]
	display := "localhost"
	if Truthy(host) {
		if s := pyval.Str(host); s != "0.0.0.0" && s != "::" {
			display = s
		}
	}
	if strings.Contains(display, ":") && !strings.HasPrefix(display, "[") {
		display = "[" + display + "]"
	}
	port, ok := extra.M["port"]
	if !ok {
		port = int64(8644)
	}
	return fmt.Sprintf("http://%s:%s", display, pyval.Str(port))
}

func get(route *pyval.Map, key string, def any) any {
	if v, ok := route.M[key]; ok {
		return v
	}
	return def
}

// RouteURL is _route_url.
func RouteURL(name string, route *pyval.Map) string {
	profile := get(route, "profile", "default")
	prefix := ""
	if s, ok := profile.(string); !ok || s != "default" {
		prefix = "/p/" + pyval.Str(profile)
	}
	return BaseURL() + prefix + "/webhooks/" + name
}

// SetupHint is _setup_hint.
func SetupHint() string {
	d := home.Display()
	return `
  Webhook platform is not enabled. To set it up:

  1. Run the gateway setup wizard:
     hermes gateway setup

  2. Or manually add to ` + d + `/config.yaml:
     platforms:
       webhook:
         enabled: true
         extra:
           port: 8644
           secret: "your-global-hmac-secret"

  3. Or set environment variables in ` + d + `/.env:
     WEBHOOK_ENABLED=true
     WEBHOOK_PORT=8644
     WEBHOOK_SECRET=your-global-secret

  Then start the gateway: hermes gateway run
`
}

// builtinDeliverPlatforms is gateway/webhook_targets.BUILTIN_DELIVER_PLATFORMS.
var builtinDeliverPlatforms = setOf("telegram", "discord", "slack", "signal", "sms", "whatsapp", "matrix",
	"mattermost", "email", "bluebubbles", "qqbot")

// leftCorePlatforms is {f.platform for f in hermes_cli.left_core_migration.LEFT_CORE} (includes "").
var leftCorePlatforms = setOf("", "dingtalk", "feishu", "homeassistant", "qqbot", "wecom", "wecom_callback", "weixin", "yuanbao")

// registeredPlatforms is platform_registry.registered_names() after discover_plugins() with the
// bundled platform plugins (official v0.23.6).
var registeredPlatforms = setOf("a2a", "bluebubbles", "buzz", "discord", "email", "google_chat", "irc", "line",
	"matrix", "mattermost", "ntfy", "photon", "raft", "signal", "simplex", "slack", "sms", "teams", "telegram",
	"whatsapp", "whatsapp_cloud")

func setOf(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// KnownDeliveryTarget is _is_known_delivery_target (is_dispatchable_target after plugin discovery).
func KnownDeliveryTarget(target any) bool {
	s, ok := target.(string)
	if !ok {
		return false
	}
	return s == "log" || s == "github_comment" || builtinDeliverPlatforms[s] || leftCorePlatforms[s] || registeredPlatforms[s]
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// SubscribeInputError is _subscribe_input_error ("" when the input is fine).
func SubscribeInputError(name, deliver string) string {
	if !nameRe.MatchString(name) {
		return fmt.Sprintf("Error: Invalid name '%s'. Use lowercase alphanumeric with hyphens/underscores.", name)
	}
	if !KnownDeliveryTarget(deliver) {
		return fmt.Sprintf("Error: Unknown delivery target '%s'. Use a platform name such as 'telegram'; "+
			"pass its chat ID separately with --deliver-chat-id.", deliver)
	}
	return ""
}

var shlexSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// ShlexQuote is shlex.quote.
func ShlexQuote(s string) string {
	if s == "" {
		return "''"
	}
	if shlexSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// RepairCommand is _repair_command.
func RepairCommand(name string, route *pyval.Map) string {
	parts := []string{"hermes", "webhook", "subscribe", name, "--deliver", "telegram", "--deliver-chat-id", "<CHAT_ID>"}
	for _, kf := range [][2]string{{"prompt", "--prompt"}, {"description", "--description"}, {"script", "--script"}, {"cron_job", "--cron-job"}} {
		if s, ok := route.M[kf[0]].(string); ok && s != "" {
			parts = append(parts, kf[1], ShlexQuote(s))
		}
	}
	for _, kf := range [][2]string{{"events", "--events"}, {"skills", "--skills"}} {
		if l, ok := route.M[kf[0]].([]any); ok && len(l) > 0 {
			ss := make([]string, len(l))
			for i, e := range l {
				ss[i] = pyval.Str(e)
			}
			parts = append(parts, kf[1], ShlexQuote(strings.Join(ss, ",")))
		}
	}
	for _, kf := range [][2]string{{"deliver_only", "--deliver-only"}, {"mirror_to_session", "--mirror-to-session"}} {
		if b, ok := route.M[kf[0]].(bool); ok && b {
			parts = append(parts, kf[1])
		}
	}
	return strings.Join(parts, " ")
}
