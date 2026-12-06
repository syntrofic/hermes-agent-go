package pets

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"sort"
	"strings"
)

// DetectTerminalGraphics is detect_terminal_graphics: richest protocol from env vars only.
func DetectTerminalGraphics(getenv func(string) string) string {
	term := strings.ToLower(getenv("TERM"))
	prog := strings.ToLower(getenv("TERM_PROGRAM"))
	wez := prog == "wezterm" || getenv("WEZTERM_PANE") != ""
	switch {
	case prog == "vscode":
		return "unicode"
	case getenv("KITTY_WINDOW_ID") != "" || strings.Contains(term, "kitty") || strings.Contains(term, "ghostty") || prog == "ghostty" || wez:
		return "kitty"
	case prog == "iterm.app" || getenv("ITERM_SESSION_ID") != "":
		return "iterm"
	case prog == "mintty" || strings.Contains(term, "foot") || strings.Contains(term, "mlterm") || strings.Contains(term, "sixel"):
		return "sixel"
	}
	return "unicode"
}

const cellW, cellH = 8, 16

// CellBox is cell_box.
func CellBox(im *RGBA) (int, int) { return max(1, im.W/cellW), max(1, im.H/cellH) }

func (im *RGBA) nrgba() *image.NRGBA {
	return &image.NRGBA{Pix: im.Pix, Stride: im.W * 4, Rect: image.Rect(0, 0, im.W, im.H)}
}

// pngBytes encodes the frame as PNG (Go's encoder, so the compressed bytes differ from Pillow's
// while the decoded pixels are identical; see docs/lanes/05.md D-05-003).
func pngBytes(im *RGBA) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, im.nrgba())
	return buf.Bytes()
}

func kittyAPC(ctrl, data string) string {
	var pieces []string
	for i := 0; i < len(data); i += 4096 {
		pieces = append(pieces, data[i:min(len(data), i+4096)])
	}
	if len(pieces) == 0 {
		pieces = []string{""}
	}
	var b strings.Builder
	last := len(pieces) - 1
	for i, p := range pieces {
		more := 0
		if i != last {
			more = 1
		}
		b.WriteString("\x1b_G")
		if i == 0 {
			b.WriteString(ctrl + ",")
		}
		fmt.Fprintf(&b, "m=%d;%s\x1b\\", more, p)
	}
	return b.String()
}

// EncodeKitty is encode_kitty.
func EncodeKitty(im *RGBA) string {
	cols, rows := CellBox(im)
	return kittyAPC(fmt.Sprintf("f=100,a=T,q=2,c=%d,r=%d", cols, rows), base64.StdEncoding.EncodeToString(pngBytes(im)))
}

// EncodeITerm is encode_iterm with the image's own cell box.
func EncodeITerm(im *RGBA) string {
	raw := pngBytes(im)
	cols, rows := CellBox(im)
	return fmt.Sprintf("\x1b]1337;File=inline=1;size=%d;preserveAspectRatio=1;width=%d;height=%d:%s\x07",
		len(raw), cols, rows, base64.StdEncoding.EncodeToString(raw))
}

type cell struct{ top, bottom [4]byte }

// downscaleCells is downscale_cells(image, target_cols=...) (rows=None).
func downscaleCells(im *RGBA, targetCols int) [][]cell {
	targetCols = max(4, targetCols)
	targetRows := max(2, pyRound(float64(targetCols)*(float64(im.H)/float64(max(1, im.W)))*0.5)*2)
	px := ResizeLanczos(im, targetCols, targetRows)
	at := func(x, y int) [4]byte {
		var c [4]byte
		copy(c[:], px.Pix[(y*targetCols+x)*4:])
		return c
	}
	var out [][]cell
	for y := 0; y < targetRows; y += 2 {
		row := make([]cell, targetCols)
		for x := range row {
			row[x].top = at(x, y)
			if y+1 < targetRows {
				row[x].bottom = at(x, y+1)
			}
		}
		out = append(out, row)
	}
	return out
}

