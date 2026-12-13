// Package imageutil contains media validation and preparation shared by tool
// producers without depending on the tool registry.
package imageutil

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	xdraw "golang.org/x/image/draw"
)

const (
	DefaultEmbedTargetBytes = 256 << 10
	MinEmbedTargetBytes     = 64 << 10
	MaxEmbedTargetBytes     = 4 << 20
	EmbedMaxDimension       = 1568
)

// PreparedImage is a bounded, provider-compatible image ready for a native
// tool result. Path is private temporary storage owned by the caller.
type PreparedImage struct {
	Path          string
	MIME          string
	Width, Height int
	Note          string
}

type visionImage struct {
	data          []byte
	mime          string
	width, height int
	note          string
}

func (v visionImage) encodedSize() int {
	return len("data:;base64,") + len(v.mime) + base64EncodedLen(len(v.data))
}

func base64EncodedLen(n int) int { return (n + 2) / 3 * 4 }

func prepare(raw []byte) (visionImage, error) {
	var empty visionImage
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return empty, fmt.Errorf("source is not a recognized image")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 100_000_000/cfg.Height {
		return empty, fmt.Errorf("image exceeds the decoded pixel limit")
	}
	mime := "image/" + format
	if format == "jpeg" {
		mime = "image/jpeg"
	}
	return visionImage{data: raw, mime: mime, width: cfg.Width, height: cfg.Height}, nil
}

// ResolveEmbedTargetBytes applies the documented 64 KiB..4 MiB clamp.
func ResolveEmbedTargetBytes(cfg any) int {
	target := DefaultEmbedTargetBytes
	if raw, ok := config.GetNested(cfg, []string{"vision", "embed_target_bytes"}); ok {
		if value, ok := nonNegativeInteger(raw); ok {
			target = value
		}
	}
	return min(max(target, MinEmbedTargetBytes), MaxEmbedTargetBytes)
}

// ReserveEmbed reserves one native embed for this profile and session. The
// release function gives back the slot if the caller cannot attach the image.
func ReserveEmbed(profileHome, sessionID, source string, cfg any, delegated bool) (func(), string) {
	cap := 0
	if raw, ok := config.GetNested(cfg, []string{"vision", "max_calls_per_image"}); ok && raw != nil {
		if value, ok := nonNegativeInteger(raw); ok {
			cap = value
		}
	}
	if cap == 0 {
		if delegated {
			cap = 3
		} else {
			return func() {}, ""
		}
	}
	if sessionID == "" || source == "" {
		return func() {}, ""
	}
	key := profileHome + "\x00" + sessionID + "\x00" + source
	embedMu.Lock()
	defer embedMu.Unlock()
	if embedCounts == nil {
		embedCounts = map[string]int{}
	}
	if count := embedCounts[key]; count >= cap {
		return func() {}, fmt.Sprintf("image not attached: this image has already been loaded into context %d time(s) in this session (vision.max_calls_per_image = %d; 0 = unlimited)", count, cap)
	}
	embedCounts[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			embedMu.Lock()
			defer embedMu.Unlock()
			count := embedCounts[key]
			if count <= 1 {
				delete(embedCounts, key)
			} else {
				embedCounts[key] = count - 1
			}
		})
	}, ""
}

var (
	embedMu     sync.Mutex
	embedCounts map[string]int
)

func nonNegativeInteger(raw any) (int, bool) {
	switch value := raw.(type) {
	case int:
		return value, value >= 0
	case int64:
		return int(value), value >= 0 && int64(int(value)) == value
	case float64:
		n := int(value)
		return n, value >= 0 && value == float64(n)
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return 0, false
		}
		var n int
		if _, err := fmt.Sscanf(text, "%d", &n); err == nil && n >= 0 && fmt.Sprint(n) == text {
			return n, true
		}
	}
	return 0, false
}

// ValidateRasterImage fully decodes the first frame and all GIF frames instead
// of trusting a valid container header over a truncated pixel stream.
func ValidateRasterImage(raw []byte) error {
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 100_000_000/config.Height {
		return fmt.Errorf("image is not decodable")
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("image is not decodable: %w", err)
	}
	if decoded.Bounds().Dx() != config.Width || decoded.Bounds().Dy() != config.Height {
		return fmt.Errorf("image dimensions are inconsistent")
	}
	if format == "gif" {
		animation, err := gif.DecodeAll(bytes.NewReader(raw))
		if err != nil {
			return fmt.Errorf("image is not decodable: %w", err)
		}
		if len(animation.Image) > 100 {
			return fmt.Errorf("image validation rejected animation: frame %d exceeds the maximum 100 validated frames", len(animation.Image))
		}
		pixels := 0
		for _, frame := range animation.Image {
			pixels += frame.Bounds().Dx() * frame.Bounds().Dy()
			if pixels > 100_000_000 {
				return fmt.Errorf("image validation rejected animation: aggregate decoded pixel count exceeds the maximum 100000000")
			}
		}
	}
	return nil
}

