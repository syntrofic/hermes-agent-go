package store

import "strings"

const memoryContextOpen = "<memory-context>"
const memoryContextClose = "</memory-context>"

// fenceRecalledContext is official fence_recalled_context: drop block-shaped
// <memory-context> spans (and an unterminated tail). Inline mentions of the
// tag stay. Unchanged text is returned as-is; changed text is stripped.
func fenceRecalledContext(text string) string {
	if text == "" {
		return text
	}
	var s memoryContextScrubber
	s.reset()
	fenced := s.feed(text) + s.flush()
	if fenced == text {
		return text
	}
	return strings.TrimSpace(fenced)
}

type memoryContextScrubber struct {
	inSpan          bool
	buf             string
	atBlockBoundary bool
}

func (s *memoryContextScrubber) reset() {
	s.inSpan = false
	s.buf = ""
	s.atBlockBoundary = true
}

func (s *memoryContextScrubber) feed(text string) string {
	if text == "" {
		return ""
	}
	buf := s.buf + text
	s.buf = ""
	var out []string
	for buf != "" {
		var tag string
		var idx, held int
		if s.inSpan {
			tag = memoryContextClose
			idx = strings.Index(strings.ToLower(buf), tag)
			held = maxPartialSuffix(buf, tag)
		} else {
			tag = memoryContextOpen
			idx = findBoundaryOpenTag(buf, s.atBlockBoundary)
			n := len(tag)
			pending := 0
			if strings.HasSuffix(strings.ToLower(buf), tag) && endsAtBlockBoundary(buf[:len(buf)-n], s.atBlockBoundary) {
				pending = n
			}
			held = pending
			if held == 0 {
				held = maxPartialSuffix(buf, tag)
			}
		}
		if idx < 0 {
			if !s.inSpan {
				visible := buf
				if held > 0 {
					visible = buf[:len(buf)-held]
				}
				s.appendVisible(&out, visible)
			}
			if held > 0 {
				s.buf = buf[len(buf)-held:]
			} else {
				s.buf = ""
			}
			break
		}
		if !s.inSpan {
			s.appendVisible(&out, buf[:idx])
		}
		buf = buf[idx+len(tag):]
		s.inSpan = !s.inSpan
	}
	return strings.Join(out, "")
}

func (s *memoryContextScrubber) flush() string {
	tail := ""
	if !s.inSpan {
		tail = s.buf
	}
	s.buf = ""
	s.inSpan = false
	return tail
}

func (s *memoryContextScrubber) appendVisible(out *[]string, text string) {
	if text == "" {
		return
	}
	*out = append(*out, text)
	s.atBlockBoundary = endsAtBlockBoundary(text, s.atBlockBoundary)
}

func maxPartialSuffix(buf, tag string) int {
	tagLower := strings.ToLower(tag)
	bufLower := strings.ToLower(buf)
	limit := len(tagLower) - 1
	if len(bufLower) < limit {
		limit = len(bufLower)
	}
	for i := limit; i > 0; i-- {
		if strings.HasPrefix(tagLower, bufLower[len(bufLower)-i:]) {
			return i
		}
	}
	return 0
}

func findBoundaryOpenTag(buf string, atBoundary bool) int {
	bufLower := strings.ToLower(buf)
	tagLen := len(memoryContextOpen)
	idx := strings.Index(bufLower, memoryContextOpen)
	for idx != -1 {
		after := idx + tagLen
		if endsAtBlockBoundary(buf[:idx], atBoundary) && after < len(buf) && (buf[after] == '\n' || buf[after] == '\r') {
			return idx
		}
		next := strings.Index(bufLower[idx+1:], memoryContextOpen)
		if next < 0 {
			return -1
		}
		idx = idx + 1 + next
	}
	return -1
}

func endsAtBlockBoundary(text string, atBoundary bool) bool {
	head, sep, tail := cutLastNL(text)
	_ = head
	return strings.TrimSpace(tail) == "" && (sep || atBoundary)
}

func cutLastNL(text string) (head string, sep bool, tail string) {
	i := strings.LastIndex(text, "\n")
	if i < 0 {
		return "", false, text
	}
	return text[:i], true, text[i+1:]
}
