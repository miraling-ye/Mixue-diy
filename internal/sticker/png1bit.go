package sticker

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"image/png"
	"regexp"
	"time"
)

const (
	Width  = 900
	Height = 1230
	DPI    = 203
	PPM    = 7992 // round(203 / 0.0254)
)

var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// Official H5 canvas 200-byte big-endian TIFF eXIf template (DateTime / DateTimeOriginal /
// DateTimeDigitized + OffsetTime*). Server work/save pre-check requires a fresh eXIf timestamp.
var (
	exifTemplate, _ = hex.DecodeString(
		"4d4d002a0000000800020132000200000014000000748769000400000001000000260000000000069000000700000004" +
			"3032333290030002000000140000008890040002000000140000009c9010000200000007000000b09011000200000007" +
			"000000b89012000200000007000000c000000000323032363a31323a32352031373a30363a303900323032363a31323a" +
			"32352031373a30363a303900323032363a31323a32352031373a30363a3039002b30383a303000002b30383a30300000" +
			"2b30383a30300000")
	exifDateRe = regexp.MustCompile(`\d{4}:\d{2}:\d{2} \d{2}:\d{2}:\d{2}`)
	exifTzRe   = regexp.MustCompile(`[+-]\d{2}:\d{2}`)
)

func buildExifChunk(now time.Time) []byte {
	if now.IsZero() {
		now = time.Now()
	}
	when := now.Format("2006:01:02 15:04:05")
	_, offSec := now.Zone()
	sign := "+"
	if offSec < 0 {
		sign = "-"
		offSec = -offSec
	}
	tz := fmt.Sprintf("%s%02d:%02d", sign, offSec/3600, (offSec%3600)/60)
	data := exifDateRe.ReplaceAll(exifTemplate, []byte(when))
	data = exifTzRe.ReplaceAll(data, []byte(tz))
	return makeChunk("eXIf", data)
}

// RefreshExif strips any existing eXIf chunk and inserts a fresh eXIf chunk right after pHYs
// (or after IHDR if pHYs is absent) with the current local timestamp. Pixel bytes are unchanged.
func RefreshExif(data []byte) []byte {
	if len(data) < 8 || !bytes.Equal(data[:8], pngMagic) {
		return data
	}
	chunk := buildExifChunk(time.Now())
	var out bytes.Buffer
	out.Grow(len(data) + len(chunk))
	out.Write(pngMagic)

	hasPhys := false
	for i := 8; i+12 <= len(data); {
		ln := int(binary.BigEndian.Uint32(data[i : i+4]))
		if i+12+ln > len(data) {
			return data
		}
		if string(data[i+4:i+8]) == "pHYs" {
			hasPhys = true
		}
		i += 12 + ln
	}

	inserted := false
	for i := 8; i+12 <= len(data); {
		ln := int(binary.BigEndian.Uint32(data[i : i+4]))
		typ := string(data[i+4 : i+8])
		end := i + 12 + ln
		if typ != "eXIf" {
			out.Write(data[i:end])
		}
		if !inserted && ((hasPhys && typ == "pHYs") || (!hasPhys && typ == "IHDR")) {
			out.Write(chunk)
			inserted = true
		}
		i = end
	}
	return out.Bytes()
}

func makeChunk(chunkType string, data []byte) []byte {
	buf := make([]byte, 12+len(data))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(data)))
	copy(buf[4:8], chunkType)
	copy(buf[8:8+len(data)], data)
	crc := crc32.ChecksumIEEE(buf[4 : 8+len(data)])
	binary.BigEndian.PutUint32(buf[8+len(data):], crc)
	return buf
}

// Pack1BitPNG encodes a pure black/white pixel slice (0 = black, 255 = white, len == w*h)
// into a strict 1-bit grayscale PNG with pHYs 7992/7992 (203 DPI) right after IHDR.
func Pack1BitPNG(px []uint8, w, h int) ([]byte, error) {
	if len(px) != w*h {
		return nil, fmt.Errorf("pixel length %d != %d*%d", len(px), w, h)
	}
	rowBytes := (w + 7) / 8
	raw := make([]byte, h*(1+rowBytes))
	for y := 0; y < h; y++ {
		off := y * (1 + rowBytes)
		raw[off] = 0 // filter type 0 (None)
		row := raw[off+1 : off+1+rowBytes]
		base := y * w
		for x := 0; x < w; x++ {
			if px[base+x] >= 128 { // white -> bit 1 (MSB first)
				row[x>>3] |= 1 << (7 - (x & 7))
			}
		}
	}

	var zbuf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&zbuf, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}

	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 1 // bit depth = 1
	ihdr[9] = 0 // color type = 0 (grayscale)
	ihdr[10] = 0
	ihdr[11] = 0
	ihdr[12] = 0

	phys := make([]byte, 9)
	binary.BigEndian.PutUint32(phys[0:4], PPM)
	binary.BigEndian.PutUint32(phys[4:8], PPM)
	phys[8] = 1 // unit = meter

	var out bytes.Buffer
	out.Write(pngMagic)
	out.Write(makeChunk("IHDR", ihdr))
	out.Write(makeChunk("pHYs", phys))
	out.Write(buildExifChunk(time.Now()))
	out.Write(makeChunk("IDAT", zbuf.Bytes()))
	out.Write(makeChunk("IEND", nil))
	return out.Bytes(), nil
}

