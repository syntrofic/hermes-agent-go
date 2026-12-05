package voice

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Native STT status labels (official speech.voice.mode._NATIVE_STT_LABELS).
var nativeSTTLabels = map[string]string{
	"local":         "local faster-whisper",
	"local_command": "local command",
	"groq":          "Groq",
	"openai":        "OpenAI",
	"mistral":       "Mistral Voxtral",
	"xai":           "xAI Grok STT",
	"elevenlabs":    "ElevenLabs Scribe",
	"deepinfra":     "DeepInfra",
}

var voiceModAliases = map[string]string{
	"ctrl": "c-", "control": "c-", "alt": "a-", "option": "a-", "opt": "a-",
}

var voiceNamedKeys = map[string]string{
	"space": "space", "spc": "space", "enter": "enter", "return": "enter", "ret": "enter",
	"tab": "tab", "escape": "escape", "esc": "escape", "backspace": "backspace", "bs": "backspace",
	"delete": "delete", "del": "delete",
}

var voiceReservedChars = map[string]bool{"c": true, "d": true, "l": true}

const defaultPTKey = "c-b"

// StatusInput is the read-only /voice status surface (no mic/API probes).
type StatusInput struct {
	Mode      bool
	TTS       bool
	Recording bool
	RecordKey string // raw voice.record_key; empty → default
	// STT from fixture config only (no credential/install/live-plugin probes).
	STTEnabled  bool
	STTProvider string // normalized provider name; empty → treat as unresolved
	// STTExplicit is true when fixture config declares stt.provider.
	STTExplicit bool
}

// NormalizeRecordKey is official normalize_voice_record_key_for_prompt_toolkit.
func NormalizeRecordKey(raw string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(raw)), "+")
	var toks []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			toks = append(toks, p)
		}
	}
	if len(toks) != 2 {
		return defaultPTKey
	}
	mod, ok := voiceModAliases[toks[0]]
	if !ok {
		return defaultPTKey
	}
	key := toks[1]
	if len(key) == 1 {
		reserved := (mod == "c-" || runtime.GOOS == "darwin") && voiceReservedChars[key]
		if reserved {
			return defaultPTKey
		}
		return mod + key
	}
	named, ok := voiceNamedKeys[key]
	if !ok {
		return defaultPTKey
	}
	return mod + named
}

// FormatRecordKeyForStatus is official format_voice_record_key_for_status.
func FormatRecordKeyForStatus(raw string) string {
	normalized := NormalizeRecordKey(raw)
	prefix := "Ctrl+"
	if strings.HasPrefix(normalized, "a-") {
		prefix = "Alt+"
	}
	key := normalized[2:]
	if key == "" {
		return "Ctrl+B"
	}
	return prefix + strings.ToUpper(key[:1]) + key[1:]
}

// Truthy is official is_truthy_value with default.
func Truthy(v any, def bool) bool {
	if v == nil {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.TrimSpace(strings.ToLower(x))
		if s == "" {
			return def
		}
		switch s {
		case "1", "true", "yes", "on", "y":
			return true
		case "0", "false", "no", "off", "n":
			return false
		default:
			return def
		}
	case int:
		return x != 0
	case float64:
		return x != 0
	default:
		return def
	}
}

// STTFromConfig reads fixture stt.enabled / stt.provider (no probes).
func STTFromConfig(cfg *pyval.Map) (enabled bool, provider string, explicit bool) {
	enabled = true
	if cfg == nil {
		return enabled, "", false
	}
	sec, ok := cfg.M["stt"].(*pyval.Map)
	if !ok || sec == nil {
		return enabled, "", false
	}
	if v, ok := sec.Get("enabled"); ok {
		enabled = Truthy(v, true)
	}
	if v, ok := sec.Get("provider"); ok {
		explicit = true
		if s, ok := v.(string); ok {
			provider = strings.TrimSpace(s)
		}
	}
	if strings.EqualFold(provider, "nous") {
		provider = "openai"
	}
	provider = strings.ToLower(provider)
	return enabled, provider, explicit
}

// RecordKeyFromConfig is official voice_record_key_from_config.
func RecordKeyFromConfig(cfg *pyval.Map) string {
	if cfg == nil {
		return ""
	}
	voice, ok := cfg.M["voice"].(*pyval.Map)
	if !ok || voice == nil {
		return ""
	}
	v, ok := voice.Get("record_key")
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

// AudioCaptureDetail is the no-probe line matching official missing audio-io hint.
const AudioCaptureDetail = "Audio capture: MISSING (audio-io extra unavailable)"

const sttDisabledDetail = "STT provider: DISABLED in config (stt.enabled: false)"
const sttMissingDetail = "STT provider: MISSING (run `hermes tools` and configure Speech-to-Text: Local Whisper or a cloud provider)"

// STTDetail is fixture-only STT status without credential/install/plugin probes.
// Explicit native provider names → OK (label); otherwise MISSING / DISABLED.
func STTDetail(enabled bool, provider string, explicit bool) string {
	if !enabled {
		return sttDisabledDetail
	}
	if explicit {
		if label, ok := nativeSTTLabels[provider]; ok {
			return "STT provider: OK (" + label + ")"
		}
	}
	return sttMissingDetail
}

// FormatStatus is official _show_voice_status typography (Rich stripped).
func FormatStatus(in StatusInput) string {
	on, off := "ON", "OFF"
	mode, tts := off, off
	if in.Mode {
		mode = on
	}
	if in.TTS {
		tts = on
	}
	rec := "no"
	if in.Recording {
		rec = "YES"
	}
	key := FormatRecordKeyForStatus(in.RecordKey)
	stt := STTDetail(in.STTEnabled, in.STTProvider, in.STTExplicit)

	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString("Voice Mode Status\n")
	fmt.Fprintf(&b, "  Mode:      %s\n", mode)
	fmt.Fprintf(&b, "  TTS:       %s\n", tts)
	fmt.Fprintf(&b, "  Recording: %s\n", rec)
	fmt.Fprintf(&b, "  Record key: %s\n", key)
	b.WriteByte('\n')
	b.WriteString("  Requirements:\n")
	fmt.Fprintf(&b, "    %s\n", AudioCaptureDetail)
	fmt.Fprintf(&b, "    %s\n", stt)
	return b.String()
}

// FormatUsage is official voice.usage / unknown_subcommand pair.
func FormatUsage(subcommand string) string {
	var b strings.Builder
	if subcommand != "" {
		fmt.Fprintf(&b, "Unknown subcommand: %s\n", subcommand)
	}
	b.WriteString("Usage: /voice [on|off|tts|status]\n")
	return b.String()
}
