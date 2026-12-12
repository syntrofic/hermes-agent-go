package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	sampleRate = 16000
	frameBytes = sampleRate * 2 / 50 // 20 ms, mono signed 16-bit little endian
	maxCapture = 25<<20 - 44
)

type Settings struct {
	RecordKey                                    string
	StopPhrases                                  []string
	SilenceThreshold, SilenceSeconds, MaxSeconds float64
	STT                                          *Transcriber
	Capture                                      []string
}

func LoadSettings(dir string) Settings {
	cfg, err := config.LoadUser(filepath.Join(dir, "config.yaml"))
	opts := Settings{RecordKey: "ctrl+b", StopPhrases: []string{"stop"}, SilenceThreshold: 200, SilenceSeconds: 3, MaxSeconds: 120}
	opts.STT = ResolveTranscriber(cfg)
	if err != nil {
		opts.STT = &Transcriber{}
	}
	opts.Capture = captureCommand()
	if cfg == nil {
		return opts
	}
	sec, ok := cfg.M["voice"].(*pyval.Map)
	if !ok {
		return opts
	}
	if k := RecordKeyFromConfig(cfg); k != "" {
		opts.RecordKey = k
	}
	number := func(name string, fallback float64) float64 {
		switch x := sec.M[name].(type) {
		case int64:
			return float64(x)
		case float64:
			if !math.IsInf(x, 0) && !math.IsNaN(x) {
				return x
			}
		}
		return fallback
	}
	opts.MaxSeconds = number("max_recording_seconds", 120)
	opts.SilenceThreshold = number("silence_threshold", 200)
	opts.SilenceSeconds = number("silence_duration", 3)
	phrases := sec.M["stop_phrases"]
	if p, ok := phrases.(string); ok {
		phrases = []any{p}
	}
	if p, ok := phrases.([]any); ok {
		opts.StopPhrases = nil
		for _, v := range p {
			switch v.(type) {
			case string, float64, int64:
				if s := strings.ToLower(strings.TrimSpace(fmt.Sprint(v))); s != "" {
					opts.StopPhrases = append(opts.StopPhrases, s)
				}
			}
		}
	}
	return opts
}

func (s Settings) StopHint() string {
	if len(s.StopPhrases) == 0 {
		return ""
	}
	return `Say "` + s.StopPhrases[0] + `" to end the voice chat.`
}

func (s Settings) IsStop(text string) bool {
	clean := strings.Trim(strings.ToLower(strings.TrimSpace(text)), ".,!?;: \t\n\"'")
	for _, p := range s.StopPhrases {
		if p == clean && p != "" {
			return true
		}
	}
	return false
}

// Probes look up executable paths only. No microphone, player, package
// manager or cloud connection is touched before a recording or speak RPC.
func captureCommand() []string {
	if path, err := exec.LookPath("arecord"); err == nil {
		return []string{path, "-q", "-t", "raw", "-f", "S16_LE", "-c", "1", "-r", "16000"}
	}
	if path, err := exec.LookPath("rec"); err == nil {
		return []string{path, "-q", "-c", "1", "-b", "16", "-e", "signed-integer", "-r", "16000", "-L", "-t", "raw", "-"}
	}
	if path, err := exec.LookPath("ffmpeg"); err == nil {
		input := []string{"-f", "pulse", "-i", "default"}
		if runtime.GOOS == "darwin" {
			input = []string{"-f", "avfoundation", "-i", ":default"}
		}
		argv := append([]string{path, "-hide_banner", "-loglevel", "error", "-nostdin"}, input...)
		return append(argv, "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1")
	}
	return nil
}

func Player() []string {
	for _, args := range [][]string{{"afplay"}, {"ffplay", "-nodisp", "-autoexit", "-loglevel", "error"}, {"mpv", "--no-config", "--no-video", "--really-quiet", "--"}, {"play", "-q"}, {"mpg123", "-q"}} {
		if full, err := exec.LookPath(args[0]); err == nil {
			args[0] = full
			return args
		}
	}
	return nil
}

