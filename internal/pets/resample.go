package pets

import "math"

// RGBA is a straight-alpha 8-bit image, row-major, 4 bytes per pixel (Pillow "RGBA").
type RGBA struct {
	W, H int
	Pix  []byte
}

func newRGBA(w, h int) *RGBA { return &RGBA{W: w, H: h, Pix: make([]byte, w*h*4)} }

// Port of Pillow's libImaging/Resample.c (8 bits per channel) with the LANCZOS filter, plus the
// RGBA → RGBa → resize → RGBA round trip Image.resize does for straight-alpha images.

const precisionBits = 32 - 8 - 2

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	x *= math.Pi
	return math.Sin(x) / x
}

func lanczos(x float64) float64 {
	if -3.0 <= x && x < 3.0 {
		return sinc(x) * sinc(x/3)
	}
	return 0
}

// precomputeCoeffs is precompute_coeffs + normalize_coeffs_8bpc for in0=0, in1=inSize.
func precomputeCoeffs(inSize, outSize int) (ksize int, bounds []int, kk []int32) {
	scale := float64(inSize) / float64(outSize)
	filterscale := scale
	if filterscale < 1.0 {
		filterscale = 1.0
	}
	support := 3.0 * filterscale
	ksize = int(math.Ceil(support))*2 + 1
	pre := make([]float64, outSize*ksize)
	bounds = make([]int, outSize*2)
	for xx := 0; xx < outSize; xx++ {
		center := (float64(xx) + 0.5) * scale
		ww := 0.0
		ss := 1.0 / filterscale
		xmin := int(center - support + 0.5)
		if xmin < 0 {
			xmin = 0
		}
		xmax := int(center + support + 0.5)
		if xmax > inSize {
			xmax = inSize
		}
		xmax -= xmin
		k := pre[xx*ksize : (xx+1)*ksize]
		for x := 0; x < xmax; x++ {
			w := lanczos((float64(x+xmin) - center + 0.5) * ss)
			k[x] = w
			ww += w
		}
		for x := 0; x < xmax; x++ {
			if ww != 0.0 {
				k[x] /= ww
			}
		}
		bounds[xx*2] = xmin
		bounds[xx*2+1] = xmax
	}
	kk = make([]int32, len(pre))
	for i, v := range pre {
		if v < 0 {
			kk[i] = int32(-0.5 + v*(1<<precisionBits))
		} else {
			kk[i] = int32(0.5 + v*(1<<precisionBits))
		}
	}
	return ksize, bounds, kk
}

func clip8(v int32) byte {
	v >>= precisionBits
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

func resampleHorizontal(in *RGBA, offset, rows, outW, ksize int, bounds []int, kk []int32) *RGBA {
	out := newRGBA(outW, rows)
	for yy := 0; yy < rows; yy++ {
		src := in.Pix[(yy+offset)*in.W*4:]
		dst := out.Pix[yy*outW*4:]
		for xx := 0; xx < outW; xx++ {
			xmin, xmax := bounds[xx*2], bounds[xx*2+1]
			k := kk[xx*ksize:]
			for c := 0; c < 4; c++ {
				ss := int32(1 << (precisionBits - 1))
				for x := 0; x < xmax; x++ {
					ss += int32(src[(x+xmin)*4+c]) * k[x]
				}
				dst[xx*4+c] = clip8(ss)
			}
		}
	}
	return out
}

func resampleVertical(in *RGBA, outH, ksize int, bounds []int, kk []int32) *RGBA {
	out := newRGBA(in.W, outH)
	for yy := 0; yy < outH; yy++ {
		ymin, ymax := bounds[yy*2], bounds[yy*2+1]
		k := kk[yy*ksize:]
		dst := out.Pix[yy*in.W*4:]
		for xx := 0; xx < in.W; xx++ {
			for c := 0; c < 4; c++ {
				ss := int32(1 << (precisionBits - 1))
				for y := 0; y < ymax; y++ {
					ss += int32(in.Pix[((y+ymin)*in.W+xx)*4+c]) * k[y]
				}
				dst[xx*4+c] = clip8(ss)
			}
		}
	}
	return out
}

func muldiv255(a, b int) byte {
	t := a*b + 128
	return byte(((t >> 8) + t) >> 8)
}

func premultiply(im *RGBA) *RGBA {
	out := newRGBA(im.W, im.H)
	for i := 0; i < len(im.Pix); i += 4 {
		a := int(im.Pix[i+3])
		out.Pix[i] = muldiv255(int(im.Pix[i]), a)
		out.Pix[i+1] = muldiv255(int(im.Pix[i+1]), a)
		out.Pix[i+2] = muldiv255(int(im.Pix[i+2]), a)
		out.Pix[i+3] = byte(a)
	}
	return out
}

func unpremultiply(im *RGBA) {
	for i := 0; i < len(im.Pix); i += 4 {
		a := int(im.Pix[i+3])
		if a == 0 || a == 255 {
			continue
		}
		for c := 0; c < 3; c++ {
			v := 255 * int(im.Pix[i+c]) / a
			if v > 255 {
				v = 255
			}
			im.Pix[i+c] = byte(v)
		}
	}
}

// ResizeLanczos is Pillow's Image.resize((w, h), Image.LANCZOS) for an RGBA image.
func ResizeLanczos(im *RGBA, w, h int) *RGBA {
	if w == im.W && h == im.H {
		cp := newRGBA(w, h)
		copy(cp.Pix, im.Pix)
		return cp
	}
	cur := premultiply(im)
	needH, needV := w != im.W, h != im.H
	// ImagingResampleInner: if height shrinks by more than twice what width does, run the
	// vertical pass first.
	horizontalFirst := !((im.H-h) > 0 && (im.H-h) > (im.W-w)*2)
	ksV, bV, kV := precomputeCoeffs(im.H, h)
	ksH, bH, kH := precomputeCoeffs(im.W, w)
	if horizontalFirst {
		if needH {
			first := bV[0]
			last := bV[h*2-2] + bV[h*2-1]
			for i := 0; i < h; i++ {
				bV[i*2] -= first
			}
			cur = resampleHorizontal(cur, first, last-first, w, ksH, bH, kH)
		}
		if needV {
			cur = resampleVertical(cur, h, ksV, bV, kV)
		}
	} else {
		if needV {
			cur = resampleVertical(cur, h, ksV, bV, kV)
		}
		if needH {
			cur = resampleHorizontal(cur, 0, h, w, ksH, bH, kH)
		}
	}
	unpremultiply(cur)
	return cur
}

// Crop is Image.crop((x0, y0, x1, y1)); pixels outside the source are transparent black.
func (im *RGBA) Crop(x0, y0, x1, y1 int) *RGBA {
	out := newRGBA(x1-x0, y1-y0)
	for y := y0; y < y1; y++ {
		if y < 0 || y >= im.H {
			continue
		}
		for x := x0; x < x1; x++ {
			if x < 0 || x >= im.W {
				continue
			}
			copy(out.Pix[((y-y0)*out.W+(x-x0))*4:][:4], im.Pix[(y*im.W+x)*4:][:4])
		}
	}
	return out
}
