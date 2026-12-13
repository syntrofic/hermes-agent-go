package chatcompletions

import "encoding/json"

// Image holds the bytes captured at admission, without retaining a path or
// consulting any remote source during a tool loop or retry.
type Image struct {
	MIME   string
	Base64 string
}

func (i Image) DataURL() string { return "data:" + i.MIME + ";base64," + i.Base64 }

// MarshalJSON keeps text-only message representation unchanged, including
// assistant/tool metadata, and emits structured user or tool content for images.
func (m Message) MarshalJSON() ([]byte, error) {
	type plain Message
	if len(m.Images) == 0 || (m.Role != "user" && m.Role != "tool") {
		return json.Marshal(plain(m))
	}
	parts := make([]any, 0, len(m.Images)+1)
	if m.Content != "" {
		parts = append(parts, map[string]any{"type": "text", "text": m.Content})
	}
	for _, img := range m.Images {
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": img.DataURL()}})
	}
	return json.Marshal(struct {
		plain
		Content []any `json:"content"`
	}{plain(m), parts})
}
