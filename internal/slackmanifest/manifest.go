// Package slackmanifest ports hermes_cli/commands_platforms.py Slack helpers and
// hermes_cli/slack_cli.py manifest building (official v0.23.6).
package slackmanifest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

const (
	MaxSlashCommands  = 50
	NameLimit         = 32
	LongDescMin       = 175
	LongDescMax       = 4000
	DefaultRequestURL = "https://hermes-agent.local/slack/commands"
)

var (
	invalidChars = regexp.MustCompile(`[^a-z0-9_\-]`)
	reserved     = map[string]struct{}{
		"me": {}, "status": {}, "away": {}, "dnd": {}, "shrug": {}, "remind": {}, "msg": {},
		"feed": {}, "who": {}, "collapse": {}, "expand": {}, "leave": {}, "join": {}, "open": {},
		"search": {}, "topic": {}, "mute": {}, "pro": {}, "shortcuts": {},
	}
	viaHermesOnly = map[string]struct{}{
		"billing": {}, "moa": {}, "debug": {}, "init": {}, "version": {}, "diff": {}, "update": {},
		"refine": {}, "review": {}, "pause": {}, "whoami": {}, "platforms": {}, "insights": {},
		"login": {}, "discard": {}, "autoprune": {},
	}
	// gatewayConfigGates mirrors COMMAND_REGISTRY gateway_config_gate (not yet on slash.CommandDef).
	gatewayConfigGates = map[string]string{
		"verbose": "display.tool_progress_command",
		"skills":  "skills.write_approval",
	}
)

// SanitizeName is _sanitize_slack_name.
func SanitizeName(raw string) string {
	s := invalidChars.ReplaceAllString(strings.ToLower(raw), "")
	s = strings.Trim(s, "-_")
	if len(s) > NameLimit {
		s = s[:NameLimit]
	}
	return s
}

func resolveConfigGates(cfg *pyval.Map) map[string]struct{} {
	out := map[string]struct{}{}
	if cfg == nil {
		return out
	}
	for name, dotted := range gatewayConfigGates {
		v, ok := config.GetNested(cfg, config.SplitKeyPath(dotted))
		if !ok {
			continue
		}
		if plugins.IsTruthyValue(v, false) {
			out[name] = struct{}{}
		}
	}
	return out
}

func isGatewayAvailable(cmd slash.CommandDef, overrides map[string]struct{}) bool {
	if !cmd.CLIOnly {
		return true
	}
	if _, ok := gatewayConfigGates[cmd.Name]; !ok {
		return false
	}
	_, ok := overrides[cmd.Name]
	return ok
}

func loadRawConfig() *pyval.Map {
	m, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return pyval.NewMap()
	}
	return m
}

// describe mirrors CommandDef.describe(): locales/en.yaml slash.<name>.description
// when it differs from the English registry source (only resume/reload today).
var describeOverrides = map[string]string{
	"resume": "Resume a previously-named session",
	"reload": "Reload .env, MCP servers (mcp) or skills (skills)",
}

func describe(cmd slash.CommandDef) string {
	if s, ok := describeOverrides[cmd.Name]; ok {
		return s
	}
	return cmd.Description
}

