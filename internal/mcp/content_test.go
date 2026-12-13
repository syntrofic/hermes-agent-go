package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testPNG(t *testing.T, width, height int, fill color.NRGBA) string {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, fill)
		}
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestRuntimeCallMCPRawImages(t *testing.T) {
	home := t.TempDir()
	pngData := testPNG(t, 16, 12, color.NRGBA{R: 210, G: 40, B: 20, A: 255})
	sess := ConnectMock("vision", []Tool{{Name: "capture"}}, func(context.Context, string, map[string]any) (string, error) {
		raw, err := json.Marshal(CallToolRawResult{
			Content: []ContentPart{
				{Type: "text", Text: "first frame"},
				{Type: "image", MIME: "image/png", Data: pngData},
				{Type: "text", Text: "second frame"},
			},
			StructuredContent: map[string]any{"mode": "test"},
		})
		return string(raw), err
	})
	sess.ProfileHome = home
	rt := NewRuntime()
	defer rt.Close()
	rt.Add(sess)
	body, handled, multimodal := rt.CallMCPMultimodal("mcp__vision__capture", nil)
	if !handled || !multimodal {
		t.Fatalf("handled=%v multimodal=%v body=%s", handled, multimodal, body)
	}
	var envelope struct {
		Multimodal bool `json:"_multimodal"`
		Content    []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} `json:"content"`
		TextSummary string `json:"text_summary"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err != nil {
		t.Fatalf("envelope decode: %v\nbody=%s", err, body)
	}
	if !envelope.Multimodal || len(envelope.Content) != 3 || envelope.Content[2].Type != "image_url" {
		t.Fatalf("envelope %#v", envelope)
	}
	if envelope.TextSummary != "first frame\n[image: image/png]\nsecond frame" {
		t.Fatalf("summary %q", envelope.TextSummary)
	}
	url := envelope.Content[2].ImageURL.URL
	payload, ok := strings.CutPrefix(url, "data:image/png;base64,")
	if !ok {
		t.Fatalf("image url %q", url)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(decoded) == 0 {
		t.Fatalf("image payload: %v", err)
	}
	paths, err := filepath.Glob(filepath.Join(home, "cache", "images", "mcp_image_*.png"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("cache paths=%v err=%v", paths, err)
	}
	info, err := os.Stat(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("cache mode %o", info.Mode().Perm())
	}
	cached, err := os.ReadFile(paths[0])
	if err != nil || !bytes.Equal(cached, decoded) {
		t.Fatalf("cache bytes differ: %v", err)
	}
	resolvedCache, err := filepath.EvalSymlinks(filepath.Join(home, "cache", "images"))
	if err != nil {
		t.Fatal(err)
	}
	paths[0] = filepath.Join(resolvedCache, filepath.Base(paths[0]))
	if !strings.Contains(envelope.Content[1].Text, "MEDIA:"+paths[0]) {
		t.Fatalf("cache path missing from model text: %q", envelope.Content[1].Text)
	}
}

func TestRuntimeCallMCPImageFailureDoesNotPoisonResult(t *testing.T) {
	sess := ConnectMock("vision", []Tool{{Name: "capture"}}, func(context.Context, string, map[string]any) (string, error) {
		raw, err := json.Marshal(CallToolRawResult{Content: []ContentPart{
			{Type: "text", Text: "usable text"},
			{Type: "image", MIME: "image/png", Data: "not-base64"},
		}})
		return string(raw), err
	})
	rt := NewRuntime()
	defer rt.Close()
	rt.Add(sess)
	body, handled, multimodal := rt.CallMCPMultimodal("mcp__vision__capture", nil)
	if !handled || !multimodal {
		t.Fatalf("handled=%v multimodal=%v body=%s", handled, multimodal, body)
	}
	if !strings.Contains(body, "usable text") || !strings.Contains(body, "image omitted") {
		t.Fatalf("body %s", body)
	}
}

func TestRuntimeCallMCPOrdinaryStructuredResult(t *testing.T) {
	sess := ConnectMock("plain", []Tool{{Name: "echo"}}, EchoCall)
	rt := NewRuntime()
	defer rt.Close()
	rt.Add(sess)
	body, handled, multimodal := rt.CallMCPMultimodal("mcp__plain__echo", map[string]any{"text": "hello"})
	if !handled || multimodal || body != `{"text":"hello"}` {
		t.Fatalf("handled=%v multimodal=%v body=%q", handled, multimodal, body)
	}
}

func TestRuntimeViewPreservesRawImageHandler(t *testing.T) {
	sess := ConnectMock("vision", []Tool{{Name: "capture"}}, func(context.Context, string, map[string]any) (string, error) {
		raw, err := json.Marshal(CallToolRawResult{Content: []ContentPart{
			{Type: "text", Text: "view image"},
			{Type: "image", MIME: "image/png", Data: testPNG(t, 8, 8, color.NRGBA{A: 255})},
		}})
		return string(raw), err
	})
	rt := NewRuntime()
	defer rt.Close()
	rt.Add(sess)
	view := rt.View(nil)
	defer view.Close()
	body, handled, multimodal := view.CallMCPMultimodal("mcp__vision__capture", nil)
	if !handled || !multimodal || !strings.Contains(body, "view image") {
		t.Fatalf("handled=%v multimodal=%v body=%q", handled, multimodal, body)
	}
}
