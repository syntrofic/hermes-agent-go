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
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func writeSSE(w http.ResponseWriter, chunks ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, c := range chunks {
		_, _ = io.WriteString(w, "data: "+c+"\n\n")
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func sseText(text, reason string) string {
	b, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"delta":         map[string]any{"content": text},
			"finish_reason": reason,
		}},
	})
	return string(b)
}

func sseTool(id, name, args string) []string {
	first, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": ""}},
		}}}},
	})
	second, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 0, "function": map[string]any{"arguments": args}},
		}}}},
	})
	done, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
	})
	return []string{string(first), string(second), string(done)}
}

func testClient(t *testing.T, h http.HandlerFunc) (*chatcompletions.Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &chatcompletions.Client{BaseURL: srv.URL}, srv
}

func TestLoopReadFileThenFinal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var bodies []map[string]any
	n := 0
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		bodies = append(bodies, body)
		n++
		if n == 1 {
			writeSSE(w, sseTool("call_1", "read_file", `{"path":"hello.txt"}`)...)
			return
		}
		writeSSE(w, sseText("FILE_OK", "stop"))
	})
	toolList, err := tools.OpenAITools([]string{"read_file"})
	if err != nil {
		t.Fatal(err)
	}
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "read hello.txt", "medium", toolList)
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: client, Request: req, MaxTurns: 8,
		ToolEnv:    tools.Env{Cwd: dir, ValidNames: []string{"read_file"}},
		ValidNames: []string{"read_file"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Final != "FILE_OK" || got.APICalls != 2 || got.ExitReason != "text_response" {
		t.Fatalf("%+v", got)
	}
	if len(bodies) != 2 {
		t.Fatalf("requests %d", len(bodies))
	}
	msgs, _ := bodies[1]["messages"].([]any)
	// system, user, assistant(tool_calls), tool, then model answers
	roles := []string{}
	var toolContent string
	for _, m := range msgs {
		mm := m.(map[string]any)
		roles = append(roles, mm["role"].(string))
		if mm["role"] == "tool" {
			toolContent, _ = mm["content"].(string)
			if mm["tool_call_id"] != "call_1" || mm["name"] != "read_file" {
				t.Errorf("tool msg %+v", mm)
			}
		}
		if mm["role"] == "assistant" {
			if tcs, ok := mm["tool_calls"].([]any); ok && len(tcs) == 1 {
				tc := tcs[0].(map[string]any)
				fn := tc["function"].(map[string]any)
				if fn["name"] != "read_file" {
					t.Errorf("assistant tool_calls %+v", tc)
				}
			}
		}
	}
	if strings.Join(roles, ",") != "system,user,assistant,tool" {
		t.Fatalf("roles %v", roles)
	}
	if !strings.Contains(toolContent, "1|hello world") {
		t.Fatalf("tool content %q", toolContent)
	}
}

func TestLoopUnknownAndUnimplementedThenFinal(t *testing.T) {
	n := 0
	var second []any
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		n++
		if n == 1 {
			// two calls in one round: unknown + unimplemented (sequential)
			w.Header().Set("Content-Type", "text/event-stream")
			chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "id": "c0", "type": "function", "function": map[string]any{"name": "cronjo", "arguments": "{}"}},
				map[string]any{"index": 1, "id": "c1", "type": "function", "function": map[string]any{"name": "cronjob", "arguments": `{}`}},
			}}, "finish_reason": "tool_calls"}}})
			_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\ndata: [DONE]\n\n")
			return
		}
		second, _ = body["messages"].([]any)
		writeSSE(w, sseText("DONE", "stop"))
	})
	valid := []string{"read_file", "terminal", "cronjob"}
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "do stuff", "medium", nil)
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: client, Request: req, MaxTurns: 4, ValidNames: valid,
		ToolEnv: tools.Env{ValidNames: valid},
	})
	if err != nil || got.Final != "DONE" {
		t.Fatalf("err=%v got=%+v", err, got)
	}
	var unknown, unimp string
	for _, m := range second {
		mm := m.(map[string]any)
		if mm["role"] != "tool" {
			continue
		}
		c, _ := mm["content"].(string)
		if mm["name"] == "cronjo" {
			unknown = c
		}
		if mm["name"] == "cronjob" {
			unimp = c
		}
	}
	if !strings.Contains(unknown, "does not exist") || !strings.Contains(unknown, "Did you mean `cronjob`") {
		t.Fatalf("unknown %q", unknown)
	}
	if !strings.Contains(unimp, "not implemented yet") {
		t.Fatalf("unimp %q", unimp)
	}
}

