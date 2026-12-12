// Package logs ports hermes_cli.logs: tail, list, and line filters for $HERMES_HOME/logs.
package logs

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Files is the official log_name → filename map (including mcp and the desktop handoff name).
var Files = map[string]string{
	"agent":   "agent.log",
	"errors":  "errors.log",
	"gateway": "gateway.log",
	"gui":     "gui.log",
	"desktop": "desktop.log",
	"update":  "update.log",
	"handoff": "desktop-update-handoff.log",
	"mcp":     "mcp-stderr.log",
}

// rootHomeLogs live under get_default_hermes_root(), not the active profile home.
var rootHomeLogs = map[string]bool{"update": true, "handoff": true}

var componentPrefixes = map[string][]string{
	"gateway": {"gateway", "hermes_plugins", "plugins.platforms", "agent.memory_caller_scope"},
	"agent":   {"agent", "run_agent", "model_tools", "batch_runner"},
	"tools":   {"tools", "browser", "speech", "utils.url_safety", "approval", "bots", "terminal_backends"},
	"cli":     {"hermes_cli", "cli"},
	"cron":    {"cron"},
	"gui":     {"hermes_cli.web_server", "hermes_cli.pty_bridge", "hermes_cli.desktop", "tui_gateway", "uvicorn"},
}

var levelOrder = map[string]int{"DEBUG": 0, "INFO": 1, "WARNING": 2, "ERROR": 3, "CRITICAL": 4}

var (
	tsRe         = regexp.MustCompile(`(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2})`)
	levelRe      = regexp.MustCompile(`\s(DEBUG|INFO|WARNING|ERROR|CRITICAL)\s`)
	loggerNameRe = regexp.MustCompile(`\s(?:DEBUG|INFO|WARNING|ERROR|CRITICAL)(?:\s+\[.*?\])?\s+(\S+):`)
	sinceRe      = regexp.MustCompile(`^(\d+)\s*([smhd])$`)
)

// Now is datetime.now for --since and list ages; tests may replace it.
var Now = time.Now

