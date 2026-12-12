package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestProxyMatchOfficial(t *testing.T) {
	isolateAuthTestEnvironment(t)
	replayOracleHomeSuite(t, "proxy.json")
}

func TestProxyDecisionsMatchOfficial(t *testing.T) {
	var oracle struct {
		Hosts   []struct{ Bound, Host, Origin, Site, Reason string }
		Streams []struct {
			Data   string
			Append bool
		}
	}
	data, err := os.ReadFile("testdata/proxy_cases.json")
	if err != nil || json.Unmarshal(data, &oracle) != nil || len(oracle.Hosts) == 0 || len(oracle.Streams) == 0 {
		t.Fatal("invalid proxy decisions")
	}
	for _, tc := range oracle.Hosts {
		req := httptest.NewRequest("GET", "/health", nil)
		req.Host = tc.Host
		if tc.Origin != "" {
			req.Header.Set("Origin", tc.Origin)
		}
		if tc.Site != "" {
			req.Header.Set("Sec-Fetch-Site", tc.Site)
		}
		if got := proxyLocalError(req, tc.Bound); got != tc.Reason {
			t.Errorf("decision %q, want %q for %#v", got, tc.Reason, tc)
		}
	}
	for _, tc := range oracle.Streams {
		var s proxySSE
		for _, b := range []byte(tc.Data) {
			s.feed([]byte{b})
		}
		if s.shouldAppend() != tc.Append {
			t.Errorf("wrong [DONE] decision for %q", tc.Data)
		}
	}
}

func proxyTestGrant(t *testing.T, provider string, rows ...*pyval.Map) {
	t.Helper()
	gatewayHome(t)
	t.Setenv("NOUS_INFERENCE_BASE_URL", "")
	testStore := oauth.DefaultStore()
	doc := oauth.EmptyStore()
	if provider == "nous" {
		oauth.StoreProviderState(doc, "nous", rows[0], false)
	} else {
		var values []any
		for _, row := range rows {
			values = append(values, row)
		}
		oauth.Section(doc, "credential_pool").Set("xai-oauth", values)
	}
	if err := testStore.Save(doc); err != nil {
		t.Fatal(err)
	}
}

