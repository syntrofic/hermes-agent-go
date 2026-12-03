package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

var showAPIKeys = [][2]string{
	{"OPENROUTER_API_KEY", "OpenRouter"},
	{"VOICE_TOOLS_OPENAI_KEY", "OpenAI (STT/TTS)"},
	{"EXA_API_KEY", "Exa"},
	{"PARALLEL_API_KEY", "Parallel"},
	{"FIRECRAWL_API_KEY", "Firecrawl"},
	{"TAVILY_API_KEY", "Tavily"},
	{"PERPLEXITY_API_KEY", "Perplexity"},
	{"BROWSERBASE_API_KEY", "Browserbase"},
	{"BROWSER_USE_API_KEY", "Browser Use"},
	{"FAL_KEY", "FAL"},
}

func onOff(v any, def bool) string {
	b := def
	if x, ok := v.(bool); ok {
		b = x
	} else if v != nil {
		b = truthy(v)
	}
	if b {
		return "on"
	}
	return "off"
}

func redactKey(v string, ok bool) string {
	if !ok || v == "" {
		return Color("(not set)", ColorDim)
	}
	return MaskSecret(v)
}

func section(title string) string {
	return "\n" + Color("◆ "+title, ColorCyan, ColorBold) + "\n"
}

func nested(m *pyval.Map, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(*pyval.Map)
		if !ok {
			return nil
		}
		v, ok := mm.Get(k)
		if !ok {
			return nil
		}
		cur = v
	}
	return cur
}

func asInt(v any, def int) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return def
}

func asFloat(v any, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case int:
		return float64(x)
	}
	return def
}