func halfBlock(b *strings.Builder, t, bo [4]byte) {
	switch {
	case t[3] < 32 && bo[3] < 32:
		b.WriteString("\x1b[0m ")
	case bo[3] < 32:
		fmt.Fprintf(b, "\x1b[0m\x1b[38;2;%d;%d;%dm▀", t[0], t[1], t[2])
	case t[3] < 32:
		fmt.Fprintf(b, "\x1b[0m\x1b[38;2;%d;%d;%dm▄", bo[0], bo[1], bo[2])
	default:
		fmt.Fprintf(b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", t[0], t[1], t[2], bo[0], bo[1], bo[2])
	}
}

// EncodeUnicode is encode_unicode: truecolor ANSI half-blocks.
func EncodeUnicode(im *RGBA, targetCols int) string {
	var b strings.Builder
	for i, row := range downscaleCells(im, targetCols) {
		if i > 0 {
			b.WriteByte('\n')
		}
		for _, c := range row {
			halfBlock(&b, c.top, c.bottom)
		}
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// EncodeSixel is encode_sixel's protocol layout (≤255 colour registers on a 0..100 scale, bands
// of 6 rows, `!n` runs longer than 3, transparent pixels skipped). The palette comes from a
// local median cut, not Pillow's MEDIANCUT quantizer, so register values can differ (D-05-003).
func EncodeSixel(im *RGBA) string {
	w, h := im.W, im.H
	palette, idx := medianCut(im, 255)
	var b strings.Builder
	fmt.Fprintf(&b, "\x1bP0;1;0q\"1;1;%d;%d", w, h)
	usedSet := map[int]bool{}
	for _, i := range idx {
		usedSet[i] = true
	}
	used := make([]int, 0, len(usedSet))
	for i := range usedSet {
		used = append(used, i)
	}
	sort.Ints(used)
	for _, i := range used {
		c := palette[i]
		fmt.Fprintf(&b, "#%d;2;%d;%d;%d", i, int(c[0])*100/255, int(c[1])*100/255, int(c[2])*100/255)
	}
	for band := 0; band < h; band += 6 {
		for _, ci := range used {
			chars := make([]byte, w)
			for x := 0; x < w; x++ {
				v := 0
				for y := band; y < min(band+6, h); y++ {
					if im.Pix[(y*w+x)*4+3] > 32 && idx[y*w+x] == ci {
						v |= 1 << (y - band)
					}
				}
				chars[x] = byte(63 + v)
			}
			fmt.Fprintf(&b, "#%d", ci)
			for x := 0; x < w; {
				n := 1
				for x+n < w && chars[x+n] == chars[x] {
					n++
				}
				if n > 3 {
					fmt.Fprintf(&b, "!%d%c", n, chars[x])
				} else {
					b.WriteString(strings.Repeat(string(chars[x]), n))
				}
				x += n
			}
			b.WriteByte('$')
		}
		b.WriteByte('-')
	}
	b.WriteString("\x1b\\")
	return b.String()
}

// medianCut quantizes the RGB channels (alpha ignored, like convert("RGB")) to at most n colours.
func medianCut(im *RGBA, n int) ([][3]byte, []int) {
	counts := map[[3]byte]int{}
	for i := 0; i < len(im.Pix); i += 4 {
		counts[[3]byte{im.Pix[i], im.Pix[i+1], im.Pix[i+2]}]++
	}
	type entry struct {
		c [3]byte
		n int
	}
	all := make([]entry, 0, len(counts))
	for c, k := range counts {
		all = append(all, entry{c, k})
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i].c, all[j].c
		return a[0] < b[0] || a[0] == b[0] && (a[1] < b[1] || a[1] == b[1] && a[2] < b[2])
	})
	boxes := [][]entry{all}
	for len(boxes) < n {
		best, bestN := -1, 0
		for i, bx := range boxes {
			if len(bx) < 2 {
				continue
			}
			tot := 0
			for _, e := range bx {
				tot += e.n
			}
			if tot > bestN {
				best, bestN = i, tot
			}
		}
		if best < 0 {
			break
		}
		bx := boxes[best]
		var lo, hi [3]byte
		lo, hi = [3]byte{255, 255, 255}, [3]byte{}
		for _, e := range bx {
			for c := 0; c < 3; c++ {
				lo[c], hi[c] = min(lo[c], e.c[c]), max(hi[c], e.c[c])
			}
		}
		axis := 0
		for c := 1; c < 3; c++ {
			if int(hi[c])-int(lo[c]) > int(hi[axis])-int(lo[axis]) {
				axis = c
			}
		}
		sort.SliceStable(bx, func(i, j int) bool { return bx[i].c[axis] < bx[j].c[axis] })
		half, acc, cut := bestN/2, 0, 1
		for i, e := range bx {
			acc += e.n
			if acc >= half {
				cut = max(1, min(len(bx)-1, i+1))
				break
			}
		}
		boxes[best] = bx[:cut]
		boxes = append(boxes, bx[cut:])
	}
	palette := make([][3]byte, len(boxes))
	lookup := map[[3]byte]int{}
	for i, bx := range boxes {
		var s [3]int
		tot := 0
		for _, e := range bx {
			for c := 0; c < 3; c++ {
				s[c] += int(e.c[c]) * e.n
			}
			tot += e.n
			lookup[e.c] = i
		}
		for c := 0; c < 3; c++ {
			palette[i][c] = byte((s[c] + tot/2) / tot)
		}
	}
	idx := make([]int, im.W*im.H)
	for i := range idx {
		p := im.Pix[i*4:]
		idx[i] = lookup[[3]byte{p[0], p[1], p[2]}]
	}
	return palette, idx
}
