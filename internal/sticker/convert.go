package sticker

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"sort"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Options configures arbitrary image -> strict 1-bit cup sticker conversion.
type Options struct {
	Fit         string  // "contain" | "cover" | "stretch"
	Trim        bool    // trim near-white margins before placing
	Mode        string  // "binary" | "dots" | "atkinson" | "sketch" | "fs" | "sierra3" | "burkes" | "bayer8"
	Threshold   int     // 0..255 for binary/dots
	Density     int     // dot matrix block size (2..24)
	Pattern     string  // dot matrix shape: "circle" | "diamond" | "cross" | "grid"
	Level       string  // "raw" | "stretch"
	Lo          float64 // stretch low point (default 100)
	Hi          float64 // stretch high point (default 240)
	Gamma       float64 // gamma after stretch (default 1.0)
	Strength    float64 // error diffusion strength (default 1.0)
	Sharpen     float64 // unsharp mask amount before dithering (0..2.0)
	Invert      bool    // invert output
	SketchRad    int     // Sauvola window radius for sketch mode (default 15)
	SketchK      float64 // Sauvola k sensitivity (default 0.22)
	EdgeBoost    float64 // Sobel/DoG edge darkening for sketch mode (default 0.55)
	StrokeBold    int     // Morphological black line dilation radius in px (0..3) to prevent thermal line dropout
	ThermalScale  int     // Physical thermal dot grid scale (1, 2, or 3 -> 300x410 native thermal dots)
	Despeckle     bool    // Remove isolated 1px black dust before bolding
	SketchTone    bool    // Overlay halftone dot-matrix grayscale inside sketch line art
	SketchToneCut float64 // Brightness cutoff (120..240): pixels darker than this get screentone dots
	SketchDotSize int     // Screentone cell size in px (4..18, default 9 = 3x thermal dot)
	SketchDotPat  string  // Screentone shape: "circle" | "diamond" | "cross" | "grid"
	XDoGSigma     float64 // XDoG fine Gaussian sigma at 2x scale (0.6..2.5, default 1.15)
	XDoGSharp     float64 // XDoG edge sharpness p (5..50, default 24)
	XDoGEps       float64 // XDoG threshold (130..235, default 195)
	DarkFill      float64 // Solid black preservation cutoff for XDoG (0..130, default 58)
	EdgeLock      float64 // Sobel edge darkening for Blue-Noise mode (0..1.2, default 0.45)
	MangaDetail   float64 // MangaInk valley threshold (8..45, lower = more fine lines, default 18)
	MangaInkBlack float64 // MangaInk solid ink fill cutoff (0..110, default 52)
	MangaBold     int     // MangaInk density-adaptive max bolding (0..3, default 2)
	MangaTone     bool    // Enable 45-degree rotated manga screentone with line-halo guard
	MangaToneCut  float64 // Screentone white cutoff (120..235, default 192)
	MangaPitch    float64 // 45-degree screentone pitch in px (7..18, default 10)
}

// DefaultOptions returns the recommended thermal-calibrated Atkinson preset.
func DefaultOptions() Options {
	return Options{
		Fit:          "contain",
		Trim:         true,
		Mode:         "atkinson",
		Threshold:    128,
		Density:      6,
		Pattern:      "circle",
		Level:        "stretch",
		Lo:           65,
		Hi:           235,
		Gamma:        0.85,
		Strength:     1.0,
		Sharpen:      0.60,
		SketchRad:    15,
		SketchK:      0.20,
		EdgeBoost:    0.55,
		StrokeBold:   0,
		ThermalScale: 3,
	}
}

// Presets maps named presets to Options (shared by CLI and API).
var Presets = map[string]Options{
	"atkinson240": {
		Fit: "contain", Trim: true, Mode: "atkinson",
		Level: "stretch", Lo: 100, Hi: 240, Gamma: 1.0, Strength: 1.0, Sharpen: 0, ThermalScale: 1,
	},
	"atkinson_hd": {
		// Calibrated for real 203 DPI thermal sticker (~300x410 physical dots):
		// 3x native dot grid prevents dot-gain black blobs; min-biased downscale keeps thin lines crisp.
		Fit: "contain", Trim: true, Mode: "atkinson",
		Level: "stretch", Lo: 65, Hi: 235, Gamma: 0.85, Strength: 1.0, Sharpen: 0.60, ThermalScale: 3,
	},
	"atkinson_raw": {
		Fit: "contain", Trim: true, Mode: "atkinson",
		Level: "raw", Strength: 1.0, ThermalScale: 1,
	},
	"sketch": {
		// Calibrated for real thermal sticker: bolds 1-2px lines by +2px (4-6px in 900x1230) so thin outlines print solid.
		Fit: "contain", Trim: true, Mode: "sketch",
		SketchRad: 15, SketchK: 0.20, EdgeBoost: 0.55, StrokeBold: 2, Despeckle: true,
	},
	"sketch_tone": {
		// Manga screentone hybrid: bold solid line art + 9px halftone dot-matrix grayscale inside shadows/hair.
		Fit: "contain", Trim: true, Mode: "sketch",
		SketchRad: 15, SketchK: 0.20, EdgeBoost: 0.55, StrokeBold: 2, Despeckle: true,
		SketchTone: true, SketchToneCut: 195, SketchDotSize: 9, SketchDotPat: "circle",
	},
	"manga": {
		// Custom MangaInk v4 engine: bilateral pre-denoise + 5-scale symmetric valley + 2px-stride step contour + smart bolding + 45° airy screentone.
		Fit: "contain", Trim: true, Mode: "manga",
		MangaDetail: 15.0, MangaInkBlack: 64.0, MangaBold: 2,
		MangaTone: true, MangaToneCut: 223.0, MangaPitch: 10.0,
	},
	"manga_line": {
		// Pure MangaInk v4 line art + solid darks (no halftone dots).
		Fit: "contain", Trim: true, Mode: "manga",
		MangaDetail: 15.0, MangaInkBlack: 64.0, MangaBold: 2,
		MangaTone: false, MangaToneCut: 223.0, MangaPitch: 10.0,
	},
	"xdog": {
		// Normalized Ratio-XDoG (illumination-invariant Gaussian contour extraction) + solid dark fill + thermal bolding.
		Fit: "contain", Trim: true, Mode: "xdog",
		XDoGSigma: 1.25, XDoGSharp: 2.2, XDoGEps: 92.0, DarkFill: 52.0,
		StrokeBold: 1, Despeckle: true,
	},
	"bluenoise": {
		// Interleaved Gradient Blue-Noise at 3x native thermal dot grid + Sobel edge lock + dot-gain compensation.
		Fit: "contain", Trim: true, Mode: "bluenoise",
		Level: "stretch", Lo: 55, Hi: 218, Gamma: 0.85, Sharpen: 0.65, EdgeLock: 0.45,
		ThermalScale: 3,
	},
	"fs240": {
		Fit: "contain", Trim: true, Mode: "fs",
		Level: "stretch", Lo: 100, Hi: 240, Gamma: 1.0, Strength: 1.0, ThermalScale: 1,
	},
	"bayer8": {
		Fit: "contain", Trim: true, Mode: "bayer8",
		Level: "raw", ThermalScale: 1,
	},
	"threshold": {
		Fit: "contain", Trim: true, Mode: "binary",
		Threshold: 128, StrokeBold: 1,
	},
	"threshold150": {
		Fit: "contain", Trim: true, Mode: "binary",
		Threshold: 150, StrokeBold: 1,
	},
}

