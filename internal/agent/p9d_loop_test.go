package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/provider/codexresponses"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestLoopOfficialResponsesReadFileThenFinal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var paths []string
	var first map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer TESTONLY-openai-key-0001" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		n++
		if n == 1 {
			first = body
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: response.output_item.done\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"hello.txt\\\"}\"}}\n\n")
			_, _ = io.WriteString(w, "event: response.completed\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"hello.txt\\\"}\"}]}}\n\n")
			return
		}
		in, _ := body["input"].([]any)
		found := false
		for _, item := range in {
			im, _ := item.(map[string]any)
			if im["type"] == "function_call_output" && im["call_id"] == "call_1" {
				found = true
			}
		}
		if !found {
			t.Errorf("second request missing function_call_output: %s", raw)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.completed\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"RESP_OK\"}]}]}}\n\n")
	}))
	t.Cleanup(srv.Close)
	toolList, err := tools.OpenAITools([]string{"read_file"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: &codexresponses.Client{BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-openai-key-0001"},
		Request: chatcompletions.Request{
			Model:    "gpt-4o",
			Messages: []chatcompletions.Message{{Role: "system", Content: "sys"}, {Role: "user", Content: "read hello.txt"}},
			Tools:    toolList,
		},
		ToolEnv:    tools.Env{Cwd: dir, ValidNames: []string{"read_file"}, State: tools.NewSessionState()},
		ValidNames: []string{"read_file"},
		MaxTurns:   8,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Final != "RESP_OK" {
		t.Fatalf("final %q", got.Final)
	}
	for _, p := range paths {
		if p != "/v1/responses" {
			t.Fatalf("path %q", p)
		}
	}
	if first["store"] != false || first["stream"] != true {
		t.Fatalf("store/stream %v %v", first["store"], first["stream"])
	}
	if _, ok := first["reasoning"]; ok {
		t.Fatalf("gpt-4o must not send reasoning")
	}
	if strings.Contains(got.Final, "TESTONLY-") {
		t.Fatal("key leaked")
	}
}
