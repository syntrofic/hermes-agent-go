package chatcompletions_test

import (
	"encoding/json"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

func TestDecodeMultimodalToolResult(t *testing.T) {
	body := `{"_multimodal":true,"content":[{"type":"text","text":"capture body"},{"type":"image_url","image_url":{"url":"data:image/png;base64,QQ=="}},{"type":"image_url","image_url":{"url":"https://example.test/remote.png"}}],"text_summary":"capture summary"}`
	text, images, ok := chatcompletions.DecodeMultimodalToolResult(body)
	if !ok || text != "capture summary" || len(images) != 1 {
		t.Fatalf("text=%q images=%#v ok=%v", text, images, ok)
	}
	if images[0].MIME != "image/png" || images[0].Base64 != "QQ==" {
		t.Fatalf("image %#v", images[0])
	}
	encoded := chatcompletions.EncodeMultimodalToolResult(text, images)
	roundTrip, gotImages, roundOK := chatcompletions.DecodeMultimodalToolResult(encoded)
	if !roundOK || roundTrip != text || len(gotImages) != 1 || gotImages[0] != images[0] {
		t.Fatalf("round trip %q %#v %v", roundTrip, gotImages, roundOK)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(encoded), &envelope); err != nil || envelope["_multimodal"] != true {
		t.Fatalf("envelope %v %v", envelope, err)
	}
}

func TestDecodeMultimodalToolResultLeavesOrdinaryJSONAlone(t *testing.T) {
	for _, body := range []string{"plain", `{"content":"value"}`, `{"_multimodal":false,"content":[]}`} {
		text, images, ok := chatcompletions.DecodeMultimodalToolResult(body)
		if ok || text != body || len(images) != 0 {
			t.Fatalf("body=%q text=%q images=%#v ok=%v", body, text, images, ok)
		}
	}
}
