package agentimport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

func (c *claw) set(kind, key string, value any) {
	if value == nil || value == "" {
		return
	}
	old := at(c.cfg, key)
	if reflect.DeepEqual(old, value) {
		return
	}
	if old != nil && old != "" && !c.Overwrite && !(key == "terminal.cwd" && slices.Contains([]string{".", "auto", "cwd"}, str(old))) {
		c.record(kind, "config.yaml "+key, "conflict", key+" already set and overwrite is disabled")
		return
	}
	putValue(c.cfg, key, value)
	c.record(kind, "config.yaml "+key, "imported", "")
}

func (c *claw) migrateConfig() {
	defaults := sub(sub(c.src, "agents"), "defaults")
	if c.workspace != "" {
		if rel, e := filepath.Rel(c.Source, c.workspace); e == nil && filepath.IsLocal(rel) {
			c.skip("working-directory", "OpenClaw's workspace is inside the OpenClaw directory; not used as Hermes' terminal.cwd")
		} else {
			c.set("working-directory", "terminal.cwd", c.workspace)
		}
	}
	model := str(defaults["model"])
	if model == "" {
		model = str(sub(defaults, "model")["primary"])
	}
	if model == "" {
		c.skip("model-config", "No default model found in OpenClaw config")
	} else {
		for _, k := range keys(sub(defaults, "models")) {
			entry := sub(defaults, "models")[k]
			m, _ := entry.(obj)
			if entry == model || m["alias"] == model {
				model = k
				break
			}
		}
		if current := c.cfg["model"]; current == model {
			c.skip("model-config", "Model already set to the same value")
		} else if current != nil && current != "" && !c.Overwrite {
			c.record("model-config", "config.yaml model", "conflict", "Model already set and overwrite is disabled")
		} else {
			c.set("model-config", "model.default", model)
		}
	}
	if p, e := target(c.Source, "exec-approvals.json"); e == nil && regular(p) {
		agents := sub(c.mapping("command-allowlist", "exec-approvals.json", false), "agents")
		set := map[string]bool{}
		for _, s := range texts(c.cfg["command_allowlist"]) {
			set[s] = true
		}
		old := len(set)
		for _, name := range keys(agents) {
			for _, rule := range dicts(sub(agents, name)["allowlist"]) {
				if p := str(rule["pattern"]); p != "" {
					set[p] = true
				}
			}
		}
		if len(set) > old {
			c.cfg["command_allowlist"] = keys(set)
			c.record("command-allowlist", "config.yaml command_allowlist", "imported", "")
		} else {
			c.skip("command-allowlist", "All patterns already present")
		}
	} else {
		c.skip("command-allowlist", "No OpenClaw exec approvals file found")
	}
	mappings := [][3]string{
		{"agent-config", "agents.defaults.verboseDefault", "agent.verbose"},
		{"agent-config", "agents.defaults.userTimezone", "timezone"},
		{"agent-config", "agents.defaults.compaction.model", "auxiliary.compression.model"},
		{"agent-config", "agents.defaults.humanDelay.mode", "human_delay.mode"},
		{"agent-config", "agents.defaults.humanDelay.minMs", "human_delay.min_ms"},
		{"agent-config", "agents.defaults.humanDelay.maxMs", "human_delay.max_ms"},
		{"browser-config", "browser.cdpUrl", "browser.cdp_url"},
		{"browser-config", "browser.headless", "browser.headless"},
		{"deep-channels", "channels.discord.requireMention", "discord.require_mention"},
		{"deep-channels", "channels.discord.autoThread", "discord.auto_thread"},
		{"tts-config", "messages.tts.provider", "tts.provider"},
	}
	for _, m := range mappings {
		c.set(m[0], m[2], at(c.src, m[1]))
	}
	for _, provider := range []string{"elevenlabs", "openai", "edge", "microsoft"} {
		keys := map[string]string{"voice": "voice"}
		if provider == "elevenlabs" {
			keys = map[string]string{"voiceId": "voice_id", "modelId": "model_id"}
		}
		if provider == "openai" {
			keys["model"] = "model"
			keys["modelId"] = "model"
		}
		for _, key := range sortedMapping(keys) {
			for _, base := range []string{"messages.tts.providers.", "talk.providers.", "messages.tts."} {
				if v := at(c.src, base+provider+"."+key); v != nil {
					name := provider
					if name == "microsoft" {
						name = "edge"
					}
					c.set("tts-config", "tts."+name+"."+keys[key], v)
					break
				}
			}
		}
	}
	if n := intValue(defaults["timeoutSeconds"]); n > 0 {
		c.set("agent-config", "agent.max_turns", min(n/10, 200))
	}
	switch defaults["thinkingDefault"] {
	case "always", "high", "xhigh":
		c.set("agent-config", "agent.reasoning_effort", "high")
	case "auto", "medium", "adaptive":
		c.set("agent-config", "agent.reasoning_effort", "medium")
	case "off", "low", "none", "minimal":
		c.set("agent-config", "agent.reasoning_effort", "low")
	}
	if m := sub(defaults, "compaction"); len(m) > 0 {
		c.set("agent-config", "compression.enabled", m["mode"] != "off")
	}
	if m := sub(defaults, "humanDelay"); m["mode"] == nil && m["enabled"] == true {
		c.set("agent-config", "human_delay.mode", "natural")
	}
	if m := sub(defaults, "sandbox"); m["backend"] == "docker" {
		c.set("agent-config", "terminal.backend", "docker")
		c.set("agent-config", "terminal.docker_image", at(m, "docker.image"))
	}
	if exec := sub(sub(c.src, "tools"), "exec"); len(exec) > 0 {
		timeout := exec["timeoutSec"]
		if timeout == nil {
			timeout = exec["timeout"]
		}
		c.set("tools-config", "terminal.timeout", timeout)
	}
	for _, key := range []string{"approvals.exec.mode", "approvals.mode", "approvals.defaultMode"} {
		if mode := str(at(c.src, key)); mode != "" {
			mapped := map[string]string{"auto": "off", "always": "manual", "smart": "smart", "manual": "manual"}[mode]
			if mapped == "" {
				mapped = "manual"
			}
			c.set("approvals-config", "approvals.mode", mapped)
			break
		}
	}
	c.openClawMCP()
	providers := sub(sub(c.src, "models"), "providers")
	custom, _ := c.cfg["custom_providers"].([]any)
	for _, name := range keys(providers) {
		p := sub(providers, name)
		if slices.Contains(strings.Fields("openrouter openai anthropic deepseek google groq"), strings.ToLower(name)) || str(p["baseUrl"]) == "" {
			continue
		}
		mode := "chat_completions"
		if typ := fallback(p, "apiType", fallback(p, "api", str(p["type"]))); strings.HasPrefix(typ, "anthropic") {
			mode = "anthropic_messages"
		}
		entry := obj{"name": name, "base_url": p["baseUrl"], "api_mode": mode, "api_key": ""}
		i := slices.IndexFunc(custom, func(v any) bool { m, _ := v.(obj); return strings.EqualFold(str(m["name"]), name) })
		if i >= 0 && !c.Overwrite {
			c.record("full-providers", "", "conflict", "Provider '"+name+"' already exists")
			continue
		}
		if i >= 0 {
			custom[i] = entry
		} else {
			custom = append(custom, entry)
		}
		c.cfg["custom_providers"] = custom
		c.record("full-providers", "config.yaml custom_providers["+name+"]", "imported", "")
	}
}
func sortedMapping(m map[string]string) []string { return keys(m) }