func TestLoopMaxTurnsRequestsSummary(t *testing.T) {
	var sawNudge, toolsOmitted bool
	n := 0
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		n++
		if n == 1 {
			writeSSE(w, sseTool("call_1", "read_file", `{"path":"x"}`)...)
			return
		}
		if body["tools"] == nil {
			toolsOmitted = true
		}
		for _, m := range body["messages"].([]any) {
			mm := m.(map[string]any)
			if mm["role"] == "user" {
				if c, _ := mm["content"].(string); c == tools.MaxIterationsSummaryRequest {
					sawNudge = true
				}
			}
		}
		writeSSE(w, sseText("SUMMARY", "stop"))
	})
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "loop", "medium", nil)
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: client, Request: req, MaxTurns: 1,
		ValidNames: []string{"read_file"},
		ToolEnv:    tools.Env{Cwd: t.TempDir(), ValidNames: []string{"read_file"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Final != "SUMMARY" || !sawNudge || !toolsOmitted {
		t.Fatalf("final=%q nudge=%v toolsNil=%v calls=%d reason=%s", got.Final, sawNudge, toolsOmitted, got.APICalls, got.ExitReason)
	}
	if !strings.HasPrefix(got.ExitReason, "max_iterations_reached(1/1)") {
		t.Fatalf("reason %s", got.ExitReason)
	}
}

func TestLoopInvalidArgs(t *testing.T) {
	n := 0
	var toolBody string
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		n++
		if n == 1 {
			writeSSE(w, sseTool("call_1", "read_file", `not-json`)...)
			return
		}
		for _, m := range body["messages"].([]any) {
			mm := m.(map[string]any)
			if mm["role"] == "tool" {
				toolBody, _ = mm["content"].(string)
			}
		}
		writeSSE(w, sseText("recovered", "stop"))
	})
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "q", "medium", nil)
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: client, Request: req, MaxTurns: 4, ValidNames: []string{"read_file"},
		ToolEnv: tools.Env{ValidNames: []string{"read_file"}},
	})
	if err != nil || got.Final != "recovered" {
		t.Fatalf("%v %+v", err, got)
	}
	if toolBody != tools.InvalidArgsJSON {
		t.Fatalf("args error %q", toolBody)
	}
}

func TestDecodeMultimodalToolResultInLoop(t *testing.T) {
	body := `{"_multimodal":true,"content":[{"type":"text","text":"capture body"},{"type":"image_url","image_url":{"url":"data:image/png;base64,QQ=="}}],"text_summary":"capture summary"}`
	text, images, ok := chatcompletions.DecodeMultimodalToolResult(body)
	if !ok || text != "capture summary" || len(images) != 1 {
		t.Fatalf("decode %q %#v %v", text, images, ok)
	}
}

type multimodalCompleter struct {
	calls int
	last  chatcompletions.Request
}

func (c *multimodalCompleter) Complete(_ context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	c.calls++
	c.last = req
	if c.calls == 1 {
		return chatcompletions.Result{ToolCalls: []chatcompletions.ToolCall{{ID: "call_capture", Type: "function", Function: chatcompletions.ToolFunction{Name: "read_file", Arguments: `{}`}}}}, nil
	}
	return chatcompletions.Result{Content: "CAPTURED"}, nil
}

func TestLoopCarriesMultimodalToolResultImages(t *testing.T) {
	client := &multimodalCompleter{}
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "capture", "medium", nil)
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: client, Request: req, MaxTurns: 4, ValidNames: []string{"read_file"},
		ToolEnv: tools.Env{ValidNames: []string{"read_file"}},
	})
	if err != nil || got.Final != "CAPTURED" || len(got.Messages) == 0 {
		t.Fatalf("err=%v got=%+v", err, got)
	}
}

func TestRunOneCarriesMultimodalToolResultImages(t *testing.T) {
	body := `{"_multimodal":true,"content":[{"type":"text","text":"capture body"},{"type":"image_url","image_url":{"url":"data:image/png;base64,QQ=="}}],"text_summary":"capture summary"}`
	message := toolResultMessage(chatcompletions.ToolCall{ID: "call_capture", Function: chatcompletions.ToolFunction{Name: "computer_use"}}, body)
	if message.Content != "capture body" || message.ToolSummary != "capture summary" || len(message.Images) != 1 || message.Images[0].Base64 != "QQ==" {
		t.Fatalf("message=%#v", message)
	}
}

func TestLoopDecodesMultimodalToolEnvelope(t *testing.T) {
	body := `{"_multimodal":true,"content":[{"type":"text","text":"capture body"},{"type":"image_url","image_url":{"url":"data:image/png;base64,QQ=="}}],"text_summary":"capture summary"}`
	text, images, ok := chatcompletions.DecodeMultimodalToolResult(body)
	if !ok || text != "capture summary" || len(images) != 1 || images[0].Base64 != "QQ==" {
		t.Fatalf("decoded %q %#v %v", text, images, ok)
	}
}
