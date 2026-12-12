package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFallbackCheckMatchOfficial(t *testing.T) {
	isolateAuthTestEnvironment(t)
	replayOracleHomeSuite(t, "fallback_check.json")
}

func TestFallbackCheckLiveOneAttempt(t *testing.T) {
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var req struct {
			Model    string
			Messages []struct{ Content string }
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer TESTONLY_local" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 1 || req.Messages[0].Content != "Reply with exactly: OK" {
			t.Error("malformed probe")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Model {
		case "ok":
			fmt.Fprint(w, `{"model":"ignored-local-id","choices":[{"message":{"content":"OK"}}]}`)
		case "empty":
			fmt.Fprint(w, `{"choices":[{"message":{"content":""}}]}`)
		case "broken":
			fmt.Fprint(w, `{"data":{"error":{"message":"echo TESTONLY_local"}}}`)
		case "redirect":
			http.Redirect(w, r, "/never", http.StatusTemporaryRedirect)
		default:
			t.Error("unexpected model")
		}
	}))
	defer srv.Close()
	cfg := "fallback_providers:\n"
	for _, model := range []string{"ok", "empty", "broken", "redirect"} {
		cfg += fmt.Sprintf("- provider: custom\n  model: %s\n  base_url: %s/v1\n  api_key: TESTONLY_local\n", model, srv.URL)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if rc, out, e := run("fallback", "check", "--json"); rc != 0 || requests.Load() != 0 || strings.Contains(out+e, "TESTONLY") {
		t.Fatal("static diagnostic sent a request or printed a key")
	}
	rc, out, e := run("fallback", "check", "--live", "--json")
	if rc != 1 || requests.Load() != 4 || strings.Contains(out+e, "TESTONLY") {
		t.Fatalf("live diagnostics: rc=%d, requests=%d", rc, requests.Load())
	}
	var report struct {
		Ready   bool
		Results []struct {
			Ready    bool
			Status   string
			Returned string `json:"model_returned"`
		}
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.Ready || len(report.Results) != 4 || !report.Results[0].Ready || report.Results[0].Returned != "" || report.Results[1].Status != "live_response" || report.Results[2].Ready || report.Results[3].Ready {
		t.Fatal("wrong verdicts")
	}
}

func TestFallbackCheckRejectsCrossOriginKey(t *testing.T) {
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("DEEPSEEK_API_KEY", "TESTONLY_stays_local")
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("sent cloud credential to unrelated URL") }))
	defer srv.Close()
	cfg := "fallback_providers:\n- provider: deepseek\n  model: probe\n  base_url: " + srv.URL + "\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if rc, out, e := run("fallback", "check", "--live"); rc != 1 || strings.Contains(out+e, "TESTONLY") {
		t.Fatal("did not reject mismatched credential origin")
	}
}

func TestFallbackEvidence(t *testing.T) {
	for _, tc := range []struct {
		requested, returned string
		ok                  bool
	}{
		{"x/chat", "chat-2024-08-06", true}, {"chat", "chat-latest", true}, {"x/chat", "y/chat", false}, {"qwen:4b", "qwen:8b", false}, {"llama:free", "llama", true}, {"chat", "", true}, {"chat", "chat-v2", false}, {"org/m", "projects/id/locations/us/publishers/org/models/m", true},
	} {
		if fallbackModelMatches(tc.requested, tc.returned) != tc.ok {
			t.Errorf("model evidence %v", tc)
		}
	}
}