// PrepareImage validates the complete raster stream, then resizes and
// re-encodes it to the history-reuse budget.
func PrepareImage(raw []byte, target int) (PreparedImage, error) {
	var empty PreparedImage
	prepared, err := prepare(raw)
	if err != nil {
		return empty, err
	}
	validateErr := ValidateRasterImage(prepared.data)
	prepared, err = resize(prepared, target)
	if err != nil {
		return empty, err
	}
	if validateErr != nil {
		return empty, validateErr
	}
	dir, err := os.MkdirTemp("", "hermes-native-image-")
	if err != nil {
		return empty, err
	}
	path := filepath.Join(dir, "image."+extension(prepared.mime))
	if err := os.WriteFile(path, prepared.data, 0600); err != nil {
		_ = os.RemoveAll(dir)
		return empty, err
	}
	return PreparedImage{
		Path: path, MIME: prepared.mime, Width: prepared.width,
		Height: prepared.height, Note: prepared.note,
	}, nil
}

func extension(mime string) string {
	switch mime {
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return "png"
	}
}

func resize(original visionImage, target int) (visionImage, error) {
	if original.encodedSize() <= target && max(original.width, original.height) <= EmbedMaxDimension {
		return original, nil
	}
	src, _, err := image.Decode(bytes.NewReader(original.data))
	if err != nil {
		return original, fmt.Errorf("image decoding failed: %w", err)
	}
	best := original
	src = toNRGBA(src)
	w, h := original.width, original.height
	if max(w, h) > EmbedMaxDimension {
		nw := max(1, w*EmbedMaxDimension/max(w, h))
		nh := max(1, h*EmbedMaxDimension/max(w, h))
		scaled := image.NewNRGBA(image.Rect(0, 0, nw, nh))
		scale(scaled, src)
		src, w, h = scaled, nw, nh
	}
	for attempt := 0; attempt < 6; attempt++ {
		for _, quality := range []int{85, 70, 50} {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: quality}); err != nil {
				return best, err
			}
			candidate := visionImage{data: buf.Bytes(), mime: "image/jpeg", width: w, height: h, note: original.note}
			if w != original.width || h != original.height {
				x, y := float64(original.width)/float64(w), float64(original.height)/float64(h)
				axes := fmt.Sprintf("any coordinates you report by %.2f", x)
				if fmt.Sprintf("%.2f", x) != fmt.Sprintf("%.2f", y) {
					axes = fmt.Sprintf("any x coordinates you report by %.2f and any y coordinates by %.2f", x, y)
				}
				candidate.note = strings.TrimSpace(fmt.Sprintf("Image downscaled from %dx%d to %dx%d for vision; multiply %s to map back to the original image. %s", original.width, original.height, w, h, axes, original.note))
			}
			if candidate.encodedSize() < best.encodedSize() {
				best = candidate
			}
			if best.encodedSize() <= target && max(best.width, best.height) <= EmbedMaxDimension {
				return best, nil
			}
		}
		nw, nh := max(1, w/2), max(1, h/2)
		if nw == w && nh == h {
			break
		}
		scaled := image.NewNRGBA(image.Rect(0, 0, nw, nh))
		scale(scaled, src)
		src, w, h = scaled, nw, nh
	}
	if best.encodedSize() > target {
		return best, fmt.Errorf("image exceeds vision.embed_target_bytes (%d bytes) after resizing", target)
	}
	return best, nil
}

func toNRGBA(src image.Image) *image.NRGBA {
	if nrgba, ok := src.(*image.NRGBA); ok {
		return nrgba
	}
	dst := image.NewNRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
	return dst
}

func scale(dst *image.NRGBA, src image.Image) {
	bounds := src.Bounds()
	white := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(white, white.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(white, white.Bounds(), src, bounds.Min, draw.Over)
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), white, bounds, draw.Src, nil)
}
