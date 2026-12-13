// Package nous ports hermes_cli/nous_subscription.py display helpers for portal info/tools.
package nous

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

// Feature is NousFeatureState.
type Feature struct {
	Key, Label, CurrentProvider      string
	IncludedByDefault                bool
	Available, Active, ManagedByNous bool
	DirectOverride, ToolsetEnabled   bool
	ExplicitConfigured               bool
}

// Features is NousSubscriptionFeatures.
type Features struct {
	Subscribed, NousAuthPresent, ProviderIsNous bool
	Items                                       []Feature // _FEATURE_ORDER
}

type featureSpec struct {
	label, coverage, gateway string
	included                 bool
	section, field           string // empty section = no selection field (modal)
	defaultDirectEnv         []string
}

var featureTable = []struct {
	key  string
	spec featureSpec
}{
	{"web", featureSpec{"Web tools", "firecrawl", "firecrawl", true, "web", "backend", []string{"PARALLEL_API_KEY", "TAVILY_API_KEY", "PERPLEXITY_API_KEY", "FIRECRAWL_API_KEY", "FIRECRAWL_API_URL"}}},
	{"image_gen", featureSpec{"Image generation", "fal", "fal-queue", true, "image_gen", "provider", nil}},
	{"video_gen", featureSpec{"Video generation", "fal-video", "fal-queue", false, "video_gen", "provider", nil}},
	{"tts", featureSpec{"OpenAI TTS", "openai-audio", "openai-audio", true, "tts", "provider", []string{"ELEVENLABS_API_KEY"}}},
	{"stt", featureSpec{"Speech-to-text", "openai-audio", "openai-audio", true, "stt", "provider", []string{"GROQ_API_KEY", "MISTRAL_API_KEY"}}},
	{"browser", featureSpec{"Browser automation", "browser-use", "browser-use", true, "browser", "cloud_provider", []string{"BROWSER_USE_API_KEY", "BROWSERBASE_API_KEY"}}},
	{"modal", featureSpec{"Modal execution", "modal", "modal", false, "", "", nil}},
}

var providerLabels = map[string]map[string]string{
	"browser": {"browserbase": "Browserbase", "browser-use": "Browser Use", "firecrawl": "Firecrawl", "local": "Local browser"},
	"tts":     {"openai": "OpenAI TTS", "elevenlabs": "ElevenLabs", "edge": "Edge TTS", "xai": "xAI TTS", "mistral": "Mistral Voxtral TTS", "neutts": "NeuTTS"},
	"stt":     {"openai": "OpenAI Whisper", "groq": "Groq Whisper", "mistral": "Mistral Voxtral Transcribe", "local": "Local faster-whisper"},
}

func providerLabel(kind, current, def string) string {
	m := providerLabels[kind]
	if current == "" {
		current = def
	}
	if l, ok := m[current]; ok {
		return l
	}
	if current != "" {
		return current
	}
	return m[def]
}

func section(cfg *pyval.Map, key string) *pyval.Map {
	if cfg == nil {
		return pyval.NewMap()
	}
	v, _ := cfg.Get(key)
	if m, ok := v.(*pyval.Map); ok {
		return m
	}
	return pyval.NewMap()
}

func norm(v any, def string) string {
	s := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	if s == "" || s == "None" {
		return def
	}
	// pyval.Str(nil) is "None" — treat non-strings carefully
	if v == nil {
		return def
	}
	if s2, ok := v.(string); ok {
		s = strings.ToLower(strings.TrimSpace(s2))
		if s == "" {
			return def
		}
		return s
	}
	s = strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	if s == "" {
		return def
	}
	return s
}

func envAny(env map[string]string, names ...string) bool {
	for _, n := range names {
		if strings.TrimSpace(env[n]) != "" {
			return true
		}
	}
	return false
}

