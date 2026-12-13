package chatcompletions

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const maxInlineToolImageBytes = 32 << 20

// DecodeMultimodalToolResult decodes the Hermes multimodal tool-result
// envelope. The returned text is the durable summary, while Images contains
// only inline data URLs that can be replayed without a filesystem lookup.
func DecodeMultimodalToolResult(body string) (string, []Image, bool) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &envelope); err != nil || envelope == nil {
		return body, nil, false
	}
	var multimodal bool
	if err := json.Unmarshal(envelope["_multimodal"], &multimodal); err != nil || !multimodal {
		return body, nil, false
	}
	var rawParts []json.RawMessage
	if err := json.Unmarshal(envelope["content"], &rawParts); err != nil || rawParts == nil {
		return body, nil, false
	}
	type partShape struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL any    `json:"image_url"`
	}
	parts := make([]partShape, 0, len(rawParts))
	for _, raw := range rawParts {
		var part partShape
		if err := json.Unmarshal(raw, &part); err != nil {
			continue
		}
		parts = append(parts, part)
	}
	var images []Image
	var texts []string
	for _, part := range parts {
		switch part.Type {
		case "text", "input_text":
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		case "image_url", "input_image", "image":
			if image, ok := inlineImage(part.ImageURL); ok {
				images = append(images, image)
			}
		}
	}
	var summary string
	if raw := envelope["text_summary"]; len(raw) > 0 {
		_ = json.Unmarshal(raw, &summary)
	}
	summary = strings.TrimSpace(summary)
	if summary != "" {
		return summary, images, true
	}
	if len(texts) > 0 {
		return strings.Join(texts, "\n"), images, true
	}
	return "[multimodal tool result]", images, true
}

// DecodeMultimodalToolResultParts returns every model-visible text part and
// the separate durable summary. Some producers add coordinate maps or attach
// notes after text_summary, and those notes must reach the model even though
// the transcript keeps the shorter summary.
func DecodeMultimodalToolResultParts(body string) (text, summary string, images []Image, multimodal bool) {
	summary, images, multimodal = DecodeMultimodalToolResult(body)
	if !multimodal {
		return body, body, nil, false
	}
	var envelope struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err != nil {
		return summary, summary, images, true
	}
	texts := make([]string, 0, len(envelope.Content))
	for _, part := range envelope.Content {
		if (part.Type == "text" || part.Type == "input_text") && part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	if len(texts) > 0 {
		text = strings.Join(texts, "\n")
	}
	return text, summary, images, true
}

// EncodeMultimodalToolResult builds the same envelope from replayable message
// fields. It is used when persisting images in the API sidecar without exposing
// base64 payloads through ordinary transcript display.
func EncodeMultimodalToolResult(text string, images []Image) string {
	return EncodeMultimodalToolResultParts(text, text, images)
}

// EncodeMultimodalToolResultParts persists the complete model-visible text
// beside a shorter transcript summary. Existing callers keep using the
// two-argument helper when both views are identical.
func EncodeMultimodalToolResultParts(text, summary string, images []Image) string {
	parts := make([]any, 0, len(images)+1)
	if text != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	for _, image := range images {
		if strings.TrimSpace(image.MIME) == "" || strings.TrimSpace(image.Base64) == "" {
			continue
		}
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": image.DataURL()}})
	}
	raw, err := json.Marshal(map[string]any{
		"_multimodal":  true,
		"content":      parts,
		"text_summary": summary,
	})
	if err != nil {
		return text
	}
	return string(raw)
}

func inlineImage(value any) (Image, bool) {
	var url string
	switch v := value.(type) {
	case string:
		url = v
	case map[string]any:
		url, _ = v["url"].(string)
	}
	header, payload, ok := strings.Cut(url, ",")
	if !ok || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") {
		return Image{}, false
	}
	mime := strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64")
	mime = strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	if mime == "" || payload == "" || len(payload) > maxInlineToolImageBytes*4/3+4 {
		return Image{}, false
	}
	if !strings.HasPrefix(mime, "image/") || strings.ContainsAny(mime, "\r\n") {
		return Image{}, false
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(decoded) == 0 || len(decoded) > maxInlineToolImageBytes {
		return Image{}, false
	}
	return Image{MIME: mime, Base64: payload}, true
}

// ValidateInlineImages rejects malformed data before a tool result enters the
// model loop.
func ValidateInlineImages(images []Image) error {
	for _, image := range images {
		if !strings.HasPrefix(image.MIME, "image/") || strings.ContainsAny(image.MIME, "\r\n") || image.Base64 == "" {
			return fmt.Errorf("invalid inline tool-result image")
		}
		decoded, err := base64.StdEncoding.DecodeString(image.Base64)
		if err != nil || len(decoded) == 0 || len(decoded) > maxInlineToolImageBytes {
			return fmt.Errorf("invalid inline tool-result image")
		}
	}
	return nil
}
