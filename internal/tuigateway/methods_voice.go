package tuigateway

import (
	"context"
	"os"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/voice"
)

type profileVoice struct {
	enabled, tts bool
	silent       int
	playing      *speechPlayback
}
type speechPlayback struct{ cancel context.CancelFunc }
type liveRecording struct {
	owner        *transport
	profile, sid string
	capture      *voice.Capture
	cancel       context.CancelFunc
}

// Modes follow the selected profile; the physical input has one owner.
// Delivery stays on the caller transport and ends on disconnect.
var voiceRuntime = struct {
	sync.Mutex
	profiles map[string]*profileVoice
	active   *liveRecording
}{profiles: map[string]*profileVoice{}}

func resetVoiceState() {
	voiceRuntime.Lock()
	defer voiceRuntime.Unlock()
	if r := voiceRuntime.active; r != nil {
		r.cancel()
	}
	for _, p := range voiceRuntime.profiles {
		p.silence()
	}
	voiceRuntime.active = nil
	clear(voiceRuntime.profiles)
}

func (p *profileVoice) silence() bool {
	if p.playing == nil {
		return false
	}
	p.playing.cancel()
	p.playing = nil
	return true
}

func (p *profileVoice) off() {
	p.enabled = false
	p.tts = false
	p.silence()
}

func voiceProfile(dir string) *profileVoice {
	p := voiceRuntime.profiles[dir]
	if p == nil {
		p = &profileVoice{enabled: os.Getenv("HERMES_VOICE") == "1", tts: os.Getenv("HERMES_VOICE_TTS") == "1"}
		voiceRuntime.profiles[dir] = p
	}
	return p
}

func init() {
	Register("voice.toggle", toggleVoice)
	Register("voice.record", recordVoice)
	Register("voice.tts", speakVoice)
}

func toggleVoice(c Conn, rid any, params map[string]any) any {
	dir := home.Dir()
	opts := voice.LoadSettings(dir)
	action := "status"
	if raw, ok := params["action"]; ok {
		action = strOrEmpty(raw)
	}
	voiceRuntime.Lock()
	defer voiceRuntime.Unlock()
	p := voiceProfile(dir)
	out := map[string]any{"record_key": opts.RecordKey}
	switch action {
	case "status":
		audio := len(opts.Capture) > 0
		stt := opts.STT.Available()
		details := voice.AudioCaptureDetail
		if audio {
			details = "Audio capture: OK"
		}
		if audio || stt || strings.Contains(opts.STT.Detail(), "DISABLED") {
			details += "\n" + opts.STT.Detail()
		}
		out["available"], out["audio_available"], out["stt_available"], out["details"] = audio && stt, audio, stt, details
	case "on":
		p.enabled = true
		out["stop_hint"] = opts.StopHint()
	case "off":
		p.off()
		p.silent = 0
		if r := voiceRuntime.active; r != nil && r.profile == dir {
			r.cancel()
		}
		out["stop_hint"] = ""
	case "tts":
		if !p.enabled {
			return Err(rid, 4014, "enable voice mode first: /voice on")
		}
		p.tts = !p.tts
		if !p.tts {
			p.silence()
		}
	default:
		return Err(rid, 4013, "unknown voice action: "+action)
	}
	out["enabled"], out["tts"] = p.enabled, p.tts
	return OK(rid, out)
}