// PresetNames returns sorted preset keys.
func PresetNames() []string {
	names := make([]string, 0, len(Presets))
	for k := range Presets {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// DecodeImage decodes PNG, JPEG, GIF, WebP, or BMP bytes.
func DecodeImage(data []byte) (image.Image, string, error) {
	return image.Decode(bytes.NewReader(data))
}

// ToStrictBytes converts any image into a strict 900x1230 1-bit grayscale 203 DPI PNG.
func ToStrictBytes(src image.Image, opts Options) ([]byte, error) {
	if opts.Fit == "" {
		opts.Fit = "contain"
	}
	if opts.Mode == "" {
		opts.Mode = "binary"
	}
	if opts.Threshold == 0 {
		opts.Threshold = 128
	}
	if opts.Strength == 0 {
		opts.Strength = 1.0
	}
	if opts.Gamma == 0 {
		opts.Gamma = 1.0
	}
	if opts.Hi <= opts.Lo {
		opts.Lo, opts.Hi = 100, 240
	}
	if opts.Density < 2 {
		opts.Density = 6
	}
	if opts.SketchRad < 3 {
		opts.SketchRad = 15
	}
	if opts.SketchK <= 0 {
		opts.SketchK = 0.22
	}

	flat := CompositeWhite(src)
	if opts.Trim {
		flat = TrimWhite(flat, 246)
	}
	canvas := Place(flat, opts.Fit, Width, Height)
	luma := LumaArray(canvas)

	tScale := opts.ThermalScale
	if tScale < 1 {
		tScale = 1
	} else if tScale > 3 {
		tScale = 3
	}

	var blackMask []bool
	switch opts.Mode {
	case "binary":
		blackMask = make([]bool, Width*Height)
		thr := float64(opts.Threshold)
		for i, v := range luma {
			blackMask[i] = v < thr
		}
	case "dots":
		blackMask = DotMatrixMask(luma, Width, Height, opts.Density, float64(opts.Threshold), opts.Pattern)
	case "sketch":
		blackMask = SketchMask(luma, Width, Height, opts.SketchRad, opts.SketchK, opts.EdgeBoost)
	case "manga":
		blackMask = MangaInkMask(canvas, luma, Width, Height, opts.MangaDetail, opts.MangaInkBlack, opts.MangaBold, opts.MangaTone, opts.MangaToneCut, opts.MangaPitch)
	case "xdog":
		blackMask = XDoGMask(luma, Width, Height, opts.XDoGSigma, opts.XDoGSharp, opts.XDoGEps, opts.DarkFill)
	case "bluenoise":
		blackMask = BlueNoiseMask(luma, Width, Height, tScale, opts.Level, opts.Lo, opts.Hi, opts.Gamma, opts.Sharpen, opts.EdgeLock)
	case "bayer8":
		l := applyLevels(luma, opts.Level, opts.Lo, opts.Hi, opts.Gamma)
		blackMask = Bayer8Mask(l, Width, Height)
	case "atkinson", "fs", "sierra3", "burkes":
		if tScale > 1 {
			sw, sh := Width/tScale, Height/tScale
			small := DownscaleLumaMinBiased(luma, Width, Height, tScale)
			if opts.Sharpen > 0 {
				small = UnsharpMask(small, sw, sh, opts.Sharpen)
			}
			l := applyLevels(small, opts.Level, opts.Lo, opts.Hi, opts.Gamma)
			smallMask := DiffuseMask(l, sw, sh, opts.Mode, opts.Strength, true)
			blackMask = UpscaleMaskNearest(smallMask, sw, sh, Width, Height, tScale)
		} else {
			if opts.Sharpen > 0 {
				luma = UnsharpMask(luma, Width, Height, opts.Sharpen)
			}
			l := applyLevels(luma, opts.Level, opts.Lo, opts.Hi, opts.Gamma)
			blackMask = DiffuseMask(l, Width, Height, opts.Mode, opts.Strength, true)
		}
	default:
		return nil, fmt.Errorf("未知转换模式: %s", opts.Mode)
	}

	if opts.Despeckle {
		blackMask = DespeckleMask(blackMask, Width, Height)
	}
	if opts.StrokeBold > 0 {
		blackMask = DilateBlackMask(blackMask, Width, Height, opts.StrokeBold)
	}
	if (opts.Mode == "sketch" || opts.Mode == "xdog") && opts.SketchTone {
		toneMask := ScreentoneMask(luma, Width, Height, opts.SketchDotSize, opts.SketchToneCut, opts.SketchDotPat)
		for i, t := range toneMask {
			if t {
				blackMask[i] = true
			}
		}
	}

	px := make([]uint8, Width*Height)
	for i, isBlack := range blackMask {
		if opts.Invert {
			isBlack = !isBlack
		}
		if isBlack {
			px[i] = 0
		} else {
			px[i] = 255
		}
	}
	return Pack1BitPNG(px, Width, Height)
}

// CompositeWhite flattens alpha onto pure white (255, 255, 255).
func CompositeWhite(src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r16, g16, b16, a16 := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			// RGBA() returns alpha-premultiplied 16-bit values [0..65535].
			// Compositing over white: out = premul + (65535 - a16)
			invA := 65535 - a16
			r := uint8((r16 + invA) >> 8)
			g := uint8((g16 + invA) >> 8)
			bl := uint8((b16 + invA) >> 8)
			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: bl, A: 255})
		}
	}
	return dst
}

// TrimWhite crops near-white margins (luma >= thr) with a small 1% padding.
func TrimWhite(src *image.RGBA, thr float64) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := src.PixOffset(x, y)
			l := float64(src.Pix[off])*0.299 + float64(src.Pix[off+1])*0.587 + float64(src.Pix[off+2])*0.114
			if l < thr {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return src
	}
	pad := int(0.01 * float64(maxInt(w, h)))
	if pad < 2 {
		pad = 2
	}
	minX = maxInt(0, minX-pad)
	minY = maxInt(0, minY-pad)
	maxX = minInt(w-1, maxX+pad)
	maxY = minInt(h-1, maxY+pad)
	cw, ch := maxX-minX+1, maxY-minY+1
	if cw <= 32 || ch <= 32 {
		return src
	}
	out := image.NewRGBA(image.Rect(0, 0, cw, ch))
	xdraw.Copy(out, image.Point{}, src, image.Rect(minX, minY, maxX+1, maxY+1), xdraw.Src, nil)
	return out
}

