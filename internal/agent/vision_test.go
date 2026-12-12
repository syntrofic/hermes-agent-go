package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOneshotVisionTool(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("TERMINAL_ENV", "local")
	t.Setenv("OPENAI_API_KEY", "sk-TEST-ONLY")
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "image.png"), picture.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var req struct {
			Model       string
			Messages    []map[string]any
			Temperature *float64
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) == 0 {
			t.Errorf("req %v", err)
			return
		}
		last := req.Messages[len(req.Messages)-1]
		switch n {
		case 1:
			writeSSE(w, sseTool("img", "vision_analyze", `{"image_url":"image.png","question":"what is it?"}`)...)
		case 2:
			body, _ := json.Marshal(last["content"])
			if req.Model != "vision-test" || req.Temperature == nil || *req.Temperature != .3 || r.Header.Get("Authorization") != "Bearer sk-VISION-ONLY" || !strings.Contains(string(body), "data:image/png;base64,"+base64.StdEncoding.EncodeToString(picture.Bytes())) || !strings.Contains(string(body), "what is it?") {
				t.Errorf("vision request model=%s temperature=%v content=%s", req.Model, req.Temperature, body)
			}
			writeSSE(w, sseText("A picture", "stop"))
		case 3:
			if last["role"] != "tool" || !strings.Contains(fmt.Sprint(last["content"]), "A picture") {
				t.Errorf("missing tool result: %v", last)
			}
			writeSSE(w, sseText("done", "stop"))
		default:
			t.Errorf("unexpected call %d", n)
		}
	}))
	defer srv.Close()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("auxiliary:\n  vision:\n    provider: openai\n    model: vision-test\n    base_url: "+srv.URL+"\n    temperature: 0.3\n    api_key: sk-VISION-ONLY\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	rc := RunOneshot(context.Background(), &out, &diag, OneshotOpts{CWD: dir, Model: "primary", Provider: "openai", APIKey: "sk-TEST-ONLY", BaseURL: srv.URL, Query: "look at my picture", ToolNames: []string{"vision_analyze"}, RestrictTools: true})
	if rc != 0 || calls.Load() != 3 || strings.TrimSpace(out.String()) != "done" {
		t.Fatalf("rc=%d calls=%d out=%s diagnostics=%s", rc, calls.Load(), out.String(), diag.String())
	}
}
