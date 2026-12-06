package httpx

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// sseTerm is the length of one SSE line terminator at i (official alternation order
// \r\n | \r(?!\n) | \n), or 0.
func sseTerm(b []byte, i int) int {
	if i >= len(b) {
		return 0
	}
	switch b[i] {
	case '\r':
		if i+1 < len(b) && b[i+1] == '\n' {
			return 2
		}
		return 1
	case '\n':
		return 1
	}
	return 0
}

// sseBoundaries ports re.finditer(_SSE_BOUNDARY_RE): end offsets of every non-overlapping
// pair of consecutive line terminators.
func sseBoundaries(b []byte) []int {
	var ends []int
	for i := 0; i < len(b); {
		if t1 := sseTerm(b, i); t1 > 0 {
			if t2 := sseTerm(b, i+t1); t2 > 0 {
				ends = append(ends, i+t1+t2)
				i += t1 + t2
				continue
			}
		}
		i++
	}
	return ends
}

const sseBoundaryCarry = 3

type capTransport struct {
	inner http.RoundTripper
	limit int64
	label string
	shown func(string) string
}

// RoundTrip ports _make_mcp_body_cap_transport: a declared Content-Length over the cap fails
// before reading; finite bodies are counted; SSE bodies are charged per completed event.
func (t *capTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.inner.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if n, err := strconv.ParseInt(strings.TrimSpace(cl), 10, 64); err == nil && n > t.limit {
			resp.Body.Close()
			return nil, &CapError{Msg: fmt.Sprintf("%sHTTP response declares Content-Length %s > %d bytes cap (from %s)",
				capPrefix(t.label), cl, t.limit, t.shown(req.URL.String()))}
		}
	}
	isSSE := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	resp.Body = &cappedBody{inner: resp.Body, sse: isSSE, limit: t.limit, label: t.label, url: t.shown(req.URL.String())}
	return resp, nil
}

type cappedBody struct {
	inner   io.ReadCloser
	sse     bool
	limit   int64
	label   string
	url     string
	counted int64
	tail    []byte
	err     error
}

func (b *cappedBody) reject() error {
	kind := "HTTP response"
	if b.sse {
		kind = "SSE event"
	}
	return &CapError{Msg: fmt.Sprintf("%s%s exceeds %d bytes (from %s)", capPrefix(b.label), kind, b.limit, b.url)}
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	n, err := b.inner.Read(p)
	if n > 0 {
		chunk := p[:n]
		if b.sse {
			window := append(append([]byte{}, b.tail...), chunk...)
			pos := 0
			for _, end := range sseBoundaries(window) {
				if end <= len(b.tail) {
					continue
				}
				start := pos
				if len(b.tail) > start {
					start = len(b.tail)
				}
				if b.counted+int64(end-start) > b.limit {
					b.err = b.reject()
					return 0, b.err
				}
				b.counted, pos = 0, end
			}
			start := pos
			if len(b.tail) > start {
				start = len(b.tail)
			}
			b.counted += int64(len(window) - start)
			if len(window) > sseBoundaryCarry {
				b.tail = append(b.tail[:0], window[len(window)-sseBoundaryCarry:]...)
			} else {
				b.tail = append(b.tail[:0], window...)
			}
		} else {
			b.counted += int64(n)
		}
		if b.counted > b.limit {
			b.err = b.reject()
			return 0, b.err
		}
	}
	return n, err
}

func (b *cappedBody) Close() error { return b.inner.Close() }
