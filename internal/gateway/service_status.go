package gateway

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

var secretField = regexp.MustCompile(`(?i)(api[_-]?key|token|password|secret|authorization|cookie|credential)`)
var inlineSecret = regexp.MustCompile(`(?i)(?:[\w.-]*(?:api[_-]?key|token|password|secret|authorization|cookie|credential)[\w.-]*)["']?\s*[:=]\s*.*`)

// Do not print manager environments or unfiltered logs. Bound the input
// before processing, remove known secret values, then apply text redaction.
func (s *Supervisor) printLogs(w io.Writer, full bool) {
	var logs string
	if s.Platform == "darwin" {
		path := filepath.Join(s.ProfileHome, "logs", "gateway.log")
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			return
		}
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		if st.Size() > 65536 {
			_, _ = f.Seek(-65536, io.SeekEnd)
		}
		b, _ := io.ReadAll(io.LimitReader(f, 65536))
		logs = string(b)
	} else {
		args := []string{"-u", s.Name(), "-n", "20", "--no-pager"}
		if !s.System {
			args = append([]string{"--user"}, args...)
		}
		if full {
			args = append(args, "-l")
		}
		value, err := s.invoke(10*time.Second, "journalctl", args...)
		if err != nil {
			return
		}
		logs = value
	}
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	logs = strings.Join(lines, "\n")
	if logs == "" {
		return
	}
	for key, value := range dotenv.ParseFile(filepath.Join(s.ProfileHome, ".env")) {
		if secretField.MatchString(key) && len(value) > 3 {
			logs = strings.ReplaceAll(logs, value, "***")
		}
	}
	for _, pair := range os.Environ() {
		key, value, _ := strings.Cut(pair, "=")
		if secretField.MatchString(key) && len(value) > 3 {
			logs = strings.ReplaceAll(logs, value, "***")
		}
	}
	logs = redact.Force(inlineSecret.ReplaceAllString(logs, "[redacted]"))
	fmt.Fprintln(w, "\nRecent logs:")
	for _, line := range strings.Split(logs, "\n") {
		line = strings.Map(func(r rune) rune {
			if r < 32 || r == 127 {
				return ' '
			}
			return r
		}, line)
		if !full && len([]rune(line)) > 256 {
			line = string([]rune(line)[:255]) + "…"
		}
		fmt.Fprintln(w, line)
	}
}

func (s *Supervisor) Status(w io.Writer, info ServiceInfo, deep, full bool) {
	if s.Platform == "darwin" {
		fmt.Fprintf(w, "Launchd plist: %s\n", s.Path())
		if data, err := s.readDefinition(); err == nil && strings.Contains(data, "<string>"+plistText(s.Executable)+"</string>") {
			fmt.Fprintln(w, "✓ Service definition matches the current Hermes install")
		} else {
			fmt.Fprintln(w, "⚠ Service definition is stale relative to the current Hermes install\n  Run: hermes gateway start")
		}
		if !info.Loaded {
			fmt.Fprintln(w, "✗ Gateway service is not loaded\n  Service definition exists locally but launchd has not loaded it.\n  Run: hermes gateway start")
		} else {
			fmt.Fprintln(w, "✓ Gateway service is registered with launchd")
		}
	} else {
		fmt.Fprintf(w, "Systemd unit: %s\n", s.Path())
		if info.Running {
			fmt.Fprintf(w, "✓ %s gateway service is running\n", s.scopeLabel())
		} else {
			fmt.Fprintf(w, "✗ %s gateway service is not running\n", s.scopeLabel())
		}
	}
	if info.PID > 0 {
		fmt.Fprintf(w, "  PID: %d\n", info.PID)
	}
	if deep {
		s.printLogs(w, full)
	}
}
