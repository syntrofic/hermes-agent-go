package cli

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/diagnostics"
)

type debugTransport func(*http.Request) (*http.Response, error)

func (m debugTransport) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }

func debugHome(t *testing.T) string {
	t.Helper()
	h := oneshotHome(t)
	isolateAuthTestEnvironment(t)
	prev := debugClient
	debugClient = diagnostics.Client{Transport: debugTransport(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected network request")
		return nil, errors.New("blocked")
	})}
	t.Cleanup(func() { debugClient = prev })
	if e := os.MkdirAll(filepath.Join(h, "logs"), 0700); e != nil {
		t.Fatal(e)
	}
	sample := `model:
  provider: test_private_provider
  default: test_private_model
toolsets: [hermes-cli, test_private_toolset]
test_private_field: test_private_value
fallback_providers:
  - provider: test_private_route
    base_url: 'https://alpha:secret@example.invalid/path?token=TESTONLY_QUERY'
    api_key: TESTONLY_INLINE
    headers: {opaque: TESTONLY_HEADER}
    command: TESTONLY_COMMAND
`
	if e := os.WriteFile(filepath.Join(h, "config.yaml"), []byte(sample), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(h, "logs", "agent.log"), []byte("previous line\n2026-01-02 00:10:30 ERROR [test_private_user] agent.test_private_name: HTTP 401 test_private_message test@example.invalid --password TESTONLY_SECRET\n"), 0600); e != nil {
		t.Fatal(e)
	}
	return h
}

