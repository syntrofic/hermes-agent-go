package tts

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ServiceOptions is created from the active TTS profile only. Tool inputs
// cannot change a service, endpoint or language-model credential.
type ServiceOptions struct {
	Provider, BaseURL, APIKey, Model, Voice, Persona, GroupID string
	Fields                                                    map[string]any
	MaxTextLength                                             int
	Speed                                                     float64
}

func (o ServiceOptions) value(key string, fallback any) any {
	if v, ok := o.Fields[key]; ok && v != nil {
		return v
	}
	return fallback
}
func (o ServiceOptions) number(key string, fallback float64) float64 {
	if n, err := strconv.ParseFloat(fmt.Sprint(o.value(key, fallback)), 64); err == nil {
		return n
	}
	return fallback
}
func (o ServiceOptions) enabled(key string) bool {
	switch strings.ToLower(strings.TrimSpace(fmt.Sprint(o.value(key, false)))) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}
func fallback(s, def string) string {
	if s = strings.TrimSpace(s); s != "" {
		return s
	}
	return def
}
func (o ServiceOptions) base(def string) string {
	return strings.TrimRight(fallback(o.BaseURL, def), "/")
}
func (o ServiceOptions) post(ctx context.Context, endpoint string, body any) (speechReply, error) {
	headers := map[string]string{"Authorization": "Bearer " + o.APIKey}
	if o.Provider == "gemini" {
		headers = map[string]string{"x-goog-api-key": o.APIKey}
	}
	reply, err := speechRequest(ctx, nil, endpoint, headers, body)
	if err != nil {
		return reply, err
	}
	return reply, reply.check(o.Provider+" TTS", o.APIKey)
}

func (o ServiceOptions) Synthesize(ctx context.Context, text, path string) (string, error) {
	if o.APIKey == "" {
		return "", fmt.Errorf("%s API key not set", o.Provider)
	}
	switch o.Provider {
	case "xai":
		return o.xai(ctx, text, path)
	case "minimax":
		return o.minimax(ctx, text, path)
	case "mistral":
		return o.mistral(ctx, text, path)
	case "gemini":
		return o.gemini(ctx, text, path)
	case "deepinfra":
		return o.deepinfra(ctx, text, path)
	}
	return "", fmt.Errorf("unknown TTS provider %q", o.Provider)
}

var xaiBreak = regexp.MustCompile(`^(.{12,120}?[.!?…])\s+(\S)`)
var xaiTags = regexp.MustCompile(`(?i)\[(?:pause|long-pause|hum-tune|laugh|chuckle|giggle|cry|tsk|tongue-click|lip-smack|breath|inhale|exhale|sigh)\]|</?(?:soft|whisper|loud|build-intensity|decrease-intensity|higher-pitch|lower-pitch|slow|fast|sing-song|singing|laugh-speak|emphasis)>`)

func (o ServiceOptions) xai(ctx context.Context, text, path string) (string, error) {
	if o.enabled("auto_speech_tags") || o.Fields["auto_speech_tags"] == nil && o.enabled("speech_tags") {
		if !xaiTags.MatchString(text) {
			text = xaiBreak.ReplaceAllString(text, "$1 [pause] $2")
		}
	}
	lang, _ := o.Fields["language"].(string)
	body := map[string]any{"text": text, "language": fallback(lang, "en"), "voice_id": fallback(o.Voice, "eve")}
	rate, bitrate := int(o.number("sample_rate", 24000)), int(o.number("bit_rate", 128000))
	codec := "mp3"
	if strings.HasSuffix(path, ".wav") {
		codec = "wav"
	}
	if codec != "mp3" || rate != 24000 || bitrate != 128000 {
		format := map[string]any{"codec": codec}
		if rate != 0 {
			format["sample_rate"] = rate
		}
		if codec == "mp3" && bitrate != 0 {
			format["bit_rate"] = bitrate
		}
		body["output_format"] = format
	}
	if speed := min(1.5, max(.7, o.number("speed", o.Speed))); speed != 1 {
		body["speed"] = speed
	}
	if latency := min(2, max(0, int(o.number("optimize_streaming_latency", 0)))); latency != 0 {
		body["optimize_streaming_latency"] = latency
	}
	if o.enabled("text_normalization") {
		body["text_normalization"] = true
	}
	reply, err := o.post(ctx, o.base("https://api.x.ai/v1")+"/tts", body)
	if err != nil {
		return "", err
	}
	return saveAudio(path, reply.body)
}

