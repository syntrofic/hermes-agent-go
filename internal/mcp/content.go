package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/imageutil"
	_ "golang.org/x/image/webp"
)

const (
	maxMCPImageBytes   = 50 << 20
	maxMCPNativeImages = 4
)

var (
	mcpImageMu       sync.Mutex
	mcpImageSequence uint64
)

// ContentPart is one MCP content block. Text uses Text, images use Data and
// MIME. Embedded resources carry Blob so the model keeps the same structured
// result that ordinary MCP servers return.
type ContentPart struct {
	Type     string         `json:"type"`
	Text     string         `json:"text,omitempty"`
	Data     string         `json:"data,omitempty"`
	MIME     string         `json:"mimeType,omitempty"`
	URI      string         `json:"uri,omitempty"`
	Name     string         `json:"name,omitempty"`
	Blob     string         `json:"blob,omitempty"`
	Resource *ResourceLinks `json:"resource,omitempty"`
	Meta     map[string]any `json:"_meta,omitempty"`
}

type ResourceLinks struct {
	URI      string         `json:"uri,omitempty"`
	MIME     string         `json:"mimeType,omitempty"`
	Text     string         `json:"text,omitempty"`
	Blob     string         `json:"blob,omitempty"`
	Meta     map[string]any `json:"_meta,omitempty"`
	Contents []ContentPart  `json:"contents,omitempty"`
}

// CallToolRawResult preserves the complete tools/call result. CallTool remains
// the text-only compatibility path used by the generic tool_call bridge.
type CallToolRawResult struct {
	Content           []ContentPart  `json:"content"`
	StructuredContent map[string]any `json:"structuredContent,omitempty"`
	IsError           bool           `json:"isError,omitempty"`
	Meta              map[string]any `json:"_meta,omitempty"`
}

func renderResourceText(part ContentPart) string {
	resource := part.Resource
	if resource == nil {
		resource = &ResourceLinks{URI: part.URI, MIME: part.MIME, Text: part.Text, Blob: part.Blob, Meta: part.Meta}
	}
	if resource.Text != "" {
		return resource.Text
	}
	if resource.Blob != "" {
		return fmt.Sprintf("[resource: %s, %d base64 characters]", resource.URI, len(resource.Blob))
	}
	if resource.URI != "" {
		if resource.MIME != "" {
			return fmt.Sprintf("[resource: %s (%s)]", resource.URI, resource.MIME)
		}
		return fmt.Sprintf("[resource: %s]", resource.URI)
	}
	return ""
}

func renderUnknownContent(part ContentPart) string {
	raw, err := json.Marshal(part)
	if err != nil {
		return ""
	}
	return string(raw)
}

func contentMIME(mime string) string {
	if strings.TrimSpace(mime) == "" {
		return "unknown type"
	}
	return mime
}

