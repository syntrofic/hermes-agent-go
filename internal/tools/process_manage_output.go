package tools

import (
	"bytes"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// ptyQueries answers the small set of terminal probes that can block a
// program waiting for an emulator on a headless PTY. Prefixes may straddle reads.
type ptyQueries struct{ pending []byte }

var decMode = regexp.MustCompile(`^\x1b\[\?([0-9]{1,10})\$p$`)

func (q *ptyQueries) process(data []byte) ([]byte, []byte) {
	if len(q.pending) == 0 && bytes.IndexByte(data, 27) < 0 {
		return data, nil
	}
	var out, replies []byte
	for _, b := range data {
		if len(q.pending) == 0 && b != 27 {
			out = append(out, b)
			continue
		}
		if b == 27 {
			out = append(out, q.pending...)
			q.pending = nil
		}
		q.pending = append(q.pending, b)
		if len(q.pending) == 1 || len(q.pending) == 2 && b == '[' ||
			q.pending[1] == '[' && (b < 0x40 || b > 0x7e) && len(q.pending) < 15 {
			continue
		}
		switch string(q.pending) {
		case "\x1b[5n":
			replies = append(replies, "\x1b[0n"...)
		case "\x1b[18t":
			replies = append(replies, "\x1b[8;30;120t"...)
		case "\x1b[6n":
			replies = append(replies, "\x1b[1;1R"...)
		default:
			if m := decMode.FindSubmatch(q.pending); m != nil {
				replies = append(replies, "\x1b[?"+string(m[1])+";0$y"...)
			} else {
				out = append(out, q.pending...)
			}
		}
		q.pending = nil
	}
	return out, replies
}

var processANSI = regexp.MustCompile(`(?s)\x1b(?:\[[0-?]*[ -/]*[@-~]|\].*?(?:\x07|\x1b\\)|[PX^_].*?\x1b\\|[ -/]+[0-~]|[0-~])|\x{9b}[0-?]*[ -/]*[@-~]|\x{9d}.*?(?:\x07|\x{9c})|[\x{80}-\x{9f}]`)
var processLineBreak = regexp.MustCompile(`\r\n|[\n\r\v\f\x1c-\x1e\x{85}\x{2028}\x{2029}]`)

func stripProcessANSI(s string) string { return processANSI.ReplaceAllString(s, "") }
func processLines(s string) []string {
	lines := processLineBreak.Split(s, -1)
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (p *bgProc) Write(data []byte) (int, error) {
	n := len(data)
	p.mu.Lock()
	if p.exit != nil {
		p.mu.Unlock()
		return n, nil
	}
	var replies []byte
	if p.queries != nil {
		data, replies = p.queries.process(data)
	}
	if len(p.incomplete) > 0 {
		data = append(p.incomplete, data...)
		p.incomplete = nil
	}
	// Never replace a valid UTF-8 code point split across two reads.
	cut := len(data)
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				cut = i
			}
			break
		}
	}
	p.incomplete = append(p.incomplete, data[cut:]...)
	chunk := string(data[:cut])
	if p.total == 0 && p.queries == nil {
		for len(chunk) > 0 {
			line, rest, _ := strings.Cut(chunk, "\n")
			if !strings.Contains(line, "no job control in this shell") && !strings.Contains(line, "cannot set terminal process group") && !strings.Contains(line, "tcsetattr: Inappropriate ioctl for device") {
				break
			}
			chunk = rest
		}
	}
	p.appendText(chunk)
	p.mu.Unlock()
	if len(replies) > 0 {
		_, _ = p.proc.Stdin.Write(replies)
	}
	return n, nil
}

func (p *bgProc) appendText(text string) {
	if text == "" {
		return
	}
	old := len(p.output)
	p.output = append(p.output, []rune(text)...)
	p.total += len(p.output) - old
	if drop := len(p.output) - maxProcessChars; drop > 0 {
		p.output = p.output[drop:]
	}
	if len(p.patterns) != 0 {
		p.scanWatch(text, time.Now())
	}
}

type watchRate struct {
	until                     time.Time
	hits, suppressed, strikes int
	struck                    bool
}

func (p *bgProc) scanWatch(text string, now time.Time) {
	var matched []string
	var pattern string
	for _, line := range processLines(text) {
		for _, part := range p.patterns {
			if strings.Contains(line, part) {
				if len(matched) == 0 {
					pattern = part
				}
				matched = append(matched, strings.TrimRight(line, " \t"))
				break
			}
		}
	}
	if len(matched) == 0 {
		return
	}
	w := &p.watch
	if now.Before(w.until) {
		w.suppressed += len(matched)
		if w.struck {
			return
		}
		w.struck = true
		w.strikes++
		if w.strikes < 3 {
			return
		}
	} else {
		if !w.struck {
			w.strikes = 0
		}
		w.struck, w.until = false, now.Add(15*time.Second)
		w.hits++
		output := []rune(strings.Join(matched[:min(20, len(matched))], "\n"))
		if len(output) > 2000 {
			output = append(output[:2000], []rune("\n...(truncated)")...)
		}
		if processWatches.admit(now, p) {
			p.events = append(p.events, map[string]any{"type": "watch_match", "pattern": pattern, "output": string(output), "suppressed": w.suppressed})
		}
		w.suppressed = 0
		if w.hits < 8 {
			return
		}
	}
	p.patterns, p.notify = nil, true
	why := "3 consecutive rate-limit windows triggered (min spacing 15s). "
	if w.hits >= 8 {
		why = "reached the lifetime cap of 8 delivered matches. "
	}
	p.events = append(p.events, map[string]any{"type": "watch_disabled", "suppressed": w.suppressed,
		"message": "Watch patterns disabled for process " + p.ID + " — " + why + "Falling back to notify_on_complete semantics; you'll get exactly one notification when the process exits."})
}

func (p *bgProc) heartbeats(interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	last, seq := 0, 0
	for {
		select {
		case <-p.done:
			return
		case <-t.C:
			p.mu.Lock()
			if delta := p.total - last; delta > 0 && p.exit == nil {
				last, seq = p.total, seq+1
				p.events = append(p.events, map[string]any{"type": "heartbeat", "seq": seq, "interval": int(interval.Seconds()),
					"elapsed": int(time.Since(p.started).Seconds()), "output": p.tail(min(delta, 2000)), "omitted": max(0, delta-2000)})
			}
			p.mu.Unlock()
		}
	}
}