func (c *claw) openClawMCP() {
	servers := sub(sub(c.src, "mcp"), "servers")
	if len(servers) == 0 {
		c.skip("mcp-servers", "No MCP servers found in OpenClaw config")
		return
	}
	existing := child(c.cfg, "mcp_servers")
	for _, name := range keys(servers) {
		if _, ok := existing[name]; ok && !c.Overwrite {
			c.record("mcp-servers", "", "conflict", "MCP server already exists in Hermes config")
			continue
		}
		src := sub(servers, name)
		if str(src["command"]) == "" && str(src["url"]) == "" {
			c.skip("mcp-servers", "Server has neither a command nor a url")
			continue
		}
		server := obj{}
		for _, key := range strings.Fields("command args cwd url enabled timeout") {
			if v, ok := src[key]; ok {
				server[key] = v
			}
		}
		if v := src["connectTimeout"]; v != nil {
			server["connect_timeout"] = v
		}
		for _, field := range []string{"env", "headers"} {
			for key, v := range sub(src, field) {
				if secretKey.MatchString(key) || strings.Contains(strings.ToLower(key), "authorization") {
					c.skip("mcp-servers", "Credential omitted: "+name+"."+field+"."+key)
					continue
				}
				child(server, field)[key] = v
			}
		}
		for _, field := range []string{"tools.include", "tools.exclude", "sampling.enabled", "sampling.model", "sampling.timeout", "sampling.max_tokens_cap", "sampling.max_rpm"} {
			if v := at(src, field); v != nil {
				putValue(server, field, v)
			}
		}
		for k, key := range map[string]string{"maxTokensCap": "max_tokens_cap", "maxRpm": "max_rpm"} {
			if v := sub(src, "sampling")[k]; v != nil {
				child(server, "sampling")[key] = v
			}
		}
		existing[name] = server
		c.record("mcp-servers", "config.yaml mcp_servers."+name, "imported", "")
	}
}
func parseEnv(raw []byte) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		values[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), "'\"")
	}
	return values
}
func applyEnv(raw []byte, m map[string]string) []byte {
	var lines []string
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		k, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if _, replace := m[strings.TrimSpace(k)]; !replace && len(raw) > 0 {
			lines = append(lines, line)
		}
	}
	for _, k := range keys(m) {
		v := m[k]
		if strings.ContainsAny(v, " \t#\"'") {
			b, _ := json.Marshal(v)
			v = string(b)
		}
		lines = append(lines, k+"="+v)
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

var envKey = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

func (c *claw) envValue(k string, v any, secret bool) {
	if secret && !c.MigrateSecrets || !envKey.MatchString(k) {
		return
	}
	value := str(v)
	switch x := v.(type) {
	case []any:
		var items []string
		for _, s := range x {
			if s != nil {
				items = append(items, fmt.Sprint(s))
			}
		}
		value = strings.Join(items, ",")
	case obj:
		if x["source"] == "env" {
			value = c.env[str(x["id"])]
		}
	}
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, ")&&strings.HasSuffix(value,") {
		value = c.env[value[2:len(value)-1]]
	}
	if value == "" || strings.ContainsAny(value, "\r\n\x00") || c.original[k] == value || c.updates[k] != "" {
		return
	}
	if _, ok := c.original[k]; ok && !c.Overwrite {
		c.record("env-var", ".env "+k, "conflict", "Env var "+k+" already set")
		return
	}
	c.updates[k] = value
	c.record("env-var", ".env "+k, "imported", "")
}
func (c *claw) migrateEnvironment() {
	if p, e := target(c.Source, "credentials/telegram-default-allowFrom.json"); e == nil && regular(p) {
		allow := c.mapping("messaging-settings", "credentials/telegram-default-allowFrom.json", false)
		c.envValue("TELEGRAM_ALLOWED_USERS", allow["allowFrom"], false)
	}
	channels := sub(c.src, "channels")
	// Map only declared channel fields. Never interpolate secrets from the
	// process environment or invoke a file/exec secret resolver.
	for _, rule := range strings.Fields(
		"telegram.botToken:TELEGRAM_BOT_TOKEN discord.token:DISCORD_BOT_TOKEN discord.botToken:DISCORD_BOT_TOKEN slack.botToken:SLACK_BOT_TOKEN slack.appToken:SLACK_APP_TOKEN " +
			"signal.account:SIGNAL_ACCOUNT signal.httpUrl:SIGNAL_HTTP_URL matrix.accessToken:MATRIX_ACCESS_TOKEN matrix.homeserverUrl:MATRIX_HOMESERVER_URL matrix.userId:MATRIX_USER_ID " +
			"mattermost.botToken:MATTERMOST_BOT_TOKEN mattermost.url:MATTERMOST_URL mattermost.teamId:MATTERMOST_TEAM_ID irc.server:IRC_SERVER irc.nick:IRC_NICK irc.channels:IRC_CHANNELS " +
			"googlechat.serviceAccountKeyPath:GOOGLE_CHAT_SA_KEY_PATH bluebubbles.server:BLUEBUBBLES_SERVER bluebubbles.password:BLUEBUBBLES_PASSWORD msteams.botToken:MSTEAMS_BOT_TOKEN " +
			"nostr.nsec:NOSTR_NSEC nostr.relays:NOSTR_RELAYS twitch.botToken:TWITCH_BOT_TOKEN twitch.channels:TWITCH_CHANNELS") {
		path, key, _ := strings.Cut(rule, ":")
		ch, field, _ := strings.Cut(path, ".")
		v := at(channels, path)
		if v == nil {
			v = at(channels, ch+".accounts.default."+field)
		}
		c.envValue(key, v, secretKey.MatchString(key) || key == "NOSTR_NSEC")
	}
	for _, name := range strings.Fields("discord slack whatsapp signal matrix mattermost msteams") {
		v := at(channels, name+".allowFrom")
		if v == nil {
			v = at(channels, name+".accounts.default.allowFrom")
		}
		c.envValue(strings.ToUpper(name)+"_ALLOWED_USERS", v, false)
	}
	if !c.MigrateSecrets {
		c.skip("secret-settings", "Secret migration disabled. Re-run with --migrate-secrets to import allowlisted secrets.")
		return
	}
	if c.Preset != "user-data" {
		providers := sub(sub(c.src, "models"), "providers")
		for _, name := range keys(providers) {
			provider := sub(providers, name)
			v := provider["apiKey"]
			if v == nil {
				v = provider["api_key"]
			}
			prefix := strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
			switch base := strings.ToLower(str(provider["baseUrl"])); {
			case strings.Contains(base, "openrouter"):
				prefix = "OPENROUTER"
			case strings.Contains(base, "openai.com"):
				prefix = "OPENAI"
			case strings.Contains(base, "anthropic") || provider["api"] == "anthropic-messages":
				prefix = "ANTHROPIC"
			}
			c.envValue(prefix+"_API_KEY", v, true)
		}
		for _, r := range [][2]string{{"messages.tts.elevenlabs.apiKey", "ELEVENLABS_API_KEY"}, {"messages.tts.openai.apiKey", "VOICE_TOOLS_OPENAI_KEY"}, {"gateway.auth.token", "HERMES_GATEWAY_TOKEN"}, {"tools.web.search.brave.apiKey", "BRAVE_API_KEY"}, {"tools.web.search.braveApiKey", "BRAVE_API_KEY"}} {
			c.envValue(r[1], at(c.src, r[0]), true)
		}
		for _, k := range strings.Fields("OPENROUTER_API_KEY OPENAI_API_KEY ANTHROPIC_API_KEY ELEVENLABS_API_KEY TELEGRAM_BOT_TOKEN DEEPSEEK_API_KEY GEMINI_API_KEY ZAI_API_KEY MINIMAX_API_KEY") {
			c.envValue(k, c.env[k], true)
			c.envValue(k, at(c.src, "env."+k), true)
			c.envValue(k, at(c.src, "env.vars."+k), true)
		}
		p, e := target(c.Source, "agents/main/agent/auth-profiles.json")
		if e == nil && regular(p) {
			auth := c.mapping("provider-keys", "agents/main/agent/auth-profiles.json", false)
			if profiles := sub(auth, "profiles"); profiles != nil {
				auth = profiles
			}
			for _, name := range keys(auth) {
				for _, provider := range []string{"openrouter", "openai", "anthropic"} {
					if strings.Contains(strings.ToLower(name), provider) {
						m := sub(auth, name)
						c.envValue(strings.ToUpper(provider)+"_API_KEY", fallback(m, "key", str(m["apiKey"])), true)
					}
				}
			}
		}
	}
}