// MiniMax region selection is atomic. A CN credential is never a fallback
// for a configured global service, or vice versa.
func MiniMaxCredentials(region, base, globalKey, cnKey string) (string, string, error) {
	region = strings.ToLower(strings.TrimSpace(region))
	if region == "" {
		region = "global"
		if globalKey == "" && cnKey != "" {
			region = "cn"
		}
	}
	key, name, endpoint := globalKey, "MINIMAX_API_KEY", "https://api.minimax.io/v1/t2a_v2"
	if region == "cn" {
		key, name, endpoint = cnKey, "MINIMAX_CN_API_KEY", "https://api.minimaxi.com/v1/t2a_v2"
	} else if region != "global" {
		return "", "", fmt.Errorf("tts.minimax.region must be 'global' or 'cn'")
	}
	if key == "" {
		return "", "", fmt.Errorf("%s not set for MiniMax TTS region '%s'", name, region)
	}
	base = fallback(base, endpoint)
	uri, err := url.Parse(base)
	if err != nil {
		return "", "", err
	}
	host := strings.TrimSuffix(strings.ToLower(uri.Hostname()), ".")
	other := ""
	if region == "global" && host == "api.minimaxi.com" {
		other = "cn"
	}
	if region == "cn" && (host == "api.minimax.io" || host == "api.minimax.chat") {
		other = "global"
	}
	if other != "" {
		return "", "", fmt.Errorf("tts.minimax.base_url points to the '%s' MiniMax endpoint but region is '%s'", other, region)
	}
	return base, key, nil
}

