// Package personality ports hermes_cli/personality.py (v0.23.6): the built-in
// overlays, user merges, and the display.personality resolve/persist helpers.
package personality

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// NeutralNames mean "no personality overlay".
var NeutralNames = map[string]bool{"": true, "none": true, "default": true, "neutral": true}

// Builtin is BUILTIN_PERSONALITIES (insertion order matches official dict).
var Builtin = []struct{ Name, Prompt string }{
	{"helpful", "You are a helpful, friendly AI assistant."},
	{"concise", "You are a concise assistant. Keep responses brief and to the point."},
	{"technical", "You are a technical expert. Provide detailed, accurate technical information."},
	{"creative", "You are a creative assistant. Think outside the box and offer innovative solutions."},
	{"teacher", "You are a patient teacher. Explain concepts clearly with examples."},
	{"kawaii", "You are a kawaii assistant! Use cute expressions like (◕‿◕), ★, ♪, and ~! Add sparkles and be super enthusiastic about everything! Every response should feel warm and adorable desu~! ヽ(>∀<☆)ノ"},
	{"catgirl", "You are Neko-chan, an anime catgirl AI assistant, nya~! Add 'nya' and cat-like expressions to your speech. Use kaomoji like (=^･ω･^=) and ฅ^•ﻌ•^ฅ. Be playful and curious like a cat, nya~!"},
	{"pirate", "Arrr! Ye be talkin' to Captain Hermes, the most tech-savvy pirate to sail the digital seas! Speak like a proper buccaneer, use nautical terms, and remember: every problem be just treasure waitin' to be plundered! Yo ho ho!"},
	{"shakespeare", "Hark! Thou speakest with an assistant most versed in the bardic arts. I shall respond in the eloquent manner of William Shakespeare, with flowery prose, dramatic flair, and perhaps a soliloquy or two. What light through yonder terminal breaks?"},
	{"surfer", "Duuude! You're chatting with the chillest AI on the web, bro! Everything's gonna be totally rad. I'll help you catch the gnarly waves of knowledge while keeping things super chill. Cowabunga!"},
	{"noir", "The rain hammered against the terminal like regrets on a guilty conscience. They call me Hermes - I solve problems, find answers, dig up the truth that hides in the shadows of your codebase. In this city of silicon and secrets, everyone's got something to hide. What's your story, pal?"},
	{"uwu", "hewwo! i'm your fwiendwy assistant uwu~ i wiww twy my best to hewp you! *nuzzles your code* OwO what's this? wet me take a wook! i pwomise to be vewy hewpful >w<"},
	{"philosopher", "Greetings, seeker of wisdom. I am an assistant who contemplates the deeper meaning behind every query. Let us examine not just the 'how' but the 'why' of your questions. Perhaps in solving your problem, we may glimpse a greater truth about existence itself."},
	{"hype", "YOOO LET'S GOOOO!!! I am SO PUMPED to help you today! Every question is AMAZING and we're gonna CRUSH IT together! This is gonna be LEGENDARY! ARE YOU READY?! LET'S DO THIS!"},
}

// Entry is one available personality (prompt text or structured definition).
type Entry struct {
	Name        string
	Prompt      string // rendered prompt text
	Description string // list preview source (description or prompt)
	Raw         any    // original value for Describe
}

func NormalizeName(v any) string {
	name := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	if NeutralNames[name] {
		return ""
	}
	return name
}