func usesGateway(sec *pyval.Map) bool {
	if value, ok := sec.M["use_gateway"].(bool); ok {
		return value
	}
	switch strings.ToLower(strings.TrimSpace(pyval.Str(sec.M["use_gateway"]))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func selectedProvider(sec *pyval.Map, nameKey string) string {
	if usesGateway(sec) {
		return "nous"
	}
	v, ok := sec.Get(nameKey)
	if !ok || v == nil {
		return ""
	}
	s := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	if _, isStr := v.(string); !isStr {
		// non-string: official str(value).strip().lower()
		s = strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	}
	return s
}

func toolsetEnabled(cfg *pyval.Map, toolsetKey string) bool {
	view := toolsets.NewView(cfg)
	target := view.Resolve(toolsetKey)
	if len(target) == 0 {
		return false
	}
	pt, _ := cfg.Get("platform_toolsets")
	ptm, ok := pt.(*pyval.Map)
	if !ok || ptm == nil || len(ptm.Keys) == 0 {
		ptm = pyval.NewMap()
		ptm.Set("cli", []any{"hermes-cli"})
	}
	for _, platform := range ptm.Keys {
		raw := ptm.M[platform]
		names, _ := toolsets.ParsePlatformToolsetsValue(raw)
		if len(names) == 0 {
			if d := toolsets.PlatformDefaultToolset(platform); d != "" {
				names = []string{d}
			}
		}
		avail := map[string]bool{}
		for _, n := range names {
			for t := range view.Resolve(n) {
				avail[t] = true
			}
		}
		ok := true
		for t := range target {
			if !avail[t] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func state(key string, f Feature) Feature {
	for _, e := range featureTable {
		if e.key == key {
			f.Key = key
			f.Label = e.spec.label
			f.IncludedByDefault = e.spec.included
			break
		}
	}
	if !f.DirectOverride {
		f.DirectOverride = f.Active && !f.ManagedByNous
	}
	return f
}

// SubscriptionOptions isolates feature detection to one profile's account and
// environment. A nil account represents logged-out or unknown entitlement.
type SubscriptionOptions struct {
	Account *AccountInfo
	Env     map[string]string
}

// GetSubscriptionFeatures is get_nous_subscription_features.
func GetSubscriptionFeatures(cfg *pyval.Map, opt SubscriptionOptions) Features {
	if cfg == nil {
		cfg = pyval.NewMap()
	}
	account := opt.Account
	env := opt.Env
	if env == nil {
		env = map[string]string{}
	}
	authPresent := account != nil && account.LoggedIn
	mv := section(cfg, "model")
	pv, _ := mv.Get("provider")
	providerIsNous := norm(pv, "") == "nous"
	managedTools := account.Entitled()

	enabled := map[string]bool{
		"web": toolsetEnabled(cfg, "web"), "image_gen": toolsetEnabled(cfg, "image_gen"),
		"video_gen": toolsetEnabled(cfg, "video_gen"), "tts": toolsetEnabled(cfg, "tts"),
		"browser": toolsetEnabled(cfg, "browser"), "terminal": toolsetEnabled(cfg, "terminal"),
	}
	selected := map[string]string{}
	useGW := map[string]bool{}
	managed := map[string]bool{}
	for _, e := range featureTable {
		if e.spec.section == "" {
			continue
		}
		sel := selectedProvider(section(cfg, e.spec.section), e.spec.field)
		selected[e.key] = sel
		useGW[e.key] = sel == "nous"
		managed[e.key] = managedTools && account.EntitledFor(e.spec.coverage) &&
			(sel == "" || useGW[e.key])
	}
	directFirecrawl := envAny(env, "FIRECRAWL_API_KEY", "FIRECRAWL_API_URL") && !useGW["web"]
	falOK := envAny(env, "FAL_KEY", "FAL_API_KEY")

	out := Features{
		Subscribed: providerIsNous || authPresent, NousAuthPresent: authPresent, ProviderIsNous: providerIsNous,
	}
	out.Items = append(out.Items,
		webFeature(section(cfg, "web"), enabled["web"], managed["web"], useGW["web"], directFirecrawl, env),
		falFeature("image_gen", enabled["image_gen"], falOK && !useGW["image_gen"], managed["image_gen"], selected["image_gen"]),
		falFeature("video_gen", enabled["video_gen"], falOK && !useGW["video_gen"], managed["video_gen"], selected["video_gen"]),
	)
	tts, stt := audioFeatures(section(cfg, "tts"), section(cfg, "stt"), enabled["tts"], managed, selected, useGW, env)
	out.Items = append(out.Items, tts, stt,
		browserFeature(section(cfg, "browser"), enabled["browser"], managed["browser"], useGW["browser"], directFirecrawl, env),
		modalFeature(section(cfg, "terminal"), enabled["terminal"], managed["modal"], managedTools, env),
	)
	return out
}

func webFeature(web *pyval.Map, toolEnabled, managed, webGW, directFirecrawl bool, env map[string]string) Feature {
	backend := norm(mustGet(web, "backend"), "")
	search := norm(mustGet(web, "search_backend"), "")
	extract := norm(mustGet(web, "extract_backend"), "")
	if backend == "nous" || webGW {
		backend = "firecrawl"
	}
	direct := map[string]bool{
		"exa": envAny(env, "EXA_API_KEY") && !webGW, "firecrawl": directFirecrawl,
		"parallel":   envAny(env, "PARALLEL_API_KEY") && !webGW,
		"tavily":     (envAny(env, "TAVILY_API_KEY") || backend == "tavily" || search == "tavily" || extract == "tavily") && !webGW,
		"perplexity": envAny(env, "PERPLEXITY_API_KEY") && !webGW, "searxng": envAny(env, "SEARXNG_URL"),
	}
	webManaged := managed && ((backend == "firecrawl" && !directFirecrawl) || search == "nous" || extract == "nous")
	active := webManaged || direct[backend] || direct[search] || ((extract == "tavily" || extract == "perplexity") && direct[extract])
	anyDirect := false
	for _, v := range direct {
		if v {
			anyDirect = true
		}
	}
	cur := backend
	if cur == "" {
		cur = search
	}
	if cur == "" {
		cur = extract
	}
	return state("web", Feature{
		Available: managed || anyDirect, Active: toolEnabled && active, ManagedByNous: webManaged,
		ToolsetEnabled: toolEnabled, CurrentProvider: cur, ExplicitConfigured: backend != "" || search != "" || extract != "",
	})
}

func mustGet(m *pyval.Map, k string) any {
	if m == nil {
		return nil
	}
	v, _ := m.Get(k)
	return v
}

func falFeature(key string, toolEnabled, direct, managed bool, selected string) Feature {
	falManaged := toolEnabled && managed && !direct
	label := ""
	if (selected != "" && selected != "nous") || (selected == "" && direct) {
		label = "FAL"
	} else if falManaged || selected == "nous" {
		label = "Nous Subscription"
	}
	return state(key, Feature{
		Available: managed || direct, Active: toolEnabled && (falManaged || direct), ManagedByNous: falManaged,
		ToolsetEnabled: toolEnabled, CurrentProvider: label, ExplicitConfigured: selected != "" || direct,
	})
}

func audioProvider(cfg *pyval.Map, def string, gw bool) string {
	p := norm(mustGet(cfg, "provider"), def)
	if p == "nous" || gw {
		return "openai"
	}
	if p == "" {
		return def
	}
	return p
}

func audioFeatures(ttsCfg, sttCfg *pyval.Map, ttsTool bool, managed map[string]bool, selected map[string]string, useGW map[string]bool, env map[string]string) (Feature, Feature) {
	ttsGW, sttGW := useGW["tts"], useGW["stt"]
	ttsCur := audioProvider(ttsCfg, "edge", ttsGW)
	sttCur := audioProvider(sttCfg, "local", sttGW)
	audioKey := envAny(env, "VOICE_TOOLS_OPENAI_KEY", "OPENAI_API_KEY")
	directOTTS, directOSTT := audioKey && !ttsGW, audioKey && !sttGW
	ttsAvail := map[string]bool{
		"edge": true, "neutts": true, "openai": managed["tts"] || directOTTS,
		"elevenlabs": envAny(env, "ELEVENLABS_API_KEY") && !ttsGW, "mistral": envAny(env, "MISTRAL_API_KEY"),
	}[ttsCur]
	tts := state("tts", Feature{
		Available: ttsAvail, Active: ttsTool && ttsAvail,
		ManagedByNous:  ttsTool && ttsCur == "openai" && managed["tts"] && !directOTTS,
		ToolsetEnabled: ttsTool, CurrentProvider: providerLabel("tts", ttsCur, "edge"),
		ExplicitConfigured: selected["tts"] != "" && selected["tts"] != "edge",
	})
	sttAvail := map[string]bool{
		"local": envAny(env, "HERMES_LOCAL_STT_COMMAND") && !sttGW, "openai": managed["stt"] || directOSTT,
		"groq": envAny(env, "GROQ_API_KEY") && !sttGW, "mistral": envAny(env, "MISTRAL_API_KEY") && !sttGW,
	}[sttCur]
	stt := state("stt", Feature{
		Available: sttAvail, Active: sttAvail, ToolsetEnabled: true,
		ManagedByNous:   sttCur == "openai" && managed["stt"] && !directOSTT,
		CurrentProvider: providerLabel("stt", sttCur, "local"), ExplicitConfigured: selected["stt"] != "",
	})
	return tts, stt
}

func browserFeature(browser *pyval.Map, toolEnabled, managed, browserGW, directFirecrawl bool, env map[string]string) Feature {
	_, explicit := browser.Get("cloud_provider")
	provider := "local"
	if explicit {
		provider = norm(mustGet(browser, "cloud_provider"), "local")
	}
	if provider == "nous" || browserGW {
		provider = "browser-use"
	}
	directBB := envAny(env, "BROWSERBASE_API_KEY") && envAny(env, "BROWSERBASE_PROJECT_ID") && !browserGW
	directBU := envAny(env, "BROWSER_USE_API_KEY") && !browserGW
	localAvail := envAny(env, "HERMES_BROWSER_HARNESS")
	localRunnable := localBrowserRunnable(browser)
	buManaged := toolEnabled && localAvail && managed && !directBU
	var current string
	var available, managedNow bool
	if explicit {
		cloud := map[string]bool{
			"browserbase": localAvail && directBB, "browser-use": localAvail && (managed || directBU),
			"firecrawl": localAvail && directFirecrawl,
		}
		current = provider
		if _, ok := cloud[provider]; !ok {
			current = "local"
		}
		if v, ok := cloud[current]; ok {
			available = v
		} else {
			available = localRunnable
		}
		managedNow = buManaged && current == "browser-use"
	} else if managed || directBU {
		current, available, managedNow = "browser-use", localAvail, buManaged
	} else if directBB {
		current, available, managedNow = "browserbase", localAvail, false
	} else {
		current, available, managedNow = "local", localRunnable, false
	}
	return state("browser", Feature{
		Available: available, Active: toolEnabled && available, ManagedByNous: managedNow,
		ToolsetEnabled: toolEnabled, CurrentProvider: providerLabel("browser", current, "local"), ExplicitConfigured: explicit,
	})
}

func localBrowserRunnable(browser *pyval.Map) bool {
	eng := norm(mustGet(browser, "engine"), "auto")
	if eng == "lightpanda" {
		return true
	}
	// Official chromium_executable: system chromium is only used when pm builds none
	// for this platform (Termux). On normal Linux the pm Chromium pin is required; without
	// it local_runnable is false even if a distro chromium is on PATH.
	return false
}

func modalFeature(terminal *pyval.Map, toolEnabled, managed, managedToolsFlag bool, env map[string]string) Feature {
	backend := norm(mustGet(terminal, "backend"), "local")
	mode := coerceModalMode(mustGet(terminal, "modal_mode"))
	directModal := envAny(env, "MODAL_TOKEN_ID") && envAny(env, "MODAL_TOKEN_SECRET")
	selected := resolveModalSelected(mode, directModal, managed, managedToolsFlag)
	isModal := backend == "modal"
	var available, active, managedNow, directOverride bool
	if !isModal || selected == "managed" || selected == "direct" {
		available, active = true, toolEnabled
		managedNow = selected == "managed" && toolEnabled
		directOverride = isModal && selected == "direct" && toolEnabled
	} else {
		available = (mode == "managed" && managed) || (mode == "direct" && directModal) || (mode == "auto" && (managed || directModal))
	}
	cur := backend
	if isModal {
		cur = "Modal"
	} else if cur == "" {
		cur = "local"
	}
	return state("modal", Feature{
		Available: available, Active: active, ManagedByNous: managedNow, DirectOverride: directOverride,
		ToolsetEnabled: toolEnabled, CurrentProvider: cur, ExplicitConfigured: isModal,
	})
}

func coerceModalMode(v any) string {
	m := norm(v, "auto")
	if m == "direct" || m == "managed" || m == "auto" {
		return m
	}
	return "auto"
}

func resolveModalSelected(mode string, hasDirect, managedReady, managedEnabled bool) string {
	managedOK := managedEnabled && managedReady
	switch mode {
	case "direct":
		if hasDirect {
			return "direct"
		}
		return ""
	case "managed":
		if managedOK {
			return "managed"
		}
		return ""
	default: // auto
		if managedOK {
			return "managed"
		}
		if hasDirect {
			return "direct"
		}
		return ""
	}
}

// AuthStatusLocal is the refresh-free snapshot for portal info (subset).
type AuthStatusLocal struct {
	LoggedIn, FreeTier              bool
	PortalBaseURL, InferenceBaseURL string
}

// GetAuthStatusLocal is filled by a hook; default returns logged-out.
var GetAuthStatusLocal = func() AuthStatusLocal { return AuthStatusLocal{} }
