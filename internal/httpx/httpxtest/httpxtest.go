// Package httpxtest runs scripted HTTP servers on 127.0.0.1 for tests of network features:
// routes with canned or sequenced responses, server-sent event streams, and a log of every
// request received. Servers never bind a non-loopback address.
package httpxtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Request is one recorded request.
type Request struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   []byte
}

// JSON decodes the recorded body into v.
func (r Request) JSON(v any) error { return json.Unmarshal(r.Body, v) }

// Responder writes a response for a recorded request.
type Responder func(w http.ResponseWriter, r *http.Request, rec Request)

// Server is a loopback test server.
type Server struct {
	t        testing.TB
	srv      *http.Server
	ln       net.Listener
	mu       sync.Mutex
	routes   map[string][]Responder // "METHOD /path" or "* /path"
	calls    map[string]int
	requests []Request
	fallback Responder
	URL      string // http://127.0.0.1:<port>
}

// New starts a server bound to 127.0.0.1:0 and closes it at test cleanup.
func New(t testing.TB) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("httpxtest: listen: %v", err)
	}
	s := &Server{t: t, ln: ln, routes: map[string][]Responder{}, calls: map[string]int{},
		URL: "http://" + ln.Addr().String()}
	s.fallback = Status(http.StatusNotFound)
	s.srv = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	t.Cleanup(s.Close)
	return s
}

// Close stops the server (idempotent).
func (s *Server) Close() { _ = s.srv.Close() }

// Handle scripts METHOD path ("*" matches any method). Several responders play in order,
// the last one repeating.
func (s *Server) Handle(method, path string, rs ...Responder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes[strings.ToUpper(method)+" "+path] = rs
}

// Fallback sets the responder for unscripted routes (default 404).
func (s *Server) Fallback(r Responder) { s.mu.Lock(); s.fallback = r; s.mu.Unlock() }

// Requests returns a copy of every request received so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// RequestsTo filters Requests by path.
func (s *Server) RequestsTo(path string) []Request {
	var out []Request
	for _, r := range s.Requests() {
		if r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rec := Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body}
	s.mu.Lock()
	s.requests = append(s.requests, rec)
	key := r.Method + " " + r.URL.Path
	rs, ok := s.routes[key]
	if !ok {
		key = "* " + r.URL.Path
		rs, ok = s.routes[key]
	}
	var resp Responder
	if ok && len(rs) > 0 {
		i := s.calls[key]
		if i >= len(rs) {
			i = len(rs) - 1
		}
		resp = rs[i]
		s.calls[key]++
	} else {
		resp = s.fallback
	}
	s.mu.Unlock()
	resp(w, r, rec)
}

// Status replies with an empty body.
func Status(code int) Responder {
	return func(w http.ResponseWriter, _ *http.Request, _ Request) { w.WriteHeader(code) }
}

// Text replies with a text/plain body.
func Text(code int, body string) Responder {
	return func(w http.ResponseWriter, _ *http.Request, _ Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

// JSON replies with v encoded as application/json.
func JSON(code int, v any) Responder {
	return func(w http.ResponseWriter, _ *http.Request, _ Request) {
		b, err := json.Marshal(v)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(b)
	}
}

// WithHeaders adds response headers before r runs.
func WithHeaders(h map[string]string, r Responder) Responder {
	return func(w http.ResponseWriter, req *http.Request, rec Request) {
		for k, v := range h {
			w.Header().Set(k, v)
		}
		r(w, req, rec)
	}
}

// Redirect replies with a redirect to target.
func Redirect(code int, target string) Responder {
	return func(w http.ResponseWriter, r *http.Request, _ Request) { http.Redirect(w, r, target, code) }
}

// Func adapts a plain handler.
func Func(f func(w http.ResponseWriter, r *http.Request, rec Request)) Responder { return f }

// SSEEvent is one event an SSE responder writes.
type SSEEvent struct {
	Event string
	Data  string // multi-line data is split into data: lines
	ID    string
	Retry int
	// Comment writes ":<Comment>" (keepalive) instead of an event.
	Comment string
	// Delay waits before writing this event.
	Delay time.Duration
}

// Format renders e in text/event-stream form.
func (e SSEEvent) Format() string {
	var b strings.Builder
	if e.Comment != "" {
		b.WriteString(":" + e.Comment + "\n\n")
		return b.String()
	}
	if e.Event != "" {
		b.WriteString("event: " + e.Event + "\n")
	}
	if e.ID != "" {
		b.WriteString("id: " + e.ID + "\n")
	}
	if e.Retry > 0 {
		fmt.Fprintf(&b, "retry: %d\n", e.Retry)
	}
	for _, l := range strings.Split(e.Data, "\n") {
		b.WriteString("data: " + l + "\n")
	}
	b.WriteString("\n")
	return b.String()
}

// SSE streams events (flushed one by one) and, when hold is true, keeps the stream open
// until the client disconnects or the server closes.
func SSE(hold bool, events ...SSEEvent) Responder {
	return func(w http.ResponseWriter, r *http.Request, _ Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		if fl != nil {
			fl.Flush()
		}
		for _, e := range events {
			if e.Delay > 0 {
				select {
				case <-time.After(e.Delay):
				case <-r.Context().Done():
					return
				}
			}
			if _, err := io.WriteString(w, e.Format()); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if hold {
			<-r.Context().Done()
		}
	}
}

// Stream is a live SSE channel the test pushes events into (e.g. an MCP SSE transport's
// GET stream): attach it with Handle(..., stream.Responder()).
type Stream struct {
	ch        chan SSEEvent
	connected chan struct{}
	once      sync.Once
}

// NewStream makes a Stream with a buffered event queue.
func NewStream() *Stream {
	return &Stream{ch: make(chan SSEEvent, 64), connected: make(chan struct{})}
}

// Send queues an event for the connected client.
func (s *Stream) Send(e SSEEvent) { s.ch <- e }

// Connected is closed when a client first attaches.
func (s *Stream) Connected() <-chan struct{} { return s.connected }

// Responder serves the stream until the client goes away.
func (s *Stream) Responder() Responder {
	return func(w http.ResponseWriter, r *http.Request, _ Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		if fl != nil {
			fl.Flush()
		}
		s.once.Do(func() { close(s.connected) })
		for {
			select {
			case e := <-s.ch:
				if _, err := io.WriteString(w, e.Format()); err != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
			case <-r.Context().Done():
				return
			}
		}
	}
}