// AvailableNames is the sorted official log keys.
func AvailableNames() []string {
	names := make([]string, 0, len(Files))
	for k := range Files {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// FilePath is log_file_path: profile home, except update/handoff under the default root.
func FilePath(logName string) (filename, path string, ok bool) {
	filename, ok = Files[logName]
	if !ok {
		return "", "", false
	}
	base := home.Dir()
	if rootHomeLogs[logName] {
		base = home.DefaultRoot()
	}
	return filename, filepath.Join(base, "logs", filename), true
}

// Options are tail_log parameters.
type Options struct {
	Name      string
	NumLines  int
	Follow    bool
	Level     string
	Session   string
	Since     string
	Component string
}

// Result is a completed (non-follow) logs invocation.
type Result struct {
	Stdout string
	Code   int
}

// Run returns the listing or initial tail. Follow also streams new records.
func Run(opts Options) Result { return prepare(opts, nil) }

func prepare(opts Options, live *lineFilter) Result {
	name := opts.Name
	if name == "" {
		name = "agent"
	}
	if name == "list" {
		return Result{Stdout: List(), Code: 0}
	}
	filename, path, ok := FilePath(name)
	if !ok {
		return Result{
			Stdout: fmt.Sprintf("Unknown log: '%s'. Available: %s\n", name, strings.Join(AvailableNames(), ", ")),
			Code:   1,
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Stdout: fmt.Sprintf("Log file not found: %s\n(Logs are created when Hermes runs — try 'hermes chat' first)\n", path), Code: 1}
		}
		if os.IsPermission(err) {
			return Result{Stdout: fmt.Sprintf("Permission denied: %s\n", path), Code: 1}
		}
		return Result{Stdout: fmt.Sprintf("Log file not found: %s\n(Logs are created when Hermes runs — try 'hermes chat' first)\n", path), Code: 1}
	}
	if st.IsDir() {
		return Result{Stdout: fmt.Sprintf("Log file not found: %s\n(Logs are created when Hermes runs — try 'hermes chat' first)\n", path), Code: 1}
	}

	var sinceAt *time.Time
	if opts.Since != "" {
		cut, err := parseSince(opts.Since, Now())
		if err != nil {
			return Result{Stdout: fmt.Sprintf("Invalid --since value: '%s'. Use format like '1h', '30m', '2d'.\n", opts.Since), Code: 1}
		}
		sinceAt = &cut
	}
	minLevel := ""
	if opts.Level != "" {
		minLevel = strings.ToUpper(opts.Level)
		if _, ok := levelOrder[minLevel]; !ok {
			return Result{Stdout: fmt.Sprintf("Invalid --level: '%s'. Use DEBUG, INFO, WARNING, ERROR, or CRITICAL.\n", opts.Level), Code: 1}
		}
	}
	var prefixes []string
	if opts.Component != "" {
		p, ok := componentPrefixes[strings.ToLower(opts.Component)]
		if !ok {
			names := make([]string, 0, len(componentPrefixes))
			for k := range componentPrefixes {
				names = append(names, k)
			}
			sort.Strings(names)
			return Result{Stdout: fmt.Sprintf("Unknown component: '%s'. Available: %s\n", opts.Component, strings.Join(names, ", ")), Code: 1}
		}
		prefixes = p
	}

	if live != nil {
		*live = lineFilter{minLevel: minLevel, session: opts.Session, since: sinceAt, prefixes: prefixes}
	}
	hasFilters := minLevel != "" || opts.Session != "" || sinceAt != nil || prefixes != nil
	lines, err := readTail(path, opts.NumLines, hasFilters, minLevel, opts.Session, sinceAt, prefixes)
	if err != nil {
		if os.IsPermission(err) {
			return Result{Stdout: fmt.Sprintf("Permission denied: %s\n", path), Code: 1}
		}
		return Result{Stdout: err.Error() + "\n", Code: 1}
	}

	var parts []string
	if minLevel != "" {
		parts = append(parts, "level>="+minLevel)
	}
	if opts.Session != "" {
		parts = append(parts, "session="+opts.Session)
	}
	if opts.Component != "" {
		parts = append(parts, "component="+opts.Component)
	}
	if opts.Since != "" {
		parts = append(parts, "since="+opts.Since)
	}
	filterDesc := ""
	if len(parts) > 0 {
		filterDesc = " [" + strings.Join(parts, ", ") + "]"
	}
	mode := fmt.Sprintf("last %d", opts.NumLines)
	if opts.Follow {
		mode = "Ctrl+C to stop"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s/logs/%s%s (%s) ---\n", home.Display(), filename, filterDesc, mode)
	for _, line := range lines {
		b.WriteString(line)
	}
	return Result{Stdout: b.String(), Code: 0}
}

// Follow starts a fresh continuation filter after the initial tail, as
// hermes_cli.logs._follow_log does. A cancellation represents Ctrl+C.
func Follow(ctx context.Context, out io.Writer, opts Options) int {
	opts.Follow = true
	if opts.Name == "" {
		opts.Name = "agent"
	}
	var live lineFilter
	res := prepare(opts, &live)
	if res.Code != 0 || opts.Name == "list" {
		fmt.Fprint(out, res.Stdout)
		return res.Code
	}
	_, path, _ := FilePath(opts.Name)
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	defer f.Close()
	if _, err = f.Seek(0, io.SeekEnd); err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	if _, err = io.WriteString(out, res.Stdout); err != nil {
		return 1
	}
	r := bufio.NewReader(f)
	for ctx.Err() == nil {
		line, err := r.ReadString('\n')
		if len(line) > 0 {
			for _, part := range splitKeep(normalizeText(line)) {
				if live.keep(part) {
					if _, e := io.WriteString(out, part); e != nil {
						return 1
					}
				}
			}
		}
		if err == nil {
			continue
		}
		if err != io.EOF {
			fmt.Fprintln(out, err)
			return 1
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
	fmt.Fprint(out, "\n--- stopped ---\n")
	return 0
}

// Text-mode log reads use UTF-8 replacement and universal newlines.
func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(string([]rune(s)), "\r", "\n")
}

func parseSince(s string, now time.Time) (time.Time, error) {
	m := sinceRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if m == nil {
		return time.Time{}, fmt.Errorf("unparseable")
	}
	var n int
	fmt.Sscanf(m[1], "%d", &n)
	switch m[2] {
	case "s":
		return now.Add(-time.Duration(n) * time.Second), nil
	case "m":
		return now.Add(-time.Duration(n) * time.Minute), nil
	case "h":
		return now.Add(-time.Duration(n) * time.Hour), nil
	case "d":
		return now.Add(-time.Duration(n) * 24 * time.Hour), nil
	}
	return time.Time{}, fmt.Errorf("unparseable")
}

func parseLineTimestamp(line string) (time.Time, bool) {
	m := tsRe.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	raw := strings.Replace(m[1], "T", " ", 1)
	t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func extractLevel(line string) string {
	m := levelRe.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return m[1]
}

func extractLoggerName(line string) string {
	m := loggerNameRe.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return m[1]
}

func canonicalLoggerName(name string) string {
	return strings.TrimPrefix(name, "hermes_agent.")
}

func matchesFilters(line, minLevel, session string, since *time.Time, prefixes []string) bool {
	if since != nil {
		if ts, ok := parseLineTimestamp(line); ok && ts.Before(*since) {
			return false
		}
	}
	if minLevel != "" {
		if level := extractLevel(line); level != "" && levelOrder[level] < levelOrder[minLevel] {
			return false
		}
	}
	if session != "" && !strings.Contains(line, session) {
		return false
	}
	if prefixes != nil {
		name := canonicalLoggerName(extractLoggerName(line))
		if name == "" {
			return false
		}
		ok := false
		for _, p := range prefixes {
			if strings.HasPrefix(name, p) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

type lineFilter struct {
	minLevel, session string
	since             *time.Time
	prefixes          []string
	carry             *bool
}

func (f *lineFilter) keep(line string) bool {
	if _, ok := parseLineTimestamp(line); ok {
		v := matchesFilters(line, f.minLevel, f.session, f.since, f.prefixes)
		f.carry = &v
		return v
	}
	if f.carry == nil {
		timed := f.since != nil || f.minLevel != ""
		if timed {
			return false
		}
		return matchesFilters(line, f.minLevel, f.session, f.since, f.prefixes)
	}
	return *f.carry
}

func readTail(path string, n int, hasFilters bool, minLevel, session string, since *time.Time, prefixes []string) ([]string, error) {
	if !hasFilters {
		all, err := readLastN(path, n)
		return all, err
	}
	over := 2000
	if n > math.MaxInt/20 {
		over = math.MaxInt
	} else if n > 100 {
		over = n * 20
	}
	raw, err := readLastN(path, over)
	if err != nil {
		return nil, err
	}
	keep := &lineFilter{minLevel: minLevel, session: session, since: since, prefixes: prefixes}
	var out []string
	for _, l := range raw {
		if keep.keep(l) {
			out = append(out, l)
		}
	}
	return last(out, n), nil
}

func readAllLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// utf-8-sig: drop a leading BOM if present.
	br := bufio.NewReader(f)
	if b, err := br.Peek(3); err == nil && len(b) == 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		_, _ = br.Discard(3)
	}
	data, err := io.ReadAll(br)
	if err != nil {
		return nil, err
	}
	return splitKeep(normalizeText(string(data))), nil
}

func readLastN(path string, n int) ([]string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() == 0 {
		return nil, nil
	}
	if st.Size() > 1<<20 {
		if lines, err := readChunks(path, st.Size(), n); err == nil {
			return last(lines, n), nil
		}
	}
	all, err := readAllLines(path)
	return last(all, n), err
}

// Python's lines[-n:] also accepts zero (all) and negative values.
func last(lines []string, n int) []string {
	if n < 0 {
		return lines[-max(n, -len(lines)):]
	}
	if n > 0 && len(lines) > n {
		return lines[len(lines)-n:]
	}
	return lines
}

// Read the end in growing blocks, retaining a partial record across blocks.
// The large-file path strips blank lines and adds a final newline upstream.
func readChunks(path string, pos int64, n int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var chunks [][]byte
	count := 0
	for size := int64(8192); pos > 0 && count-1 <= n; size = min(2*size, 65536) {
		buf := make([]byte, min(size, pos))
		pos -= int64(len(buf))
		if _, err = f.ReadAt(buf, pos); err != nil {
			return nil, err
		}
		if len(chunks) == 0 {
			count = 1
		}
		count += bytes.Count(buf, []byte{'\n'})
		chunks = append(chunks, buf)
	}
	for lo, hi := 0, len(chunks)-1; lo < hi; lo, hi = lo+1, hi-1 {
		chunks[lo], chunks[hi] = chunks[hi], chunks[lo]
	}
	var lines []string
	for _, line := range bytes.Split(bytes.Join(chunks, nil), []byte{'\n'}) {
		if len(bytes.Trim(line, " \t\r\v\f")) != 0 {
			lines = append(lines, string([]rune(string(line)))+"\n")
		}
	}
	return lines, nil
}

func splitKeep(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// List is list_logs.
func List() string {
	logDir := filepath.Join(home.Dir(), "logs")
	var rootLogs []string
	for _, name := range []string{"handoff", "update"} { // sorted ROOT_HOME_LOGS
		_, path, ok := FilePath(name)
		if !ok {
			continue
		}
		if filepath.Dir(path) != logDir {
			if st, err := os.Stat(path); err == nil && !st.IsDir() {
				rootLogs = append(rootLogs, path)
			}
		}
	}
	if _, err := os.Stat(logDir); os.IsNotExist(err) && len(rootLogs) == 0 {
		return fmt.Sprintf("No logs directory at %s/logs/\n", home.Display())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Log files in %s/logs/:\n\n", home.Display())
	var entries []string
	if ents, err := os.ReadDir(logDir); err == nil {
		for _, e := range ents {
			entries = append(entries, filepath.Join(logDir, e.Name()))
		}
		sort.Strings(entries)
	}
	entries = append(entries, rootLogs...)
	found := false
	now := Now()
	for _, entry := range entries {
		st, err := os.Stat(entry)
		if err != nil || st.IsDir() || filepath.Ext(entry) != ".log" {
			continue
		}
		label := filepath.Base(entry)
		if filepath.Dir(entry) != logDir {
			label = filepath.Base(entry) + " (root)"
		}
		fmt.Fprintf(&b, "  %-25s %8s   %s\n", label, sizeLabel(st.Size()), ageLabel(st.ModTime(), now))
		found = true
	}
	if !found {
		b.WriteString("  (no log files yet — run 'hermes chat' to generate logs)\n")
	}
	return b.String()
}

func sizeLabel(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%dB", size)
	}
	if size < 1024*1024 {
		return fmt.Sprintf("%.1fKB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1fMB", float64(size)/(1024*1024))
}

func ageLabel(mtime, now time.Time) string {
	age := now.Sub(mtime).Seconds()
	if age < 60 {
		return "just now"
	}
	if age < 3600 {
		return fmt.Sprintf("%dm ago", int(age/60))
	}
	if age < 86400 {
		return fmt.Sprintf("%dh ago", int(age/3600))
	}
	return mtime.In(time.Local).Format("2006-01-02")
}