func recordVoice(c Conn, rid any, params map[string]any) any {
	action := "start"
	if raw, ok := params["action"]; ok {
		action = strOrEmpty(raw)
	}
	if action != "start" && action != "stop" {
		return Err(rid, 4019, "unknown voice action: "+action)
	}
	if c.transport != nil && !c.LocalOperator || c.OwnerCapabilities != nil && !c.OwnerCapabilities["voice:record"] {
		return refused(rid, "permission_denied", "")
	}
	dir := home.Dir()
	sid := strOrEmpty(params["session_id"])
	opts := voice.LoadSettings(dir)
	voiceRuntime.Lock()
	defer voiceRuntime.Unlock()
	p := voiceProfile(dir)
	if action == "start" && !p.enabled {
		return Err(rid, 4015, "voice mode is off — enable with /voice on")
	}
	live := voiceRuntime.active
	if live != nil && (live.profile != dir || live.owner != c.transport || live.sid != sid) {
		return Err(rid, 4016, "voice capture is busy in another session")
	}
	if action == "stop" {
		if live != nil {
			live.capture.Stop()
		}
		return OK(rid, map[string]any{"status": "stopped"})
	}
	if live != nil {
		return OK(rid, map[string]any{"status": "busy"})
	}
	if c.transport == nil || c.transport.ctx.Err() != nil {
		return Err(rid, 5025, "voice module not available — install audio dependencies")
	}
	interrupted := p.silence()
	ctx, cancel := context.WithCancel(c.transport.ctx)
	capture, err := voice.StartCapture(ctx, opts)
	if err != nil {
		cancel()
		return Err(rid, 5025, err.Error())
	}
	live = &liveRecording{c.transport, dir, sid, capture, cancel}
	voiceRuntime.active = live
	c.transport.workers.Add(1)
	go live.deliver(ctx, c, opts, interrupted)
	return OK(rid, map[string]any{"status": "recording"})
}

func (r *liveRecording) deliver(ctx context.Context, c Conn, opts voice.Settings, interrupted bool) {
	defer r.owner.workers.Done()
	defer r.cancel()
	emit := func(kind string, payload map[string]any) {
		if ctx.Err() == nil {
			_ = c.emit(r.sid, kind, payload)
		}
	}
	if interrupted {
		emit("voice.interrupted", map[string]any{})
	}
	emit("voice.status", map[string]any{"state": "listening"})
	data, err := r.capture.Wait()
	var text string
	if ctx.Err() == nil && err == nil && len(data) > 0 {
		emit("voice.status", map[string]any{"state": "transcribing"})
		text, err = opts.STT.Transcribe(ctx, data)
	}
	voiceRuntime.Lock()
	if voiceRuntime.active != r {
		voiceRuntime.Unlock()
		return
	}
	var message map[string]any
	if ctx.Err() == nil && err == nil {
		p := voiceProfile(r.profile)
		if text != "" {
			p.silent = 0
			message = map[string]any{"text": text}
			if opts.IsStop(text) {
				message["stop_phrase"] = true
				p.off()
			}
		} else if !runningVoiceSession() {
			p.silent++
			if p.silent >= 3 {
				message = map[string]any{"no_speech_limit": true}
				p.silent = 0
			}
		}
	}
	voiceRuntime.Unlock()
	if message != nil {
		emit("voice.transcript", message)
	}
	voiceRuntime.Lock()
	if voiceRuntime.active == r {
		voiceRuntime.active = nil
	}
	voiceRuntime.Unlock()
	if r.owner.ctx.Err() == nil {
		_ = c.emit(r.sid, "voice.status", map[string]any{"state": "idle"})
	}
}

func runningVoiceSession() bool {
	liveMu.Lock()
	defer liveMu.Unlock()
	for _, s := range liveByRuntime {
		if s.Running {
			return true
		}
	}
	return false
}

func speakVoice(c Conn, rid any, params map[string]any) any {
	text := strOrEmpty(params["text"])
	if text == "" {
		return Err(rid, 4020, "text required")
	}
	if c.transport != nil && !c.LocalOperator || c.OwnerCapabilities != nil && !c.OwnerCapabilities["voice:play"] {
		return refused(rid, "permission_denied", "")
	}
	// The RPC acknowledges scheduling. A missing player does not justify
	// sending text to a speech service that cannot be heard on this host.
	if c.transport != nil && c.transport.ctx.Err() == nil {
		if player := voice.Player(); len(player) != 0 {
			dir := home.Dir()
			ctx, cancel := context.WithCancel(c.transport.ctx)
			current := &speechPlayback{cancel}
			voiceRuntime.Lock()
			p := voiceProfile(dir)
			p.silence()
			p.playing = current
			voiceRuntime.Unlock()
			c.transport.workers.Add(1)
			go func() {
				defer c.transport.workers.Done()
				defer cancel()
				_ = tools.SpeakForPlayback(ctx, dir, text, func(ctx context.Context, file string) error { return voice.Play(ctx, player, file) })
				voiceRuntime.Lock()
				if p.playing == current {
					p.playing = nil
				}
				voiceRuntime.Unlock()
			}()
		}
	}
	return OK(rid, map[string]any{"status": "speaking"})
}