func TestDumpNativeReport(t *testing.T) {
	h := debugHome(t)
	t.Setenv("OPENAI_API_KEY", "abcdTESTONLYefgh")
	t.Setenv("TERMINAL_ENV", "docker")
	if e := os.MkdirAll(filepath.Join(h, "cron"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(h, "cron", "jobs.json"), []byte("\ufeff"+`{"jobs":[{},{"enabled":false}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	for _, args := range [][]string{{"dump"}, {"dump", "--show-keys"}} {
		code, out, se := run(args...)
		if code != 0 || se != "" || strings.Contains(out, "TESTONLY") || strings.Contains(out, "alpha:secret") || !strings.Contains(out, "1 active / 2 total") || !strings.Contains(out, "TERMINAL_ENV overrides") || !strings.Contains(out, "credential_source") || strings.Contains(out, "abcd...efgh") != (len(args) > 1) {
			t.Fatalf("dump %d %q %q", code, out, se)
		}
	}
}

func TestDebugOfflineAndConsent(t *testing.T) {
	h := debugHome(t)
	if e := os.MkdirAll(filepath.Join(h, "pastes"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(h, "pastes", "pending.json"), []byte(`[{"url":"https://paste.rs/old","expire_at":1}]`), 0600); e != nil {
		t.Fatal(e)
	}
	code, out, se := run("debug")
	if code != 0 || se != "" || !strings.Contains(out, "Usage: hermes debug") {
		t.Fatalf("usage %d %q %q", code, out, se)
	}
	for _, args := range [][]string{{"debug", "share"}, {"debug", "share", "--nous"}} {
		code, out, se = runWithStdin("yes\n", args...)
		if code != 1 || !strings.Contains(se, "requires --yes") || strings.Contains(out, "test_private_message") {
			t.Fatalf("confirmation %d %q %q", code, out, se)
		}
	}
	for _, args := range [][]string{{"debug", "share", "--local", "--nous", "--lines", "1"}, {"-z", "/debug local upload nous"}} {
		code, out, se = run(args...)
		if code != 0 || se != "" || strings.Contains(out, "TESTONLY") || strings.Contains(out, "test@example") || !strings.Contains(out, "FULL agent.log") || !strings.Contains(out, "test_private_message") {
			t.Fatalf("local %d %q %q", code, out, se)
		}
	}
	code, out, se = run("-z", "/debug do not upload")
	if code != 0 || se != "" || !strings.Contains(out, "Nothing was uploaded.") {
		t.Fatalf("refusal %d %q %q", code, out, se)
	}
}

func TestDebugSharePublicAndDelete(t *testing.T) {
	h := debugHome(t)
	calls := 0
	debugClient.Transport = debugTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method == "DELETE" {
			if r.URL.String() != "https://paste.rs/TESTONLY" {
				t.Fatal("wrong delete address")
			}
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
		}
		if r.URL.String() != "https://paste.rs/" || r.Method != "POST" {
			t.Fatal("unexpected target")
		}
		b, e := io.ReadAll(r.Body)
		if e != nil || bytes.Contains(b, []byte("TESTONLY")) || bytes.Contains(b, []byte("test_private")) || bytes.Contains(b, []byte(h)) || !bytes.Contains(b, []byte("401  x1")) || !bytes.Contains(b, []byte("PUBLIC SUMMARY")) {
			t.Fatalf("public summary %s %v", b, e)
		}
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader("https://paste.rs/TESTONLY\n"))}, nil
	})
	for _, args := range [][]string{{"debug", "share", "-y", "--no-redact"}, {"-z", "/debug upload"}} {
		code, out, se := run(args...)
		if code != 0 || se != "" || !strings.Contains(out, "Debug summary uploaded:") || !strings.Contains(out, "auto-delete in 6 hours") {
			t.Fatalf("share %d %q %q", code, out, se)
		}
	}
	code, out, se := run("debug", "delete", "https://paste.rs/TESTONLY", "https://dpaste.com/ABC/", "https://example.invalid/logs?access_token=TESTONLY_OPAQUE", "https://paste.rs/../unexpected")
	if code != 0 || se != "" || calls != 3 || strings.Contains(out, "TESTONLY_OPAQUE") || !strings.Contains(out, "✓ Deleted") || !strings.Contains(out, "only paste.rs") || !strings.Contains(out, "dpaste.com pastes cannot") {
		t.Fatalf("delete %d %q %q", code, out, se)
	}
}

func TestDebugDpasteFallback(t *testing.T) {
	debugHome(t)
	debugClient.Transport = debugTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "paste.rs" {
			return nil, errors.New("TESTONLY_FAILURE")
		}
		if r.URL.Host != "dpaste.com" || r.FormValue("expiry_days") != "3" || !strings.Contains(r.FormValue("content"), "PUBLIC SUMMARY") || strings.Contains(r.FormValue("content"), "test_private") {
			t.Fatal("unexpected fallback form")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("https://dpaste.com/ABC/"))}, nil
	})
	code, out, se := run("debug", "share", "--yes", "--expire", "3")
	if code != 0 || se != "" || !strings.Contains(out, "3 day(s)") || strings.Contains(out, "TESTONLY_FAILURE") {
		t.Fatalf("fallback %d %q %q", code, out, se)
	}
}

func TestDebugPrivateLoopback(t *testing.T) {
	debugHome(t)
	var target string
	var size int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/diagnostics/upload-url":
			var req struct {
				ContentType string
				SizeBytes   int
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || req.ContentType != "application/gzip" || req.SizeBytes < 1 {
				t.Error("invalid presign request")
			}
			size = req.SizeBytes
			fmt.Fprintf(w, `{"uploadUrl":"%s/upload?signature=TESTONLY_SIGNATURE","viewUrl":"%s/view","expiresAt":"2026-02-12T00:00:00Z"}`, target, target)
		case "/upload":
			if r.Method != "PUT" || r.ContentLength != int64(size) || r.Header.Get("Content-Type") != "application/gzip" {
				t.Error("invalid PUT headers")
			}
			z, e := gzip.NewReader(r.Body)
			if e != nil {
				t.Error(e)
				return
			}
			defer z.Close()
			var doc struct {
				Format   string
				Redacted bool
				Files    map[string]string
			}
			if json.NewDecoder(z).Decode(&doc) != nil || doc.Format != "hermes-debug-share/1" || !doc.Redacted || !strings.Contains(doc.Files["agent.log"], "test_private_message") || strings.Contains(doc.Files["report"], "TESTONLY") {
				t.Error("bad envelope")
			}
		default:
			t.Error("unknown endpoint")
		}
	}))
	defer srv.Close()
	target = srv.URL
	t.Setenv("HERMES_DIAGNOSTICS_BASE_URL", target)
	debugClient.Transport = debugTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.String(), target+"/") {
			t.Fatal("outside loopback")
		}
		return srv.Client().Transport.RoundTrip(r)
	})
	code, out, se := run("debug", "share", "--nous", "--yes")
	if code != 0 || se != "" || strings.Contains(out, "TESTONLY") || !strings.Contains(out, "View URL  "+target+"/view") {
		t.Fatalf("private %d %q %q", code, out, se)
	}
}

func TestDebugGatewaySweepStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls int
	sweepDebugPastes(ctx, time.Millisecond, func() { calls++; cancel() })
	if calls < 1 {
		t.Fatal("missing cleanup tick")
	}
}
