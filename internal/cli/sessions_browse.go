package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func cmdSessionsBrowse(c *Ctx) int {
	return browseSessions(c, func(args []string) error {
		// Re-enter this binary, even when an unrelated hermes is on PATH.
		path, err := os.Executable()
		if err != nil {
			return err
		}
		return syscall.Exec(path, append([]string{path}, args...), os.Environ())
	})
}

func browseSessions(c *Ctx, relaunch func([]string) error) int {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		fmt.Fprintln(c.Stdout, "No sessions found.")
		return 0
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		fmt.Fprintf(c.Stdout, openStoreFailed, err)
		return 1
	}
	limit := intArg(c, "limit", 500)
	if limit == 0 {
		limit = 500
	}
	rows, err := db.BrowseSessions(store.ListOpts{Limit: limit, Source: strArg(c, "source"), All: boolArg(c, "all")})
	if err != nil {
		db.Close()
		return sessionExportError(c, err)
	}
	if len(rows) == 0 {
		db.Close()
		fmt.Fprintln(c.Stdout, "No sessions found.")
		return 0
	}
	status, _ := db.LifecycleStatuses(rows)
	db.Close()
	picker := sessionPicker{rows: rows, status: status, remove: func(id string) (bool, error) {
		writer, err := store.Open(path)
		if err != nil {
			return false, err
		}
		defer writer.Close()
		removed, err := writer.DeleteSession(id)
		if err != nil {
			return false, err
		}
		store.RemoveSessionFiles(filepath.Join(home.Dir(), "sessions"), removed)
		return len(removed) > 0, nil
	}}
	picker.refilter(true)
	if !picker.terminal(c) {
		picker.result = picker.fallback(c, time.Now())
	}
	if picker.result == "" {
		fmt.Fprintln(c.Stdout, "Cancelled.")
		return 0
	}
	fmt.Fprintf(c.Stdout, "Resuming session: %s\n", browseClean(picker.result))
	if err := relaunch(browseResumeArgs(c.Argv, picker.result)); err != nil {
		fmt.Fprintf(c.Stderr, "Hermes relaunch failed: %v\n", err)
		return 1
	}
	return 0
}

// Inherit the same root/chat flags as hermes_cli.relaunch. A consumed
// profile override is carried by HERMES_HOME in the child environment.
func browseResumeArgs(argv []string, id string) []string {
	var out []string
	for i := 0; i < len(argv); i++ {
		key, _, assigned := strings.Cut(argv[i], "=")
		switch key {
		case "-m", "--model", "--provider", "--reasoning", "--skills", "-s", "--profile", "-p":
			out = append(out, argv[i])
			if !assigned && i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
				i++
				out = append(out, argv[i])
			}
		case "--accept-hooks", "--yolo", "--pass-session-id", "--checkpoints", "--ignore-user-config", "--ignore-rules", "--safe-mode", "--tui", "--native", "--tui-native", "--cli", "--dev":
			out = append(out, argv[i])
		}
	}
	return append(out, "--resume", id)
}

type sessionPicker struct {
	rows, filtered        []store.ListEntry
	status                map[string]string
	remove                func(string) (bool, error)
	cursor, scroll        int
	search, flash, result string
	confirm               *store.ListEntry
}