// Place scales and places src onto a white w x h canvas using contain, cover, or stretch.
func Place(src *image.RGBA, fit string, w, h int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(dst.Pix); i++ {
		dst.Pix[i] = 255
	}
	if sw == 0 || sh == 0 {
		return dst
	}
	if fit == "stretch" {
		if sw == w && sh == h {
			copy(dst.Pix, src.Pix)
			return dst
		}
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
		return dst
	}

	sx := float64(w) / float64(sw)
	sy := float64(h) / float64(sh)
	scale := sx
	if fit == "contain" {
		if sy < scale {
			scale = sy
		}
	} else { // cover
		if sy > scale {
			scale = sy
		}
	}
	nw := maxInt(1, int(math.Round(float64(sw)*scale)))
	nh := maxInt(1, int(math.Round(float64(sh)*scale)))

	scaled := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, src.Bounds(), xdraw.Src, nil)

	if fit == "cover" {
		ox := (nw - w) / 2
		oy := (nh - h) / 2
		xdraw.Copy(dst, image.Point{}, scaled, image.Rect(ox, oy, ox+w, oy+h), xdraw.Src, nil)
	} else {
		ox := (w - nw) / 2
		oy := (h - nh) / 2
		xdraw.Copy(dst, image.Point{X: ox, Y: oy}, scaled, scaled.Bounds(), xdraw.Src, nil)
	}
	return dst
}

// LumaArray computes ITU-R 601-2 luminance (0..255) for an RGBA image.
func LumaArray(img *image.RGBA) []float64 {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := img.PixOffset(x, y)
			out[y*w+x] = float64(img.Pix[off])*0.299 +
				float64(img.Pix[off+1])*0.587 +
				float64(img.Pix[off+2])*0.114
		}
	}
	return out
}

// UnsharpMask enhances fine edges before 1-bit dithering so thermal prints stay crisp.
func UnsharpMask(luma []float64, w, h int, amount float64) []float64 {
	if amount <= 0 {
		return luma
	}
	// Fast 3x3 Gaussian blur: [1 2 1; 2 4 2; 1 2 1] / 16
	out := make([]float64, len(luma))
	for y := 0; y < h; y++ {
		y0 := maxInt(0, y-1)
		y2 := minInt(h-1, y+1)
		for x := 0; x < w; x++ {
			x0 := maxInt(0, x-1)
			x2 := minInt(w-1, x+1)
			blur := (luma[y0*w+x0] + 2*luma[y0*w+x] + luma[y0*w+x2] +
				2*luma[y*w+x0] + 4*luma[y*w+x] + 2*luma[y*w+x2] +
				luma[y2*w+x0] + 2*luma[y2*w+x] + luma[y2*w+x2]) / 16.0
			v := luma[y*w+x] + amount*(luma[y*w+x]-blur)
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			out[y*w+x] = v
		}
	}
	return out
}

func applyLevels(luma []float64, level string, lo, hi, gamma float64) []float64 {
	out := make([]float64, len(luma))
	if level != "stretch" || hi <= lo {
		copy(out, luma)
		return out
	}
	span := hi - lo
	for i, v := range luma {
		t := (v - lo) / span
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		if gamma != 1.0 && gamma > 0 {
			t = math.Pow(t, gamma)
		}
		out[i] = t * 255.0
	}
	return out
}

type diffTap struct {
	dx, dy int
	wt     float64
}

// DiffuseMask performs serpentine error diffusion (atkinson, fs, sierra3, burkes).
// Returns true for black pixels.
func DiffuseMask(luma []float64, w, h int, method string, strength float64, serpentine bool) []bool {
	buf := make([]float64, len(luma))
	copy(buf, luma)
	out := make([]bool, w*h)

	var kern []diffTap
	var div float64
	switch method {
	case "atkinson":
		kern = []diffTap{{1, 0, 1}, {2, 0, 1}, {-1, 1, 1}, {0, 1, 1}, {1, 1, 1}, {0, 2, 1}}
		div = 8.0
	case "sierra3":
		kern = []diffTap{
			{1, 0, 5}, {2, 0, 3},
			{-2, 1, 2}, {-1, 1, 4}, {0, 1, 5}, {1, 1, 4}, {2, 1, 2},
			{-1, 2, 3}, {0, 2, 2}, {1, 2, 1},
		}
		div = 32.0
	case "burkes":
		kern = []diffTap{
			{1, 0, 8}, {2, 0, 4},
			{-2, 1, 2}, {-1, 1, 4}, {0, 1, 8}, {1, 1, 4}, {2, 1, 2},
		}
		div = 32.0
	default: // fs
		kern = []diffTap{{1, 0, 7}, {-1, 1, 3}, {0, 1, 5}, {1, 1, 1}}
		div = 16.0
	}

	for y := 0; y < h; y++ {
		rev := serpentine && (y&1 == 1)
		start, end, step := 0, w, 1
		if rev {
			start, end, step = w-1, -1, -1
		}
		for x := start; x != end; x += step {
			idx := y*w + x
			old := buf[idx]
			var nw float64
			if old >= 128.0 {
				nw = 255.0
			} else {
				nw = 0.0
				out[idx] = true
			}
			errVal := (old - nw) * strength / div
			if errVal == 0 {
				continue
			}
			for _, t := range kern {
				nx := x + t.dx
				if rev {
					nx = x - t.dx
				}
				if nx < 0 || nx >= w {
					continue
				}
				ny := y + t.dy
				if ny >= h {
					continue
				}
				buf[ny*w+nx] += errVal * t.wt
			}
		}
	}
	return out
}

var bayer8 = [8][8]float64{
	{0, 32, 8, 40, 2, 34, 10, 42},
	{48, 16, 56, 24, 50, 18, 58, 26},
	{12, 44, 4, 36, 14, 46, 6, 38},
	{60, 28, 52, 20, 62, 30, 54, 22},
	{3, 35, 11, 43, 1, 33, 9, 41},
	{51, 19, 59, 27, 49, 17, 57, 25},
	{15, 47, 7, 39, 13, 45, 5, 37},
	{63, 31, 55, 23, 61, 29, 53, 21},
}

// Bayer8Mask performs 8x8 ordered Bayer dithering.
func Bayer8Mask(luma []float64, w, h int) []bool {
	out := make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			thr := (bayer8[y&7][x&7] + 0.5) * (255.0 / 64.0)
			out[y*w+x] = luma[y*w+x] < thr
		}
	}
	return out
}

