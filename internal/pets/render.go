package pets

import (
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"sync"

	_ "golang.org/x/image/webp"
)

// RenderModes are the names accepted by display.pet.render_mode.
var RenderModes = []string{"auto", "kitty", "iterm", "sixel", "unicode", "off"}

func isRenderMode(m string) bool {
	for _, r := range RenderModes {
		if r == m {
			return true
		}
	}
	return false
}

// ResolveMode is resolve_mode: effective render mode from config + env; "off" when not a TTY.
func ResolveMode(configured string, isTTY bool, getenv func(string) string) string {
	mode := strings.ToLower(strings.TrimSpace(configured))
	if mode == "" {
		mode = "auto"
	}
	if !isRenderMode(mode) {
		mode = "auto"
	}
	if mode == "off" || !isTTY {
		return "off"
	}
	if mode == "auto" {
		return DetectTerminalGraphics(getenv)
	}
	return mode
}

// DecodeRGBA is Image.open(path).convert("RGBA").
func DecodeRGBA(path string) (*RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	return DecodeRGBAFromImage(img)
}

// DecodeRGBAFromImage converts a decoded image to straight-alpha RGBA.
func DecodeRGBAFromImage(img image.Image) (*RGBA, error) {
	b := img.Bounds()
	out := newRGBA(b.Dx(), b.Dy())
	if n, ok := img.(*image.NRGBA); ok {
		for y := 0; y < out.H; y++ {
			off := n.PixOffset(b.Min.X, b.Min.Y+y)
			copy(out.Pix[y*out.W*4:(y+1)*out.W*4], n.Pix[off:off+out.W*4])
		}
		return out, nil
	}
	i := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = c.R, c.G, c.B, c.A
			i += 4
		}
	}
	return out, nil
}

const blankAlpha = 8

func frameIsBlank(f *RGBA) bool {
	for i := 3; i < len(f.Pix); i += 4 {
		if f.Pix[i] > blankAlpha {
			return false
		}
	}
	return true
}

// RawFrames is _raw_frames: cropped RGBA frames for one state row, stopping at the first blank
// column; nil on any decode failure.
func RawFrames(sheetPath, state string) []*RGBA {
	sheet, err := DecodeRGBA(sheetPath)
	if err != nil {
		return nil
	}
	return rawFramesOf(sheet, state)
}

func rawFramesOf(sheet *RGBA, state string) []*RGBA {
	cols, rows := max(1, sheet.W/FrameW), max(1, sheet.H/FrameH)
	top := min(StateRowIndex(state, rows)*FrameH, max(0, sheet.H-FrameH))
	var out []*RGBA
	for i := 0; i < min(FramesPerState, cols); i++ {
		f := sheet.Crop(i*FrameW, top, (i+1)*FrameW, top+FrameH)
		if frameIsBlank(f) {
			break
		}
		out = append(out, f)
	}
	return out
}

// Renderer is PetRenderer: a pet's spritesheet plus cached decoded frames per state.
type Renderer struct {
	Spritesheet string
	Mode        string
	Scale       float64
	UnicodeCols int

	mu     sync.Mutex
	sheet  *RGBA
	failed bool
	frames map[string][]*RGBA
}

// NewRenderer mirrors PetRenderer.__post_init__ (unknown modes coerce to "unicode").
func NewRenderer(sheet, mode string, scale float64, unicodeCols int) *Renderer {
	if !isRenderMode(mode) {
		mode = "unicode"
	}
	return &Renderer{Spritesheet: sheet, Mode: mode, Scale: scale, UnicodeCols: unicodeCols, frames: map[string][]*RGBA{}}
}

// Frames is PetRenderer._frames: the scaled frames of one state.
func (r *Renderer) Frames(state string) []*RGBA {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fr, ok := r.frames[state]; ok {
		return fr
	}
	if r.sheet == nil && !r.failed {
		s, err := DecodeRGBA(r.Spritesheet)
		if err != nil {
			r.failed = true
		} else {
			r.sheet = s
		}
	}
	var out []*RGBA
	if r.sheet != nil {
		raw := rawFramesOf(r.sheet, state)
		sw, sh := max(1, int(FrameW*r.Scale)), max(1, int(FrameH*r.Scale))
		if sw == FrameW && sh == FrameH {
			out = raw
		} else {
			for _, f := range raw {
				out = append(out, ResizeLanczos(f, sw, sh))
			}
		}
	}
	r.frames[state] = out
	return out
}

// FrameCount is PetRenderer.frame_count.
func (r *Renderer) FrameCount(state string) int { return len(r.Frames(state)) }

// Frame is PetRenderer.frame: the encoded escape string for one frame, or "".
func (r *Renderer) Frame(state string, index int) string {
	if r.Mode == "off" {
		return ""
	}
	frames := r.Frames(state)
	if len(frames) == 0 {
		return ""
	}
	f := frames[((index%len(frames))+len(frames))%len(frames)]
	switch r.Mode {
	case "kitty":
		return EncodeKitty(f)
	case "iterm":
		return EncodeITerm(f)
	case "sixel":
		return EncodeSixel(f)
	}
	return EncodeUnicode(f, r.UnicodeCols)
}