// CheckFormat strictly validates that data conforms to Mixue's cup-sticker PNG spec:
// 900x1230, bit depth 1, color type 0 (grayscale), pHYs 7992/7992 unit=1, no tRNS,
// and every decoded pixel is pure black (0) or pure white (255) with alpha=255.
func CheckFormat(data []byte) (bool, []string) {
	ok := true
	var notes []string
	bad := func(msg string) {
		ok = false
		notes = append(notes, "FAIL  "+msg)
	}
	pass := func(msg string) {
		notes = append(notes, "PASS  "+msg)
	}

	if len(data) < 8 || !bytes.Equal(data[:8], pngMagic) {
		bad("不是 PNG")
		return false, notes
	}
	pass("PNG magic")

	chunks := make(map[string][][]byte)
	i := 8
	for i+12 <= len(data) {
		ln := int(binary.BigEndian.Uint32(data[i : i+4]))
		typ := string(data[i+4 : i+8])
		if i+12+ln > len(data) {
			bad("PNG chunk 截断")
			return false, notes
		}
		chunks[typ] = append(chunks[typ], data[i+8:i+8+ln])
		i += 12 + ln
	}

	ihdrList := chunks["IHDR"]
	if len(ihdrList) == 0 || len(ihdrList[0]) < 10 {
		bad("缺少 IHDR")
		return false, notes
	}
	ihdr := ihdrList[0]
	w := int(binary.BigEndian.Uint32(ihdr[0:4]))
	h := int(binary.BigEndian.Uint32(ihdr[4:8]))
	depth := ihdr[8]
	ctype := ihdr[9]

	if w != Width || h != Height {
		bad(fmt.Sprintf("尺寸 %dx%d ≠ %dx%d", w, h, Width, Height))
	} else {
		pass(fmt.Sprintf("尺寸 %dx%d", w, h))
	}
	if depth != 1 {
		bad(fmt.Sprintf("bit depth %d ≠ 1（小程序上传的是 1-bit 灰度图）", depth))
	} else {
		pass("bit depth 1")
	}
	if ctype != 0 {
		bad(fmt.Sprintf("color type %d ≠ 0（应为 grayscale）", ctype))
	} else {
		pass("color type 0 (grayscale)")
	}

	physList := chunks["pHYs"]
	if len(physList) == 0 || len(physList[0]) < 9 {
		bad("缺少 pHYs（小程序带 203 DPI）")
	} else {
		xp := binary.BigEndian.Uint32(physList[0][0:4])
		yp := binary.BigEndian.Uint32(physList[0][4:8])
		unit := physList[0][8]
		if xp != PPM || yp != PPM || unit != 1 {
			bad(fmt.Sprintf("pHYs %d/%d unit=%d ≠ 7992/7992/1（203 DPI）", xp, yp, unit))
		} else {
			pass("pHYs 7992/7992 unit=1 (203 DPI)")
		}
	}

	if exifList := chunks["eXIf"]; len(exifList) == 0 {
		bad("缺少 eXIf 块（服务端前置判定会校验该块，缺失会返回 6003）")
	} else {
		ex := exifList[0]
		pass(fmt.Sprintf("eXIf 块存在 (%d bytes)", len(ex)))
		if m := exifDateRe.Find(ex); m == nil {
			bad("eXIf 缺少 DateTime 时间戳")
		} else {
			pass("eXIf DateTime = " + string(m))
		}
	}

	if len(chunks["tRNS"]) > 0 {
		bad("含 tRNS 块（灰度图可能带透明），小程序要求完全不透明")
	} else {
		pass("无 tRNS 块")
	}

	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		bad("PNG 解码失败: " + err.Error())
		return false, notes
	}
	b := img.Bounds()
	pureBW := true
	opaque := true
	for y := b.Min.Y; y < b.Max.Y && pureBW && opaque; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			r8, g8, b8, a8 := uint8(r>>8), uint8(g>>8), uint8(bl>>8), uint8(a>>8)
			if a8 != 255 {
				opaque = false
				break
			}
			if (r8 != 0 && r8 != 255) || r8 != g8 || g8 != b8 {
				pureBW = false
				break
			}
		}
	}
	if !opaque {
		bad("存在非不透明像素")
	} else if !pureBW {
		bad("像素灰度值不是纯 0/255")
	} else {
		pass("像素为纯黑白且完全不透明")
	}

	return ok, notes
}