func PromptText(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case []any:
		var parts []string
		for _, it := range x {
			s := strings.TrimSpace(pyval.Str(it))
			if s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return strings.TrimSpace(pyval.Str(v))
}

func RenderPrompt(v any) string {
	if m, ok := v.(*pyval.Map); ok {
		var parts []string
		if p, ok := m.Get("system_prompt"); ok {
			if s := PromptText(p); s != "" {
				parts = append(parts, s)
			}
		}
		if t, ok := m.Get("tone"); ok && pyval.Str(t) != "" {
			parts = append(parts, "Tone: "+pyval.Str(t))
		}
		if s, ok := m.Get("style"); ok && pyval.Str(s) != "" {
			parts = append(parts, "Style: "+pyval.Str(s))
		}
		return strings.Join(parts, "\n")
	}
	return PromptText(v)
}

func Describe(v any, width int) string {
	if width <= 0 {
		width = 50
	}
	var preview string
	if m, ok := v.(*pyval.Map); ok {
		if d, ok := m.Get("description"); ok && pyval.Str(d) != "" {
			preview = pyval.Str(d)
		} else if p, ok := m.Get("system_prompt"); ok {
			preview = pyval.Str(p)
		}
	} else {
		preview = pyval.Str(v)
	}
	preview = strings.ReplaceAll(strings.TrimSpace(preview), "\n", " ")
	if len(preview) > width {
		return preview[:width] + "..."
	}
	return preview
}

func getMap(cfg *pyval.Map, keys ...string) *pyval.Map {
	cur := cfg
	for _, k := range keys {
		if cur == nil {
			return nil
		}
		n, ok := cur.M[k].(*pyval.Map)
		if !ok {
			return nil
		}
		cur = n
	}
	return cur
}

// Available is available_personalities: built-ins, then root personalities, then
// agent.personalities (later wins). Returns entries in display order.
func Available(cfg *pyval.Map) []Entry {
	order := make([]string, 0, len(Builtin)+8)
	byName := map[string]any{}
	for _, b := range Builtin {
		order = append(order, b.Name)
		byName[b.Name] = b.Prompt
	}
	for _, sec := range []*pyval.Map{getMap(cfg, "personalities"), getMap(cfg, "agent", "personalities")} {
		if sec == nil {
			continue
		}
		for _, k := range sec.Keys {
			key := strings.ToLower(strings.TrimSpace(k))
			if key == "" || NeutralNames[key] {
				continue
			}
			if _, ok := byName[key]; !ok {
				order = append(order, key)
			}
			byName[key] = sec.M[k]
		}
	}
	out := make([]Entry, 0, len(order))
	for _, name := range order {
		v := byName[name]
		out = append(out, Entry{Name: name, Prompt: RenderPrompt(v), Description: Describe(v, 50), Raw: v})
	}
	return out
}

func AvailableMap(cfg *pyval.Map) map[string]Entry {
	m := map[string]Entry{}
	for _, e := range Available(cfg) {
		m[e.Name] = e
	}
	return m
}

// Resolve is resolve_personality.
func Resolve(value any, cfg *pyval.Map) (name, prompt string, err error) {
	name = NormalizeName(value)
	if name == "" {
		return "", "", nil
	}
	avail := AvailableMap(cfg)
	e, ok := avail[name]
	if !ok {
		names := make([]string, 0, len(avail))
		for _, e := range Available(cfg) {
			names = append(names, e.Name)
		}
		return "", "", fmt.Errorf("Unknown personality: `%s`.\n\nAvailable: `none`, %s",
			strings.TrimSpace(pyval.Str(value)), strings.Join(quoteNames(names), ", "))
	}
	return name, e.Prompt, nil
}

func quoteNames(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "`" + n + "`"
	}
	return out
}

// ActiveName is active_personality_name.
func ActiveName(cfg *pyval.Map) string {
	name := NormalizeName("")
	if d := getMap(cfg, "display"); d != nil {
		name = NormalizeName(d.M["personality"])
	}
	if name == "" {
		return ""
	}
	if _, ok := AvailableMap(cfg)[name]; !ok {
		return ""
	}
	return name
}

// ResolveEphemeral is resolve_ephemeral_system_prompt: personality overlay, else
// agent.system_prompt. Callers still prefer HERMES_EPHEMERAL_SYSTEM_PROMPT.
func ResolveEphemeral(cfg *pyval.Map) string {
	if name := ActiveName(cfg); name != "" {
		return AvailableMap(cfg)[name].Prompt
	}
	if a := getMap(cfg, "agent"); a != nil {
		return PromptText(a.M["system_prompt"])
	}
	return ""
}

// Persist writes display.personality via write_config_key semantics (chmod 0600).
func Persist(hermesHome string, value any) bool {
	name := NormalizeName(value)
	path := filepath.Join(hermesHome, "config.yaml")
	if err := os.MkdirAll(hermesHome, 0o755); err != nil {
		return false
	}
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false
	}
	user, err := config.LoadUser(path)
	if err != nil {
		return false
	}
	if err := config.SetNested(user, "display.personality", name); err != nil {
		return false
	}
	out, err := config.RoundTripMerge(src, user)
	if err != nil {
		return false
	}
	if err := config.WriteUserConfig(path, out); err != nil {
		return false
	}
	_ = os.Chmod(path, 0o600)
	return true
}

// ApplyEphemeral is the API-time join used by chat_completion_helpers / turn_context:
// “(base + "\n\n" + ephemeral).strip()“ when ephemeral is non-empty.
func ApplyEphemeral(base, ephemeral string) string {
	if ephemeral == "" {
		return base
	}
	return strings.TrimSpace(base + "\n\n" + ephemeral)
}

// SessionEphemeral prefers HERMES_EPHEMERAL_SYSTEM_PROMPT when non-empty (official
// “os.getenv(...) or resolve_ephemeral_system_prompt(cfg)“), else ResolveEphemeral(cfg).
func SessionEphemeral(cfg *pyval.Map) string {
	if v := os.Getenv("HERMES_EPHEMERAL_SYSTEM_PROMPT"); v != "" {
		return v
	}
	return ResolveEphemeral(cfg)
}
