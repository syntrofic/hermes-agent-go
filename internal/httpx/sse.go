package httpx

import (
	"bufio"
	"bytes"
	"io"
	"strconv"
	"strings"
)

// Event is one server-sent event (WHATWG EventSource processing model).
type Event struct {
	Event string // "" means the default "message"
	Data  string
	ID    string
	Retry int // milliseconds, 0 when absent
}

// SSEReader parses a text/event-stream body.
type SSEReader struct {
	r       *bufio.Reader
	started bool
	lastID  string
}

// NewSSEReader wraps a response body.
func NewSSEReader(r io.Reader) *SSEReader { return &SSEReader{r: bufio.NewReader(r)} }

// LastEventID is the most recent id field seen (sent back as Last-Event-ID on reconnect).
func (s *SSEReader) LastEventID() string { return s.lastID }

// readLine returns one line without its terminator (CR, LF or CRLF).
func (s *SSEReader) readLine() (string, error) {
	var buf bytes.Buffer
	for {
		c, err := s.r.ReadByte()
		if err != nil {
			if buf.Len() > 0 && err == io.EOF {
				return buf.String(), io.ErrUnexpectedEOF
			}
			return "", err
		}
		switch c {
		case '\n':
			return buf.String(), nil
		case '\r':
			if n, err := s.r.Peek(1); err == nil && n[0] == '\n' {
				_, _ = s.r.ReadByte()
			}
			return buf.String(), nil
		}
		buf.WriteByte(c)
	}
}

// Next returns the next dispatched event, or io.EOF at end of stream. An event with no data
// lines is not dispatched (spec), but its id still updates LastEventID.
func (s *SSEReader) Next() (Event, error) {
	var ev Event
	var data []string
	hasData := false
	for {
		line, err := s.readLine()
		if err != nil {
			// The spec discards an incomplete trailing event.
			if err == io.ErrUnexpectedEOF {
				err = io.EOF
			}
			return Event{}, err
		}
		if !s.started {
			s.started = true
			line = strings.TrimPrefix(line, "\ufeff")
		}
		if line == "" {
			if !hasData {
				ev = Event{}
				continue
			}
			ev.Data = strings.Join(data, "\n")
			ev.ID = s.lastID
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if found {
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "event":
			ev.Event = value
		case "data":
			data = append(data, value)
			hasData = true
		case "id":
			if !strings.ContainsRune(value, 0) {
				s.lastID = value
			}
		case "retry":
			if n, err := strconv.Atoi(value); err == nil && n >= 0 && strings.Trim(value, "0123456789") == "" {
				ev.Retry = n
			}
		}
	}
}