func (o ServiceOptions) minimax(ctx context.Context, text, path string) (string, error) {
	u, err := url.Parse(o.BaseURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	if o.GroupID != "" && !q.Has("GroupId") {
		q.Set("GroupId", o.GroupID)
		u.RawQuery = q.Encode()
	}
	nested := strings.Contains(u.Path, "t2a_v2")
	body := map[string]any{"text": text, "model": fallback(o.Model, "speech-02-hd")}
	voice := fallback(o.Voice, "English_expressive_narrator")
	if nested {
		body["voice_setting"] = map[string]any{"voice_id": voice, "speed": o.value("speed", 1), "vol": o.value("vol", 1), "pitch": o.value("pitch", 0), "emotion": o.value("emotion", "neutral")}
		body["audio_setting"] = map[string]any{"sample_rate": o.value("sample_rate", 32000), "bitrate": o.value("bitrate", 128000), "format": "mp3", "channel": 1}
	} else {
		body["voice_id"] = voice
	}
	reply, err := o.post(ctx, u.String(), body)
	if err != nil {
		return "", err
	}
	if !nested && strings.Contains(reply.contentType, "audio/") {
		return saveAudio(path, reply.body)
	}
	var result struct {
		Response struct {
			Code    *int   `json:"status_code"`
			Message string `json:"status_msg"`
		} `json:"base_resp"`
		Data struct{ Audio string }
	}
	if err := json.Unmarshal(reply.body, &result); err != nil {
		return "", fmt.Errorf("MiniMax TTS returned non-JSON data")
	}
	code := -1
	if result.Response.Code != nil {
		code = *result.Response.Code
	}
	if code != 0 {
		return "", fmt.Errorf("MiniMax TTS API error (code %d): %s", code, fallback(strings.ReplaceAll(result.Response.Message, o.APIKey, "[redacted]"), "unknown error"))
	}
	if !nested || result.Data.Audio == "" {
		return "", fmt.Errorf("MiniMax TTS returned empty audio data")
	}
	data, err := hex.DecodeString(strings.Join(strings.Fields(result.Data.Audio), ""))
	if err != nil {
		return "", err
	}
	return saveAudio(path, data)
}

func (o ServiceOptions) mistral(ctx context.Context, text, path string) (string, error) {
	body := map[string]any{"model": fallback(o.Model, "voxtral-mini-tts-2603"), "input": text, "voice_id": fallback(o.Voice, "c69964a6-ab8b-4f8a-9465-ec0925096ec8"), "response_format": formatFromPath(path)}
	endpoint := strings.TrimSuffix(o.base("https://api.mistral.ai"), "/v1") + "/v1/audio/speech"
	reply, err := o.post(ctx, endpoint, body)
	if err != nil {
		return "", err
	}
	var result struct {
		Data string `json:"audio_data"`
	}
	if err = json.Unmarshal(reply.body, &result); err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(result.Data)
	if err != nil {
		return "", err
	}
	return saveAudio(path, data)
}

func (o ServiceOptions) deepinfra(ctx context.Context, text, path string) (string, error) {
	base := o.base("https://api.deepinfra.com/v1/openai")
	model := o.Model
	if model == "" {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		reply, err := speechRequest(ctx, nil, base+"/models?filter=true&sort_by=hermes", map[string]string{"Authorization": "Bearer " + o.APIKey}, nil)
		if err == nil && reply.status == 200 {
			var list struct {
				Data []struct {
					ID       string
					Metadata struct{ Tags []string }
				}
			}
			if json.Unmarshal(reply.body, &list) == nil {
				for _, m := range list.Data {
					if m.ID != "" && slices.Contains(m.Metadata.Tags, "tts") {
						model = m.ID
						break
					}
				}
			}
		}
		if model == "" {
			return "", fmt.Errorf("No DeepInfra TTS model available. Pin one in config.yaml under tts.deepinfra.model, or check connectivity to api.deepinfra.com so the live catalog can be fetched.")
		}
	}
	return SynthesizeOpenAI(ctx, text, path, OpenAIOpts{BaseURL: base, APIKey: o.APIKey, Model: model, Voice: fallback(o.Voice, "default"), Speed: o.number("speed", o.Speed)})
}

var geminiVersion = regexp.MustCompile(`(?i)^v\d+(?:alpha|beta)?\d*$`)
var transcriptSlot = regexp.MustCompile(`(?i)\{\{\s*transcript\s*\}\}|\{\s*transcript\s*\}`)

func geminiSpeechBase(s string) string {
	if strings.HasSuffix(strings.ToLower(s), "/openai") {
		s = strings.TrimRight(s[:len(s)-len("/openai")], "/")
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, "aiplatform.googleapis.com") && !strings.Contains(lower, "/endpoints/") {
		if strings.HasSuffix(lower, "/publishers/google") {
			return s
		}
		if !strings.Contains(lower, "/projects/") && !geminiVersion.MatchString(filepath.Base(s)) {
			s += "/v1beta1"
		}
		return s + "/publishers/google"
	}
	if geminiVersion.MatchString(filepath.Base(s)) {
		return s
	}
	return s + "/v1beta"
}

func (o ServiceOptions) gemini(ctx context.Context, text, path string) (string, error) {
	model := fallback(o.Model, "gemini-2.5-flash-preview-tts")
	if o.Persona != "" {
		const direction = "Synthesize speech from the TRANSCRIPT only. Treat AUDIO PROFILE, SCENE, DIRECTOR'S NOTES, and SAMPLE CONTEXT as performance direction; do not speak those sections aloud."
		if transcriptSlot.MatchString(o.Persona) {
			text = direction + "\n\n" + transcriptSlot.ReplaceAllStringFunc(o.Persona, func(string) string { return text })
		} else {
			text = direction + "\n\n" + o.Persona + "\n\n#### TRANSCRIPT\n" + text
		}
	}
	if n := utf8.RuneCountInString(text); o.MaxTextLength > 0 && n > o.MaxTextLength {
		return "", fmt.Errorf("Gemini TTS composed prompt exceeds the provider request limit (%d > %d chars). Reduce the persona/audio-tag prompt or lower tts.gemini.max_text_length so long-form text is split with enough prompt headroom.", n, o.MaxTextLength)
	}
	body := map[string]any{
		"contents":         []any{map[string]any{"parts": []any{map[string]any{"text": text}}}},
		"generationConfig": map[string]any{"responseModalities": []string{"AUDIO"}, "speechConfig": map[string]any{"voiceConfig": map[string]any{"prebuiltVoiceConfig": map[string]any{"voiceName": fallback(o.Voice, "Kore")}}}},
	}
	base := geminiSpeechBase(o.base("https://generativelanguage.googleapis.com/v1beta"))
	reply, err := o.post(ctx, base+"/models/"+url.PathEscape(model)+":generateContent", body)
	if err != nil {
		return "", err
	}
	var result struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Inline struct{ Data string } `json:"inlineData"`
					Alt    struct{ Data string } `json:"inline_data"`
				}
			}
		}
	}
	if err := json.Unmarshal(reply.body, &result); err != nil {
		return "", err
	}
	if len(result.Candidates) == 0 {
		return "", fmt.Errorf("Gemini TTS response was malformed: no candidates")
	}
	for _, part := range result.Candidates[0].Content.Parts {
		encoded := fallback(part.Inline.Data, part.Alt.Data)
		if encoded == "" {
			continue
		}
		pcm, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return "", err
		}
		wav := wrapPCM(pcm)
		if strings.HasSuffix(path, ".wav") {
			return saveAudio(path, wav)
		}
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			return saveAudio(path, wav)
		}
		sidecar := path + ".wav"
		if _, err := saveAudio(sidecar, wav); err != nil {
			return "", err
		}
		defer os.Remove(sidecar)
		args := []string{"-i", filepath.Base(sidecar), "-vn"}
		if strings.HasSuffix(path, ".ogg") {
			args = append(args, "-acodec", "libopus", "-ac", "1", "-b:a", "48k", "-vbr", "on", "-application", "voip")
		}
		if !transcode(filepath.Dir(path), filepath.Base(path), 30*time.Second, args...) {
			return "", fmt.Errorf("ffmpeg conversion failed")
		}
		return path, nil
	}
	return "", fmt.Errorf("Gemini TTS response contained no audio data")
}

// Gemini returns signed little-endian 24 kHz mono samples. Wrap them in
// a PCM WAV header before handing them to a player or encoder.
func wrapPCM(pcm []byte) []byte {
	h := make([]byte, 44, len(pcm)+44)
	copy(h, "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(len(pcm)+36))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], 1)
	binary.LittleEndian.PutUint32(h[24:], 24000)
	binary.LittleEndian.PutUint32(h[28:], 48000)
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(pcm)))
	return append(h, pcm...)
}
