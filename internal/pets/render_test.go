package pets

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"image/png"
	"regexp"
	"strings"
	"testing"
)

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// Official PetRenderer / _raw_frames / encode_unicode on synthetic sheets (scripts/gen_pets_render_corpus.py).
func TestRendererMatchesOfficial(t *testing.T) {
	c := loadRenderCorpus(t)
	for _, k := range c.Cases {
		for _, sheet := range []string{k.Sheet, k.Webp} {
			path := "../../" + sheet
			if got := ResolveCols(k.Scale, k.UnicodeCols); got != k.Cols {
				t.Fatalf("resolve_cols(%v,%d)=%d want %d", k.Scale, k.UnicodeCols, got, k.Cols)
			}
			raw := RawFrames(path, k.State)
			if len(raw) != len(k.RawRGBA) {
				t.Fatalf("%s %s: %d raw frames, want %d", sheet, k.State, len(raw), len(k.RawRGBA))
			}
			for i, f := range raw {
				if sha(f.Pix) != k.RawRGBA[i] {
					t.Fatalf("%s %s raw frame %d differs", sheet, k.State, i)
				}
			}
			r := NewRenderer(path, "unicode", k.Scale, k.Cols)
			if r.FrameCount(k.State) != k.Count {
				t.Fatalf("%s %s scale %v: count %d want %d", sheet, k.State, k.Scale, r.FrameCount(k.State), k.Count)
			}
			for i, f := range r.Frames(k.State) {
				if [2]int{f.W, f.H} != k.ScaledSize[i] || sha(f.Pix) != k.ScaledRGBA[i] {
					t.Fatalf("%s %s scale %v: scaled frame %d differs", sheet, k.State, k.Scale, i)
				}
				if sha([]byte(r.Frame(k.State, i))) != k.Unicode[i] {
					t.Fatalf("%s %s scale %v cols %d: unicode frame %d differs", sheet, k.State, k.Scale, k.Cols, i)
				}
			}
			if k.Text0 != "" && r.Frame(k.State, 0) != k.Text0 {
				t.Fatalf("unicode text differs")
			}
		}
	}
}

func TestDetectTerminalGraphicsMatchesOfficial(t *testing.T) {
	for _, d := range loadRenderCorpus(t).Detect {
		env := d.Env
		if got := DetectTerminalGraphics(func(k string) string { return env[k] }); got != d.Mode {
			t.Errorf("%v: %s want %s", env, got, d.Mode)
		}
	}
}

// kitty/iterm carry a PNG of the frame: the escape framing must match encode_kitty/encode_iterm
// and the payload must decode to exactly the frame's pixels.
func TestKittyAndITermPayloadsDecodeToFrame(t *testing.T) {
	r := NewRenderer("../../testdata/pets/codex.png", "kitty", 0.5, 0)
	f := r.Frames("idle")[0]
	k := r.Frame("idle", 0)
	m := regexp.MustCompile(`^\x1b_Gf=100,a=T,q=2,c=12,r=6,m=([01]);`).FindStringSubmatch(k)
	if m == nil {
		t.Fatalf("kitty header: %q", k[:40])
	}
	var b64 strings.Builder
	for _, chunk := range regexp.MustCompile(`m=[01];([^\x1b]*)\x1b\\`).FindAllStringSubmatch(k, -1) {
		if len(chunk[1]) > 4096 {
			t.Fatal("chunk > 4096")
		}
		b64.WriteString(chunk[1])
	}
	if !strings.HasSuffix(k, "\x1b\\") || !strings.Contains(k, "m=0;") {
		t.Fatal("kitty tail")
	}
	checkPNG(t, b64.String(), f)
	r.Mode = "iterm"
	it := r.Frame("idle", 0)
	im := regexp.MustCompile(`^\x1b\]1337;File=inline=1;size=(\d+);preserveAspectRatio=1;width=12;height=6:([A-Za-z0-9+/=]+)\x07$`).FindStringSubmatch(it)
	if im == nil {
		t.Fatalf("iterm framing: %q", it[:60])
	}
	checkPNG(t, im[2], f)
}

func checkPNG(t *testing.T, b64 string, f *RGBA) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	dec, err := DecodeRGBAFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec.Pix, f.Pix) {
		t.Fatal("png payload pixels differ from frame")
	}
}

func TestSixelFraming(t *testing.T) {
	r := NewRenderer("../../testdata/pets/legacy.png", "sixel", 0.33, 0)
	s := r.Frame("idle", 0)
	if !strings.HasPrefix(s, "\x1bP0;1;0q\"1;1;63;68#") || !strings.HasSuffix(s, "-\x1b\\") {
		t.Fatalf("sixel framing %q", s[:30])
	}
	if strings.Count(s, "-") != (68+5)/6 {
		t.Fatalf("bands: %d", strings.Count(s, "-"))
	}
}

func TestScaleHelpers(t *testing.T) {
	nan := 0.0
	nan = nan / nan
	for in, want := range map[float64]float64{99: 3, 0: 0.1, 0.5: 0.5, -5: 0.1} {
		if ClampScale(in) != want {
			t.Errorf("clamp %v", in)
		}
	}
	if ClampScale(nan) != 3 {
		t.Error("clamp nan")
	}
	if ColsForScale(0) != 16 || ColsForScale(1) != 24 || ColsForScale(2.5) != 60 || ColsForScale(0.6875) != 16 {
		t.Error("cols_for_scale")
	}
}