// SketchMask implements Scheme 2: Sauvola Adaptive Local Thresholding using O(1)
// integral images + Sobel edge enhancement. Eliminates uneven shadow blobs and turns
// photos or colored illustrations into crisp manga-like line art for 203 DPI printing.
func SketchMask(luma []float64, w, h int, radius int, k float64, edgeBoost float64) []bool {
	if radius < 3 {
		radius = 15
	}
	if k <= 0 {
		k = 0.22
	}

	// Build 1-indexed integral image & squared integral image: (w+1) x (h+1)
	stride := w + 1
	intSum := make([]float64, (h+1)*stride)
	intSq := make([]float64, (h+1)*stride)

	for y := 0; y < h; y++ {
		rowSum := 0.0
		rowSq := 0.0
		for x := 0; x < w; x++ {
			v := luma[y*w+x]
			rowSum += v
			rowSq += v * v
			cur := (y+1)*stride + (x + 1)
			prev := y*stride + (x + 1)
			intSum[cur] = intSum[prev] + rowSum
			intSq[cur] = intSq[prev] + rowSq
		}
	}

	out := make([]bool, w*h)
	for y := 0; y < h; y++ {
		y1 := maxInt(0, y-radius)
		y2 := minInt(h-1, y+radius)
		for x := 0; x < w; x++ {
			x1 := maxInt(0, x-radius)
			x2 := minInt(w-1, x+radius)
			area := float64((x2 - x1 + 1) * (y2 - y1 + 1))

			s := intSum[(y2+1)*stride+(x2+1)] - intSum[y1*stride+(x2+1)] - intSum[(y2+1)*stride+x1] + intSum[y1*stride+x1]
			sq := intSq[(y2+1)*stride+(x2+1)] - intSq[y1*stride+(x2+1)] - intSq[(y2+1)*stride+x1] + intSq[y1*stride+x1]

			mean := s / area
			variance := (sq / area) - mean*mean
			if variance < 0 {
				variance = 0
			}
			std := math.Sqrt(variance)

			// Sauvola threshold formula
			thr := mean * (1.0 + k*(std/128.0-1.0))

			val := luma[y*w+x]
			if edgeBoost > 0 && x > 0 && x < w-1 && y > 0 && y < h-1 {
				// Sobel gradient magnitude for crisp fine-line preservation
				gx := -luma[(y-1)*w+(x-1)] + luma[(y-1)*w+(x+1)] -
					2*luma[y*w+(x-1)] + 2*luma[y*w+(x+1)] -
					luma[(y+1)*w+(x-1)] + luma[(y+1)*w+(x+1)]
				gy := -luma[(y-1)*w+(x-1)] - 2*luma[(y-1)*w+x] - luma[(y-1)*w+(x+1)] +
					luma[(y+1)*w+(x-1)] + 2*luma[(y+1)*w+x] + luma[(y+1)*w+(x+1)]
				grad := math.Sqrt(gx*gx+gy*gy) * 0.25
				val -= grad * edgeBoost
			}

			out[y*w+x] = val < thr
		}
	}
	return out
}

// DotMatrixMask implements block halftone dot patterns (circle/diamond/cross/grid).
func DotMatrixMask(luma []float64, w, h int, density int, threshold float64, pattern string) []bool {
	blockSize := maxInt(2, minInt(32, density))
	out := make([]bool, w*h)

	type entry struct {
		idx   int
		p1    float64
		p2    float64
		desc2 bool
	}

	buildOrder := func(bw, bh int) []int {
		cx := float64(bw-1) / 2.0
		cy := float64(bh-1) / 2.0
		entries := make([]entry, 0, bw*bh)
		for y := 0; y < bh; y++ {
			for x := 0; x < bw; x++ {
				dx := float64(x) - cx
				dy := float64(y) - cy
				idx := y*bw + x
				switch pattern {
				case "diamond":
					entries = append(entries, entry{idx: idx, p1: math.Abs(dx) + math.Abs(dy), p2: math.Atan2(dy, dx)})
				case "cross":
					adx, ady := math.Abs(dx), math.Abs(dy)
					entries = append(entries, entry{idx: idx, p1: math.Max(adx, ady), p2: math.Abs(adx - ady), desc2: true})
				case "grid":
					entries = append(entries, entry{idx: idx, p1: math.Max(math.Abs(dx), math.Abs(dy)), p2: math.Atan2(dy, dx)})
				default: // circle
					entries = append(entries, entry{idx: idx, p1: dx*dx + dy*dy, p2: math.Atan2(dy, dx)})
				}
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].p1 != entries[j].p1 {
				return entries[i].p1 < entries[j].p1
			}
			if entries[i].desc2 {
				return entries[i].p2 > entries[j].p2
			}
			return entries[i].p2 < entries[j].p2
		})
		res := make([]int, len(entries))
		for i, e := range entries {
			res[i] = e.idx
		}
		return res
	}

	cache := make(map[[2]int][]int)
	for y := 0; y < h; y += blockSize {
		bh := minInt(blockSize, h-y)
		for x := 0; x < w; x += blockSize {
			bw := minInt(blockSize, w-x)
			count := bw * bh
			sum := 0.0
			for oy := 0; oy < bh; oy++ {
				for ox := 0; ox < bw; ox++ {
					sum += luma[(y+oy)*w+(x+ox)]
				}
			}
			gray := sum / float64(count)
			if 255.0-gray >= threshold {
				for oy := 0; oy < bh; oy++ {
					for ox := 0; ox < bw; ox++ {
						out[(y+oy)*w+(x+ox)] = true
					}
				}
				continue
			}
			whitePixels := int(math.Round((gray / 255.0) * float64(count)))
			key := [2]int{bw, bh}
			order, ok := cache[key]
			if !ok {
				order = buildOrder(bw, bh)
				cache[key] = order
			}
			for i, local := range order {
				if i >= whitePixels {
					oy := local / bw
					ox := local % bw
					out[(y+oy)*w+(x+ox)] = true
				}
			}
		}
	}
	return out
}

