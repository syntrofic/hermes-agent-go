package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

type chunkBody struct {
	chunks []string
	i      int
}

func (b *chunkBody) Read(p []byte) (int, error) {
	if b.i >= len(b.chunks) {
		return 0, io.EOF
	}
	n := copy(p, b.chunks[b.i])
	if n < len(b.chunks[b.i]) {
		b.chunks[b.i] = b.chunks[b.i][n:]
	} else {
		b.i++
	}
	return n, nil
}
func (b *chunkBody) Close() error { return nil }

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestBodyCapMatchesOfficial replays testdata/golden/oracle/httpx_cap.json, recorded from the
// official tools.mcp.errors._make_mcp_body_cap_transport by scripts/oracle_httpx_cap.py.
func TestBodyCapMatchesOfficial(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/oracle/httpx_cap.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name          string   `json:"name"`
		ContentType   string   `json:"content_type"`
		ContentLength *string  `json:"content_length"`
		Limit         int64    `json:"limit"`
		Chunks        []string `json:"chunks"`
		Body          string   `json:"body"`
		Error         *string  `json:"error"`
	}
	if err := json.Unmarshal(b, &cases); err != nil || len(cases) < 10 {
		t.Fatal(err, len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			inner := rtFunc(func(r *http.Request) (*http.Response, error) {
				h := http.Header{"Content-Type": {c.ContentType}}
				if c.ContentLength != nil {
					h.Set("Content-Length", *c.ContentLength)
				}
				return &http.Response{StatusCode: 200, Header: h, Body: &chunkBody{chunks: append([]string(nil), c.Chunks...)}, Request: r}, nil
			})
			cl, _ := New(Options{Transport: inner, MaxBodyBytes: c.Limit, CapLabel: "MCP"})
			req, _ := cl.NewRequest(context.Background(), "GET", "http://mcp.test/stream", nil)
			var got []byte
			var gotErr error
			resp, err := cl.Do(req)
			if err != nil {
				gotErr = err
			} else {
				buf := make([]byte, 64)
				for {
					n, err := resp.Body.Read(buf)
					got = append(got, buf[:n]...)
					if err != nil {
						if err != io.EOF {
							gotErr = err
						}
						break
					}
				}
			}
			if string(got) != c.Body {
				t.Fatalf("body %q want %q", got, c.Body)
			}
			switch {
			case c.Error == nil && gotErr != nil:
				t.Fatalf("unexpected %v", gotErr)
			case c.Error != nil && (gotErr == nil || !strings.Contains(gotErr.Error(), *c.Error) || !errors.Is(gotErr, ErrBodyTooLarge)):
				t.Fatalf("err %v want %s", gotErr, *c.Error)
			}
		})
	}
}

func TestBaseURLHeadersAndJSON(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("POST", "/v1/chat/completions", httpxtest.JSON(200, map[string]any{"ok": true}))
	c, err := New(Options{BaseURL: s.URL + "/v1", Headers: map[string]string{"Authorization": "Bearer TESTONLY-k"}, UserAgent: "hermes-test"})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := c.NewRequest(context.Background(), "POST", "chat/completions", strings.NewReader(`{"m":1}`))
	resp, err := c.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(err)
	}
	resp.Body.Close()
	rs := s.RequestsTo("/v1/chat/completions")
	if len(rs) != 1 || rs[0].Header.Get("Authorization") != "Bearer TESTONLY-k" || rs[0].Header.Get("User-Agent") != "hermes-test" || string(rs[0].Body) != `{"m":1}` {
		t.Fatalf("%+v", rs)
	}
	if _, err := New(Options{BaseURL: "not a url"}); err == nil {
		t.Fatal("bad base accepted")
	}
}

func TestRedirectStripsAuthorizationCrossOrigin(t *testing.T) {
	other := httpxtest.New(t)
	other.Handle("GET", "/land", httpxtest.Text(200, "ok"))
	s := httpxtest.New(t)
	s.Handle("GET", "/same", httpxtest.Redirect(302, "/land"))
	s.Handle("GET", "/land", httpxtest.Text(200, "ok"))
	s.Handle("GET", "/cross", httpxtest.Redirect(302, other.URL+"/land"))
	for _, strict := range []bool{false, true} {
		c, _ := New(Options{Headers: map[string]string{"Authorization": "Bearer TESTONLY-a", "X-Api-Key": "TESTONLY-b"}, StrictRedirectHeaders: strict})
		for _, p := range []string{"/same", "/cross"} {
			req, _ := c.NewRequest(context.Background(), "GET", s.URL+p, nil)
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
		}
		same := s.RequestsTo("/land")
		cross := other.RequestsTo("/land")
		if same[len(same)-1].Header.Get("Authorization") == "" || same[len(same)-1].Header.Get("X-Api-Key") == "" {
			t.Fatal("same-origin redirect lost headers")
		}
		last := cross[len(cross)-1]
		if last.Header.Get("Authorization") != "" {
			t.Fatal("Authorization crossed origins")
		}
		if strict != (last.Header.Get("X-Api-Key") == "") {
			t.Fatalf("strict=%v X-Api-Key=%q", strict, last.Header.Get("X-Api-Key"))
		}
	}
}