func TestProxyNousLoopback(t *testing.T) {
	var refresh, calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			if r.Method != "POST" || r.FormValue("refresh_token") != "TESTONLY_refresh" || r.Header.Get("Authorization") != "" {
				t.Error("wrong refresh request")
			}
			refresh.Add(1)
			fmt.Fprint(w, `{"access_token":"TESTONLY_new","expires_in":600}`)
		case "/v1/chat/completions":
			data, _ := io.ReadAll(r.Body)
			if string(data) != "{}" || r.URL.RawQuery != "id=a%2Fb" || r.Header.Get("X-Test") != "forward" || r.Header.Get("X-Hop") != "" || r.Header.Get("Cookie") != "" {
				t.Error("incorrect proxy request")
			}
			count := calls.Add(1)
			if count == 1 {
				if r.Header.Get("Authorization") != "Bearer TESTONLY_old" {
					t.Error("wrong initial bearer")
				}
				w.WriteHeader(401)
				return
			}
			if r.Header.Get("Authorization") != "Bearer TESTONLY_new" {
				t.Error("wrong retry bearer")
			}
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("Authorization", "Bearer TESTONLY_new")
			w.Header().Set("X-Replay", "echo TESTONLY_new")
			fmt.Fprint(w, "data: {\"lastOne\":true}\n\n")
		default:
			t.Error("proxy forwarded a disallowed path")
			w.WriteHeader(400)
		}
	}))
	defer upstream.Close()
	old := authRefreshURL
	authRefreshURL = func(provider string) string { return upstream.URL + "/oauth/token" }
	t.Cleanup(func() { authRefreshURL = old })
	row := peerObject("access_token", "TESTONLY_old", "refresh_token", "TESTONLY_refresh", "inference_base_url", "https://unexpected.invalid/v1")
	proxyTestGrant(t, "nous", row)
	if proxyNousBase(row) != oauth.DefaultNousInferenceURL {
		t.Fatal("untrusted token response changed origin")
	}
	t.Setenv("NOUS_INFERENCE_BASE_URL", upstream.URL+"/v1")
	if rc, o, e := run("proxy", "status"); rc != 0 || !strings.Contains(o, "Nous Portal — ready") || strings.Contains(o+e, "TESTONLY") {
		t.Fatal("bad proxy status")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- proxyAdapters[0].serve(ctx, "127.0.0.1", listener) }()
	base := "http://" + listener.Addr().String()
	for _, tc := range []struct {
		path, origin, want string
		status             int
	}{
		{"/health", "", "\"authenticated\":true", 200},
		{"/v1/responses", "", "path_not_allowed", 404},
		{"/v1/chat/completions", "https://other.invalid", "origin_not_allowed", 403},
		{"/v1/chat/completions?id=a%2Fb", "", "data: {\"lastOne\":true}\n\ndata: [DONE]\n\n", 200},
	} {
		method := "POST"
		if tc.path == "/health" {
			method = "GET"
		}
		req, err := http.NewRequest(method, base+tc.path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		req.Header.Set("Authorization", "Bearer TESTONLY_client")
		req.Header.Set("X-Test", "forward")
		req.Header.Set("Connection", "X-Hop")
		req.Header.Set("X-Hop", "must not forward")
		req.Header.Set("Cookie", "test")
		resp, err := authGrantClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.status || !strings.Contains(string(data), tc.want) || strings.Contains(string(data)+fmt.Sprint(resp.Header), "TESTONLY") {
			t.Fatalf("unexpected proxy result for %s (HTTP %d)", tc.path, resp.StatusCode)
		}
	}
	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("proxy did not stop")
	}
	if refresh.Load() != 1 || calls.Load() != 2 {
		t.Fatal("wrong refresh/retry count")
	}
}

func TestProxyXAIQuotaRotation(t *testing.T) {
	var requests atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if r.URL.Path != "/v1/responses" {
			t.Error("xai path")
		}
		if n == 1 {
			if r.Header.Get("Authorization") != "Bearer TESTONLY_a" {
				t.Error("first xai bearer")
			}
			w.WriteHeader(429)
			return
		}
		if r.Header.Get("Authorization") != "Bearer TESTONLY_b" {
			t.Error("retry xai bearer")
		}
		fmt.Fprint(w, "rotated")
	}))
	defer up.Close()
	proxyTestGrant(t, "xai", peerObject("id", "one", "access_token", "TESTONLY_a", "base_url", up.URL+"/v1", "priority", int64(1)), peerObject("id", "two", "access_token", "TESTONLY_b", "base_url", up.URL+"/v1", "priority", int64(2)))
	h := proxyAdapters[1].handler("localhost")
	for range 2 {
		r := httptest.NewRequest("POST", "http://localhost/v1/responses", strings.NewReader("{}"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || w.Body.String() != "rotated" {
			t.Fatalf("xai rotation failed, HTTP %d", w.Code)
		}
	}
	if requests.Load() != 3 {
		t.Fatal("cooldown was not persisted")
	}
}

func TestProxyNoRedirect(t *testing.T) {
	var leaked atomic.Bool
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer sink.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, sink.URL, 307) }))
	defer redirect.Close()
	proxyTestGrant(t, "nous", peerObject("access_token", "TESTONLY", "refresh_token", "TESTONLY"))
	t.Setenv("NOUS_INFERENCE_BASE_URL", redirect.URL+"/v1")
	req := httptest.NewRequest("GET", "http://localhost/v1/models", nil)
	w := httptest.NewRecorder()
	proxyAdapters[0].handler("localhost").ServeHTTP(w, req)
	if w.Code != 307 || leaked.Load() {
		t.Fatal("followed untrusted redirect")
	}
}
