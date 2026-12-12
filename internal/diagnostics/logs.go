package diagnostics

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/logs"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"golang.org/x/sys/unix"
)

const maxLogBytes = 512000

type snapshot struct {
	tail, full string
	present    bool
}

func scrubber(enabled bool) func(string) string {
	if !enabled {
		return func(s string) string { return s }
	}
	// Include opaque shell/.env credentials even if they have no detectable
	// prefix. Keep the values local to this collection, never in global state.
	values := map[string]bool{}
	add := func(k, v string) {
		if len(v) >= 5 && (config.IsSecretConfigKey(k) || redact.IsSecretFieldName(k)) {
			values[v] = true
		}
	}
	for k, v := range dotenv.ParseFile(home.EnvPath()) {
		add(k, v)
	}
	for _, entry := range os.Environ() {
		k, v, _ := strings.Cut(entry, "=")
		add(k, v)
	}
	secret := make([]string, 0, len(values))
	for v := range values {
		secret = append(secret, v)
	}
	sort.Slice(secret, func(i, j int) bool { return len(secret[i]) > len(secret[j]) })
	return func(s string) string {
		for _, v := range secret {
			if strings.Contains(s, v) {
				s = strings.ReplaceAll(s, v, "[REDACTED]")
			}
		}
		return redact.DebugSupportText(s)
	}
}

func readLog(f *os.File, size int64, maxBytes, lines int, scrub func(string) string) (snapshot, error) {
	pos := size
	var chunks [][]byte
	chunk, scanned, newlines := 8192, 0, 0
	for pos > 0 && scanned < maxBytes*2 && (scanned < maxBytes || newlines <= lines+1) {
		n := min(int64(chunk), pos)
		pos -= n
		b := make([]byte, int(n))
		if _, e := f.ReadAt(b, pos); e != nil {
			return snapshot{}, e
		}
		chunks = append(chunks, b)
		newlines += bytes.Count(b, []byte{'\n'})
		scanned += int(n)
		chunk = min(65536, chunk*2)
	}
	// The same bytes populate both the bounded view and the full attachment.
	// No second open of the path may race with log rotation.
	raw := make([]byte, 0, scanned)
	for i := len(chunks) - 1; i >= 0; i-- {
		raw = append(raw, chunks[i]...)
	}
	text := scrub(strings.ToValidUTF8(string(raw), "\uFFFD"))
	if pos > 0 {
		var last [1]byte
		if _, e := f.ReadAt(last[:], pos-1); e != nil {
			return snapshot{}, e
		}
		if last[0] != '\n' {
			_, text, _ = strings.Cut(text, "\n")
		}
	}
	tail := strings.TrimSuffix(text, "\n")
	if lines > 0 {
		chunks := strings.Split(tail, "\n")
		tail = strings.Join(chunks[max(0, len(chunks)-lines):], "\n")
	}
	full := text
	if len(full) > maxBytes {
		cut := len(full) - maxBytes
		full = full[cut:]
		if text[cut-1] != '\n' {
			_, full, _ = strings.Cut(full, "\n")
		}
	}
	if len(text) > maxBytes || size > int64(maxBytes) {
		full = fmt.Sprintf("[... truncated — showing last ~%dKB ...]\n", maxBytes/1024) + full
	}
	return snapshot{tail: strings.TrimRight(tail, "\n"), full: full, present: true}, nil
}

func captureLog(name string, lines int, scrub func(string) string) snapshot {
	_, primary, ok := logs.FilePath(name)
	missing := "(file not found)"
	if reason := Catalog.ClientLogs[name]; reason != "" {
		missing = fmt.Sprintf("(not on this host: %s — expected at %s)", reason, primary)
	}
	if !ok {
		return snapshot{tail: missing}
	}
	if st, e := os.Lstat(filepath.Dir(primary)); e != nil || !st.IsDir() {
		return snapshot{tail: missing}
	}
	for _, path := range []string{primary, primary + ".1"} {
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() {
			continue
		}
		if st.Size() == 0 {
			if path == primary {
				missing = "(file empty)"
			}
			continue
		}
		f, e := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if e != nil {
			return snapshot{tail: "(error reading: cannot open log)"}
		}
		defer f.Close()
		if current, e := f.Stat(); e != nil || !current.Mode().IsRegular() || !os.SameFile(st, current) {
			return snapshot{tail: "(error reading: file changed)"}
		}
		part, e := readLog(f, st.Size(), maxLogBytes, lines, scrub)
		if e != nil {
			return snapshot{tail: "(error reading: incomplete log)"}
		}
		return part
	}
	return snapshot{tail: missing}
}

type Bundle map[string]string

func Collect(lines int, redacted bool, dump string) Bundle {
	scrub := scrubber(redacted)
	dump = scrub(dump)
	banner := ""
	if redacted {
		banner = Catalog.Redaction
	}
	result := Bundle{}
	var report strings.Builder
	report.WriteString(banner + dump + "\n")
	for _, name := range Catalog.LogNames {
		budget := lines
		if name != "agent" {
			budget = min(lines, 100)
		}
		snap := captureLog(name, budget, scrub)
		filename := logs.Files[name]
		fmt.Fprintf(&report, "\n--- %s (last %d lines) ---\n%s\n", filename, budget, snap.tail)
		if name != "errors" && snap.full != "" {
			result[filename] = banner + dump + "\n\n--- full " + filename + " ---\n" + snap.full
		}
	}
	result["report"] = report.String()
	return result
}

func (b Bundle) PrintLocal(w io.Writer) {
	fmt.Fprintln(w, b["report"])
	for _, name := range Catalog.Full {
		label := logs.Files[name]
		if text := b[label]; text != "" {
			ruler := strings.Repeat("=", 60)
			fmt.Fprintf(w, "\n\n%s\nFULL %s\n%s\n\n%s\n", ruler, label, ruler, text)
		}
	}
}
func (b Bundle) Encode(now time.Time, redacted bool) ([]byte, error) {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	e := json.NewEncoder(z).Encode(map[string]any{"format": "hermes-debug-share/1", "redacted": redacted, "created": oauth.PyISOFormatUTC(now), "files": b})
	if e != nil {
		return nil, e
	}
	if e = z.Close(); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