// NativeSlashes is slack_native_slashes: (name, desc, hint) triples.
func NativeSlashes() [][3]string {
	overrides := resolveConfigGates(loadRawConfig())
	var available []slash.CommandDef
	for _, cmd := range slash.Registry() {
		if isGatewayAvailable(cmd, overrides) {
			available = append(available, cmd)
		}
	}
	type trip struct{ name, desc, hint string }
	var wanted []trip
	for _, cmd := range available {
		wanted = append(wanted, trip{cmd.Name, describe(cmd), cmd.ArgsHint})
	}
	for _, cmd := range available {
		for _, alias := range cmd.Aliases {
			desc := fmt.Sprintf("Alias for /%s — %s", cmd.Name, describe(cmd))
			wanted = append(wanted, trip{alias, desc, cmd.ArgsHint})
		}
	}
	entries := [][3]string{{"hermes", "Talk to Hermes or run a subcommand", "[subcommand] [args]"}}
	seen := map[string]struct{}{"hermes": {}}
	for _, w := range wanted {
		slackName := SanitizeName(w.name)
		if slackName == "" {
			continue
		}
		if _, ok := seen[slackName]; ok {
			continue
		}
		if _, ok := reserved[slackName]; ok {
			continue
		}
		if _, ok := viaHermesOnly[slackName]; ok {
			continue
		}
		if len(entries) >= MaxSlashCommands {
			continue
		}
		desc := w.desc
		if len(desc) > 140 {
			desc = desc[:140]
		}
		hint := w.hint
		if len(hint) > 100 {
			hint = hint[:100]
		}
		entries = append(entries, [3]string{slackName, desc, hint})
		seen[slackName] = struct{}{}
	}
	return entries
}

// SlashCommandsArray is features.slash_commands for slack_app_manifest.
func SlashCommandsArray(requestURL string) []any {
	if requestURL == "" {
		requestURL = DefaultRequestURL
	}
	var slashes []any
	for _, e := range NativeSlashes() {
		name, desc, usage := e[0], e[1], e[2]
		if desc == "" {
			desc = fmt.Sprintf("Run /%s", name)
		}
		entry := pyval.NewMap()
		entry.Set("command", "/"+name)
		entry.Set("description", desc)
		entry.Set("should_escape", false)
		entry.Set("url", requestURL)
		if usage != "" {
			entry.Set("usage_hint", usage)
		}
		slashes = append(slashes, entry)
	}
	return slashes
}

// AppManifestSlashesOnly returns the slash_commands array (slashes-only mode).
func AppManifestSlashesOnly() any {
	return SlashCommandsArray(DefaultRequestURL)
}

// BuildFullManifest is _build_full_manifest.
func BuildFullManifest(botName, botDescription, messagingExperience string, longDescription *string) (*pyval.Map, error) {
	messagingExperience = strings.ToLower(strings.TrimSpace(messagingExperience))
	if messagingExperience == "" {
		messagingExperience = "assistant"
	}
	switch messagingExperience {
	case "assistant", "agent", "none":
	default:
		return nil, fmt.Errorf("messaging_experience must be one of: assistant, agent, none")
	}
	if botName == "" {
		botName = "Hermes"
	}
	if botDescription == "" {
		botDescription = "Your Hermes agent on Slack"
	}
	features := pyval.NewMap()
	appHome := pyval.NewMap()
	appHome.Set("home_tab_enabled", false)
	appHome.Set("messages_tab_enabled", true)
	appHome.Set("messages_tab_read_only_enabled", false)
	features.Set("app_home", appHome)
	botUser := pyval.NewMap()
	bn := botName
	if len(bn) > 80 {
		bn = bn[:80]
	}
	botUser.Set("display_name", bn)
	botUser.Set("always_online", true)
	features.Set("bot_user", botUser)
	features.Set("slash_commands", SlashCommandsArray(DefaultRequestURL))

	botScopes := []string{
		"app_mentions:read", "channels:history", "channels:read", "chat:write", "commands",
		"files:read", "files:write", "groups:history", "groups:read", "im:history", "im:read",
		"im:write", "mpim:history", "mpim:read", "reactions:read", "users:read",
	}
	botEvents := []string{
		"app_mention", "message.channels", "message.groups", "message.im", "message.mpim",
		"reaction_added", "reaction_removed",
	}
	switch messagingExperience {
	case "assistant":
		av := pyval.NewMap()
		av.Set("assistant_description", "Chat with Hermes in threads and DMs.")
		features.Set("assistant_view", av)
		botScopes = append(botScopes, "assistant:write")
		botEvents = append(botEvents, "assistant_thread_context_changed", "assistant_thread_started")
	case "agent":
		av := pyval.NewMap()
		av.Set("agent_description", "Chat with Hermes in Slack Messages.")
		features.Set("agent_view", av)
		botScopes = append(botScopes, "assistant:write")
		botEvents = append(botEvents, "app_context_changed", "app_home_opened")
	}
	sort.Strings(botScopes)
	sort.Strings(botEvents)

	display := pyval.NewMap()
	dn := botName
	if len(dn) > 35 {
		dn = dn[:35]
	}
	display.Set("name", dn)
	dd := botDescription
	if len(dd) > 140 {
		dd = dd[:140]
	}
	display.Set("description", dd)
	display.Set("background_color", "#1a1a2e")
	if longDescription != nil {
		display.Set("long_description", *longDescription)
	}

	scopes := pyval.NewMap()
	var scopeAny []any
	for _, s := range botScopes {
		scopeAny = append(scopeAny, s)
	}
	scopes.Set("bot", scopeAny)
	oauth := pyval.NewMap()
	oauth.Set("scopes", scopes)

	var eventAny []any
	for _, e := range botEvents {
		eventAny = append(eventAny, e)
	}
	eventSubs := pyval.NewMap()
	eventSubs.Set("bot_events", eventAny)
	interactivity := pyval.NewMap()
	interactivity.Set("is_enabled", true)
	settings := pyval.NewMap()
	settings.Set("event_subscriptions", eventSubs)
	settings.Set("interactivity", interactivity)
	settings.Set("org_deploy_enabled", false)
	settings.Set("socket_mode_enabled", true)
	settings.Set("token_rotation_enabled", false)

	meta := pyval.NewMap()
	meta.Set("major_version", int64(1))
	meta.Set("minor_version", int64(1))

	root := pyval.NewMap()
	root.Set("_metadata", meta)
	root.Set("display_information", display)
	root.Set("features", features)
	root.Set("oauth_config", oauth)
	root.Set("settings", settings)
	return root, nil
}

