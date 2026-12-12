package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type dashboardProbeMock func(*http.Request) (*http.Response, error)

func (f dashboardProbeMock) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDashboardProbeMatchOfficial(t *testing.T) {
	p10bHome(t)
	var cases []struct {
		Body, Payload   json.RawMessage
		Code, Transport int
		Custom          bool
		Response        map[string]any
	}
	b, err := os.ReadFile("testdata/dashboard_probe.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 15 {
		t.Fatal("incomplete fixture")
	}
	for i, tc := range cases {
		value, err := pyval.FromJSON(tc.Body)
		if err != nil {
			t.Fatal(err)
		}
		body := value.(*pyval.Map)
		client := &http.Client{Transport: dashboardProbeMock(func(r *http.Request) (*http.Response, error) {
			if tc.Custom || body.M["key"] == "OPENAI_BASE_URL" {
				if r.URL.Host != "endpoint.invalid" {
					t.Fatal("unexpected endpoint")
				}
			} else {
				if r.URL.String() != dashboardCredentialChecks[body.M["key"].(string)] {
					t.Fatal("unexpected fixed target")
				}
				if body.M["key"] == "GEMINI_API_KEY" && r.Header.Get("x-goog-api-key") != "TESTONLY" {
					t.Fatal("missing Gemini header")
				}
			}
			code := tc.Code
			if r.Method == "POST" {
				code = tc.Transport
			}
			return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(tc.Payload))}, nil
		})}
		result := checkDashboardProvider(context.Background(), client, body, tc.Custom)
		raw, _ := json.Marshal(result)
		var got map[string]any
		if json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got, tc.Response) {
			t.Errorf("case %d response differs", i)
		}
	}
}

func TestDashboardProbeLoopback(t *testing.T) {
	p10bHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	var gets, posts, redirected atomic.Int64
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer redirect.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer TESTONLY-probe" {
			t.Error("missing authorization")
		}
		if strings.HasPrefix(r.URL.Path, "/bounce") {
			http.Redirect(w, r, redirect.URL, http.StatusFound)
			return
		}
		switch r.URL.Path {
		case "/models":
			gets.Add(1)
			w.WriteHeader(404)
		case "/v1/models":
			gets.Add(1)
			io.WriteString(w, `{"data":[{"id":"local","reasoning_effort":"low"}]}`)
		case "/v1/chat/completions":
			posts.Add(1)
			var body map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "local" || body["max_tokens"] != float64(1) {
				t.Error("invalid transport request")
			}
			w.WriteHeader(400)
		default:
			t.Error("unexpected endpoint path")
		}
	}))
	defer srv.Close()
	target := customEndpointPath + "/validate"
	body := `{"name":"fixture","base_url":"` + srv.URL + `","model":"","api_key":"TESTONLY-probe"}`
	if dashboardSettingsCall(h, "POST", target, "", body).Code != 401 || dashboardSettingsCall(h, "POST", "/api/providers/validate", "", "{}").Code != 401 {
		t.Fatal("missing auth accepted")
	}
	resp := dashboardSettingsCall(h, "POST", target, fixtureToken, body)
	var out map[string]any
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &out) != nil || out["ok"] != true || out["resolved_base_url"] != srv.URL+"/v1" || posts.Load() != 1 || gets.Load() != 2 {
		t.Fatal("fallback /v1 probe")
	}
	body = strings.ReplaceAll(body, srv.URL, srv.URL+"/bounce")
	resp = dashboardSettingsCall(h, "POST", target, fixtureToken, body)
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &out) != nil || out["ok"] != false || redirected.Load() != 0 {
		t.Fatal("redirect followed")
	}
	if strings.Contains(resp.Body.String(), "TESTONLY-probe") {
		t.Fatal("credential in response")
	}
	if dashboardSettingsCall(h, "POST", "/api/providers/validate", fixtureToken, `{"key":"TESTONLY","value":"unused"}`).Code != 200 {
		t.Fatal("unknown provider")
	}
}
