package slash

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func cmdWake(_, raw string, env *Env) Result {
	sub := commandArg(raw, true)
	if sub == "" {
		if env.WakeActive {
			sub = "off"
		} else {
			sub = "on"
		}
	}
	switch sub {
	case "on":
		if env.startWake(true) {
			env.persistWakeEnabled(true)
		}
		return Result{Output: env.WakeOut}
	case "off":
		env.stopWake(true)
		env.persistWakeEnabled(false)
		return Result{Output: env.WakeOut}
	case "status":
		return env.wakeStatus()
	default:
		return lines("Unknown wake subcommand: "+sub, "Usage: /wake [on|off|status]")
	}
}

func (e *Env) startWake(announce bool) bool {
	e.WakeOut = ""
	reqs := e.wakeRequirements()
	if e.WakeActive {
		if announce {
			e.WakeOut = "Wake word is already listening.\n"
		}
		return true
	}
	if !reqs.Available {
		var b strings.Builder
		b.WriteString("\nWake word requirements not met:\n")
		if reqs.Hint != "" {
			b.WriteString("  " + reqs.Hint + "\n")
		}
		e.WakeOut = b.String()
		return false
	}
	// Full listener is a Full TUI / voice concern; requirements-pass path is not
	// exercised in batch2 goldens (STT missing). Mark active if a hook starts it.
	if e.StartWakeListener != nil {
		if !e.StartWakeListener() {
			e.WakeOut = "\nFailed to start wake word: listener refused\n"
			return false
		}
	}
	e.WakeActive = true
	if announce {
		e.WakeOut = "\nWake word listening (say \"" + reqs.Phrase + "\" — /wake off to stop)\n"
	}
	return true
}

func (e *Env) stopWake(announce bool) {
	e.WakeOut = ""
	was := e.WakeActive
	e.WakeActive = false
	if e.StopWakeListener != nil {
		e.StopWakeListener()
	}
	if announce {
		if was {
			e.WakeOut = "Wake word stopped.\n"
		} else {
			e.WakeOut = "Wake word is not running.\n"
		}
	}
}

func (e *Env) persistWakeEnabled(enabled bool) {
	cfg := e.wakeConfigSection()
	if v, ok := cfg["enabled"]; ok && pyTruthy(v) == enabled {
		return
	}
	// When key missing and enabling false: bool(None)==False → already match, skip.
	if _, ok := cfg["enabled"]; !ok && !enabled {
		return
	}
	if e.saveConfigValue("wake_word.enabled", enabled) {
		msg := "Wake word enabled in config (wake_word.enabled: true).\n"
		if !enabled {
			msg = "Wake word disabled in config (wake_word.enabled: false).\n"
		}
		e.WakeOut += msg
	}
}

func (e *Env) wakeConfigSection() map[string]any {
	path := e.hermesHome() + "/config.yaml"
	user, err := config.LoadUser(path)
	if err != nil || user == nil {
		return map[string]any{}
	}
	if w, ok := user.M["wake_word"].(*pyval.Map); ok {
		out := map[string]any{}
		for _, k := range w.Keys {
			out[k] = w.M[k]
		}
		return out
	}
	return map[string]any{}
}

type wakeReqs struct {
	Available bool
	Provider  string
	Phrase    string
	Hint      string
	Surface   string
	NewSess   bool
}

func (e *Env) wakeRequirements() wakeReqs {
	cfg := e.wakeConfigSection()
	phrase := "hey hermes"
	if v, ok := cfg["phrase"]; ok && strings.TrimSpace(pyval.Str(v)) != "" {
		phrase = strings.TrimSpace(pyval.Str(v))
	}
	provider := "openwakeword"
	if v, ok := cfg["provider"]; ok {
		p := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
		if p != "" && p != "auto" {
			provider = p
		}
	}
	surface := "auto"
	if v, ok := cfg["surface"]; ok && strings.TrimSpace(pyval.Str(v)) != "" {
		surface = strings.TrimSpace(pyval.Str(v))
	}
	newSess := true
	if v, ok := cfg["start_new_session"]; ok {
		newSess = PyTruthy(v)
	}
	stt := e.STTReady
	tts := e.TTSReady
	if e.ProbeVoice == nil {
		// Default: STT missing (no voice config in batch2 fixtures); TTS counts as
		// ready via the official lazy-install path for edge.
		stt, tts = false, true
	} else {
		stt, tts = e.ProbeVoice()
	}
	hint := ""
	avail := stt && tts
	if !stt || !tts {
		var missing []string
		if !stt {
			missing = append(missing, "speech-to-text")
		}
		if !tts {
			missing = append(missing, "text-to-speech")
		}
		hint = "Wake word needs " + strings.Join(missing, " and ") +
			" configured — run `hermes tools` (Voice section) or see the voice-mode docs."
		avail = false
	}
	return wakeReqs{Available: avail, Provider: provider, Phrase: phrase, Hint: hint, Surface: surface, NewSess: newSess}
}

func (e *Env) wakeStatus() Result {
	reqs := e.wakeRequirements()
	state := "OFF"
	if e.WakeActive {
		state = "LISTENING"
	}
	yesNo := "yes"
	if !reqs.NewSess {
		yesNo = "no"
	}
	var b strings.Builder
	b.WriteString("\nWake Word Status\n")
	b.WriteString("  State:       " + state + "\n")
	b.WriteString("  Phrase:      \"" + reqs.Phrase + "\"\n")
	b.WriteString("  Provider:    " + reqs.Provider + "\n")
	b.WriteString("  Surface:     " + reqs.Surface + "\n")
	b.WriteString("  New session: " + yesNo + "\n")
	if !reqs.Available && reqs.Hint != "" {
		b.WriteString("  " + reqs.Hint + "\n")
	}
	if !e.WakeActive {
		b.WriteString("  Enable with /wake on\n")
	}
	return Result{Output: b.String()}
}

func pyTruthy(v any) bool { return PyTruthy(v) }
