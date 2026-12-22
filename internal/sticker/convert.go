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
	MangaDetail   float64 // MangaInk ridge/edge threshold (6..28, lower = more fine lines, default 10)
	MangaInkBlack float64 // MangaInk solid ink fill cutoff (0..115, default 62)
	MangaBold     int     // MangaInk SVG-capsule pen weight level (0..3, default 2)
	MangaTone     bool    // Enable full-hierarchy 45-degree rotated manga screentone
	MangaToneCut  float64 // Screentone white highlight cutoff (140..244, default 236)
	MangaPitch    float64 // 45-degree screentone pitch in px (7..16, default 9)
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
		// Custom MangaInk v7 engine: 2D halftone descreener + calligraphic top-hat & sharp-flank chibi fill + ETF coherent ridge/monotonic color step-edge + SVG capsule pen + full-hierarchy 45° screentone.
		Fit: "contain", Trim: true, Mode: "manga",
		MangaDetail: 10.0, MangaInkBlack: 62.0, MangaBold: 2,
		MangaTone: true, MangaToneCut: 236.0, MangaPitch: 9.0,
	},
	"manga_line": {
		// Pure MangaInk v7 coherent line art + solid darks (no halftone dots).
		Fit: "contain", Trim: true, Mode: "manga",
		MangaDetail: 10.0, MangaInkBlack: 62.0, MangaBold: 2,
		MangaTone: false, MangaToneCut: 236.0, MangaPitch: 9.0,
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
	rad := int(math.Ceil(sigma * 2.6))
	if rad < 1 {
		rad = 1
	} else if rad > 22 {
		rad = 22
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

// fastBlurWide applies an O(1) 2-pass separable tent blur (box * box) for wide sigmas (>= 2.4).
func fastBlurWide(src []float64, w, h int, sigma float64) []float64 {
	r := int(math.Round(sigma * 1.22))
	if r < 1 {
		r = 1
	}
	n := w * h
	tmp := make([]float64, n)
	out := make([]float64, n)
	inv := 1.0 / float64(2*r+1)
	for pass := 0; pass < 2; pass++ {
		inp := src
		if pass == 1 {
			inp = out
		}
		for y := 0; y < h; y++ {
			row := y * w
			sum := inp[row] * float64(r+1)
			for ix := 1; ix <= r; ix++ {
				px := ix
				if px >= w {
					px = w - 1
				}
				sum += inp[row+px]
			}
			for x := 0; x < w; x++ {
				tmp[row+x] = sum * inv
				addX := x + r + 1
				if addX >= w {
					addX = w - 1
				}
				subX := x - r
				if subX < 0 {
					subX = 0
				}
				sum += inp[row+addX] - inp[row+subX]
			}
		}
		for x2 := 0; x2 < w; x2++ {
			sumY := tmp[x2] * float64(r+1)
			for iy := 1; iy <= r; iy++ {
				py := iy
				if py >= h {
					py = h - 1
				}
				sumY += tmp[py*w+x2]
			}
			for y2 := 0; y2 < h; y2++ {
				out[y2*w+x2] = sumY * inv
				addY := y2 + r + 1
				if addY >= h {
					addY = h - 1
				}
				subY := y2 - r
				if subY < 0 {
					subY = 0
				}
				sumY += tmp[addY*w+x2] - tmp[subY*w+x2]
			}
		}
	}
	return out
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func bilerpAt(buf []float64, w, h int, fx, fy float64) float64 {
	if fx < 0 {
		fx = 0
	} else if fx > float64(w-1) {
		fx = float64(w - 1)
	}
	if fy < 0 {
		fy = 0
	} else if fy > float64(h-1) {
		fy = float64(h - 1)
	}
	x0 := int(fx)
	y0 := int(fy)
	x1 := x0 + 1
	if x1 >= w {
		x1 = w - 1
	}
	y1 := y0 + 1
	if y1 >= h {
		y1 = h - 1
	}
	dx := fx - float64(x0)
	dy := fy - float64(y0)
	v00 := buf[y0*w+x0]
	v10 := buf[y0*w+x1]
	v01 := buf[y1*w+x0]
	v11 := buf[y1*w+x1]
	return (v00*(1.0-dx)+v10*dx)*(1.0-dy) + (v01*(1.0-dx)+v11*dx)*dy
}

func slidingExtrema1D(src []float64, w, h, r int, horiz, isMax bool) []float64 {
	out := make([]float64, len(src))
	length, lines := w, h
	if !horiz {
		length, lines = h, w
	}
	dq := make([]int, 0, length)
	for ln := 0; ln < lines; ln++ {
		at := func(k int) int {
			if horiz {
				return ln*w + k
			}
			return k*w + ln
		}
		dq = dq[:0]
		next := 0
		for k := 0; k < length; k++ {
			hi := k + r
			if hi > length-1 {
				hi = length - 1
			}
			for next <= hi {
				v := src[at(next)]
				if isMax {
					for len(dq) > 0 && v >= src[at(dq[len(dq)-1])] {
						dq = dq[:len(dq)-1]
					}
				} else {
					for len(dq) > 0 && v <= src[at(dq[len(dq)-1])] {
						dq = dq[:len(dq)-1]
					}
				}
				dq = append(dq, next)
				next++
			}
			for dq[0] < k-r {
				dq = dq[1:]
			}
			out[at(k)] = src[at(dq[0])]
		}
	}
	return out
}

func morphMax(src []float64, w, h, r int) []float64 {
	return slidingExtrema1D(slidingExtrema1D(src, w, h, r, true, true), w, h, r, false, true)
}

func morphMin(src []float64, w, h, r int) []float64 {
	return slidingExtrema1D(slidingExtrema1D(src, w, h, r, true, false), w, h, r, false, false)
}

func morphClose(src []float64, w, h, r int) []float64 {
	return morphMin(morphMax(src, w, h, r), w, h, r)
}

func detectContentBounds(canvas *image.RGBA, luma []float64, w, h int) (int, int, int, int) {
	if canvas == nil {
		return 0, 0, w - 1, h - 1
	}
	yTop, yBot := 0, h-1
	for y := 0; y < h; y++ {
		allWhite := true
		row := y * w
		for x := 0; x < w; x++ {
			off := canvas.PixOffset(x, y)
			if luma[row+x] < 253.5 || canvas.Pix[off] < 252 || canvas.Pix[off+1] < 252 || canvas.Pix[off+2] < 252 {
				allWhite = false
				break
			}
		}
		if !allWhite {
			yTop = y
			break
		}
	}
	for y := h - 1; y >= yTop; y-- {
		allWhite := true
		row := y * w
		for x := 0; x < w; x++ {
			off := canvas.PixOffset(x, y)
			if luma[row+x] < 253.5 || canvas.Pix[off] < 252 || canvas.Pix[off+1] < 252 || canvas.Pix[off+2] < 252 {
				allWhite = false
				break
			}
		}
		if !allWhite {
			yBot = y
			break
		}
	}
	xLeft, xRight := 0, w-1
	for x := 0; x < w; x++ {
		allWhite := true
		for y := yTop; y <= yBot; y++ {
			off := canvas.PixOffset(x, y)
			if luma[y*w+x] < 253.5 || canvas.Pix[off] < 252 || canvas.Pix[off+1] < 252 || canvas.Pix[off+2] < 252 {
				allWhite = false
				break
			}
		}
		if !allWhite {
			xLeft = x
			break
		}
	}
	for x := w - 1; x >= xLeft; x-- {
		allWhite := true
		for y := yTop; y <= yBot; y++ {
			off := canvas.PixOffset(x, y)
			if luma[y*w+x] < 253.5 || canvas.Pix[off] < 252 || canvas.Pix[off+1] < 252 || canvas.Pix[off+2] < 252 {
				allWhite = false
				break
			}
		}
		if !allWhite {
			xRight = x
			break
		}
	}
	return xLeft, yTop, xRight, yBot
}

// MangaInkMask is our custom MangaInk v7 engine tailored for 203 DPI thermal cup stickers:
//  1. 2D Isotropy-Gated Halftone Descreener: automatically melts pre-existing manga screentone dots
//     without blurring parallel hair lines or pastel illustrations.
//  2. Calligraphic Drawn-Ink Body Layer: fine black top-hat (<=8px strokes) + sharp-flank 2D hysteresis
//     for wide colored chibi strokes (up to 32px) + subpixel Gaussian contour smoothing.
//  3. Multi-Channel Opponent-Color Structure Tensor + 11-tap Curved ETF Streamline Integration:
//     extracts continuous ridges AND path-monotonic region silhouettes (white cat ears, flower petals)
//     with focus/acutance bokeh rejection and zero double-line artifacts.
//  4. Subpixel SVG-Capsule Pen Rendering: angle-invariant uniform stroke width with tapered free tips.
//  5. Ink-Fringe-Excluded Surface Tone + Full-Hierarchy [7.5%..90% -> 100%] 45° Manga Screentone.
func MangaInkMask(canvas *image.RGBA, luma []float64, w, h int, detailThr, inkBlack float64, boldLevel int, useTone bool, toneCutoff, pitch float64) []bool {
	if detailThr <= 2 {
		detailThr = 10.0
	}
	if inkBlack < 0 {
		inkBlack = 62.0
	}
	if boldLevel < 0 {
		boldLevel = 0
	} else if boldLevel > 3 {
		boldLevel = 3
	}
	if toneCutoff <= 60 || toneCutoff > 248 {
		toneCutoff = 236.0
	}
	if pitch < 6 {
		pitch = 9.0
	}

	n := w * h
	ax0, ay0, ax1, ay1 := detectContentBounds(canvas, luma, w, h)
	hasTopPad := ay0 > 8
	hasBotPad := ay1 < h-9
	hasLeftPad := ax0 > 8
	hasRightPad := ax1 < w-9

	// 1. Perceptual Opponent Channels (L, Ca, Cb) + Color-Rich Ink Luminance + Lit Anime Skin Guard
	ca := make([]float64, n)
	cb := make([]float64, n)
	lInk := make([]float64, n)
	skinMask := make([]float64, n)
	if canvas != nil {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				off := canvas.PixOffset(x, y)
				r := float64(canvas.Pix[off])
				g := float64(canvas.Pix[off+1])
				b := float64(canvas.Pix[off+2])
				idx := y*w + x
				ca[idx] = 0.5 * (r - g)
				cb[idx] = 0.25 * (r + g - 2.0*b)

				minC := r
				if g < minC {
					minC = g
				}
				if b < minC {
					minC = b
				}
				lInk[idx] = 0.68*luma[idx] + 0.32*minC

				if luma[idx] >= 202.0 && r >= 220.0 && g >= 188.0 && b >= 180.0 && r >= g-2.0 && (r-g) <= 34.0 && (b-r) <= 8.0 && (r-b) <= 50.0 {
					skinMask[idx] = 1.0
				}
			}
		}
	} else {
		copy(lInk, luma)
	}
	skinSmooth := fastBlurWide(skinMask, w, h, 3.0)

	isPadSeam := func(x, y int) bool {
		idx := y*w + x
		if luma[idx] < 88.0 && (math.Abs(ca[idx])+math.Abs(cb[idx])) < 7.0 {
			return false
		}
		if hasTopPad && y >= ay0-5 && y <= ay0+5 {
			return true
		}
		if hasBotPad && y >= ay1-5 && y <= ay1+5 {
			return true
		}
		if hasLeftPad && x >= ax0-5 && x <= ax0+5 {
			return true
		}
		if hasRightPad && x >= ax1-5 && x <= ax1+5 {
			return true
		}
		return false
	}

	lToneFine := gaussianBlurSep(luma, w, h, 1.0)
	lMid := gaussianBlurSep(luma, w, h, 1.8)
	lDesc := fastBlurWide(luma, w, h, 3.0)
	lAmb := fastBlurWide(luma, w, h, 7.5)
	inkFine := gaussianBlurSep(lInk, w, h, 1.0)
	inkDesc := fastBlurWide(lInk, w, h, 3.0)
	cas := gaussianBlurSep(ca, w, h, 1.15)
	cbs := gaussianBlurSep(cb, w, h, 1.15)

	// 2. Precision 2D Screentone Detector (Texture Density × Mid-Gray Gate × 2D Isotropy Gate)
	tex := make([]float64, n)
	lJxx := make([]float64, n)
	lJyy := make([]float64, n)
	lJxy := make([]float64, n)
	for y := 1; y < h-1; y++ {
		row := y * w
		for x := 1; x < w-1; x++ {
			i := row + x
			if math.Abs(luma[i]-lMid[i]) > 4.0 {
				tex[i] = 1.0
			}
			dx := 0.5 * (lToneFine[i+1] - lToneFine[i-1])
			dy := 0.5 * (lToneFine[i+w] - lToneFine[i-w])
			lJxx[i], lJyy[i], lJxy[i] = dx*dx, dy*dy, dx*dy
		}
	}
	texFrac := fastBlurWide(tex, w, h, 5.0)
	isoJxx := fastBlurWide(lJxx, w, h, 4.2)
	isoJyy := fastBlurWide(lJyy, w, h, 4.2)
	isoJxy := fastBlurWide(lJxy, w, h, 4.2)

	htRaw := make([]float64, n)
	for i := 0; i < n; i++ {
		df := isoJxx[i] - isoJyy[i]
		cohL := math.Sqrt(df*df+4.0*isoJxy[i]*isoJxy[i]) / (isoJxx[i] + isoJyy[i] + 1.0)
		isoGate := clampFloat((0.44-cohL)/0.16, 0.0, 1.0)
		grayGate := clampFloat((242.0-lDesc[i])/14.0, 0.0, 1.0) * clampFloat((lDesc[i]-82.0)/22.0, 0.0, 1.0)
		htRaw[i] = clampFloat((texFrac[i]-0.40)/0.18, 0.0, 1.0) * grayGate * isoGate
	}
	htW := fastBlurWide(htRaw, w, h, 3.0)

	ls := make([]float64, n)
	lsTone := make([]float64, n)
	for i := 0; i < n; i++ {
		wgt := clampFloat(htW[i]*1.35, 0.0, 1.0)
		ls[i] = inkFine[i]*(1.0-wgt) + inkDesc[i]*wgt
		lsTone[i] = lToneFine[i]*(1.0-wgt) + lDesc[i]*wgt
	}

	// 3. Multi-Channel DiZenzo Structure Tensor (sigma=1.95 agile + sigma=5.5 macro)
	jxx := make([]float64, n)
	jxy := make([]float64, n)
	jyy := make([]float64, n)
	gradFine := make([]float64, n)
	for y := 1; y < h-1; y++ {
		row := y * w
		for x := 1; x < w-1; x++ {
			i := row + x
			lx := 0.5 * (ls[i+1] - ls[i-1])
			ly := 0.5 * (ls[i+w] - ls[i-w])
			ax := 0.5 * (cas[i+1] - cas[i-1])
			ay := 0.5 * (cas[i+w] - cas[i-w])
			bx := 0.5 * (cbs[i+1] - cbs[i-1])
			by := 0.5 * (cbs[i+w] - cbs[i-w])
			gradFine[i] = math.Sqrt(lx*lx + ly*ly)
			jxx[i] = lx*lx + 2.4*(ax*ax+bx*bx)
			jxy[i] = lx*ly + 2.4*(ax*ay+bx*by)
			jyy[i] = ly*ly + 2.4*(ay*ay+by*by)
		}
	}
	sxx := gaussianBlurSep(jxx, w, h, 1.95)
	sxy := gaussianBlurSep(jxy, w, h, 1.95)
	syy := gaussianBlurSep(jyy, w, h, 1.95)

	mxx := fastBlurWide(jxx, w, h, 5.5)
	mxy := fastBlurWide(jxy, w, h, 5.5)
	myy := fastBlurWide(jyy, w, h, 5.5)

	cohFine := make([]float32, n)
	macroCoh := make([]float32, n)
	nxArr := make([]float32, n)
	nyArr := make([]float32, n)

	for i := 0; i < n; i++ {
		tr := sxx[i] + syy[i]
		df := sxx[i] - syy[i]
		disc := math.Sqrt(df*df + 4.0*sxy[i]*sxy[i])
		cohFine[i] = float32(disc / (tr + 12.0))

		mtr := mxx[i] + myy[i]
		mdf := mxx[i] - myy[i]
		mdisc := math.Sqrt(mdf*mdf + 4.0*mxy[i]*mxy[i])
		macroCoh[i] = float32(mdisc / (mtr + 12.0))

		useDf, useSxy, useDisc := df, sxy[i], disc
		if htW[i] > 0.30 {
			useDf, useSxy, useDisc = mdf, mxy[i], mdisc
		}
		vx := useDf + useDisc
		vy := 2.0 * useSxy
		if math.Abs(vx)+math.Abs(vy) < 1e-6 {
			vx = 2.0 * useSxy
			vy = -useDf + useDisc
		}
		mag := math.Sqrt(vx*vx + vy*vy)
		if mag > 1e-8 {
			nxArr[i] = float32(vx / mag)
			nyArr[i] = float32(vy / mag)
		} else {
			nxArr[i] = 1
			nyArr[i] = 0
		}
	}

	// 3b. Bright-on-Dark Embroidery & Eye Catchlight Guard (preserves gold embroidery on dark navy dresses & pupil sparkles)
	catchlight := make([]bool, n)
	for y := 3; y < h-3; y++ {
		row := y * w
		for x := 3; x < w-3; x++ {
			i := row + x
			lv := lToneFine[i]
			if luma[i] >= 180.0 {
				minNb := 255.0
				for dy := -2; dy <= 2; dy += 2 {
					for dx := -2; dx <= 2; dx += 2 {
						if v := lsTone[(y+dy)*w+x+dx]; v < minNb {
							minNb = v
						}
					}
				}
				if minNb < inkBlack+24.0 && (luma[i]-minNb) > 52.0 {
					catchlight[i] = true
					continue
				}
			}
			if lAmb[i] < 118.0 && lv > lAmb[i]+24.0 && lv > 76.0 {
				fx, fy := float64(x), float64(y)
				nx, ny := float64(nxArr[i]), float64(nyArr[i])
				vp := bilerpAt(lToneFine, w, h, fx+2.4*nx, fy+2.4*ny)
				vm := bilerpAt(lToneFine, w, h, fx-2.4*nx, fy-2.4*ny)
				if lv-math.Max(vp, vm) > 10.0 || (lv-lAmb[i] > 36.0 && lv > 96.0) {
					catchlight[i] = true
				}
			}
		}
	}

	// 4. Calligraphic Drawn-Ink Body Layer (Deep Ink + Fine Top-Hat + Sharp-Flank Wide Chibi Hysteresis)
	cSmall := morphClose(ls, w, h, 4)
	cLarge := morphClose(ls, w, h, 16)
	gNear4 := morphMax(gradFine, w, h, 4)

	solidBody := make([]bool, n)
	strokeInk := make([]bool, n)
	chibiSeed := make([]int, 0, 2048)

	for y := 4; y < h-4; y++ {
		row := y * w
		for x := 4; x < w-4; x++ {
			i := row + x
			if isPadSeam(x, y) || catchlight[i] {
				continue
			}

			rv := ls[i]
			rt := lsTone[i]
			hw := htW[i]

			chroma := math.Abs(cas[i]) + math.Abs(cbs[i])
			effInk := inkBlack
			if chroma > 10.0 && lAmb[i] < 105.0 {
				effInk = inkBlack * 0.66
			}
			if rt < effInk && hw < 0.25 {
				sharpDark := rt < effInk*0.62 || (lAmb[i]-rt) > 15.0 || cohFine[i] > 0.52
				if sharpDark {
					solidBody[i] = true
					if (lAmb[i] - rt) > 18.0 {
						strokeInk[i] = true
					}
					continue
				}
			}

			topS := cSmall[i] - rv
			if hw < 0.20 && rv < 145.0 && topS >= detailThr*2.6 && gNear4[i] >= topS*0.25 {
				solidBody[i] = true
				strokeInk[i] = true
				continue
			}

			topL := cLarge[i] - rv
			if hw < 0.15 && rt < 116.0 && topL >= 46.0 && gNear4[i] >= 12.5 {
				solidBody[i] = true
				strokeInk[i] = true
				chibiSeed = append(chibiSeed, i)
			}
		}
	}

	for len(chibiSeed) > 0 {
		cur := chibiSeed[len(chibiSeed)-1]
		chibiSeed = chibiSeed[:len(chibiSeed)-1]
		cx, cy := cur%w, cur/w
		for dy := -1; dy <= 1; dy++ {
			ny := cy + dy
			if ny < 4 || ny >= h-4 {
				continue
			}
			for dx := -1; dx <= 1; dx++ {
				nx := cx + dx
				if nx < 4 || nx >= w-4 {
					continue
				}
				ni := ny*w + nx
				if !solidBody[ni] && !catchlight[ni] && htW[ni] < 0.18 && lsTone[ni] < 120.0 && (cLarge[ni]-ls[ni]) >= 34.0 {
					solidBody[ni] = true
					strokeInk[ni] = true
					chibiSeed = append(chibiSeed, ni)
				}
			}
		}
	}

	visS := make([]bool, n)
	qTmp := make([]int, 0, 256)
	cTmp := make([]int, 0, 256)
	for i := 0; i < n; i++ {
		if !solidBody[i] || visS[i] {
			continue
		}
		visS[i] = true
		qTmp = append(qTmp[:0], i)
		cTmp = cTmp[:0]
		for len(qTmp) > 0 {
			cur := qTmp[len(qTmp)-1]
			qTmp = qTmp[:len(qTmp)-1]
			cTmp = append(cTmp, cur)
			cx, cy := cur%w, cur/w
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
					if solidBody[ni] && !visS[ni] {
						visS[ni] = true
						qTmp = append(qTmp, ni)
					}
				}
			}
		}
		if len(cTmp) < 16 {
			for _, idx := range cTmp {
				solidBody[idx] = false
				strokeInk[idx] = false
			}
		}
	}

	bodyF := make([]float64, n)
	for i, b := range solidBody {
		if b {
			bodyF[i] = 1.0
		}
	}
	bodyBlur := gaussianBlurSep(bodyF, w, h, 0.95)
	for i := 0; i < n; i++ {
		solidBody[i] = !catchlight[i] && bodyBlur[i] >= 0.45
	}

	deepSolid := make([]bool, n)
	for y := 2; y < h-2; y++ {
		row := y * w
		for x := 2; x < w-2; x++ {
			if !solidBody[row+x] {
				continue
			}
			allS := true
			for dy := -2; dy <= 2 && allS; dy++ {
				for dx := -2; dx <= 2; dx++ {
					if !solidBody[(y+dy)*w+x+dx] {
						allS = false
						break
					}
				}
			}
			deepSolid[row+x] = allS
		}
	}

	// 5. Coherent Directional Ridge (FDoG) + Path-Monotonic Perceptual Step-Edge Score
	rawRidge := make([]float64, n)
	rawStep := make([]float64, n)

	for y := 11; y < h-11; y++ {
		row := y * w
		for x := 11; x < w-11; x++ {
			i := row + x
			if catchlight[i] || isPadSeam(x, y) || deepSolid[i] {
				continue
			}
			fx, fy := float64(x), float64(y)
			nx, ny := float64(nxArr[i]), float64(nyArr[i])
			cf := float64(cohFine[i])
			mc := float64(macroCoh[i])
			hw := htW[i]

			effCoh := cf*(1.0-hw) + math.Min(cf, mc*1.05)*hw

			c0 := ls[i]
			p1 := bilerpAt(ls, w, h, fx+1.6*nx, fy+1.6*ny)
			m1 := bilerpAt(ls, w, h, fx-1.6*nx, fy-1.6*ny)
			p2 := bilerpAt(ls, w, h, fx+3.0*nx, fy+3.0*ny)
			m2 := bilerpAt(ls, w, h, fx-3.0*nx, fy-3.0*ny)
			p3 := bilerpAt(ls, w, h, fx+4.6*nx, fy+4.6*ny)
			m3 := bilerpAt(ls, w, h, fx-4.6*nx, fy-4.6*ny)

			surr := 0.22*(p1+m1) + 0.18*(p2+m2) + 0.10*(p3+m3)
			dog := surr - c0
			sideP := math.Max(p1, math.Max(p2, p3))
			sideM := math.Max(m1, math.Max(m2, m3))
			symNarrow := math.Min(sideP, sideM) - c0

			if dog > 0.8 && symNarrow > 1.2 {
				pWide := bilerpAt(ls, w, h, fx+10.5*nx, fy+10.5*ny)
				mWide := bilerpAt(ls, w, h, fx-10.5*nx, fy-10.5*ny)
				symWide := math.Min(math.Max(sideP, pWide), math.Max(sideM, mWide)) - c0
				ridgeFocus := clampFloat((symNarrow/(symWide+3.5)-0.36)/0.22, 0.0, 1.0)

				cohBoost := clampFloat((effCoh-0.25)/0.32, 0.0, 1.0)
				if hw > 0.25 && mc < 0.42 {
					cohBoost = 0
				}

				tx, ty := -ny, nx
				q1 := bilerpAt(ls, w, h, fx+2.8*tx, fy+2.8*ty)
				q2 := bilerpAt(ls, w, h, fx-2.8*tx, fy-2.8*ty)
				isoDot := math.Min(q1, q2) - c0
				if isoDot > detailThr*1.25 && symNarrow > detailThr*1.25 && lAmb[i] > 190 && hw < 0.08 {
					cohBoost = 1.0
					ridgeFocus = 1.0
				}

				rawRidge[i] = math.Sqrt(dog*symNarrow) * ridgeFocus * cohBoost * (1.0 - 0.35*hw)
			}

			if effCoh > 0.32 && hw < 0.22 && !solidBody[i] {
				var sL, sA, sB [7]float64
				hasSolidNear := false
				for k := -3; k <= 3; k++ {
					offD := float64(k) * 1.6
					sx, sy := fx+offD*nx, fy+offD*ny
					sL[k+3] = bilerpAt(ls, w, h, sx, sy)
					sA[k+3] = bilerpAt(cas, w, h, sx, sy)
					sB[k+3] = bilerpAt(cbs, w, h, sx, sy)
					ix, iy := int(math.Round(sx)), int(math.Round(sy))
					if ix >= 0 && ix < w && iy >= 0 && iy < h {
						ni := iy*w + ix
						if solidBody[ni] || (cSmall[ni]-ls[ni]) > detailThr*1.35 {
							hasSolidNear = true
						}
					}
				}
				for _, fd := range [2]float64{-6.5, 6.5} {
					ix, iy := int(math.Round(fx+fd*nx)), int(math.Round(fy+fd*ny))
					if ix >= 0 && ix < w && iy >= 0 && iy < h && solidBody[iy*w+ix] {
						if sL[3] > 235 || math.Max(sL[2], sL[4]) > 240 {
							hasSolidNear = true
						}
					}
				}
				if hasSolidNear {
					continue
				}

				dlF, daF, dbF := sL[4]-sL[2], sA[4]-sA[2], sB[4]-sB[2]
				gFine := math.Sqrt(dlF*dlF + 2.8*(daF*daF+dbF*dbF))

				dlM, daM, dbM := sL[6]-sL[0], sA[6]-sA[0], sB[6]-sB[0]
				gMid := math.Sqrt(dlM*dlM + 2.8*(daM*daM+dbM*dbM))

				dlB := bilerpAt(ls, w, h, fx+9.5*nx, fy+9.5*ny) - bilerpAt(ls, w, h, fx-9.5*nx, fy-9.5*ny)
				daB := bilerpAt(cas, w, h, fx+9.5*nx, fy+9.5*ny) - bilerpAt(cas, w, h, fx-9.5*nx, fy-9.5*ny)
				dbB := bilerpAt(cbs, w, h, fx+9.5*nx, fy+9.5*ny) - bilerpAt(cbs, w, h, fx-9.5*nx, fy-9.5*ny)
				gBokeh := math.Sqrt(dlB*dlB + 2.8*(daB*daB+dbB*dbB))

				totalVar := 0.0
				for k := 1; k <= 6; k++ {
					ddL := sL[k] - sL[k-1]
					ddA := sA[k] - sA[k-1]
					ddB := sB[k] - sB[k-1]
					totalVar += math.Sqrt(ddL*ddL + 2.8*(ddA*ddA+ddB*ddB))
				}
				monotonic := gMid / (totalVar + 1.8)
				monoW := clampFloat((monotonic-0.70)/0.16, 0.0, 1.0)
				if monoW <= 0 {
					continue
				}

				gRef := math.Max(gMid, gBokeh*0.88)
				sharpRatio := gFine / (gRef + 3.8)
				focusW := clampFloat((sharpRatio-0.38)/0.20, 0.0, 1.0)
				cohW := clampFloat((effCoh-0.32)/0.26, 0.0, 1.0)

				if focusW > 0 && cohW > 0 {
					rawStep[i] = gFine * 0.52 * monoW * focusW * cohW
				}
			}
		}
	}

	// 6. Edge Tangent Flow (ETF) Streamline Integration (±5px curved walk, skipping empty space)
	rawAny := make([]float64, n)
	for i := 0; i < n; i++ {
		rawAny[i] = rawRidge[i] + rawStep[i]
	}
	nearActive := morphMax(rawAny, w, h, 5)

	flowRidge := make([]float64, n)
	flowStep := make([]float64, n)
	tWeights := [6]float64{1.0, 0.92, 0.76, 0.56, 0.36, 0.20}

	for y := 8; y < h-8; y++ {
		row := y * w
		for x := 8; x < w-8; x++ {
			i := row + x
			if nearActive[i] <= 0.2 || isPadSeam(x, y) || deepSolid[i] {
				continue
			}
			accR := rawRidge[i] * tWeights[0]
			accS := rawStep[i] * tWeights[0]
			wSum := tWeights[0]

			for dir := -1.0; dir <= 1.0; dir += 2.0 {
				cx, cy := float64(x), float64(y)
				ptx, pty := float64(-nyArr[i])*dir, float64(nxArr[i])*dir
				for step := 1; step <= 5; step++ {
					cx += ptx
					cy += pty
					ix, iy := int(math.Round(cx)), int(math.Round(cy))
					if ix < 3 || ix >= w-3 || iy < 3 || iy >= h-3 {
						break
					}
					wt := tWeights[step]
					accR += bilerpAt(rawRidge, w, h, cx, cy) * wt
					accS += bilerpAt(rawStep, w, h, cx, cy) * wt
					wSum += wt

					ni := iy*w + ix
					ntx, nty := float64(-nyArr[ni]), float64(nxArr[ni])
					if ntx*ptx+nty*pty < 0 {
						ntx, nty = -ntx, -nty
					}
					ptx, pty = ntx, nty
				}
			}
			flowRidge[i] = accR / wSum
			flowStep[i] = accS / wSum
		}
	}

	combScore := make([]float64, n)
	for y := 8; y < h-8; y++ {
		row := y * w
		for x := 8; x < w-8; x++ {
			i := row + x
			if nearActive[i] <= 0.2 {
				continue
			}
			fx, fy := float64(x), float64(y)
			nx, ny := float64(nxArr[i]), float64(nyArr[i])

			r0 := flowRidge[i]
			rNear := r0
			for _, d := range [3]float64{1.6, 3.2, 4.8} {
				rp := bilerpAt(flowRidge, w, h, fx+d*nx, fy+d*ny)
				rm := bilerpAt(flowRidge, w, h, fx-d*nx, fy-d*ny)
				if rp > rNear {
					rNear = rp
				}
				if rm > rNear {
					rNear = rm
				}
			}
			s0 := flowStep[i]
			if rNear > detailThr*0.42 {
				s0 = 0
			}
			if s0 > r0 {
				combScore[i] = s0
			} else {
				combScore[i] = r0
			}
		}
	}

	// 7. 1D Subpixel Non-Maximum Suppression + Hysteresis + 14px Tangent Gap Bridging
	skelPeak := make([]float64, n)
	tLow := detailThr * 0.34
	for y := 8; y < h-8; y++ {
		row := y * w
		for x := 8; x < w-8; x++ {
			i := row + x
			v := combScore[i]
			if v < tLow || catchlight[i] || deepSolid[i] {
				continue
			}
			fx, fy := float64(x), float64(y)
			nx, ny := float64(nxArr[i]), float64(nyArr[i])
			vp1 := bilerpAt(combScore, w, h, fx+1.2*nx, fy+1.2*ny)
			vm1 := bilerpAt(combScore, w, h, fx-1.2*nx, fy-1.2*ny)
			vp2 := bilerpAt(combScore, w, h, fx+2.3*nx, fy+2.3*ny)
			vm2 := bilerpAt(combScore, w, h, fx-2.3*nx, fy-2.3*ny)
			if v >= vp1 && v >= vm1 && v >= vp2*0.97 && v >= vm2*0.97 {
				skelPeak[i] = v
			}
		}
	}

	skel := make([]bool, n)
	queue := make([]int, 0, 4096)
	for i := 0; i < n; i++ {
		if skelPeak[i] >= detailThr*(1.0+0.35*htW[i]) {
			skel[i] = true
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		cx, cy := cur%w, cur/w
		for dy := -1; dy <= 1; dy++ {
			ny := cy + dy
			if ny < 1 || ny >= h-1 {
				continue
			}
			for dx := -1; dx <= 1; dx++ {
				if dx == 0 && dy == 0 {
					continue
				}
				nx := cx + dx
				if nx < 1 || nx >= w-1 {
					continue
				}
				ni := ny*w + nx
				if !skel[ni] && skelPeak[ni] >= tLow*(1.0+0.5*htW[ni]) {
					skel[ni] = true
					queue = append(queue, ni)
				}
			}
		}
	}

	var endpoints []int
	for y := 8; y < h-8; y++ {
		row := y * w
		for x := 8; x < w-8; x++ {
			i := row + x
			if !skel[i] {
				continue
			}
			nb := 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if (dx != 0 || dy != 0) && (skel[(y+dy)*w+x+dx] || solidBody[(y+dy)*w+x+dx]) {
						nb++
					}
				}
			}
			if nb == 1 {
				endpoints = append(endpoints, i)
			}
		}
	}
	for _, ep := range endpoints {
		ex, ey := ep%w, ep/w
		prevX, prevY := ex, ey
		curX, curY := ex, ey
		for step := 0; step < 3; step++ {
			found := false
			for dy := -1; dy <= 1 && !found; dy++ {
				for dx := -1; dx <= 1 && !found; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx2, ny2 := curX+dx, curY+dy
					if nx2 == prevX && ny2 == prevY {
						continue
					}
					if skel[ny2*w+nx2] || solidBody[ny2*w+nx2] {
						prevX, prevY = curX, curY
						curX, curY = nx2, ny2
						found = true
					}
				}
			}
			if !found {
				break
			}
		}
		tx, ty := float64(ex-curX), float64(ey-curY)
		tlen := math.Sqrt(tx*tx + ty*ty)
		if tlen > 0.5 {
			tx /= tlen
			ty /= tlen
		} else {
			tx, ty = float64(-nyArr[ep]), float64(nxArr[ep])
		}

		bestDist := 9999
		bestIdx := -1
		for dy := -14; dy <= 14; dy++ {
			ty2 := ey + dy
			if ty2 < 4 || ty2 >= h-4 {
				continue
			}
			for dx := -14; dx <= 14; dx++ {
				d2 := dx*dx + dy*dy
				if d2 < 4 || d2 > 196 {
					continue
				}
				tx2 := ex + dx
				if tx2 < 4 || tx2 >= w-4 {
					continue
				}
				dist := math.Sqrt(float64(d2))
				cosA := (float64(dx)*tx + float64(dy)*ty) / dist
				minCos := 0.75
				if dist > 8.0 {
					minCos = 0.86
				}
				if cosA < minCos {
					continue
				}
				ni := ty2*w + tx2
				if skel[ni] || solidBody[ni] {
					if dist > 7.0 && skel[ni] {
						ttx, tty := float64(-nyArr[ni]), float64(nxArr[ni])
						if math.Abs((float64(dx)*ttx+float64(dy)*tty)/dist) < 0.75 {
							continue
						}
					}
					if d2 < bestDist {
						bestDist = d2
						bestIdx = ni
					}
				}
			}
		}
		if bestIdx >= 0 {
			bx, by := bestIdx%w, bestIdx/w
			steps := maxInt(int(math.Abs(float64(bx-ex))), int(math.Abs(float64(by-ey))))
			for s := 1; s < steps; s++ {
				mx := ex + int(math.Round(float64((bx-ex)*s)/float64(steps)))
				my := ey + int(math.Round(float64((by-ey)*s)/float64(steps)))
				mi := my*w + mx
				if !catchlight[mi] && !isPadSeam(mx, my) {
					skel[mi] = true
					if skelPeak[mi] < detailThr*0.85 {
						skelPeak[mi] = detailThr * 0.85
					}
				}
			}
		}
	}

	// 8. Prune tiny isolated chaff twigs (< 18px) unless touching solidBody or deliberate strong facial dot
	visited := make([]bool, n)
	comp := make([]int, 0, 256)
	for i := 0; i < n; i++ {
		if !skel[i] || visited[i] {
			continue
		}
		visited[i] = true
		queue = append(queue[:0], i)
		comp = comp[:0]
		touchesSolid := false
		maxP := 0.0
		minX, maxX := i%w, i%w
		minY, maxY := i/w, i/w

		for len(queue) > 0 {
			cur := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			comp = append(comp, cur)
			if skelPeak[cur] > maxP {
				maxP = skelPeak[cur]
			}
			cx, cy := cur%w, cur/w
			minX, maxX = minInt(minX, cx), maxInt(maxX, cx)
			minY, maxY = minInt(minY, cy), maxInt(maxY, cy)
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
					if solidBody[ni] {
						touchesSolid = true
					}
					if skel[ni] && !visited[ni] {
						visited[ni] = true
						queue = append(queue, ni)
					}
				}
			}
		}
		span := maxInt(maxX-minX+1, maxY-minY+1)
		cxMid, cyMid := (minX+maxX)/2, (minY+maxY)/2
		midIdx := cyMid*w + cxMid
		if !touchesSolid && len(comp) < 16 && span < 14 {
			isCleanDot := maxP >= detailThr*1.45 && lAmb[midIdx] > 195 && ls[midIdx] < 185 && htW[midIdx] < 0.08
			if !isCleanDot {
				for _, idx := range comp {
					skel[idx] = false
				}
			}
		} else if !touchesSolid && skinSmooth[midIdx] > 0.65 && span <= 15 && len(comp) <= 40 && lsTone[midIdx] > 165.0 {
			for _, idx := range comp {
				skel[idx] = false
			}
		}
	}

	// 9. Smooth Density-Adaptive Subpixel SVG-Capsule Stroke Rendering
	skelF := make([]float64, n)
	for i := 0; i < n; i++ {
		if skel[i] {
			skelF[i] = 1.0
		}
	}
	skelDen := fastBlurWide(skelF, w, h, 6.5)
	tipDist := make([]uint8, n)
	for i := range tipDist {
		tipDist[i] = 10
	}
	epQ := make([]int, 0, 512)
	for y := 1; y < h-1; y++ {
		row := y * w
		for x := 1; x < w-1; x++ {
			i := row + x
			if !skel[i] {
				continue
			}
			nb := 0
			hasSolid := false
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					ni := (y+dy)*w + x + dx
					if skel[ni] {
						nb++
					}
					if solidBody[ni] {
						hasSolid = true
					}
				}
			}
			if nb <= 1 && !hasSolid {
				tipDist[i] = 0
				epQ = append(epQ, i)
			}
		}
	}
	for head := 0; head < len(epQ); head++ {
		cur := epQ[head]
		d := tipDist[cur]
		if d >= 3 {
			continue
		}
		cx, cy := cur%w, cur/w
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				ni := (cy+dy)*w + cx + dx
				if skel[ni] && tipDist[ni] > d+1 {
					tipDist[ni] = d + 1
					epQ = append(epQ, ni)
				}
			}
		}
	}

	smoothPeak := make([]float64, n)
	for y := 1; y < h-1; y++ {
		row := y * w
		for x := 1; x < w-1; x++ {
			i := row + x
			if !skel[i] {
				continue
			}
			sumP := skelPeak[i] * 2.0
			cntP := 2.0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if (dx != 0 || dy != 0) && skel[(y+dy)*w+x+dx] {
						sumP += skelPeak[(y+dy)*w+x+dx]
						cntP += 1.0
					}
				}
			}
			smoothPeak[i] = sumP / cntP
		}
	}

	baseR := 1.68
	strongR := 1.98
	switch boldLevel {
	case 0:
		baseR, strongR = 1.05, 1.25
	case 1:
		baseR, strongR = 1.35, 1.60
	case 2:
		baseR, strongR = 1.68, 1.98
	default:
		baseR, strongR = 2.05, 2.40
	}
	minThermalR := baseR * 0.84

	inkField := make([]float32, n)
	stampDisk := func(cx, cy, rad float64) {
		x0 := maxInt(0, int(math.Floor(cx-rad-0.6)))
		x1 := minInt(w-1, int(math.Ceil(cx+rad+0.6)))
		y0 := maxInt(0, int(math.Floor(cy-rad-0.6)))
		y1 := minInt(h-1, int(math.Ceil(cy+rad+0.6)))
		for py := y0; py <= y1; py++ {
			dy := float64(py) - cy
			row := py * w
			for px := x0; px <= x1; px++ {
				dx := float64(px) - cx
				cov := float32(rad + 0.5 - math.Sqrt(dx*dx+dy*dy))
				if cov > inkField[row+px] {
					inkField[row+px] = cov
				}
			}
		}
	}

	for y := 1; y < h-1; y++ {
		row := y * w
		for x := 1; x < w-1; x++ {
			i := row + x
			if !skel[i] {
				continue
			}
			t := clampFloat((smoothPeak[i]-detailThr)/(detailThr*2.2), 0.0, 1.0)
			rad := baseR + t*(strongR-baseR)
			denSlim := clampFloat((skelDen[i]-0.06)/0.14, 0.0, 1.0)
			rad *= 1.0 - 0.12*denSlim
			if tipDist[i] < 3 {
				rad *= 0.84 + 0.055*float64(tipDist[i])
			}
			if rad < minThermalR {
				rad = minThermalR
			}
			fx, fy := float64(x), float64(y)
			stampDisk(fx, fy, rad)
			for _, d := range [4][2]int{{1, 1}, {-1, 1}, {1, 0}, {0, 1}} {
				nx2, ny2 := x+d[0], y+d[1]
				if skel[ny2*w+nx2] {
					stampDisk(fx+0.5*float64(d[0]), fy+0.5*float64(d[1]), rad)
				}
			}
		}
	}

	inkOut := make([]bool, n)
	haloMask := make([]bool, n)
	for i := 0; i < n; i++ {
		if catchlight[i] {
			continue
		}
		if solidBody[i] {
			inkOut[i] = true
			if strokeInk[i] {
				haloMask[i] = true
			}
		}
		if inkField[i] >= 0.5 {
			inkOut[i] = true
			haloMask[i] = true
		}
	}

	if !useTone {
		return inkOut
	}

	// 10. Ink-Excluded Surface Tone Estimation + Full-Hierarchy 45° Manga Screentone
	out := make([]bool, n)
	copy(out, inkOut)

	inkFringe := make([]bool, n)
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			if !inkOut[row+x] {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				for dx := -2; dx <= 2; dx++ {
					nx := x + dx
					if nx >= 0 && nx < w {
						inkFringe[ny*w+nx] = true
					}
				}
			}
		}
	}

	stride := w + 1
	intHalo := make([]int, (h+1)*stride)
	intTSum := make([]float64, (h+1)*stride)
	intTCnt := make([]int, (h+1)*stride)

	for y := 0; y < h; y++ {
		rh, rc := 0, 0
		rs := 0.0
		for x := 0; x < w; x++ {
			idx := y*w + x
			if haloMask[idx] {
				rh++
			}
			if !inkFringe[idx] {
				rs += lsTone[idx]
				rc++
			}
			cur := (y+1)*stride + x + 1
			prev := y*stride + x + 1
			intHalo[cur] = intHalo[prev] + rh
			intTSum[cur] = intTSum[prev] + rs
			intTCnt[cur] = intTCnt[prev] + rc
		}
	}

	const invSqrt2 = 0.7071067811865475
	freq := (2.0 * math.Pi) / pitch
	toneLow := inkBlack * 0.65
	toneSpan := math.Max(30.0, toneCutoff-toneLow)

	for y := 0; y < h; y++ {
		row := y * w
		hy0, hy1 := maxInt(0, y-1), minInt(h-1, y+1)
		ty0, ty1 := maxInt(0, y-5), minInt(h-1, y+5)
		for x := 0; x < w; x++ {
			idx := row + x
			if inkOut[idx] || catchlight[idx] {
				continue
			}
			if skinSmooth[idx] > 0.45 && lsTone[idx] >= 202.0 {
				continue
			}

			tx0, tx1 := maxInt(0, x-5), minInt(w-1, x+5)
			cnt := intTCnt[(ty1+1)*stride+tx1+1] - intTCnt[ty0*stride+tx1+1] - intTCnt[(ty1+1)*stride+tx0] + intTCnt[ty0*stride+tx0]
			var surfL float64
			if cnt > 0 {
				s := intTSum[(ty1+1)*stride+tx1+1] - intTSum[ty0*stride+tx1+1] - intTSum[(ty1+1)*stride+tx0] + intTSum[ty0*stride+tx0]
				surfL = s / float64(cnt)
			} else {
				surfL = lsTone[idx]
			}

			if surfL > 125.0 {
				hx0, hx1 := maxInt(0, x-1), minInt(w-1, x+1)
				nearHalo := intHalo[(hy1+1)*stride+hx1+1] - intHalo[hy0*stride+hx1+1] - intHalo[(hy1+1)*stride+hx0] + intHalo[hy0*stride+hx0]
				if nearHalo > 0 {
					continue
				}
			}

			chroma := math.Abs(cas[idx]) + math.Abs(cbs[idx])
			effCutoff := toneCutoff
			if chroma < 3.8 && htW[idx] < 0.15 {
				effCutoff = math.Min(toneCutoff, 224.0)
			}
			if surfL >= effCutoff {
				continue
			}

			t := clampFloat((effCutoff-surfL)/toneSpan, 0.0, 1.0)
			tCurve := math.Pow(t, 1.32)
			if tCurve < 0.045 {
				continue
			}

			duty := 0.145 + tCurve*0.72
			if surfL < 38.0 {
				out[idx] = true
				continue
			}
			if duty > 0.85 {
				duty = 0.85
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