// DumpIndent2 is json.dumps(v, indent=2, ensure_ascii=False) + "\n".
func DumpIndent2(v any) string {
	return indentPy(v, 0) + "\n"
}

func indentPy(v any, depth int) string {
	pad := strings.Repeat("  ", depth+1)
	end := strings.Repeat("  ", depth)
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = pad + indentPy(e, depth+1)
		}
		return "[\n" + strings.Join(parts, ",\n") + "\n" + end + "]"
	case *pyval.Map:
		if len(x.Keys) == 0 {
			return "{}"
		}
		parts := make([]string, 0, len(x.Keys))
		for _, k := range x.Keys {
			parts = append(parts, pad+pyval.JSONDumps(k)+": "+indentPy(x.M[k], depth+1))
		}
		return "{\n" + strings.Join(parts, ",\n") + "\n" + end + "}"
	}
	return pyval.JSONDumps(v)
}

// ReadLongDescriptionFile reads with utf-8-sig semantics and newline="" (raw newlines).
func ReadLongDescriptionFile(sourceArg string) (string, error) {
	path := expandUser(sourceArg)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := string(data)
	s = strings.TrimPrefix(s, "\ufeff")
	return s, nil
}

// PyOSError formats like Python OSError/FileNotFoundError str().
func PyOSError(path string, err error) string {
	if err == nil {
		return ""
	}
	if os.IsNotExist(err) {
		return fmt.Sprintf("[Errno 2] No such file or directory: '%s'", path)
	}
	if pe, ok := err.(*os.PathError); ok && os.IsNotExist(pe.Err) {
		return fmt.Sprintf("[Errno 2] No such file or directory: '%s'", path)
	}
	return err.Error()
}

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(p, "~/"))
		}
	}
	return p
}

// DefaultWritePath is $HERMES_HOME/slack-manifest.json.
func DefaultWritePath() string { return filepath.Join(home.Dir(), "slack-manifest.json") }

// ExpandWriteTarget expands ~ in a write path.
func ExpandWriteTarget(p string) string { return expandUser(p) }