func TestProxyEnvAndNoProxy(t *testing.T) {
	proxy := httpxtest.New(t)
	proxy.Fallback(httpxtest.Text(200, "via-proxy"))
	env := map[string]string{"HTTP_PROXY": proxy.URL}
	c, _ := New(Options{Getenv: func(k string) string { return env[k] }})
	req, _ := c.NewRequest(context.Background(), "GET", "http://upstream.invalid/x", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "via-proxy" || len(proxy.Requests()) != 1 {
		t.Fatalf("%q %d", body, len(proxy.Requests()))
	}
	for host, want := range map[string]bool{"api.example.com": true, "example.com": true, "other.org": false, "10.1.2.3": true, "svc:8080": false} {
		h, port := host, ""
		if i := strings.Index(host, ":"); i > 0 {
			h, port = host[:i], host[i+1:]
		}
		if got := noProxyMatch(h, port, ".example.com, 10.0.0.0/8, svc:9090"); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
	if !noProxyMatch("anything", "", "*") {
		t.Error("* bypass")
	}
	env2 := map[string]string{"ALL_PROXY": proxy.URL, "NO_PROXY": "upstream.invalid"}
	c2, _ := New(Options{Getenv: func(k string) string { return env2[k] }, Timeout: 2 * time.Second})
	req2, _ := c2.NewRequest(context.Background(), "GET", "http://upstream.invalid/x", nil)
	if resp2, err := c2.Do(req2); err == nil {
		resp2.Body.Close()
	}
	if n := len(proxy.Requests()); n != 1 {
		t.Fatalf("NO_PROXY host went through the proxy (%d requests)", n)
	}
}

func TestSSEReaderSpec(t *testing.T) {
	stream := "\ufeff: comment\nevent: a\ndata: one\ndata: two\nid: 7\n\n" +
		"data:no-space\r\n\r\nretry: 1500\ndata: r\n\nid: 9\n\nevent: x\ndata: last\n\ndata: partial"
	r := NewSSEReader(strings.NewReader(stream))
	want := []Event{{Event: "a", Data: "one\ntwo", ID: "7"}, {Data: "no-space", ID: "7"}, {Data: "r", Retry: 1500, ID: "7"}, {Event: "x", Data: "last", ID: "9"}}
	for i, w := range want {
		e, err := r.Next()
		if err != nil || e != w {
			t.Fatalf("%d: %+v %v want %+v", i, e, err, w)
		}
	}
	if _, err := r.Next(); err != io.EOF {
		t.Fatalf("partial trailing event dispatched: %v", err)
	}
	if r.LastEventID() != "9" {
		t.Fatal(r.LastEventID())
	}
}

func TestSSEEndToEndWithLoopbackStream(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("GET", "/burst", httpxtest.SSE(false, httpxtest.SSEEvent{Event: "endpoint", Data: "/messages?id=1"}, httpxtest.SSEEvent{Comment: "ping"}, httpxtest.SSEEvent{Data: "a\nb", ID: "2"}))
	st := httpxtest.NewStream()
	s.Handle("GET", "/live", st.Responder())
	c, _ := New(Options{BaseURL: s.URL, Timeout: -1, MaxBodyBytes: DefaultMaxBodyBytes, CapLabel: "MCP"})
	req, _ := c.NewRequest(context.Background(), "GET", "/burst", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r := NewSSEReader(resp.Body)
	e1, _ := r.Next()
	e2, _ := r.Next()
	resp.Body.Close()
	if e1.Event != "endpoint" || e1.Data != "/messages?id=1" || e2.Data != "a\nb" || e2.ID != "2" {
		t.Fatalf("%+v %+v", e1, e2)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ = c.NewRequest(ctx, "GET", "/live", nil)
	resp, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	<-st.Connected()
	st.Send(httpxtest.SSEEvent{Event: "message", Data: `{"jsonrpc":"2.0"}`})
	e, err := NewSSEReader(resp.Body).Next()
	if err != nil || e.Data != `{"jsonrpc":"2.0"}` {
		t.Fatalf("%+v %v", e, err)
	}
	cancel()
	resp.Body.Close()
}

func TestSequencedResponsesAndMaskedURL(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("*", "/flaky", httpxtest.Status(503), httpxtest.JSON(200, map[string]int{"n": 1}))
	c, _ := New(Options{})
	var codes []int
	for i := 0; i < 3; i++ {
		req, _ := c.NewRequest(context.Background(), "GET", s.URL+"/flaky", nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		codes = append(codes, resp.StatusCode)
	}
	if codes[0] != 503 || codes[1] != 200 || codes[2] != 200 {
		t.Fatal(codes)
	}
	if got := MaskURLPassword("https://user:TESTONLY-pw@host.test/p"); strings.Contains(got, "TESTONLY") {
		t.Fatal(got)
	}
}
