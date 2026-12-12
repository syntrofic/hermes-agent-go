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

func TestProfileDescribeAuto(t *testing.T) {
	dir := fixtureHome(t)
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MaxTokens   int `json:"max_tokens"`
			Temperature float64
			Messages    []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.MaxTokens != 400 || req.Temperature != 0.3 || len(req.Messages) != 2 || !strings.Contains(req.Messages[1].Content, "notes/index") || strings.Contains(req.Messages[1].Content, "PRIVATE NOTES") {
			t.Errorf("unexpected profile prompt %v", err)
			w.WriteHeader(400)
			return
		}
		reply := `{"description":"Focused on indexing."}`
		if count.Add(1) == 2 {
			reply = `{"description":"partial`
		}
		payload, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", payload)
	}))
	defer srv.Close()
	setMockEndpoint(t, srv.URL)
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(fmt.Sprintf("auxiliary:\n  profile_describer:\n    model: local\n    provider: custom\n    api_key: TESTONLY-mock\n    base_url: %s\n", srv.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(dir, "skills", "notes", "index")
	if err := os.MkdirAll(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("PRIVATE NOTES"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out, msg := run("profile", "describe", "default", "--auto"); code != 0 || out != "Described 'default': Focused on indexing.\n" {
		t.Fatalf("%d %q %q", code, out, msg)
	}
	if code, _, msg := run("profile", "describe", "default", "--auto"); code != 1 || !strings.Contains(msg, "malformed/truncated JSON") {
		t.Fatalf("%d %q", code, msg)
	}
	if code, out, _ := run("profile", "describe", "default"); code != 0 || !strings.Contains(out, "Focused on indexing.") {
		t.Fatal(code, out)
	}
	if code, _, e := run("profile", "describe", "default", "--text", "manual"); code != 0 {
		t.Fatal(e)
	}
	if code, _, msg := run("profile", "describe", "default", "--auto"); code != 1 || !strings.Contains(msg, "user-authored") || count.Load() != 2 {
		t.Fatal(code, msg)
	}
	if code, _, msg := run("profile", "describe", "--all", "--auto"); code != 0 || count.Load() != 2 {
		t.Fatal(code, msg)
	}
}