// ScreentoneMask generates clean manga halftone dot-matrix grayscale for regions darker
// than cutoff (leaving highlights/skin 100% pure white). Designed to be OR-composited
// underneath bold line art so outlines never break and shadows show crisp halftone dots.
func ScreentoneMask(luma []float64, w, h, dotSize int, cutoff float64, pattern string) []bool {
	if dotSize < 4 {
		dotSize = 9
	} else if dotSize > 24 {
		dotSize = 24
	}
	if cutoff <= 40 || cutoff > 250 {
		cutoff = 195
	}
	if pattern == "" {
		pattern = "circle"
	}

	out := make([]bool, w*h)

	type entry struct {
		idx   int
		p1    float64
		p2    float64
		desc2 bool
	}
	buildOrder := func(bw, bh int) []int {
		cx := float64(bw-1) / 2.0
		cy := float64(bh-1) / 2.0
		entries := make([]entry, 0, bw*bh)
		for y := 0; y < bh; y++ {
			for x := 0; x < bw; x++ {
				dx := float64(x) - cx
				dy := float64(y) - cy
				idx := y*bw + x
				switch pattern {
				case "diamond":
					entries = append(entries, entry{idx: idx, p1: math.Abs(dx) + math.Abs(dy), p2: math.Atan2(dy, dx)})
				case "cross":
					adx, ady := math.Abs(dx), math.Abs(dy)
					entries = append(entries, entry{idx: idx, p1: math.Max(adx, ady), p2: math.Abs(adx - ady), desc2: true})
				case "grid":
					entries = append(entries, entry{idx: idx, p1: math.Max(math.Abs(dx), math.Abs(dy)), p2: math.Atan2(dy, dx)})
				default: // circle
					entries = append(entries, entry{idx: idx, p1: dx*dx + dy*dy, p2: math.Atan2(dy, dx)})
				}
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].p1 != entries[j].p1 {
				return entries[i].p1 < entries[j].p1
			}
			if entries[i].desc2 {
				return entries[i].p2 > entries[j].p2
			}
			return entries[i].p2 < entries[j].p2
		})
		res := make([]int, len(entries))
		for i, e := range entries {
			res[i] = e.idx
		}
		return res
	}

	cache := make(map[[2]int][]int)
	for y := 0; y < h; y += dotSize {
		bh := minInt(dotSize, h-y)
		for x := 0; x < w; x += dotSize {
			bw := minInt(dotSize, w-x)
			count := bw * bh
			sum := 0.0
			for oy := 0; oy < bh; oy++ {
				row := (y + oy) * w
				for ox := 0; ox < bw; ox++ {
					sum += luma[row+x+ox]
				}
			}
			gray := sum / float64(count)
			if gray >= cutoff {
				continue // pure white highlight/skin
			}
			// Map darkness in [0, cutoff] -> black dot fill ratio (capped slightly for midtones so thermal dots don't smear)
			darkness := (cutoff - gray) / cutoff
			if gray < 35 {
				darkness = 1.0 // truly dark areas stay solid black
			} else {
				darkness *= 0.80 // airy screentone so white gaps survive thermal dot gain
			}
			blackPixels := int(math.Round(darkness * float64(count)))
			if blackPixels <= 0 {
				continue
			}
			key := [2]int{bw, bh}
			order, ok := cache[key]
			if !ok {
				order = buildOrder(bw, bh)
				cache[key] = order
			}
			// Fill from center outward (order[0] is center) for crisp black dots on white paper
			for i := 0; i < blackPixels && i < count; i++ {
				local := order[i]
				oy := local / bw
				ox := local % bw
				out[(y+oy)*w+(x+ox)] = true
			}
		}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// DownscaleLumaMinBiased downscales luma by integer factor scale (e.g., 3 -> 300x410
// physical thermal dot grid) using 0.55*mean + 0.45*min so thin dark lines stay dark
// instead of washing out, while smooth tones retain accurate brightness.
func DownscaleLumaMinBiased(luma []float64, w, h, scale int) []float64 {
	sw, sh := w/scale, h/scale
	out := make([]float64, sw*sh)
	for sy := 0; sy < sh; sy++ {
		y0 := sy * scale
		for sx := 0; sx < sw; sx++ {
			x0 := sx * scale
			sum := 0.0
			minV := 255.0
			count := 0
			for dy := 0; dy < scale; dy++ {
				row := (y0 + dy) * w
				for dx := 0; dx < scale; dx++ {
					v := luma[row+x0+dx]
					sum += v
					if v < minV {
						minV = v
					}
					count++
				}
			}
			mean := sum / float64(count)
			out[sy*sw+sx] = 0.55*mean + 0.45*minV
		}
	}
	return out
}

// UpscaleMaskNearest expands a native thermal-dot mask back to 900x1230 via nearest neighbor.
func UpscaleMaskNearest(small []bool, sw, sh, w, h, scale int) []bool {
	out := make([]bool, w*h)
	for y := 0; y < h; y++ {
		sy := y / scale
		if sy >= sh {
			sy = sh - 1
		}
		for x := 0; x < w; x++ {
			sx := x / scale
			if sx >= sw {
				sx = sw - 1
			}
			out[y*w+x] = small[sy*sw+sx]
		}
	}
	return out
}

// DespeckleMask removes isolated 1px black speckles (0 or 1 black 8-neighbors)
// so morphological line bolding won't enlarge stray noise dust.
func DespeckleMask(mask []bool, w, h int) []bool {
	out := make([]bool, len(mask))
	copy(out, mask)
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			idx := y*w + x
			if !mask[idx] {
				continue
			}
			nb := 0
			for dy := -1; dy <= 1; dy++ {
				row := (y + dy) * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					if mask[row+x+dx] {
						nb++
					}
				}
			}
			if nb <= 1 {
				out[idx] = false
			}
		}
	}
	return out
}

// DilateBlackMask thickens black strokes by a circular radius (1..3 px) so thin
// 1-2px lines survive ~3x thermal printer downscaling without breaking or vanishing.
func DilateBlackMask(mask []bool, w, h, radius int) []bool {
	if radius <= 0 {
		return mask
	}
	if radius > 3 {
		radius = 3
	}
	type off struct{ dx, dy int }
	var offsets []off
	r2 := radius*radius + 1 // circular disk
	for dy := -radius; dy <= radius; dy++ {
		for dx := -radius; dx <= radius; dx++ {
			if dx*dx+dy*dy <= r2 {
				offsets = append(offsets, off{dx, dy})
			}
		}
	}
	out := make([]bool, len(mask))
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			if !mask[row+x] {
				continue
			}
			for _, o := range offsets {
				nx, ny := x+o.dx, y+o.dy
				if nx >= 0 && nx < w && ny >= 0 && ny < h {
					out[ny*w+nx] = true
				}
			}
		}
	}
	return out
}

// gaussianBlurSep applies a fast separable 1D Gaussian blur with standard deviation sigma.
func gaussianBlurSep(src []float64, w, h int, sigma float64) []float64 {
	if sigma <= 0.1 {
		cp := make([]float64, len(src))
		copy(cp, src)
		return cp
	}
	rad := int(math.Ceil(sigma * 2.5))
	if rad < 1 {
		rad = 1
	} else if rad > 12 {
		rad = 12
	}
	kern := make([]float64, 2*rad+1)
	sumK := 0.0
	inv2s2 := 1.0 / (2.0 * sigma * sigma)
	for i := -rad; i <= rad; i++ {
		v := math.Exp(-float64(i*i) * inv2s2)
		kern[i+rad] = v
		sumK += v
	}
	for i := range kern {
		kern[i] /= sumK
	}

	tmp := make([]float64, w*h)
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			acc := 0.0
			for k := -rad; k <= rad; k++ {
				nx := x + k
				if nx < 0 {
					nx = 0
				} else if nx >= w {
					nx = w - 1
				}
				acc += src[row+nx] * kern[k+rad]
			}
			tmp[row+x] = acc
		}
	}

	out := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			acc := 0.0
			for k := -rad; k <= rad; k++ {
				ny := y + k
				if ny < 0 {
					ny = 0
				} else if ny >= h {
					ny = h - 1
				}
				acc += tmp[ny*w+x] * kern[k+rad]
			}
			out[y*w+x] = acc
		}
	}
	return out
}