func browseClean(s string) string {
	// Database labels can include pasted ANSI control sequences.
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func browseLabel(s store.ListEntry) string {
	for _, text := range []string{s.Title, s.Preview, s.ID} {
		if v := strings.TrimSpace(text); v != "" {
			return browseClean(v)
		}
	}
	return ""
}

func browseClip(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return string([]rune(text)[:n-3]) + "..."
}

func (p *sessionPicker) tag(id string) string {
	switch p.status[id] {
	case "complete":
		return "done"
	case "interrupted":
		return "intr"
	case "error":
		return "err"
	case "empty":
		return "empty"
	}
	return "-"
}

func (p *sessionPicker) fallback(c *Ctx, now time.Time) string {
	fmt.Fprint(c.Stdout, "\n  Browse sessions  (enter number to resume, q to cancel)\n\n")
	for i, s := range p.rows {
		fmt.Fprintf(c.Stdout, "  %3d. %-50s  %-5s  %5d  %-10s  %.6s\n", i+1, browseClip(browseLabel(s), 50), p.tag(s.ID), s.MessageCount, store.RelativeTime(s.LastActive, now), browseClean(s.Source))
	}
	in := bufio.NewScanner(c.Stdin)
	for {
		fmt.Fprintf(c.Stdout, "\n  Select [1-%d]: ", len(p.rows))
		if !in.Scan() {
			fmt.Fprintln(c.Stdout)
			return ""
		}
		val := strings.ToLower(strings.TrimSpace(in.Text()))
		switch val {
		case "", "q", "quit", "exit":
			return ""
		}
		n, err := strconv.Atoi(val)
		if err != nil {
			fmt.Fprintln(c.Stdout, "  Invalid input. Enter a number or q to cancel.")
			continue
		}
		if n < 1 || n > len(p.rows) {
			fmt.Fprintf(c.Stdout, "  Invalid selection. Enter 1-%d or q to cancel.\n", len(p.rows))
			continue
		}
		return p.rows[n-1].ID
	}
}

func (p *sessionPicker) refilter(reset bool) {
	p.filtered = nil
	query := strings.ToLower(p.search)
	for _, s := range p.rows {
		for _, text := range []string{s.Title, s.Preview, s.ID, s.Source} {
			if strings.Contains(strings.ToLower(text), query) {
				p.filtered = append(p.filtered, s)
				break
			}
		}
	}
	if reset {
		p.cursor, p.scroll = 0, 0
	}
	p.cursor = max(0, min(p.cursor, len(p.filtered)-1))
}

const (
	browseUp = 256 + iota
	browseDown
)

func (p *sessionPicker) key(key int) bool {
	if p.confirm != nil {
		target := p.confirm
		p.confirm = nil
		if key != 'y' && key != 'Y' {
			return false
		}
		ok, err := p.remove(target.ID)
		var guarded *store.ErrSessionWriteGuarded
		switch {
		case errors.As(err, &guarded):
			p.flash = "Session is active (a live turn owns it); try again when it finishes."
		case err != nil || !ok:
			p.flash = "Delete failed."
		default:
			for i, s := range p.rows {
				if s.ID == target.ID {
					p.rows = append(p.rows[:i], p.rows[i+1:]...)
					break
				}
			}
			p.refilter(false)
			p.flash = "Deleted."
			return len(p.rows) == 0
		}
		return false
	}
	n := len(p.filtered)
	switch {
	case key == 3:
		return true
	case key == browseUp || key == browseDown:
		if n > 0 {
			step := 1
			if key == browseUp {
				step = -1
			}
			p.cursor = (p.cursor + step + n) % n
		}
	case key == 10 || key == 13:
		if n > 0 {
			p.result = p.filtered[p.cursor].ID
		}
		return true
	case (key == 27 || key == 'q') && p.search == "":
		return true
	case key == 27:
		p.search = ""
		p.refilter(true)
	case key == 127 || key == 8:
		if p.search != "" {
			p.search = p.search[:len(p.search)-1]
			p.refilter(true)
		}
	case key == 'd' && p.search == "" && p.remove != nil && n > 0:
		p.confirm = &p.filtered[p.cursor]
	case key >= 32 && key <= 126:
		p.search += string(rune(key))
		p.refilter(true)
	}
	return false
}

func (p *sessionPicker) draw(w io.Writer, width, height int, now time.Time, color bool) {
	const fixed = 3 + 5 + 2 + 5 + 2 + 12 + 6 + 18 + 6
	fmt.Fprint(w, "\x1b[H\x1b[2J")
	put := func(y, x int, text, style string) {
		r := []rune(text)
		fmt.Fprintf(w, "\x1b[%d;%dH", y+1, x+1)
		if color && style != "" {
			fmt.Fprintf(w, "\x1b[%sm", style)
		}
		fmt.Fprint(w, string(r[:min(len(r), width-1-x)]))
		if color && style != "" {
			fmt.Fprint(w, "\x1b[0m")
		}
	}
	if width < 40 || height < 5 {
		fmt.Fprint(w, "Terminal too small")
		return
	}
	if p.search != "" {
		put(0, 0, "  Browse sessions — filter: "+p.search+"█", "1;36")
	} else {
		put(0, 0, "  Browse sessions — ↑↓ navigate  Enter select  Type to filter  Esc quit", "1;33")
	}
	put(1, 0, fmt.Sprintf("   %-*s  %-5s  %5s  %-10s  %-5s ID", max(20, width-fixed), "Title / Preview", "Stat", "Msgs", "Active", "Src"), "90")
	n := len(p.filtered)
	if n == 0 {
		put(3, 0, "  No sessions match the filter.", "2")
	}
	visible := height - 4
	p.scroll = max(0, min(p.cursor, max(p.scroll, p.cursor-visible+1)))
	nameWidth := max(20, width-3-fixed)
	for i := p.scroll; i < min(n, p.scroll+visible); i++ {
		s := p.filtered[i]
		mark, style := "   ", ""
		if i == p.cursor {
			mark, style = " → ", "1;32"
		}
		name := browseLabel(s)
		if strings.TrimSpace(s.Title) == "" && strings.TrimSpace(s.Preview) == "" {
			name = fmt.Sprintf("%.18s", name)
		}
		row := fmt.Sprintf("%s%-*.*s  %-5s  %5d  %-10s  %-5.6s %.18s", mark, nameWidth, nameWidth, name, p.tag(s.ID), s.MessageCount, store.RelativeTime(s.LastActive, now), browseClean(s.Source), browseClean(s.ID))
		y := 3 + i - p.scroll
		put(y, 0, row, style)
		tagX := 3 + nameWidth + 2
		if i != p.cursor && tagX+5 < width-1 && color {
			shade := map[string]string{"complete": "32", "interrupted": "33", "error": "31", "empty": "90"}[p.status[s.ID]]
			put(y, tagX, fmt.Sprintf("%-5s", p.tag(s.ID)), shade)
		}
	}
	footer, style := "", "90"
	switch {
	case p.confirm != nil:
		footer, style = "  Delete session '"+browseClip(browseLabel(*p.confirm), 40)+"'? [y/N]", "1;31"
	case p.flash != "":
		footer = "  " + p.flash
		p.flash = ""
	default:
		idx, total := p.cursor+1, n
		if n == 0 {
			idx, total = 0, len(p.rows)
		}
		footer = fmt.Sprintf("  %d/%d sessions", idx, total)
		if n > 0 && n < len(p.rows) {
			footer += fmt.Sprintf(" (filtered from %d)", len(p.rows))
		}
		if p.remove != nil && p.search == "" {
			footer += "   d delete"
		}
	}
	put(height-1, 0, footer, style)
}

func (p *sessionPicker) terminal(c *Ctx) bool {
	if !stdinIsTTY(c.Stdin) || !stdoutIsTTY(c.Stdout) || os.Getenv("TERM") == "dumb" {
		return false
	}
	fd := int(c.Stdin.(*os.File).Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return false
	}
	defer term.Restore(fd, state)
	fmt.Fprint(c.Stdout, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(c.Stdout, "\x1b[0m\x1b[?25h\x1b[?1049l")
	in := bufio.NewReader(c.Stdin)
	for {
		width, height, err := term.GetSize(fd)
		if err != nil {
			return false
		}
		p.draw(c.Stdout, width, height, time.Now(), os.Getenv("NO_COLOR") == "")
		key, err := browseReadKey(in, fd)
		if err != nil || width < 40 || height < 5 || p.key(key) {
			return true
		}
	}
}

func browseReadKey(in *bufio.Reader, fd int) (int, error) {
	key, err := in.ReadByte()
	if key != 27 || err != nil {
		return int(key), err
	}
	// Distinguish a lone Esc key from ANSI and application cursor keys.
	var params strings.Builder
	for i := 0; i < 33; i++ {
		if in.Buffered() == 0 {
			n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 50)
			if err != nil {
				return 0, err
			}
			if n == 0 {
				if i == 0 {
					return 27, nil
				}
				return -1, nil
			}
		}
		b, err := in.ReadByte()
		if err != nil {
			return 0, err
		}
		if i == 0 {
			if b == 27 {
				return 27, in.UnreadByte()
			}
			if b == '[' || b == 'O' {
				continue
			}
			return -1, nil
		}
		switch b {
		case 'A', 'k':
			return browseUp, nil
		case 'B', 'j':
			return browseDown, nil
		case 'u', '~':
			return browseEnhancedKey(params.String(), b), nil
		}
		if b < 0x20 || b > 0x3f {
			return -1, nil
		}
		params.WriteByte(b)
	}
	return -1, nil
}

func browseEnhancedKey(raw string, final byte) int {
	parts := strings.Split(raw, ";")
	num := func(s string) int { v, _, _ := strings.Cut(s, ":"); n, _ := strconv.Atoi(v); return n }
	code, modifier := num(parts[0]), 1
	if len(parts) > 1 {
		modifier = num(parts[1])
		_, event, _ := strings.Cut(parts[1], ":")
		if final == 'u' && event == "3" {
			return -1
		}
	}
	if final == '~' {
		if code != 27 || len(parts) < 3 {
			return -1
		}
		code = num(parts[2])
	}
	ctrl := (max(1, modifier)-1)&4 != 0
	switch {
	case code == 10 || code == 13 || code == 27 || code == 32:
		return code
	case code == 3 || ctrl && (code == 'c' || code == 'C'):
		return 3
	case code == 4 || ctrl && (code == 'd' || code == 'D'):
		return 27
	}
	return -1
}