func redacted(v any) any {
	switch x := v.(type) {
	case obj:
		out := obj{}
		for k, val := range x {
			if secretKey.MatchString(k) || strings.Contains(strings.ToLower(k), "token") || strings.Contains(strings.ToLower(k), "password") || strings.Contains(strings.ToLower(k), "secret") || strings.EqualFold(k, "nsec") {
				out[k] = "[redacted]"
			} else {
				out[k] = redacted(val)
			}
		}
		return out
	case []any:
		items := make([]any, len(x))
		for i, val := range x {
			items[i] = redacted(val)
		}
		return items
	case string:
		return tokenPattern.ReplaceAllString(x, "[redacted]")
	}
	return v
}

func (c *claw) archive() {
	for _, s := range [][2]string{
		{"plugins", "plugins-config"}, {"cron", "cron-config"}, {"hooks", "hooks-config"}, {"agents.list", "agents-list"}, {"bindings", "bindings"}, {"gateway", "gateway-config"}, {"session", "session-config"}, {"agents.defaults.models", "model-aliases"}, {"channels", "channels-deep-config"}, {"browser", "browser-config"}, {"tools", "tools-config"}, {"approvals", "approvals-config"}, {"memory", "memory-backend-config"}, {"skills", "skills-registry-config"}, {"ui", "ui-identity-config"}, {"logging", "logging-diagnostics-config"},
	} {
		value := at(c.src, s[0])
		if value == nil {
			continue
		}
		rel := filepath.Join(c.output, "archive", s[1]+".json")
		if c.execute {
			raw, e := json.MarshalIndent(redacted(value), "", "  ")
			if e == nil {
				e = write(c.Home, rel, append(raw, '\n'))
			}
			if e != nil {
				c.record(s[1], "", "error", e.Error())
				continue
			}
		}
		c.record(s[1], rel, "archived", "Saved for manual review")
	}
	for _, name := range []string{"IDENTITY.md", "TOOLS.md", "HEARTBEAT.md", "BOOTSTRAP.md", ".learnings", "memory"} {
		src := c.candidate(name)
		if src == "" {
			continue
		}
		paths := []string{src}
		if dir(src) {
			paths = treeFiles(src)
		}
		for _, p := range paths {
			rel, _ := filepath.Rel(filepath.Dir(src), p)
			dst := filepath.Join(c.output, "archive", "workspace", rel)
			if c.execute {
				raw, e := read(p)
				if e == nil {
					e = write(c.Home, dst, raw)
				}
				if e != nil {
					c.record("archive", "", "error", e.Error())
					continue
				}
			}
			c.record("archive", dst, "archived", "No direct Hermes destination; archived for manual review")
		}
	}
	for _, name := range []string{"openclaw.json", "credentials/telegram-default-allowFrom.json"} {
		if p, e := target(c.Source, name); e == nil && regular(p) {
			c.skip("raw-config-skip", "Selected Hermes-compatible values were extracted; raw OpenClaw config was not copied.")
		}
	}
	for _, name := range []string{"memory/main.sqlite", "credentials", "devices", "identity", "workspace.zip"} {
		if p, e := target(c.Source, name); e == nil {
			if _, e = os.Lstat(p); e == nil {
				c.skip("sensitive-skip", "Contains secrets, binary state, or product-specific runtime data")
			}
		}
	}
}