func Play(ctx context.Context, command []string, path string) error {
	if len(command) == 0 {
		return errors.New("no audio player available")
	}
	res := proc.Run(ctx, proc.Cmd{Argv: append(append([]string(nil), command...), path), Timeout: 5 * time.Minute, Env: childEnv(), MaxOutput: 1024})
	if res.Err != nil {
		return res.Err
	}
	if res.ExitCode != 0 {
		return errors.New("audio player failed")
	}
	return nil
}

func childEnv() []string { return proc.EnvList(proc.ScrubEnv(proc.EnvironMap(), nil)) }

type recording struct {
	settings      Settings
	pcm           []byte
	offset, quiet int
	speech, done  bool
	stop          context.CancelFunc
}

func (r *recording) Write(p []byte) (int, error) {
	n := len(p)
	if r.done {
		return n, nil
	}
	r.pcm = append(r.pcm, p[:min(len(p), maxCapture-len(r.pcm))]...)
	for r.offset+frameBytes <= len(r.pcm) {
		end := r.offset + frameBytes
		var energy float64
		for i := r.offset; i < end; i += 2 {
			sample := float64(int16(binary.LittleEndian.Uint16(r.pcm[i:])))
			energy += sample * sample
		}
		r.offset = end
		if math.Sqrt(energy/(frameBytes/2)) > r.settings.SilenceThreshold {
			r.speech = true
			r.quiet = 0
		} else {
			r.quiet += frameBytes
		}
		elapsed := float64(end) / (sampleRate * 2)
		quiet := float64(r.quiet) / (sampleRate * 2)
		if r.settings.MaxSeconds > 0 && elapsed >= r.settings.MaxSeconds || r.quiet > 0 && quiet >= r.settings.SilenceSeconds && (r.speech || elapsed >= 10) {
			r.pcm = r.pcm[:end]
			r.done = true
			break
		}
	}
	if r.done || len(r.pcm) >= maxCapture {
		r.done = true
		r.stop()
	}
	return n, nil
}

type Capture struct {
	rec   *recording
	p     *proc.Process
	child context.Context
}

func StartCapture(ctx context.Context, settings Settings) (*Capture, error) {
	if len(settings.Capture) == 0 {
		return nil, errors.New("voice module not available — install audio dependencies")
	}
	if settings.STT == nil || !settings.STT.Available() {
		return nil, errors.New("no speech-to-text provider is available")
	}
	var child context.Context
	var stop context.CancelFunc
	if settings.MaxSeconds > 0 && settings.MaxSeconds < 1e8 {
		child, stop = context.WithTimeout(ctx, time.Duration(settings.MaxSeconds*float64(time.Second)))
	} else {
		child, stop = context.WithCancel(ctx)
	}
	r := &recording{settings: settings, stop: stop}
	p, err := proc.StartWithOutput(child, proc.Cmd{Argv: settings.Capture, Env: childEnv(), Grace: 300 * time.Millisecond}, r, io.Discard)
	if err != nil {
		stop()
		return nil, err
	}
	return &Capture{r, p, child}, nil
}

// Stop ends capture and retains recorded samples. Cancel the parent context
// instead when disconnecting or disabling voice to drop pending transcripts.
func (c *Capture) Stop() { c.rec.stop() }

func (c *Capture) Wait() ([]byte, error) {
	defer c.rec.stop()
	code, err := c.p.Wait()
	if c.child.Err() == nil && (code != 0 || err != nil) {
		return nil, errors.New("audio capture failed")
	}
	if !c.rec.speech {
		return nil, nil
	}
	return wav(c.rec.pcm), nil
}

func wav(pcm []byte) []byte {
	pcm = pcm[:len(pcm)/2*2]
	out := bytes.NewBuffer(make([]byte, 0, len(pcm)+44))
	u32 := func(x int) { _ = binary.Write(out, binary.LittleEndian, uint32(x)) }
	u16 := func(x int) { _ = binary.Write(out, binary.LittleEndian, uint16(x)) }
	out.WriteString("RIFF")
	u32(len(pcm) + 36)
	out.WriteString("WAVEfmt ")
	u32(16)
	u16(1)
	u16(1)
	u32(sampleRate)
	u32(sampleRate * 2)
	u16(2)
	u16(16)
	out.WriteString("data")
	u32(len(pcm))
	out.Write(pcm)
	return out.Bytes()
}
