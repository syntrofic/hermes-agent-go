package computeruse

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

type multimodalToolFence struct{}

func (multimodalToolFence) AssertAgentMayAct() (botdesktop.Lease, error) {
	return botdesktop.Lease{Holder: botdesktop.Agent, Epoch: 1}, nil
}

func (multimodalToolFence) Lease() botdesktop.Lease {
	return botdesktop.Lease{Holder: botdesktop.Agent, Epoch: 1}
}

func TestComputerUseToolReturnsNativeScreenshotEnvelope(t *testing.T) {
	profile := t.TempDir()
	mock := newMockBackend(t, func(name string, _ map[string]any, _ int) mcp.CallToolRawResult {
		switch name {
		case "list_windows":
			return mcp.CallToolRawResult{StructuredContent: map[string]any{"windows": []any{map[string]any{
				"app_name": "Notes", "window_id": 77, "pid": 42, "title": "Note", "z_index": 1,
			}}}}
		case "screenshot":
			return mcp.CallToolRawResult{Content: []mcp.ContentPart{
				{Type: "text", Text: "captured"},
				{Type: "image", MIME: "image/png", Data: "iVBORw0KGgo="},
			}}
		}
		return mcp.CallToolRawResult{}
	})
	backend := mock.backend(profile)
	body := Tool{
		ProfileHome: profile,
		SessionID:   "multimodal-fixture",
		Fence:       multimodalToolFence{},
		Get: func(context.Context, string, string, bool) (*Backend, error) {
			return backend, nil
		},
	}.Run(context.Background(), map[string]any{"action": "capture", "mode": "vision"})
	var envelope struct {
		Multimodal  bool             `json:"_multimodal"`
		Content     []map[string]any `json:"content"`
		TextSummary string           `json:"text_summary"`
		Meta        map[string]any   `json:"meta"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err != nil {
		t.Fatalf("decode %v: %s", err, body)
	}
	if !envelope.Multimodal || len(envelope.Content) != 2 || envelope.Content[1]["type"] != "image_url" {
		t.Fatalf("envelope %#v", envelope)
	}
	if !strings.Contains(envelope.TextSummary, "capture mode=vision") {
		t.Fatalf("summary %q", envelope.TextSummary)
	}
	path, _ := envelope.Meta["screenshot_path"].(string)
	if path == "" {
		t.Fatalf("screenshot path missing: %#v", envelope.Meta)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("screenshot permissions %v %v", info, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || base64.StdEncoding.EncodeToString(data) != "iVBORw0KGgo=" {
		t.Fatalf("screenshot bytes %v", err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(profile, "cache", "images"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != resolved {
		t.Fatalf("screenshot path %q", path)
	}
}