// Show renders `hermes config show` (no managed banner / skill settings / project root).
func Show(cfg *pyval.Map) string {
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(Color("┌─────────────────────────────────────────────────────────┐", ColorCyan) + "\n")
	b.WriteString(Color("│              ☤ Hermes Configuration                    │", ColorCyan) + "\n")
	b.WriteString(Color("└─────────────────────────────────────────────────────────┘", ColorCyan) + "\n")

	b.WriteString(section("Paths"))
	fmt.Fprintf(&b, "  Config:       %s\n", home.ConfigPath())
	fmt.Fprintf(&b, "  Secrets:      %s\n", home.EnvPath())
	fmt.Fprintf(&b, "  Install:      %s\n", version.InstallDir())

	b.WriteString(section("API Keys"))
	for _, kv := range showAPIKeys {
		v, ok := GetEnvValue(kv[0])
		fmt.Fprintf(&b, "  %-14s %s\n", kv[1], redactKey(v, ok))
	}
	av, aok := GetEnvValue("ANTHROPIC_API_KEY")
	if !aok || av == "" {
		av, aok = GetEnvValue("ANTHROPIC_TOKEN")
	}
	fmt.Fprintf(&b, "  %-14s %s\n", "Anthropic", redactKey(av, aok))

	b.WriteString(section("Model"))
	fmt.Fprintf(&b, "  Model:        %s\n", pyval.Repr(RedactValue(nested(cfg, "model"), 0)))
	defTurns, _ := DefaultValueForKey("agent.max_turns")
	turns := nested(cfg, "agent", "max_turns")
	if turns == nil {
		turns = defTurns
	}
	fmt.Fprintf(&b, "  Max turns:    %s\n", pyval.Str(turns))

	b.WriteString(section("Display"))
	display, _ := cfg.M["display"].(*pyval.Map)
	personality := "none"
	if display != nil {
		if p, ok := display.M["personality"].(string); ok && p != "" {
			personality = p
		}
	}
	fmt.Fprintf(&b, "  Personality:  %s\n", personality)
	showR := any(true)
	bellC, bellP := any(false), any(false)
	var ump *pyval.Map
	if display != nil {
		if v, ok := display.Get("show_reasoning"); ok {
			showR = v
		}
		if v, ok := display.Get("bell_on_complete"); ok {
			bellC = v
		}
		if v, ok := display.Get("bell_on_prompt"); ok {
			bellP = v
		}
		if m, ok := display.M["user_message_preview"].(*pyval.Map); ok {
			ump = m
		}
	}
	fmt.Fprintf(&b, "  Reasoning:    %s\n", onOff(showR, true))
	fmt.Fprintf(&b, "  Bell:         complete=%s, prompt=%s\n", onOff(bellC, false), onOff(bellP, false))
	first, last := 2, 2
	if ump != nil {
		first = asInt(ump.M["first_lines"], 2)
		last = asInt(ump.M["last_lines"], 2)
	}
	fmt.Fprintf(&b, "  User preview: first %d line(s), last %d line(s)\n", first, last)

	b.WriteString(section("Terminal"))
	term, _ := cfg.M["terminal"].(*pyval.Map)
	backend, cwd := "local", "."
	timeout := nested(Defaults(), "terminal", "timeout")
	if term != nil {
		if v, ok := term.M["backend"].(string); ok && v != "" {
			backend = v
		}
		if v, ok := term.M["cwd"].(string); ok && v != "" {
			cwd = v
		}
		if v, ok := term.Get("timeout"); ok {
			timeout = v
		}
	}
	fmt.Fprintf(&b, "  Backend:      %s\n", backend)
	fmt.Fprintf(&b, "  Working dir:  %s\n", cwd)
	fmt.Fprintf(&b, "  Timeout:      %ss\n", pyval.Str(timeout))
	const defaultImg = "nousresearch/hermes-sandbox:desktop"
	const defaultVercel = "vercel/sandbox/universal:latest"
	cfgd := func(names ...string) string {
		for _, n := range names {
			if _, ok := GetEnvValue(n); !ok {
				return "(not set)"
			}
		}
		return "configured"
	}
	switch backend {
	case "docker":
		img := defaultImg
		if term != nil {
			if v, ok := term.M["docker_image"].(string); ok && v != "" {
				img = v
			}
		}
		fmt.Fprintf(&b, "  Docker image: %s\n", img)
	case "modal":
		img := defaultImg
		if term != nil {
			if v, ok := term.M["modal_image"].(string); ok && v != "" {
				img = v
			}
		}
		fmt.Fprintf(&b, "  Modal image:  %s\n", img)
		fmt.Fprintf(&b, "  Modal token:  %s\n", cfgd("MODAL_TOKEN_ID"))
	case "daytona":
		img := defaultImg
		if term != nil {
			if v, ok := term.M["daytona_image"].(string); ok && v != "" {
				img = v
			}
		}
		fmt.Fprintf(&b, "  Daytona image: %s\n", img)
		fmt.Fprintf(&b, "  API key:      %s\n", cfgd("DAYTONA_API_KEY"))
	case "vercel_sandbox":
		img := defaultVercel
		if term != nil {
			if v, ok := term.M["vercel_runtime"].(string); ok && v != "" {
				img = v
			} else if v, ok := term.M["vercel_image"].(string); ok && v != "" {
				img = v
			}
		}
		auth := "(not set)"
		if _, ok := GetEnvValue("VERCEL_OIDC_TOKEN"); ok {
			auth = "configured"
		} else if _, ok := GetEnvValue("VERCEL_TOKEN"); ok {
			if _, ok2 := GetEnvValue("VERCEL_PROJECT_ID"); ok2 {
				if _, ok3 := GetEnvValue("VERCEL_TEAM_ID"); ok3 {
					auth = "configured"
				}
			}
		}
		fmt.Fprintf(&b, "  Vercel image:   %s\n", img)
		fmt.Fprintf(&b, "  Vercel auth:    %s\n", auth)
	case "ssh":
		host, _ := GetEnvValue("TERMINAL_SSH_HOST")
		user, _ := GetEnvValue("TERMINAL_SSH_USER")
		if host == "" {
			host = "(not set)"
		}
		if user == "" {
			user = "(not set)"
		}
		fmt.Fprintf(&b, "  SSH host:     %s\n", host)
		fmt.Fprintf(&b, "  SSH user:     %s\n", user)
	}

	b.WriteString(section("Timezone"))
	tz := ""
	if v, ok := cfg.M["timezone"].(string); ok {
		tz = v
	}
	if tz == "" {
		fmt.Fprintf(&b, "  Timezone:     %s\n", Color("(server-local)", ColorDim))
	} else {
		fmt.Fprintf(&b, "  Timezone:     %s\n", tz)
	}

	b.WriteString(section("Context Compression"))
	comp, _ := cfg.M["compression"].(*pyval.Map)
	enabled := true
	threshold, target := 0.50, 0.20
	protectLast, protectFirst := 20, 3
	if comp != nil {
		if v, ok := comp.M["enabled"].(bool); ok {
			enabled = v
		}
		threshold = asFloat(comp.M["threshold"], 0.50)
		target = asFloat(comp.M["target_ratio"], 0.20)
		protectLast = asInt(comp.M["protect_last_n"], 20)
		protectFirst = asInt(comp.M["protect_first_n"], 3)
	}
	if enabled {
		fmt.Fprintf(&b, "  Enabled:      yes\n")
		fmt.Fprintf(&b, "  Threshold:    %s%%\n", strconv.Itoa(int(threshold*100+0.5)))
		if comp != nil {
			if tt := asInt(comp.M["threshold_tokens"], 0); tt > 0 {
				fmt.Fprintf(&b, "  Token cap:    %s tokens (takes lower of ratio vs absolute)\n", comma(tt))
			}
		}
		fmt.Fprintf(&b, "  Target ratio: %s%% of threshold preserved\n", strconv.Itoa(int(target*100+0.5)))
		fmt.Fprintf(&b, "  Protect last: %d messages\n", protectLast)
		fmt.Fprintf(&b, "  Protect first: %d non-system head messages\n", protectFirst)
		aux := nested(cfg, "auxiliary", "compression")
		model := ""
		prov := "auto"
		if am, ok := aux.(*pyval.Map); ok {
			if v, ok := am.M["model"].(string); ok {
				model = v
			}
			if v, ok := am.M["provider"].(string); ok && v != "" {
				prov = v
			}
		}
		if model == "" {
			model = "(auto)"
		}
		fmt.Fprintf(&b, "  Model:        %s\n", model)
		if prov != "auto" {
			fmt.Fprintf(&b, "  Provider:     %s\n", prov)
		}
	} else {
		fmt.Fprintf(&b, "  Enabled:      no\n")
	}

	b.WriteString(section("Messaging Platforms"))
	for _, kv := range [][2]string{{"Telegram", "TELEGRAM_BOT_TOKEN"}, {"Discord", "DISCORD_BOT_TOKEN"}} {
		_, ok := GetEnvValue(kv[1])
		state := "configured"
		if !ok {
			state = Color("not configured", ColorDim)
		}
		fmt.Fprintf(&b, "  %-13s %s\n", kv[0]+":", state)
	}

	b.WriteByte('\n')
	b.WriteString(Color(strings.Repeat("─", 60), ColorDim) + "\n")
	b.WriteString(Color("  hermes config edit     # Edit config file", ColorDim) + "\n")
	b.WriteString(Color("  hermes config set <key> <value>", ColorDim) + "\n")
	b.WriteString(Color("  hermes setup           # Run setup wizard", ColorDim) + "\n")
	b.WriteByte('\n')
	return b.String()
}

func comma(n int) string {
	s := strconv.Itoa(n)
	if n < 1000 {
		return s
	}
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	return s + "," + strings.Join(parts, ",")
}