// XDoGMask implements illumination-invariant Normalized Ratio-XDoG at 2x scale (450x615)
// + solid dark-fill preservation, then upscales to 900x1230.
// Flat regions of ANY brightness stay 100% pure white (zero shadow blobs), while dark
// strokes extract cleanly with silky Gaussian contours.
func XDoGMask(luma []float64, w, h int, sigma, ratioK, epsPct, darkFill float64) []bool {
	if sigma <= 0 {
		sigma = 1.25
	}
	if ratioK <= 1.1 {
		ratioK = 2.2
	}
	if epsPct <= 50 || epsPct >= 100 {
		epsPct = 92.0
	}
	if darkFill < 0 {
		darkFill = 52.0
	}
	thr := epsPct / 100.0

	const scale = 2
	sw, sh := w/scale, h/scale
	small := DownscaleLumaMinBiased(luma, w, h, scale)

	g1 := gaussianBlurSep(small, sw, sh, sigma)
	g2 := gaussianBlurSep(small, sw, sh, sigma*ratioK)

	smallMask := make([]bool, sw*sh)
	for i := 0; i < sw*sh; i++ {
		// Illumination-invariant Gaussian ratio: flat surfaces = 1.0 (pure white), dark lines < thr (black)
		ratio := (g1[i] + 6.0) / (g2[i] + 6.0)
		if ratio < thr || small[i] < darkFill {
			smallMask[i] = true
		}
	}
	return UpscaleMaskNearest(smallMask, sw, sh, w, h, scale)
}

// BlueNoiseMask implements Interleaved Gradient Blue-Noise (Jimenez 2014) at native
// physical thermal dot resolution (3x = 300x410) with Sobel edge locking and thermal
// dot-gain compensation.
func BlueNoiseMask(luma []float64, w, h, scale int, level string, lo, hi, gamma, sharpen, edgeLock float64) []bool {
	if scale < 1 {
		scale = 3
	} else if scale > 3 {
		scale = 3
	}
	var work []float64
	ww, wh := w, h
	if scale > 1 {
		ww, wh = w/scale, h/scale
		work = DownscaleLumaMinBiased(luma, w, h, scale)
	} else {
		work = make([]float64, len(luma))
		copy(work, luma)
	}

	if sharpen > 0 {
		work = UnsharpMask(work, ww, wh, sharpen)
	}
	if level == "" {
		level = "stretch"
	}
	work = applyLevels(work, level, lo, hi, gamma)

	smallMask := make([]bool, ww*wh)
	for y := 0; y < wh; y++ {
		for x := 0; x < ww; x++ {
			idx := y*ww + x
			val := work[idx]
			if edgeLock > 0 && x > 0 && x < ww-1 && y > 0 && y < wh-1 {
				gx := -work[(y-1)*ww+(x-1)] + work[(y-1)*ww+(x+1)] -
					2*work[y*ww+(x-1)] + 2*work[y*ww+(x+1)] -
					work[(y+1)*ww+(x-1)] + work[(y+1)*ww+(x+1)]
				gy := -work[(y-1)*ww+(x-1)] - 2*work[(y-1)*ww+x] - work[(y-1)*ww+(x+1)] +
					work[(y+1)*ww+(x-1)] + 2*work[(y+1)*ww+x] + work[(y+1)*ww+(x+1)]
				grad := math.Sqrt(gx*gx+gy*gy) * 0.25
				val -= grad * edgeLock
			}
			ign := math.Mod(52.9829189*math.Mod(0.06711056*float64(x)+0.00583715*float64(y), 1.0), 1.0)
			if ign < 0 {
				ign += 1.0
			}
			if val >= 252.0 {
				smallMask[idx] = false
			} else if val <= 3.0 {
				smallMask[idx] = true
			} else {
				smallMask[idx] = (val / 255.0) < ign
			}
		}
	}

	if scale > 1 {
		return UpscaleMaskNearest(smallMask, ww, wh, w, h, scale)
	}
	return smallMask
}

