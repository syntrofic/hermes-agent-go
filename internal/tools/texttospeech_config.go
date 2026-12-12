package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

//go:embed tts_find_voices.json
var ttsFindVoicesSchema []byte

// Keep a single profile snapshot for the entire request. Speech is a separate
// service from inference: an inference API key cannot opt a user into paid TTS.
type speechConfig struct {
	dir, provider string
	cfg           *pyval.Map
}

func loadSpeechConfig(env Env) speechConfig {
	dir := env.HermesHome
	if dir == "" {
		dir = home.Dir()
	}
	cfg, _ := config.LoadUser(filepath.Join(dir, "config.yaml"))
	s := speechConfig{dir: dir, cfg: cfg}
	s.provider = strings.ToLower(s.text("provider"))
	switch {
	case ttsProviderOverride != "":
		s.provider = ttsProviderOverride
	case ttsOpenAIBase != "":
		s.provider = "openai" // injected transport in tests
	case s.provider == "":
		s.provider = "edge"
	}
	return s
}

func (s speechConfig) value(path ...string) any {
	if s.cfg == nil {
		return nil
	}
	v, _ := config.GetNested(s.cfg, append([]string{"tts"}, path...))
	return v
}

func (s speechConfig) text(path ...string) string {
	v, _ := s.value(path...).(string)
	return strings.TrimSpace(v)
}

func (s speechConfig) elevenLabs() tts.ElevenLabsOpts {
	base := s.text("elevenlabs", "base_url")
	voice := s.text("elevenlabs", "voice_id")
	model := s.text("elevenlabs", "model_id")
	if ttsElevenLabsBase != "" {
		base = ttsElevenLabsBase
	}
	if ttsElevenLabsVoiceID != "" {
		voice = ttsElevenLabsVoiceID
	}
	if ttsElevenLabsModelID != "" {
		model = ttsElevenLabsModelID
	}
	return tts.ElevenLabsOpts{BaseURL: tts.ElevenLabsAPIBase(base) + "/v1", APIKey: elevenLabsAPIKey(), VoiceID: voice, ModelID: model}
}

func (s speechConfig) searchVoices(raw any) string {
	find, ok := raw.(map[string]any)
	if !ok {
		return ttsErr(`find_voices must be an object, e.g. {"query": "orc"}`)
	}
	if s.provider != "elevenlabs" {
		return ttsErr("find_voices needs tts.provider: elevenlabs")
	}
	opts := s.elevenLabs()
	if opts.APIKey == "" {
		return ttsErr("ELEVENLABS_API_KEY not set. Get one at https://elevenlabs.io/")
	}
	result, err := tts.FindElevenLabsVoices(context.Background(), find, opts)
	if err != nil {
		return ttsErr(err.Error())
	}
	return officialJSON(result)
}

func speechSchema(fn map[string]any, env Env) {
	cfg := loadSpeechConfig(env)
	dir := cfg.dir
	if env.HermesHome == "" {
		dir = home.Display()
	} else {
		user := env.Home
		if user == "" {
			user, _ = os.UserHomeDir()
		}
		if user != "" && strings.HasPrefix(dir, user+string(filepath.Separator)) {
			dir = "~" + strings.TrimPrefix(dir, user)
		}
	}
	params := fn["parameters"].(map[string]any)
	props := params["properties"].(map[string]any)
	props["output_path"].(map[string]any)["description"] = "Optional custom file path to save the audio. Defaults to " + dir + "/audio_cache/<timestamp>.mp3"
	if cfg.provider != "elevenlabs" {
		return
	}
	var search map[string]any
	if err := json.Unmarshal(ttsFindVoicesSchema, &search); err != nil {
		panic(err)
	}
	props["find_voices"] = search
	props["voice_id"] = map[string]any{"type": "string", "description": "ElevenLabs voice for this audio (a voice_id from find_voices). Omit to use the user's configured voice."}
	params["required"] = []any{}
	const original = "Voice and provider are user-configured (built-in providers like edge/openai or custom command providers under tts.providers.<name>), not model-selected."
	const specialized = "The provider is user-configured (ElevenLabs); pick a voice per call with voice_id, found with find_voices (one character per voice, e.g. for game NPCs)."
	fn["description"] = strings.Replace(fn["description"].(string), original, specialized, 1)
}

func deferredFunction(name string, env Env) (map[string]any, error) {
	fn, err := RegistryFunction(name)
	if err == nil && name == "text_to_speech" {
		speechSchema(fn, env)
	}
	return fn, err
}
