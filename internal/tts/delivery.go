package tts

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// DeliveryProfile constrains the final encoded files, after provider calls
// and any container conversion.
type DeliveryProfile struct {
	Platform    string `json:"platform"`
	MaxBytes    int64  `json:"max_file_bytes"`
	TargetBytes int64  `json:"target_file_bytes"`
}

func (p DeliveryProfile) WantsOpus() bool {
	switch p.Platform {
	case "telegram", "matrix", "whatsapp", "signal":
		return true
	}
	return false
}

// All media names are generated inside a private scratch directory. Only
// local files are valid inputs, including those referenced by a concat list.
func transcode(dir, output string, timeout time.Duration, args ...string) bool {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return false
	}
	argv := []string{path, "-nostdin", "-y", "-loglevel", "error", "-protocol_whitelist", "file"}
	argv = append(argv, args...)
	argv = append(argv, output)
	r := proc.Run(context.Background(), proc.Cmd{Dir: dir, Argv: argv, Env: proc.EnvList(proc.HermesSubprocessEnv(nil, false)), MaxOutput: 16384, Timeout: timeout})
	if r.Err != nil || r.TimedOut || r.ExitCode != 0 {
		return false
	}
	st, err := os.Lstat(filepath.Join(dir, output))
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func audioContainer(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, 12))
	b := string(data)
	switch {
	case strings.HasPrefix(b, "OggS"):
		return ".ogg"
	case strings.HasPrefix(b, "RIFF") && len(b) >= 12 && b[8:] == "WAVE":
		return ".wav"
	case strings.HasPrefix(b, "ID3") || len(data) > 1 && data[0] == 0xff && data[1]&0xe0 == 0xe0:
		return ".mp3"
	case strings.HasPrefix(b, "fLaC"):
		return ".flac"
	case len(b) >= 8 && b[4:8] == "ftyp":
		return ".m4a"
	}
	return ""
}

// PrepareAudio repairs mislabelled Ogg and attempts Opus conversion for
// encoders that can only supply MP3 to a voice-bubble platform.
func (p DeliveryProfile) PrepareAudio(path string, native bool) (string, bool, error) {
	ext := strings.ToLower(filepath.Ext(path))
	format := ""
	if ext == ".ogg" {
		format = audioContainer(path)
	}
	if ext == ".ogg" && (format == ".ogg" || format == "") {
		return path, native && p.WantsOpus(), nil
	}
	if ext != ".ogg" && (!p.WantsOpus() || native) {
		return path, false, nil
	}
	output := filepath.Base(path) + ".converted.ogg"
	dir := filepath.Dir(path)
	if transcode(dir, output, 30*time.Second, "-i", filepath.Base(path), "-vn", "-acodec", "libopus", "-ac", "1", "-b:a", "48k", "-vbr", "on", "-application", "voip", "-compression_level", "10") {
		return filepath.Join(dir, output), p.WantsOpus(), nil
	}
	if ext == ".ogg" && format != "" {
		honest := strings.TrimSuffix(path, filepath.Ext(path)) + format
		if err := os.Rename(path, honest); err != nil {
			return "", false, err
		}
		return honest, false, nil
	}
	return path, false, nil
}

// PackAudio returns only artifacts which fit the hard limit. If combining
// fails, the original independently encoded chunks remain deliverable.
func (p DeliveryProfile) PackAudio(paths []string, voice bool) ([]string, bool, error) {
	if len(paths) == 0 {
		return nil, false, fmt.Errorf("No final-encoded TTS audio chunks")
	}
	var groups [][]string
	var total int64
	dir := filepath.Dir(paths[0])
	ext := ""
	for _, path := range paths {
		st, err := os.Lstat(path)
		if err != nil {
			return nil, false, err
		}
		if !st.Mode().IsRegular() || st.Size() == 0 || filepath.Dir(path) != dir {
			return nil, false, fmt.Errorf("invalid TTS output: %s", path)
		}
		if st.Size() > p.MaxBytes {
			return nil, false, fmt.Errorf("Final-encoded TTS chunk exceeds %s delivery limit (%d > %d bytes): %s", p.Platform, st.Size(), p.MaxBytes, path)
		}
		suffix := strings.ToLower(filepath.Ext(path))
		if len(groups) == 0 || total+st.Size() > p.TargetBytes || ext != suffix {
			groups = append(groups, nil)
			total = 0
		}
		total += st.Size()
		ext = suffix
		i := len(groups) - 1
		groups[i] = append(groups[i], path)
	}

	combined := false
	index := 0
	var emit func([]string) []string
	emit = func(group []string) []string {
		if len(group) < 2 {
			return group
		}
		index++
		suffix := strings.ToLower(filepath.Ext(group[0]))
		list := fmt.Sprintf("playlist-%d.txt", index)
		output := fmt.Sprintf("delivery-%d%s", index, suffix)
		var lines strings.Builder
		for _, path := range group {
			name := filepath.Base(path)
			if strings.ContainsAny(name, "'\r\n\\") {
				return group
			}
			fmt.Fprintf(&lines, "file '%s'\n", name)
		}
		if os.WriteFile(filepath.Join(dir, list), []byte(lines.String()), 0600) != nil {
			return group
		}
		args := []string{"-f", "concat", "-safe", "1", "-i", list, "-vn"}
		if voice || suffix == ".ogg" || suffix == ".opus" {
			args = append(args, "-c:a", "libopus", "-ac", "1", "-b:a", "64k", "-vbr", "off")
		} else if suffix == ".mp3" {
			args = append(args, "-c:a", "copy")
		}
		if !transcode(dir, output, 120*time.Second, args...) {
			return group
		}
		final := filepath.Join(dir, output)
		st, err := os.Stat(final)
		if err != nil {
			return group
		}
		if st.Size() <= p.MaxBytes {
			combined = true
			return []string{final}
		}
		middle := len(group) / 2
		return append(emit(group[:middle]), emit(group[middle:])...)
	}
	var result []string
	for _, group := range groups {
		result = append(result, emit(group)...)
	}
	return result, combined, nil
}