// RenderText keeps the model-facing text, structured content, and resource
// links while representing media without embedding its bytes.
func (r CallToolRawResult) RenderText() (string, error) {
	parts := make([]string, 0, len(r.Content)+1)
	for _, part := range r.Content {
		switch part.Type {
		case "", "text":
			if part.Text != "" {
				parts = append(parts, part.Text)
			}
		case "resource", "resource_link":
			if text := renderResourceText(part); text != "" {
				parts = append(parts, text)
			}
		case "image":
			parts = append(parts, fmt.Sprintf("[image: %s]", contentMIME(part.MIME)))
		case "audio":
			parts = append(parts, fmt.Sprintf("[audio: %s]", contentMIME(part.MIME)))
		default:
			if text := renderUnknownContent(part); text != "" {
				parts = append(parts, text)
			}
		}
	}
	text := strings.Join(parts, "\n")
	if r.IsError {
		if text == "" {
			text = "MCP tool returned an error"
		}
		return "", fmt.Errorf("%s", text)
	}
	if text != "" || r.StructuredContent == nil {
		return text, nil
	}
	raw, err := json.Marshal(r.StructuredContent)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// CacheContentImages stores every usable image once, returns the private paths
// and a readable fallback for results that cannot attach images natively.
func CacheContentImages(profileHome string, content []ContentPart) ([]string, string) {
	paths := make([]string, 0, min(len(content), maxMCPNativeImages))
	notes := make([]string, 0)
	for _, part := range content {
		if len(paths) >= maxMCPNativeImages {
			notes = append(notes, fmt.Sprintf("[%d additional image(s) omitted from the native result]", countImageParts(content)-len(paths)))
			break
		}
		if part.Type != "image" {
			continue
		}
		data, mime, err := DecodeImagePart(part)
		if err != nil {
			notes = append(notes, "[image omitted: "+err.Error()+"]")
			continue
		}
		if err := imageutil.ValidateRasterImage(data); err != nil {
			notes = append(notes, "[image omitted: "+err.Error()+"]")
			continue
		}
		path, err := cacheImageBytes(profileHome, data, imageExtension(mime))
		if err != nil {
			notes = append(notes, "[image cache failed: "+err.Error()+"]")
			continue
		}
		paths = append(paths, path)
	}
	return paths, strings.Join(notes, "\n")
}

func countImageParts(content []ContentPart) int {
	count := 0
	for _, part := range content {
		if part.Type == "image" {
			count++
		}
	}
	return count
}

// DecodeImagePart validates MCP image bytes before they enter a model request.
func DecodeImagePart(part ContentPart) ([]byte, string, error) {
	mime := strings.ToLower(strings.TrimSpace(strings.SplitN(part.MIME, ";", 2)[0]))
	if !strings.HasPrefix(mime, "image/") || part.Data == "" || len(part.Data) > maxMCPImageBytes*4/3+4 {
		return nil, "", fmt.Errorf("invalid image content")
	}
	data, err := base64.StdEncoding.DecodeString(part.Data)
	if err != nil || len(data) == 0 || len(data) > maxMCPImageBytes {
		return nil, "", fmt.Errorf("invalid image content")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 100_000_000/config.Height {
		return nil, "", fmt.Errorf("image is not decodable")
	}
	return data, mime, nil
}

func cacheImageBytes(profileHome string, data []byte, extension string) (string, error) {
	if profileHome == "" {
		profileHome = home.Dir()
	}
	dir := filepath.Join(profileHome, "cache", "images")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if err := os.Chmod(resolved, 0700); err != nil {
		return "", err
	}
	mcpImageMu.Lock()
	defer mcpImageMu.Unlock()
	mcpImageSequence++
	name := fmt.Sprintf("mcp_image_%d_%d%s", timeNowUnixNano(), mcpImageSequence, extension)
	path := filepath.Join(resolved, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	pruneMCPImages(resolved)
	return path, nil
}

func timeNowUnixNano() int64 {
	return time.Now().UnixNano()
}

func pruneMCPImages(dir string) {
	matches, _ := filepath.Glob(filepath.Join(dir, "mcp_image_*"))
	if len(matches) <= 100 {
		return
	}
	for i := 0; i < len(matches)-100; i++ {
		_ = os.Remove(matches[i])
	}
}

func imageExtension(mime string) string {
	switch mime {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".png"
	}
}

// EncodeNativeImages mirrors Hermes' MCP image envelope: readable text stays
// in text_summary, coordinate notes stay in their own part, and only bounded
// inline image bytes enter the provider request.
func EncodeNativeImages(profileHome, text string, content []ContentPart) string {
	return EncodeNativeImagesWithBudget(profileHome, text, content, nil)
}

// EncodeNativeImagesWithBudget additionally bounds the bytes that will be
// re-sent in later provider requests.
func EncodeNativeImagesWithBudget(profileHome, text string, content []ContentPart, cfg any) string {
	return EncodeNativeImagesWithBudgetAndSession(profileHome, text, content, cfg, "", false)
}

// EncodeNativeImagesWithBudgetAndSession applies the per-session image embed
// cap in addition to the byte and dimension budget.
func EncodeNativeImagesWithBudgetAndSession(profileHome, text string, content []ContentPart, cfg any, sessionID string, delegated bool) string {
	paths, notes := CacheContentImages(profileHome, content)
	if len(paths) == 0 {
		if notes == "" {
			return text
		}
		if strings.HasPrefix(strings.TrimSpace(text), "{") {
			var payload map[string]any
			if json.Unmarshal([]byte(text), &payload) == nil {
				previous, _ := payload["result"].(string)
				payload["result"] = previous + notes
				if raw, err := json.Marshal(payload); err == nil {
					return string(raw)
				}
			}
		} else if strings.HasPrefix(strings.TrimSpace(text), "[") {
			var payload []any
			if json.Unmarshal([]byte(text), &payload) == nil {
				payload = append(payload, notes)
				if raw, err := json.Marshal(payload); err == nil {
					return string(raw)
				}
			}
		}
		return text + "\n" + notes
	}
	parts := []any{map[string]any{"type": "text", "text": text}}
	header := "The image(s) from this call are attached — inspect them with your native vision."
	for _, path := range paths {
		header += "\nMEDIA:" + path
	}
	if notes != "" {
		header += "\n" + notes
	}
	parts = append(parts, map[string]any{"type": "text", "text": header})
	attached := 0
	originalData := make([]string, 0, len(content))
	for _, part := range content {
		if part.Type == "image" {
			originalData = append(originalData, part.Data)
		}
	}
	originalIndex := 0
	for _, path := range paths {
		if attached >= maxMCPNativeImages {
			break
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		mime := detectMIME(data)
		if cfg != nil {
			source := ""
			if originalIndex < len(originalData) {
				source = originalData[originalIndex]
			}
			originalIndex++
			release, refusal := imageutil.ReserveEmbed(profileHome, sessionID, source, cfg, delegated)
			if refusal != "" {
				notes += "\n[image omitted: " + refusal + "]"
				continue
			}
			prepared, err := imageutil.PrepareImage(data, imageutil.ResolveEmbedTargetBytes(cfg))
			if err != nil {
				release()
				notes += "\n[image omitted: " + err.Error() + "]"
				continue
			}
			data, err = os.ReadFile(prepared.Path)
			if err != nil {
				release()
				notes += "\n[image omitted: " + err.Error() + "]"
				_ = os.Remove(prepared.Path)
				_ = os.Remove(filepath.Dir(prepared.Path))
				continue
			}
			mime = prepared.MIME
			_ = os.Remove(prepared.Path)
			_ = os.Remove(filepath.Dir(prepared.Path))
			if prepared.Note != "" {
				notes += "\nMEDIA:" + path + ": " + prepared.Note
			}
			release()
		}
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)}})
		attached++
	}
	if attached < len(paths) {
		notes += fmt.Sprintf("\n[%d additional image(s) omitted from the native result]", len(paths)-attached)
	}
	if notes != "" {
		parts[1] = map[string]any{"type": "text", "text": header + "\n" + notes}
	}
	raw, err := json.Marshal(map[string]any{"_multimodal": true, "content": parts, "text_summary": text})
	if err != nil {
		return text
	}
	return string(raw)
}

func detectMIME(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case strings.HasPrefix(string(data[:min(len(data), 12)]), "RIFF") && strings.Contains(string(data[:min(len(data), 12)]), "WEBP"):
		return "image/webp"
	case strings.HasPrefix(string(data[:min(len(data), 6)]), "GIF8"):
		return "image/gif"
	default:
		return "image/png"
	}
}
