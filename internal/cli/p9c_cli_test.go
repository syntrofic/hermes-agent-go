package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOneshotGeminiMockRequestShapeAndLoop(t *testing.T) {
	home := p9aHome(t)
	t.Setenv("GOOGLE_API_KEY", "TESTONLY-google-key-0001")
	var paths, queries []string
	var first map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		queries = append(queries, r.URL.RawQuery)
		if r.Header.Get("x-goog-api-key") != "TESTONLY-google-key-0001" {
			t.Errorf("missing x-goog-api-key")
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization must not be set for an API key")
		}
		if strings.Contains(r.URL.RawQuery, "key=") {
			t.Errorf("API key must not be in the query")
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		n++
		if n == 1 {
			first = body
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"read_file\",\"args\":{\"path\":\"note.txt\"}}}]},\"finishReason\":\"STOP\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		// Second turn: tool result must be a user functionResponse, not an OpenAI tool role.
		contents, _ := body["contents"].([]any)
		found := false
		for _, c := range contents {
			cm, _ := c.(map[string]any)
			if cm["role"] != "user" {
				continue
			}
			parts, _ := cm["parts"].([]any)
			for _, p := range parts {
				pm, _ := p.(map[string]any)
				if fr, ok := pm["functionResponse"].(map[string]any); ok && fr["name"] == "read_file" {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("second request missing functionResponse: %s", raw)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"GEMINI_OK\"}]},\"finishReason\":\"STOP\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GEMINI_BASE_URL", srv.URL)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"model:\n  default: gemini-2.5-flash\n  provider: gemini\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "note.txt"), []byte("secret-payload\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldwd) })

	code, so, se := run("--provider", "gemini", "-z", "read the note")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "GEMINI_OK\n" {
		t.Fatalf("stdout %q", so)
	}
	for i, p := range paths {
		if p != "/v1beta/models/gemini-2.5-flash:streamGenerateContent" {
			t.Fatalf("path %q", p)
		}
		if queries[i] != "alt=sse" {
			t.Fatalf("query %q", queries[i])
		}
	}
	if _, ok := first["model"]; ok {
		t.Fatalf("model must be in the URL, not the body")
	}
	if _, ok := first["systemInstruction"]; !ok {
		t.Fatal("missing systemInstruction")
	}
	gen, _ := first["generationConfig"].(map[string]any)
	if gen["maxOutputTokens"] != float64(65535) {
		t.Fatalf("maxOutputTokens %v", gen["maxOutputTokens"])
	}
	tools, _ := first["tools"].([]any)
	if len(tools) == 0 {
		t.Fatal("missing tools")
	}
	tool0, _ := tools[0].(map[string]any)
	decls, _ := tool0["functionDeclarations"].([]any)
	if len(decls) == 0 {
		t.Fatalf("tools shape %v", tool0)
	}
	decl0, _ := decls[0].(map[string]any)
	if _, ok := decl0["parametersJsonSchema"]; !ok {
		t.Fatalf("v1beta tools must use parametersJsonSchema: %v", decl0)
	}
	if strings.Contains(so, "TESTONLY-") || strings.Contains(se, "TESTONLY-") {
		t.Fatal("key leaked")
	}
}

func TestOneshotGeminiMissingKeyTypography(t *testing.T) {
	p9aHome(t)
	code, so, se := run("--provider", "gemini", "-m", "gemini-2.5-flash", "-z", "hi")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(se, "No usable credentials found for provider 'gemini'. Set GOOGLE_API_KEY, GEMINI_API_KEY.") {
		t.Fatalf("stderr %q", se)
	}
}
