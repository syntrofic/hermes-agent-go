package tools

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/clipboard"
	xdraw "golang.org/x/image/draw"
)

const visionPayloadLimit = 20 << 20
const visionResizeTarget = 5 << 20

type visionImage struct {
	data          []byte
	mime          string
	width, height int
	note          string
}

func (v visionImage) encodedSize() int {
	return len("data:;base64,") + len(v.mime) + base64.StdEncoding.EncodedLen(len(v.data))
}

func prepareVisionImage(raw []byte, region []int) (visionImage, error) {
	var empty visionImage
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return empty, fmt.Errorf("source is not a recognized image")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 100_000_000/cfg.Height {
		return empty, fmt.Errorf("image exceeds the decoded pixel limit")
	}
	v := visionImage{data: raw, mime: clipboard.MIME(raw), width: cfg.Width, height: cfg.Height}
	if len(region) == 0 && (v.mime == "image/jpeg" || v.mime == "image/png" || v.mime == "image/gif" || v.mime == "image/webp") {
		return v, nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return empty, fmt.Errorf("image decoding failed: %w", err)
	}
	var converted image.Image = src
	if len(region) > 0 {
		x1, y1 := max(0, min(v.width, region[0])), max(0, min(v.height, region[1]))
		x2, y2 := max(0, min(v.width, region[2])), max(0, min(v.height, region[3]))
		if x1 >= x2 || y1 >= y2 {
			return empty, fmt.Errorf("Invalid region [%d, %d, %d, %d]: crops to zero area after clamping to the image bounds. The image is %dx%d px — pick x1<x2 and y1<y2 inside [0, 0, %d, %d].", region[0], region[1], region[2], region[3], v.width, v.height, v.width, v.height)
		}
		v.width, v.height = x2-x1, y2-y1
		crop := image.NewNRGBA(image.Rect(0, 0, v.width, v.height))
		draw.Draw(crop, crop.Bounds(), src, src.Bounds().Min.Add(image.Pt(x1, y1)), draw.Src)
		converted = crop
		v.note = fmt.Sprintf("Analysis was performed on a cropped region of the original image starting at offset (%d, %d); coordinates are relative to that crop origin — add the offset to map back to the full image.", x1, y1)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, converted); err != nil {
		return empty, err
	}
	v.mime, v.data = "image/png", out.Bytes()
	return v, nil
}

func resizeVisionImage(original visionImage, target int) (visionImage, error) {
	if original.encodedSize() <= target {
		return original, nil
	}
	src, _, err := image.Decode(bytes.NewReader(original.data))
	if err != nil {
		return original, fmt.Errorf("image decoding failed: %w", err)
	}
	best := original
	w, h := original.width, original.height
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			nw, nh := min(w, max(64, w/2)), min(h, max(64, h/2))
			if nw == w && nh == h {
				break
			}
			scaled := image.NewNRGBA(image.Rect(0, 0, nw, nh))
			xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, src.Bounds(), draw.Src, nil)
			src, w, h = scaled, nw, nh
		}
		quality := []int{85, 70, 50}
		if original.mime == "image/png" {
			quality = []int{0}
		}
		for _, q := range quality {
			var buf bytes.Buffer
			mime := "image/jpeg"
			if q == 0 {
				mime = "image/png"
				err = png.Encode(&buf, src)
			} else {
				err = jpeg.Encode(&buf, src, &jpeg.Options{Quality: q})
			}
			if err != nil {
				return best, err
			}
			if buf.Len() < len(best.data) {
				best = visionImage{data: buf.Bytes(), mime: mime, width: w, height: h, note: original.note}
				if w != original.width || h != original.height {
					x, y := fmt.Sprintf("%.2f", float64(original.width)/float64(w)), fmt.Sprintf("%.2f", float64(original.height)/float64(h))
					axes := "any coordinates you report by " + x
					if x != y {
						axes = "any x coordinates you report by " + x + " and any y coordinates by " + y
					}
					best.note = strings.TrimSpace(fmt.Sprintf("Image downscaled from %dx%d to %dx%d for vision; multiply %s to map back to the original image. %s", original.width, original.height, w, h, axes, original.note))
				}
			}
			if best.encodedSize() <= target {
				return best, nil
			}
		}
	}
	if best.encodedSize() > visionPayloadLimit {
		return best, fmt.Errorf("Image too large for vision API: base64 payload is %.1f MB (limit 20 MB) even after resizing. Run `hermes pm repair` to restore Pillow for auto-resize, or compress the image manually.", float64(best.encodedSize())/(1<<20))
	}
	return best, nil
}

func imageSizeError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, s := range []string{"too large", "payload", "413", "content_too_large", "request_too_large", "exceeds", "size limit", "image_url", "invalid_request"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}
