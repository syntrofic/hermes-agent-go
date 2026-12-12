package webhook

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Loopback mock receiver: verifies each pinned scheme the way the gateway adapter does.
func TestPostTestSignsForEachScheme(t *testing.T) {
	const secret = "TESTONLY-secret-0123456789abcdef"
	var got http.Header
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(202)
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	now := time.Unix(1700000000, 0)
	body := []byte(DefaultTestPayload)
	for _, scheme := range []any{"generic", "github", "gitlab", "linear", nil, false} {
		status, resp, err := PostTest(srv.URL+"/webhooks/a", body, TestSignatureHeaders(scheme, secret, body, now))
		if err != nil || status != 202 || resp != "ok" {
			t.Fatalf("%v: %d %q %v", scheme, status, resp, err)
		}
		if string(gotBody) != string(body) || got.Get("Content-Type") != "application/json" {
			t.Fatalf("%v: body/ctype %q %q", scheme, gotBody, got.Get("Content-Type"))
		}
		switch scheme {
		case "github":
			if got.Get("X-Hub-Signature-256") != "sha256="+mac(secret, body) || got.Get("X-GitHub-Event") != "test" {
				t.Fatal("github headers")
			}
		case "linear":
			if got.Get("Linear-Signature") != mac(secret, body) {
				t.Fatal("linear header")
			}
		case "gitlab":
			if got.Get("X-Gitlab-Token") != secret {
				t.Fatal("gitlab header")
			}
		default:
			if got.Get("X-Webhook-Timestamp") != "1700000000" ||
				got.Get("X-Webhook-Signature-V2") != mac(secret, append([]byte("1700000000."), body...)) {
				t.Fatalf("%v: v2 headers %v", scheme, got)
			}
		}
	}
}

func TestPostTestErrorsReadLikeURLLib(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }))
	_, _, err := PostTest(srv.URL, nil, nil)
	srv.Close()
	if err == nil || err.Error() != "HTTP Error 404: Not Found" {
		t.Fatalf("%v", err)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	_, _, err = PostTest("http://"+addr+"/x", nil, nil)
	if err == nil || err.Error() != "<urlopen error [Errno 111] Connection refused>" {
		t.Fatalf("%v", err)
	}
}

func TestShlexQuote(t *testing.T) {
	for in, want := range map[string]string{"": "''", "a,b": "a,b", "it's": `'it'"'"'s'`, "a b": "'a b'"} {
		if got := ShlexQuote(in); got != want {
			t.Fatalf("%q: %q", in, got)
		}
	}
}
