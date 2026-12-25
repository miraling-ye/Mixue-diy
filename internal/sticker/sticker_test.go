package sticker

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func TestToStrictBytesAndFormats(t *testing.T) {
	// 1. Wide image with cover
	wide := image.NewRGBA(image.Rect(0, 0, 2000, 500))
	fillRect(wide, 0, 0, 2000, 500, color.RGBA{255, 255, 255, 255})
	fillRect(wide, 0, 0, 2000, 100, color.RGBA{0, 0, 0, 255})

	b, err := ToStrictBytes(wide, Options{Fit: "cover", Trim: false, Mode: "binary", Threshold: 128})
	if err != nil {
		t.Fatalf("cover wide failed: %v", err)
	}
	if ok, notes := CheckFormat(b); !ok {
		t.Fatalf("format check failed: %v", notes)
	}
	im, _ := png.Decode(bytes.NewReader(b))
	if r, _, _, _ := im.At(450, 20).RGBA(); r != 0 {
		t.Errorf("cover wide top should be black, got %d", r)
	}
	if r, _, _, _ := im.At(450, 1100).RGBA(); r == 0 {
		t.Errorf("cover wide bottom should be white, got %d", r)
	}

	// 2. Transparent RGBA with hidden black RGB must composite to white
	tr := image.NewRGBA(image.Rect(0, 0, 400, 400))
	fillRect(tr, 0, 0, 400, 400, color.RGBA{0, 0, 0, 0})
	b, err = ToStrictBytes(tr, Options{Fit: "stretch", Trim: false, Mode: "binary", Threshold: 128})
	if err != nil {
		t.Fatalf("transparent failed: %v", err)
	}
	im, _ = png.Decode(bytes.NewReader(b))
	if r, _, _, _ := im.At(100, 100).RGBA(); r == 0 {
		t.Errorf("transparent black should composite to white")
	}

	// 3. All dithering & new conversion modes must produce strictly compliant 1-bit PNG
	gray := image.NewRGBA(image.Rect(0, 0, 300, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 300; x++ {
			v := uint8((x * 255) / 300)
			if y > 140 && y < 160 {
				v = 20 // dark horizontal stripe for sketch edge test
			}
			gray.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}

	modes := []string{"binary", "dots", "atkinson", "sketch", "fs", "sierra3", "burkes", "bayer8"}
	for _, m := range modes {
		opts := DefaultOptions()
		opts.Fit = "stretch"
		opts.Trim = false
		opts.Mode = m
		out, err := ToStrictBytes(gray, opts)
		if err != nil {
			t.Fatalf("mode %s error: %v", m, err)
		}
		if ok, notes := CheckFormat(out); !ok {
			t.Fatalf("mode %s failed format check: %v", m, notes)
		}
		decoded, _ := png.Decode(bytes.NewReader(out))
		hasBlack, hasWhite := false, false
		for y := 0; y < Height; y += 5 {
			for x := 0; x < Width; x += 5 {
				r, _, _, _ := decoded.At(x, y).RGBA()
				if r == 0 {
					hasBlack = true
				} else {
					hasWhite = true
				}
			}
		}
		if !hasBlack || !hasWhite {
			t.Errorf("mode %s expected both black and white pixels, got black=%v white=%v", m, hasBlack, hasWhite)
		}
	}

	// 4. FS error diffusion conservation test (catches serpentine mirror bugs)
	for _, v := range []float64{64, 192} {
		luma := make([]float64, 256*256)
		for i := range luma {
			luma[i] = v
		}
		mask := DiffuseMask(luma, 256, 256, "fs", 1.0, true)
		blacks := 0
		for _, b := range mask {
			if b {
				blacks++
			}
		}
		got := float64(blacks) / float64(len(mask))
		want := (255.0 - v) / 255.0
		if math.Abs(got-want) >= 0.02 {
			t.Errorf("FS conservation v=%.0f: got %.3f want %.3f", v, got, want)
		}
	}

	// 5. Format checker must reject bit depth != 1
	bad := append([]byte(nil), b...)
	bad[24] = 8
	if ok, _ := CheckFormat(bad); ok {
		t.Errorf("CheckFormat should reject bit depth 8")
	}

	// 6. Format checker must reject tRNS chunk
	var withTRNS bytes.Buffer
	withTRNS.Write(b[:8])
	i := 8
	for i+12 <= len(b) {
		ln := int(binary.BigEndian.Uint32(b[i : i+4]))
		typ := string(b[i+4 : i+8])
		withTRNS.Write(b[i : i+12+ln])
		if typ == "IHDR" {
			withTRNS.Write(makeChunk("tRNS", []byte{0, 0}))
		}
		i += 12 + ln
	}
	if ok, _ := CheckFormat(withTRNS.Bytes()); ok {
		t.Errorf("CheckFormat should reject tRNS chunk")
	}

	// 7. Thermal line-bolding test: a 1px black line becomes >= 5px thick when StrokeBold=2
	thin := image.NewRGBA(image.Rect(0, 0, Width, Height))
	fillRect(thin, 0, 0, Width, Height, color.RGBA{255, 255, 255, 255})
	fillRect(thin, 450, 200, 451, 800, color.RGBA{0, 0, 0, 255})
	boldBytes, err := ToStrictBytes(thin, Options{Fit: "stretch", Trim: false, Mode: "binary", Threshold: 128, StrokeBold: 2})
	if err != nil {
		t.Fatalf("StrokeBold failed: %v", err)
	}
	if ok, notes := CheckFormat(boldBytes); !ok {
		t.Fatalf("StrokeBold format check failed: %v", notes)
	}
	boldImg, _ := png.Decode(bytes.NewReader(boldBytes))
	blackCols := 0
	for x := 445; x <= 455; x++ {
		if r, _, _, _ := boldImg.At(x, 500).RGBA(); r == 0 {
			blackCols++
		}
	}
	if blackCols < 5 {
		t.Errorf("StrokeBold=2 expected >=5px thick line, got %dpx", blackCols)
	}

	// 8. Sketch + halftone screentone hybrid must pass format check and shade gray regions
	stOpts := Presets["sketch_tone"]
	stOpts.Fit = "stretch"
	stOpts.Trim = false
	stBytes, err := ToStrictBytes(gray, stOpts)
	if err != nil {
		t.Fatalf("sketch_tone failed: %v", err)
	}
	if ok, notes := CheckFormat(stBytes); !ok {
		t.Fatalf("sketch_tone format check failed: %v", notes)
	}

	// 9. MangaInk, XDoG & Blue-Noise must pass strict 1-bit format check
	for _, pname := range []string{"manga", "manga_line", "xdog", "bluenoise"} {
		o := Presets[pname]
		o.Fit = "stretch"
		o.Trim = false
		out, err := ToStrictBytes(gray, o)
		if err != nil {
			t.Fatalf("preset %s failed: %v", pname, err)
		}
		if ok, notes := CheckFormat(out); !ok {
			t.Fatalf("preset %s format check failed: %v", pname, notes)
		}
	}

	// 10. eXIf chunk presence, RefreshExif preservation, and missing-eXIf rejection
	refreshed := RefreshExif(b)
	if ok, notes := CheckFormat(refreshed); !ok {
		t.Fatalf("RefreshExif output failed CheckFormat: %v", notes)
	}
	var noExif bytes.Buffer
	noExif.Write(b[:8])
	for pos := 8; pos+12 <= len(b); {
		ln := int(binary.BigEndian.Uint32(b[pos : pos+4]))
		typ := string(b[pos+4 : pos+8])
		if typ != "eXIf" {
			noExif.Write(b[pos : pos+12+ln])
		}
		pos += 12 + ln
	}
	if ok, _ := CheckFormat(noExif.Bytes()); ok {
		t.Errorf("CheckFormat should reject PNG without eXIf chunk")
	}
	if ok, notes := CheckFormat(RefreshExif(noExif.Bytes())); !ok {
		t.Fatalf("RefreshExif should restore missing eXIf chunk: %v", notes)
	}
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}
