package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func multimodalFixturePNG(t *testing.T) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 24, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 24; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestLoopMCPImageReachesNextProviderRequest(t *testing.T) {
	profile := t.TempDir()
	pngData := multimodalFixturePNG(t)
	runtime := mcp.NewRuntime()
	defer runtime.Close()
	runtime.Add(mcp.ConnectMock("vision", []mcp.Tool{{Name: "capture"}}, func(context.Context, string, map[string]any) (string, error) {
		raw, err := json.Marshal(mcp.CallToolRawResult{Content: []mcp.ContentPart{
			{Type: "text", Text: "MCP screenshot summary"},
			{Type: "image", MIME: "image/png", Data: pngData},
		}})
		return string(raw), err
	}))
	runtime.SetProfileHome(profile)
	var requests []map[string]any
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		requests = append(requests, body)
		if len(requests) == 1 {
			writeSSE(w, sseTool("call_mcp_image", "tool_call", `{"name":"mcp__vision__capture","arguments":{}}`)...)
			return
		}
		writeSSE(w, sseText("IMAGE_SEEN", "stop"))
	})
	toolList, err := tools.OpenAITools([]string{"tool_call"})
	if err != nil {
		t.Fatal(err)
	}
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "capture", "medium", toolList)
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: client, Request: req, MaxTurns: 4,
		ValidNames: []string{"tool_call"},
		ToolEnv: tools.Env{
			MCP: runtime, HermesHome: profile, ValidNames: []string{"tool_call"},
			Assembly: &tools.Assembly{Visible: []string{"tool_call"}, Deferred: []string{"mcp__vision__capture"}},
		},
	})
	if err != nil || got.Final != "IMAGE_SEEN" || len(requests) != 2 {
		t.Fatalf("err=%v final=%q requests=%d", err, got.Final, len(requests))
	}
	raw, err := json.Marshal(requests[1])
	if err != nil {
		t.Fatal(err)
	}
	wire := string(raw)
	if !strings.Contains(wire, `"type":"image_url"`) || !strings.Contains(wire, "data:image/png;base64,"+pngData) {
		t.Fatalf("next request has no MCP image: %s", wire)
	}
	if strings.Contains(wire, `"_multimodal"`) || strings.Contains(wire, "MCP screenshot summary\n[image:") {
		t.Fatalf("raw envelope reached provider: %s", wire)
	}
	var toolMessage chatcompletions.Message
	for _, message := range got.Messages {
		if message.Role == "tool" && message.Name == "tool_call" {
			toolMessage = message
		}
	}
	if len(toolMessage.Images) != 1 || toolMessage.Images[0].Base64 != pngData {
		t.Fatalf("tool message %#v", toolMessage)
	}
	if !strings.Contains(toolMessage.ToolSummary, "MCP screenshot summary") || strings.Contains(toolMessage.ToolSummary, pngData) {
		t.Fatalf("tool summary %q", toolMessage.ToolSummary)
	}
}