// MangaInkMask is our custom-built manga conversion engine tailored for 203 DPI thermal cup stickers:
//  1. Full-resolution 900x1230 RGB color-aware narrow valley detector (captures equal-luminance color boundaries
//     and fine anime strokes without triggering on soft cheek/forehead gradients).
//  2. Solid manga ink layer with eye-catchlight highlight protection.
//  3. Density-adaptive smart bolding: thickens sparse thin outer contours (+2px) so thermal printing never drops
//     them, while keeping high-density regions (eyes, eyelashes, lace, brooches) at 0px dilation so they never blob.
//  4. Non-line isolated tone estimation + 45-degree rotated cosine manga screentone + 2px white line-breathing halo
//     + minimum printable dot-core clamp (eliminates cheek tone bleed and 1px unprintable dust).
func MangaInkMask(canvas *image.RGBA, luma []float64, w, h int, valleyThr, inkBlack float64, maxBold int, useTone bool, toneCutoff, pitch float64) []bool {
	if valleyThr <= 2 {
		valleyThr = 15.0
	}
	if inkBlack < 0 {
		inkBlack = 64.0
	}
	if maxBold < 0 {
		maxBold = 0
	} else if maxBold > 3 {
		maxBold = 3
	}
	if toneCutoff <= 60 || toneCutoff > 248 {
		toneCutoff = 223.0
	}
	if pitch < 6 {
		pitch = 10.0
	}

	n := w * h
	stride := w + 1

	// 1. Edge-preserving 5x5 bilateral pre-filter: wipes out JPEG 8x8 mosquito ringing
	//    and upscaling artifacts while keeping real anime strokes razor-sharp.
	clean := make([]float64, n)
	const rangeSigma2 = 2.0 * 26.0 * 26.0
	var spWeight = [5][5]float64{
		{0.25, 0.5, 0.6, 0.5, 0.25},
		{0.5, 0.85, 1.0, 0.85, 0.5},
		{0.6, 1.0, 1.2, 1.0, 0.6},
		{0.5, 0.85, 1.0, 0.85, 0.5},
		{0.25, 0.5, 0.6, 0.5, 0.25},
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := luma[y*w+x]
			wSum, vSum := 0.0, 0.0
			for dy := -2; dy <= 2; dy++ {
				ny := y + dy
				if ny < 0 {
					ny = 0
				} else if ny >= h {
					ny = h - 1
				}
				row := ny * w
				for dx := -2; dx <= 2; dx++ {
					nx := x + dx
					if nx < 0 {
						nx = 0
					} else if nx >= w {
						nx = w - 1
					}
					v := luma[row+nx]
					diff := v - c
					wt := spWeight[dy+2][dx+2] * math.Exp(-(diff*diff)/rangeSigma2)
					wSum += wt
					vSum += wt * v
				}
			}
			clean[y*w+x] = vSum / wSum
		}
	}

	// Gaussian smooth (sigma=1.35) of bilateral-cleaned luma turns upscaled low-res JPEG staircases into smooth vector curves
	smooth := gaussianBlurSep(clean, w, h, 1.35)

	// 2. Multi-scale 4-directional Symmetric Valley Detector (radii 2..16 covers 1px hair strands up to 32px thick chibi strokes!)
	rawLine := make([]bool, n)
	strongPeak := make([]bool, n)
	catchlight := make([]bool, n)

	dirs := [4][2]int{{1, 0}, {0, 1}, {1, 1}, {1, -1}}
	radii := [5]int{2, 4, 7, 11, 16}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			lv := smooth[idx]
			rawLv := clean[idx]

			// Eye catchlight guard: bright local sparkle next to dark pupil
			if rawLv >= 178 && x > 2 && x < w-3 && y > 2 && y < h-3 {
				minNb := 255.0
				for dy := -2; dy <= 2; dy += 2 {
					for dx := -2; dx <= 2; dx += 2 {
						if v := clean[(y+dy)*w+x+dx]; v < minNb {
							minNb = v
						}
					}
				}
				if minNb < inkBlack+25 && (rawLv-minNb) > 55 {
					catchlight[idx] = true
					continue
				}
			}

			// Multi-scale symmetric valley response across 4 orientations
			bestValley := 0.0
			for _, r := range radii {
				for _, d := range dirs {
					dx, dy := d[0]*r, d[1]*r
					x1, y1 := x-dx, y-dy
					x2, y2 := x+dx, y+dy
					if x1 < 0 || x1 >= w || y1 < 0 || y1 >= h || x2 < 0 || x2 >= w || y2 < 0 || y2 >= h {
						continue
					}
					v1 := smooth[y1*w+x1]
					v2 := smooth[y2*w+x2]
					smallerSide := v1
					if v2 < smallerSide {
						smallerSide = v2
					}
					val := smallerSide - lv
					if val > bestValley {
						bestValley = val
					}
				}
			}

			// Thin localized step-edge & RGB color-difference contour across 2px stride (captures anti-aliased
			// boundaries like white cat ears against pastel background without creating double-lines!)
			stepScore := 0.0
			if x > 2 && x < w-3 && y > 2 && y < h-3 {
				gx := clean[y*w+x+2] - clean[y*w+x-2]
				gy := clean[(y+2)*w+x] - clean[(y-2)*w+x]
				grad2 := math.Sqrt(gx*gx + gy*gy)
				lap2 := (clean[y*w+x-2]+clean[y*w+x+2]+clean[(y-2)*w+x]+clean[(y+2)*w+x])*0.25 - rawLv
				if lap2 > 2.2 && grad2 > valleyThr*1.6 {
					stepScore = grad2 * 0.46
				}
				if canvas != nil {
					oL := canvas.PixOffset(x-2, y)
					oR := canvas.PixOffset(x+2, y)
					oU := canvas.PixOffset(x, y-2)
					oD := canvas.PixOffset(x, y+2)
					dr := math.Abs(float64(canvas.Pix[oR])-float64(canvas.Pix[oL])) + math.Abs(float64(canvas.Pix[oD])-float64(canvas.Pix[oU]))
					dg := math.Abs(float64(canvas.Pix[oR+1])-float64(canvas.Pix[oL+1])) + math.Abs(float64(canvas.Pix[oD+1])-float64(canvas.Pix[oU+1]))
					db := math.Abs(float64(canvas.Pix[oR+2])-float64(canvas.Pix[oL+2])) + math.Abs(float64(canvas.Pix[oD+2])-float64(canvas.Pix[oU+2]))
					maxC := math.Max(dr, math.Max(dg, db)) * 0.35
					if lap2 > 1.5 && maxC > stepScore {
						stepScore = maxC * 0.55
					}
				}
			}

			score := bestValley
			if stepScore > score {
				score = stepScore
			}
			if score >= valleyThr || rawLv < inkBlack {
				rawLine[idx] = true
				if bestValley >= valleyThr*1.65 || rawLv < inkBlack*0.8 {
					strongPeak[idx] = true
				}
			}
		}
	}

	// 3. Connected-component micro-blob filter: strips JPEG mosquito crumbs & pre-existing micro-screentone dots
	//    (< 28 px and short span < 8 px) while preserving genuine deliberate dots (beauty marks / nose dots with strongPeak
	//    in an otherwise empty neighborhood) and all real elongated strokes!
	visited := make([]bool, n)
	queue := make([]int, 0, 256)
	comp := make([]int, 0, 256)

	// Quick integral count of rawLine to detect dense pre-existing halftone neighborhoods
	intPre := make([]int, (h+1)*stride)
	for y := 0; y < h; y++ {
		rs := 0
		for x := 0; x < w; x++ {
			if rawLine[y*w+x] {
				rs++
			}
			intPre[(y+1)*stride+x+1] = intPre[y*stride+x+1] + rs
		}
	}

	for i := 0; i < n; i++ {
		if !rawLine[i] || visited[i] {
			continue
		}
		visited[i] = true
		queue = queue[:0]
		comp = comp[:0]
		queue = append(queue, i)
		minX, maxX := i%w, i%w
		minY, maxY := i/w, i/w
		hasStrong := false

		for len(queue) > 0 {
			cur := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			comp = append(comp, cur)
			if strongPeak[cur] {
				hasStrong = true
			}
			cx, cy := cur%w, cur/w
			if cx < minX {
				minX = cx
			}
			if cx > maxX {
				maxX = cx
			}
			if cy < minY {
				minY = cy
			}
			if cy > maxY {
				maxY = cy
			}
			for dy := -1; dy <= 1; dy++ {
				ny := cy + dy
				if ny < 0 || ny >= h {
					continue
				}
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := cx + dx
					if nx < 0 || nx >= w {
						continue
					}
					ni := ny*w + nx
					if rawLine[ni] && !visited[ni] {
						visited[ni] = true
						queue = append(queue, ni)
					}
				}
			}
		}

		area := len(comp)
		span := maxInt(maxX-minX+1, maxY-minY+1)
		if area < 5 {
			for _, idx := range comp {
				rawLine[idx] = false
			}
		} else if area < 44 && span < 10 {
			// Keep deliberate isolated facial dots (nose dot / beauty mark sitting alone in clean white face),
			// while wiping out clustered JPEG mosquito crumbs & pre-existing halftone grain!
			cx, cy := (minX+maxX)/2, (minY+maxY)/2
			wx0, wx1 := maxInt(0, cx-18), minInt(w-1, cx+18)
			wy0, wy1 := maxInt(0, cy-18), minInt(h-1, cy+18)
			nearCnt := intPre[(wy1+1)*stride+wx1+1] - intPre[wy0*stride+wx1+1] - intPre[(wy1+1)*stride+wx0] + intPre[wy0*stride+wx0]
			otherPixels := nearCnt - area
			keep := (otherPixels == 0 && area >= 6) || (hasStrong && otherPixels <= 8 && area >= 12)
			if !keep {
				for _, idx := range comp {
					rawLine[idx] = false
				}
			}
		}
	}

	// 4. Density-adaptive smart bolding via integral image of cleaned rawLine
	intRaw := make([]int, (h+1)*stride)
	for y := 0; y < h; y++ {
		rs := 0
		for x := 0; x < w; x++ {
			if rawLine[y*w+x] {
				rs++
			}
			intRaw[(y+1)*stride+x+1] = intRaw[y*stride+x+1] + rs
		}
	}

	boldLine := make([]bool, n)
	copy(boldLine, rawLine)

	if maxBold > 0 {
		const denRad = 6 // 13x13 neighborhood for local ink density
		for y := 0; y < h; y++ {
			row := y * w
			dy0, dy1 := maxInt(0, y-denRad), minInt(h-1, y+denRad)
			for x := 0; x < w; x++ {
				if !rawLine[row+x] {
					continue
				}
				dx0, dx1 := maxInt(0, x-denRad), minInt(w-1, x+denRad)
				dArea := (dx1 - dx0 + 1) * (dy1 - dy0 + 1)
				cnt := intRaw[(dy1+1)*stride+dx1+1] - intRaw[dy0*stride+dx1+1] - intRaw[(dy1+1)*stride+dx0] + intRaw[dy0*stride+dx0]
				density := float64(cnt) / float64(dArea)

				r := 0
				if density <= 0.16 {
					r = maxBold
				} else if density < 0.30 {
					r = minInt(1, maxBold)
				}
				if r <= 0 {
					continue
				}
				r2 := r*r + 1
				for oy := -r; oy <= r; oy++ {
					ny := y + oy
					if ny < 0 || ny >= h {
						continue
					}
					nrow := ny * w
					for ox := -r; ox <= r; ox++ {
						if ox*ox+oy*oy > r2 {
							continue
						}
						nx := x + ox
						if nx >= 0 && nx < w && !catchlight[nrow+nx] {
							boldLine[nrow+nx] = true
						}
					}
				}
			}
		}
	}

	// 1-pass anti-jaggy curve smoothing
	smoothed := make([]bool, n)
	copy(smoothed, boldLine)
	for y := 1; y < h-1; y++ {
		row := y * w
		for x := 1; x < w-1; x++ {
			idx := row + x
			if catchlight[idx] {
				smoothed[idx] = false
				continue
			}
			if !boldLine[idx] {
				nb := 0
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						if (dx != 0 || dy != 0) && boldLine[(y+dy)*w+x+dx] {
							nb++
						}
					}
				}
				if nb >= 6 {
					smoothed[idx] = true
				}
			}
		}
	}
	boldLine = smoothed

	if !useTone {
		return boldLine
	}

	// 5. 45-degree rotated manga screentone with non-line isolated tone estimation & 2px white line-breathing halo
	intBold := make([]int, (h+1)*stride)
	intToneSum := make([]float64, (h+1)*stride)
	intToneCnt := make([]int, (h+1)*stride)
	for y := 0; y < h; y++ {
		rb, rCnt := 0, 0
		rSum := 0.0
		for x := 0; x < w; x++ {
			idx := y*w + x
			if boldLine[idx] {
				rb++
			}
			if !rawLine[idx] {
				rSum += clean[idx]
				rCnt++
			}
			cur := (y+1)*stride + x + 1
			prev := y*stride + x + 1
			intBold[cur] = intBold[prev] + rb
			intToneSum[cur] = intToneSum[prev] + rSum
			intToneCnt[cur] = intToneCnt[prev] + rCnt
		}
	}

	out := make([]bool, n)
	copy(out, boldLine)

	const (
		toneWin  = 6 // 13x13 window smoothly averages over any pre-existing manga screentone
		haloRad  = 2 // 2px white breathing halo around ink lines
		invSqrt2 = 0.7071067811865475
	)
	freq := (2.0 * math.Pi) / pitch
	toneSpan := math.Max(20.0, toneCutoff-inkBlack)

	for y := 0; y < h; y++ {
		row := y * w
		hy0, hy1 := maxInt(0, y-haloRad), minInt(h-1, y+haloRad)
		ty0, ty1 := maxInt(0, y-toneWin), minInt(h-1, y+toneWin)
		for x := 0; x < w; x++ {
			idx := row + x
			if boldLine[idx] || catchlight[idx] {
				continue
			}
			hx0, hx1 := maxInt(0, x-haloRad), minInt(w-1, x+haloRad)
			nearInk := intBold[(hy1+1)*stride+hx1+1] - intBold[hy0*stride+hx1+1] - intBold[(hy1+1)*stride+hx0] + intBold[hy0*stride+hx0]
			if nearInk > 0 {
				continue
			}

			tx0, tx1 := maxInt(0, x-toneWin), minInt(w-1, x+toneWin)
			cnt := intToneCnt[(ty1+1)*stride+tx1+1] - intToneCnt[ty0*stride+tx1+1] - intToneCnt[(ty1+1)*stride+tx0] + intToneCnt[ty0*stride+tx0]
			var regionLuma float64
			if cnt > 0 {
				s := intToneSum[(ty1+1)*stride+tx1+1] - intToneSum[ty0*stride+tx1+1] - intToneSum[(ty1+1)*stride+tx0] + intToneSum[ty0*stride+tx0]
				regionLuma = s / float64(cnt)
			} else {
				regionLuma = clean[idx]
			}

			if regionLuma >= toneCutoff {
				continue
			}

			darkness := (toneCutoff - regionLuma) / toneSpan
			if darkness <= 0.05 {
				continue
			}
			// Airy manga screentone duty cycle [0.22 .. 0.54]:
			// >=0.22 guarantees >=3x3 printable thermal dot core (no 1px dust);
			// <=0.54 prevents heavy dark checkerboards so characters pop cleanly!
			duty := 0.22 + darkness*0.32
			if duty > 0.54 {
				duty = 0.54
			}

			fx, fy := float64(x), float64(y)
			u := (fx + fy) * invSqrt2
			v := (fx - fy) * invSqrt2
			spot := 0.5 - 0.25*(math.Cos(freq*u)+math.Cos(freq*v))
			if spot < duty {
				out[idx] = true
			}
		}
	}
	return out
}
