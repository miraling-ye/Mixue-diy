# -*- coding: utf-8 -*-
"""按蜜雪杯贴**小程序的真实格式**生成杯贴图（任意图片 → 严格合规 PNG）。

逐字节复刻 H5 前端包 `mxsa-h5.mxbc.net/js/common-cf46247f.js` 里的三步流水线
（`wr` → `he` → `Qr` 的核心算法照抄；`Qr` 里 chunk 重排的完整实现未逐行读完，
所以产出**格式一致**，但不保证与浏览器生成的字节完全相同）：

  1) `wr(ctx)`  —— 灰度二值化（亮度阈值 128）
     for (e=0; e<data.length; e+=4) {
       const n = data[e]*0.299 + data[e+1]*0.587 + data[e+2]*0.114 < 128 ? 0 : 255;
       data[e] = data[e+1] = data[e+2] = n;
     }                       // alpha 不动（要求 255）

  2) `he({width,height,data})` —— 手工拼 **1-bit 灰度 PNG**
     - 每像素必须是 R∈{0,255} 且 G==R 且 B==R 且 A==255，否则抛
       「请先将图片转为不透明的纯黑白图片」
     - 每行 ceil(w/8)+1 字节：第 0 字节是 filter type(0)，其后位图 MSB first，
       白色(255)=1、黑色(0)=0
     - IHDR: bit depth = 1，color type = 0（grayscale）
     - IDAT: zlib deflate(level 9)

  3) `Qr(blob, 203)` —— 注入 pHYs（DPI）
     - e = round(203 / 0.0254) = 7992 像素/米（203 DPI）
     - pHYs: xppu=7992, yppu=7992, unit=1(米)；插在 IHDR 之后

所以**真实小程序上传的就是这种字节**：900×1230、1-bit 灰度、每像素纯黑/纯白、带 203 DPI。

本模块在此之上多提供一条**抖动灰度**通道（`dither=` 参数）：因为格式只有 1 bit，
想要"灰度层次"只能靠**误差扩散抖动 / 有序抖动**把中间调铺成黑白网点。
可选：
    fs        Floyd–Steinberg 误差扩散（蛇形扫描，经典）
    atkinson  Atkinson（只扩散 6/8 误差 → 更干净、亮部更白）
    sierra3   Sierra-3（噪点更细腻，颗粒感弱）
    burkes    Burkes（介于 fs 与 atkinson 之间）
    bayer8    8×8 Bayer 有序抖动（规则网点，矢量感强）
`level="stretch"` 会先把 100..225 的亮度区间拉满再抖（暗部纯黑、亮部纯白、中间调抖动）。

用法:
    python mixue\\core\\mixue_make_sticker.py                  # 生成测试图 + 自检
    python mixue\\core\\mixue_make_sticker.py --selftest       # 离线自测
    python mixue\\core\\mixue_make_sticker.py --convert a.jpg --out b.png \
        --fit contain --method fs --level stretch
"""
import os
import struct
import sys
import zlib

W, H = 900, 1230          # 900×1230（bt*3 / Mt*3，scale=3）
DPI = 203
PPM = int(round(DPI / 0.0254))   # 7992 像素/米

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import _paths  # noqa: E402

DEFAULT_OUT = _paths.STRICT_IMG

# ------------------------------------------------------------------ 风格预设
# **单一配方表**：CLI（--preset）和控制台（/api/convert?preset=）共用，
# 避免两处各写一份参数、写歪了还互相看不出来。
#
# 注意方向：映射 l' = clamp((l-lo)/(hi-lo))*255
#   hi 越大 → 画面越暗；hi 越小 → 越亮。
PRESETS = {
    # 实测定档（2026-12-18，两张竖版动漫图用户认可的那一版）
    "atkinson240": dict(dither="atkinson", level="stretch",
                        lo=100.0, hi=240.0, gamma=1.0),
    # 同算法但不拉中间调（原生亮度抖动）
    "atkinson_raw": dict(dither="atkinson", level="raw"),
    # 经典误差扩散，颗粒比 Atkinson 粗
    "fs240": dict(dither="fs", level="stretch", lo=100.0, hi=240.0),
    # 有序网点，规则网纹
    "bayer8": dict(dither="bayer8", level="raw"),
    # 小程序默认风格：硬阈值 128（线稿会偏淡）
    "threshold": dict(dither=None, threshold=128),
    # 硬阈值但提亮一档，浅色图线稿更清楚
    "threshold150": dict(dither=None, threshold=150),
}


def preset_kwargs(name):
    """取某个预设的参数副本；名字不存在直接报错（不猜）。"""
    if name not in PRESETS:
        raise KeyError("未知预设: %r（可用: %s）" % (name, ", ".join(sorted(PRESETS))))
    return dict(PRESETS[name])


# ---------------------------------------------------------------- 绘制内容
def draw_content():
    """画一张纯黑白（0/255）的内容图，返回 PIL 'L' 模式 Image。"""
    from PIL import Image, ImageDraw
    im = Image.new("L", (W, H), 255)
    d = ImageDraw.Draw(im)

    # 安全区：H5 里 contentWidth/Height = 900/1230, top=bottom=0（整张画布），
    # 界面上只有一句「内容不能超出安全区域」的引导文案，**包里没有找到数值常量**，
    # 所以这里的 60px 内缩是**保守自选的安全留白，不是从代码里读出来的规格**。
    M = 60
    d.rectangle([M, M, W - M, H - M], outline=0, width=8)

    # 字体：优先用 Windows 自带粗体
    font = None
    for name in ("arialbd.ttf", "arial.ttf", "segoeuib.ttf", "msyhbd.ttc"):
        p = os.path.join(os.environ.get("WINDIR", r"C:\Windows"), "Fonts", name)
        if os.path.isfile(p):
            try:
                from PIL import ImageFont
                font = ImageFont.truetype(p, 96)
                small = ImageFont.truetype(p, 44)
            except Exception:
                font = None
            break
    if font is None:
        from PIL import ImageFont
        font = ImageFont.truetype(os.path.join(
            os.environ.get("WINDIR", r"C:\Windows"), "Fonts", "arial.ttf"), 96)
        small = font

    def ctext(y, s, f):
        try:
            bb = d.textbbox((0, 0), s, font=f)
            d.text(((W - (bb[2] - bb[0])) / 2 - bb[0], y), s, fill=0, font=f)
        except Exception:
            d.text((60, y), s, fill=0, font=f)

    ctext(150, "MIXUE CUP", font)
    ctext(260, "FORMAT TEST", font)
    ctext(380, "900x1230  1-bit  BW", small)

    # 打印校准棋盘格（8x8 格，每格 40px）
    gx, gy, cell, n = 200, 500, 40, 8
    for r in range(n):
        for c in range(n):
            if (r + c) % 2 == 0:
                d.rectangle([gx + c * cell, gy + r * cell,
                             gx + (c + 1) * cell - 1, gy + (r + 1) * cell - 1], fill=0)

    # 边缘渐变条（验证半调/阈值效果）
    for x in range(W - 2 * 60):
        v = x * 255 // (W - 2 * 60)
        d.point((60 + x, 880), fill=v)
    d.rectangle([60, 860, W - 60, 900], outline=0, width=4)

    ctext(950, "NOT THE ORIGINAL", small)
    ctext(1030, "1-bit / 203DPI / PURE BW", small)
    return im


# ------------------------------------------------- 复刻 wr()：亮度阈值 128
def binarize(im):
    """PIL 'L' 的转换系数就是 ITU-R 601-2 的 0.299/0.587/0.114，与 wr() 一致。"""
    g = im.convert("L")
    px = g.load()
    out = bytearray(W * H)
    for i in range(W * H):
        out[i] = 0 if px[i % W, i // W] < 128 else 255
    return out


# --------------------------------------- 复刻 he()：手工拼 1-bit 灰度 PNG
def _chunk(typ, data):
    return (struct.pack(">I", len(data)) + typ + data
            + struct.pack(">I", zlib.crc32(typ + data) & 0xFFFFFFFF))


def pack_1bit_png(px, w=W, h=H):
    rowbytes = (w + 7) // 8
    raw = bytearray()
    for y in range(h):
        raw.append(0)                      # filter type 0
        line = bytearray(rowbytes)
        for x in range(w):
            if px[y * w + x] == 255:       # 白 -> 位 1
                line[x >> 3] |= 1 << (7 - (x & 7))
        raw += line
    ihdr = struct.pack(">IIBBBBB", w, h, 1, 0, 0, 0, 0)   # bit depth=1, color type=0
    return (b"\x89PNG\r\n\x1a\n"
            + _chunk(b"IHDR", ihdr)
            + _chunk(b"IDAT", zlib.compress(bytes(raw), 9))
            + _chunk(b"IEND", b""))


# ---------------------------------- 复刻 Qr()：注入 pHYs（203 DPI -> 7992 ppm）
def add_phys(png, ppm=PPM):
    sig = b"\x89PNG\r\n\x1a\n"
    assert png[:8] == sig
    body = png[8:]
    out = bytearray(sig)
    phys = _chunk(b"pHYs", struct.pack(">IIB", ppm, ppm, 1))
    i = 0
    injected = False
    while i < len(body):
        ln = struct.unpack(">I", body[i:i + 4])[0]
        typ = body[i + 4:i + 8]
        piece = body[i:i + 12 + ln]
        out += piece
        if typ == b"IHDR" and not injected:
            out += phys
            injected = True
        i += 12 + ln
    assert injected, "没有找到 IHDR"
    return bytes(out)


# ------------------------------------------------------------------- 自检
def verify(png):
    """严格校验产出是否符合小程序格式。"""
    ok = True
    def chk(cond, msg):
        nonlocal ok
        print(("  PASS  " if cond else "  FAIL  ") + msg)
        ok = ok and bool(cond)

    print("=== 格式自检 ===")
    chk(png[:8] == b"\x89PNG\r\n\x1a\n", "PNG magic")
    i = 8
    chunks = {}
    while i < len(png):
        ln = struct.unpack(">I", png[i:i + 4])[0]
        typ = png[i + 4:i + 8]
        chunks.setdefault(typ, []).append(png[i + 8:i + 8 + ln])
        i += 12 + ln
    ihdr = chunks[b"IHDR"][0]
    w, h, depth, ctype, comp, filt, inter = struct.unpack(">IIBBBBB", ihdr)
    chk((w, h) == (W, H), "尺寸 %dx%d（要求 900x1230）" % (w, h))
    chk(depth == 1, "bit depth = %d（要求 1）" % depth)
    chk(ctype == 0, "color type = %d（要求 0 grayscale）" % ctype)
    chk(b"pHYs" in chunks, "含 pHYs 块（DPI 信息）")
    if b"pHYs" in chunks:
        xp, yp, unit = struct.unpack(">IIB", chunks[b"pHYs"][0])
        chk((xp, yp, unit) == (PPM, PPM, 1),
            "pHYs = %d/%d unit=%d（= %d DPI）" % (xp, yp, unit, DPI))
    # 解码回像素，确认纯黑白
    from PIL import Image
    import io
    im = Image.open(io.BytesIO(png))
    g = im.convert("L")
    vals = set(g.getdata())
    chk(vals <= {0, 255}, "所有像素为纯黑白，实际取值集合=%s" % sorted(vals)[:6])
    chk(im.mode in ("1", "L"), "PIL 读回 mode=%s" % im.mode)
    print("=== 自检%s ===" % ("通过" if ok else "未通过"))
    return ok


# ============================================================ 灰度 / 抖动通道
def _composite_white(im):
    """RGBA 合成到白底（小程序那边 alpha 恒为 255；这里不能丢 alpha）。"""
    from PIL import Image
    src = im.convert("RGBA")
    flat = Image.new("RGBA", src.size, (255, 255, 255, 255))
    flat.paste(src, (0, 0), src)
    return flat.convert("RGB")


def luma_array(im):
    """RGB(A) → float 亮度数组（ITU-R 601-2，与 wr() 的 0.299/0.587/0.114 一致）。"""
    import numpy as np
    a = np.asarray(_composite_white(im), dtype=np.float64)
    return a[:, :, 0] * 0.299 + a[:, :, 1] * 0.587 + a[:, :, 2] * 0.114


_BAYER8 = None


def _bayer8_matrix():
    global _BAYER8
    if _BAYER8 is None:
        m = [[0]]
        while len(m) < 8:
            n = len(m)
            m2 = [[0] * (n * 2) for _ in range(n * 2)]
            for y in range(n):
                for x in range(n):
                    v = m[y][x] * 4
                    m2[y][x] = v + 0
                    m2[y][x + n] = v + 2
                    m2[y + n][x] = v + 3
                    m2[y + n][x + n] = v + 1
            m = m2
        _BAYER8 = m
    return _BAYER8


def _diffuse(luma, method, strength, serpentine=True):
    """误差扩散，返回 bool 掩码（True = 黑点）。"""
    h, w = luma.shape
    rows = [[float(v) for v in row] for row in luma]
    out = [[False] * w for _ in range(h)]

    if method == "atkinson":
        kern = [(1, 0, 1), (2, 0, 1), (-1, 1, 1), (0, 1, 1), (1, 1, 1), (0, 2, 1)]
        div = 8.0
    elif method == "sierra3":
        kern = [(1, 0, 5), (2, 0, 3), (-2, 1, 2), (-1, 1, 4), (0, 1, 5),
                (1, 1, 4), (2, 1, 2), (-1, 2, 3), (0, 2, 2), (1, 2, 1)]
        div = 32.0
    elif method == "burkes":
        kern = [(1, 0, 8), (2, 0, 4), (-2, 1, 2), (-1, 1, 4), (0, 1, 8),
                (1, 1, 4), (2, 1, 2)]
        div = 32.0
    else:  # fs
        kern = [(1, 0, 7), (-1, 1, 3), (0, 1, 5), (1, 1, 1)]
        div = 16.0

    for y in range(h):
        row = rows[y]
        rev = serpentine and (y & 1)
        xs = range(w - 1, -1, -1) if rev else range(w)
        for x in xs:
            old = row[x]
            new = 255.0 if old >= 128.0 else 0.0
            out[y][x] = (new == 0.0)
            err = (old - new) * strength / div
            if err == 0:
                continue
            for dx, dy, wt in kern:
                # 蛇形扫描的反向行必须**镜像横向偏移**，否则误差会扩散到
                # 已经量化过的像素上（横向误差丢失，蛇形等于白扫）
                nx = (x - dx) if rev else (x + dx)
                if nx < 0 or nx >= w:
                    continue
                ny = y + dy
                if ny >= h:
                    continue
                rows[ny][nx] += err * wt
    import numpy as np
    return np.array(out, dtype=bool)


def dither_mask(luma, method="fs", strength=1.0, level="raw",
                lo=100.0, hi=225.0, gamma=1.0):
    """灰度 → 1-bit 抖动掩码（True = 黑）。

    level:
      raw      直接对亮度抖动（暗→实黑，亮→实白，中间调出网点）
      stretch  先把 [lo,hi] 的亮度区间拉满再抖：暗部纯黑、亮部纯白、中间调抖动
    lo/hi    stretch 的两个端点。映射为 l' = clamp((l-lo)/(hi-lo))*255，
              所以 **hi 越大 → 画面越暗**（中间调被压向黑）；**hi 越小 → 越亮**
              （更多像素保持纯白）。皮肤偏亮时想让脸更干净，应**调小 hi**。
    gamma    stretch 之后的伽马：<1 → 中间调更亮（更白）；>1 → 更暗
    """
    import numpy as np
    l = np.asarray(luma, dtype=np.float64)
    if level == "stretch":
        t = (l - lo) / (hi - lo)
        t = np.clip(t, 0.0, 1.0)
        if gamma != 1.0:
            t = t ** gamma
        l = t * 255.0
    if method == "bayer8":
        mat = _bayer8_matrix()
        h, w = l.shape
        thr = np.array([[mat[y % 8][x % 8] for x in range(w)] for y in range(h)],
                       dtype=np.float64)
        return l < (thr + 0.5) * (255.0 / 64.0)
    return _diffuse(l, method, strength)


def _trim_white(rgb, thr=246):
    """裁掉近白边框（很多插画四周是纯白底，裁掉人物能占满画面）。"""
    g = rgb.convert("L")
    bw = g.point(lambda v: 0 if v >= thr else 255)
    bbox = bw.getbbox()
    if not bbox:
        return rgb
    pad = max(2, int(0.01 * max(rgb.size)))
    l, t, r, b = bbox
    l = max(0, l - pad); t = max(0, t - pad)
    r = min(rgb.size[0], r + pad); b = min(rgb.size[1], b + pad)
    if (r - l) > 32 and (b - t) > 32:
        return rgb.crop((l, t, r, b))
    return rgb


def _place(src, fit, w, h):
    from PIL import Image
    sw, sh = src.size
    base = Image.new("RGB", (w, h), (255, 255, 255))
    if fit == "stretch":
        base.paste(src.resize((w, h), Image.LANCZOS), (0, 0))
        return base
    sx, sy = w / sw, h / sh
    s = min(sx, sy) if fit == "contain" else max(sx, sy)   # cover 要用 max
    nw, nh = max(1, int(round(sw * s))), max(1, int(round(sh * s)))
    r = src.resize((nw, nh), Image.LANCZOS)
    if fit == "cover":
        ox, oy = (nw - w) // 2, (nh - h) // 2
        r = r.crop((ox, oy, ox + w, oy + h))
        base.paste(r, (0, 0))
    else:
        base.paste(r, ((w - nw) // 2, (h - nh) // 2))
    return base


def to_strict_bytes(im, fit="contain", w=W, h=H, threshold=128, trim=True,
                    dither=None, strength=1.0, level="raw",
                    lo=100.0, hi=225.0, gamma=1.0):
    """**任意图片** → 严格合规 PNG 字节。

    流程与小程序一致：
      1) 放到 w×h 画布上（白底；stretch 拉伸 / contain 等比适应 / cover 等比填充）
      2) 二值化：默认走 wr() 的亮度阈值（threshold=128）；
         给定 dither= 则改走**抖动灰度**（误差扩散 / 有序抖动）
      3) 手工拼 1-bit 灰度 PNG（he()）
      4) 注入 pHYs 203 DPI（Qr()）

    ⚠️ 透明像素必须**先合成到白底**再算亮度：直接 convert("L") 会丢掉 alpha，
       透明区域会按隐藏的 RGB 变黑（小程序那边 alpha 恒为 255）。

    参数：
        threshold  二值化阈值（luma < 阈值 → 黑）。128 是小程序默认；
                   浅色图（白头发/淡紫）要**调高**才留得住线稿。
        trim       是否裁掉近白边框（很多插画四周是纯白底，裁掉人物能占满画面）
        dither     None（硬阈值）或 'fs' / 'atkinson' / 'sierra3' / 'burkes' / 'bayer8'
        strength   误差扩散强度（1.0 = 标准；<1 噪点更弱、<1 更"闷"）
        level      'raw'（直接抖）或 'stretch'（先把 100..225 拉满再抖）
    """
    import numpy as np
    from PIL import Image
    src = _composite_white(im)
    if trim:
        src = _trim_white(src)
    canvas = _place(src, fit, w, h)
    luma = luma_array(canvas)
    if dither:
        mask = dither_mask(luma, method=dither, strength=strength, level=level,
                           lo=lo, hi=hi, gamma=gamma)
    else:
        mask = luma < threshold
    flat = np.where(mask, 0, 255).astype(np.uint8).tobytes()
    return add_phys(pack_1bit_png(flat, w, h))


def _selftest():
    """离线自测：cover 缩放 / 透明合成 / 格式合规 / 抖动通道。不联网。"""
    from PIL import Image
    import io
    ok_all = True

    def chk(cond, msg):
        nonlocal ok_all
        ok_all = ok_all and bool(cond)
        print("  %s  %s" % ("PASS" if cond else "FAIL", msg))

    print("=== to_strict_bytes 自测 ===")
    # 1) cover：宽图必须按宽铺满并裁掉左右；用横条验证上下留白
    #    （放置类用例一律 trim=False：合成图的白边会被裁掉，裁完只剩那根条）
    wide = Image.new("RGB", (2000, 500), (255, 255, 255))
    wide.paste((0, 0, 0), (0, 0, 2000, 100))          # 顶部一条黑
    b = to_strict_bytes(wide, "cover", trim=False)
    im = Image.open(io.BytesIO(b)).convert("L")
    chk(im.size == (W, H), "cover 输出尺寸 %s" % (im.size,))
    chk(im.getpixel((450, 20)) == 0, "cover 宽图：顶部黑条保留")
    chk(im.getpixel((450, 1100)) == 255, "cover 宽图：下方被裁成白（cover 正确）")

    # 2) cover：竖图必须按高铺满并裁掉上下
    tall = Image.new("RGB", (500, 2000), (255, 255, 255))
    tall.paste((0, 0, 0), (0, 0, 100, 2000))          # 左侧一条黑
    b = to_strict_bytes(tall, "cover", trim=False)
    im = Image.open(io.BytesIO(b)).convert("L")
    chk(im.getpixel((20, 600)) == 0, "cover 竖图：左侧黑条保留")
    chk(im.getpixel((600, 600)) == 255, "cover 竖图：右侧被裁成白")

    # 3) contain：宽图应上下留白、左右铺满
    b = to_strict_bytes(wide, "contain", trim=False)
    im = Image.open(io.BytesIO(b)).convert("L")
    chk(im.getpixel((450, 20)) == 255, "contain 宽图：上下留白")
    # 2000×500 → contain 缩放 0.45 → 900×225，贴在 y=(1230-225)//2=502
    chk(im.getpixel((450, 520)) == 0, "contain 宽图：黑条落在中间 (y≈520)")
    chk(im.getpixel((450, 1100)) == 255, "contain 宽图：底部留白")

    # 3b) trim：白底上的小黑块 → 裁掉白边后放大居中
    box = Image.new("RGB", (600, 600), (255, 255, 255))
    box.paste((0, 0, 0), (100, 100, 200, 200))
    im = Image.open(io.BytesIO(to_strict_bytes(box, "contain", trim=True))).convert("L")
    chk(im.getpixel((450, 615)) == 0, "trim 后黑块放大到画布中央")
    chk(im.getpixel((10, 10)) == 255, "trim 后四周仍是白")

    # 4) 透明合成：全透明但 RGB 是黑的图 → 应变成白色，不能变黑
    tr = Image.new("RGBA", (400, 400), (0, 0, 0, 0))
    b = to_strict_bytes(tr, "stretch")
    im = Image.open(io.BytesIO(b)).convert("L")
    chk(im.getextrema() == (255, 255), "全透明(隐藏RGB=黑) → 合成到白底，不变黑")

    # 5) 半透明黑叠白底：alpha=64 → 合成后 ≈191(>128) → 白；
    #    若 alpha 被丢弃（按隐藏 RGB=黑）→ 0 → 黑。这个用例能区分两者。
    half = Image.new("RGBA", (400, 400), (0, 0, 0, 64))
    b = to_strict_bytes(half, "stretch")
    im = Image.open(io.BytesIO(b)).convert("L")
    chk(im.getextrema() == (255, 255),
        "半透明黑(alpha=64)叠白底 → 191>128 → 白（若丢 alpha 会变黑）")

    # 6) 产出必须严格合规
    ok, notes = check_format_strict(to_strict_bytes(wide, "contain"))
    chk(ok, "产出通过格式自检")

    # 7) 抖动通道：50% 灰 → 必须抖出黑白两种像素（不是被压成全黑/全白）
    gray = Image.new("RGB", (300, 300), (128, 128, 128))
    for meth in ("fs", "atkinson", "sierra3", "burkes", "bayer8"):
        b = to_strict_bytes(gray, "stretch", dither=meth)
        im = Image.open(io.BytesIO(b)).convert("L")
        ext = im.getextrema()
        chk(ext == (0, 255), "抖动 %s：灰阶图同时出现黑白像素 %s" % (meth, ext))

    # 8) 抖动产出也必须严格合规
    ok, notes = check_format_strict(to_strict_bytes(gray, "stretch", dither="fs"))
    chk(ok, "抖动产出通过格式自检")

    # 9) 纯白图抖动后应仍接近纯白（stretch 不应把白场变灰）
    white = Image.new("RGB", (300, 300), (255, 255, 255))
    b = to_strict_bytes(white, "stretch", dither="fs")
    im = Image.open(io.BytesIO(b)).convert("L")
    chk(im.getextrema() == (255, 255), "纯白图抖动后仍是纯白")

    # 10) 硬阈值与小程序 wr() 一致：128 阈值下 127 变黑、129 变白
    g1 = Image.new("RGB", (64, 64), (127, 127, 127))
    im = Image.open(io.BytesIO(to_strict_bytes(g1, "stretch"))).convert("L")
    chk(im.getpixel((32, 32)) == 0, "127 亮度 → 黑（阈值 128）")
    g2 = Image.new("RGB", (64, 64), (129, 129, 129))
    im = Image.open(io.BytesIO(to_strict_bytes(g2, "stretch"))).convert("L")
    chk(im.getpixel((32, 32)) == 255, "129 亮度 → 白（阈值 128）")

    # 11) 误差扩散必须**守恒**：输出黑点率要等于 (255-亮度)/255。
    #     这条能抓住"蛇形扫描反向行没镜像内核"的 bug——修复前偏差可达 0.05+
    import numpy as np
    for v in (64, 192):
        g = np.full((256, 256), float(v))
        m = dither_mask(g, method="fs", level="raw")
        ideal = (255.0 - v) / 255.0
        chk(abs(m.mean() - ideal) < 0.02,
            "FS 抖动守恒：灰度 %d → 黑点率 %.3f（理想 %.3f）" % (v, m.mean(), ideal))
    grad = np.tile(np.linspace(0, 255, 512, dtype=float), (256, 1))
    m = dither_mask(grad, method="fs", level="raw")
    ideal = (255.0 - grad.mean()) / 255.0
    chk(abs(m.mean() - ideal) < 0.02,
        "FS 抖动守恒：横向渐变 → 黑点率 %.3f（理想 %.3f）" % (m.mean(), ideal))

    print("=== 自测%s ===" % ("通过" if ok_all else "未通过"))
    return 0 if ok_all else 1


def check_format_strict(data):
    """就地导入 mixue_save_sticker 的格式校验（避免循环导入）。"""
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    from mixue_save_sticker import check_format
    return check_format(data)


def _argval(flag, default=None):
    if flag in sys.argv:
        i = sys.argv.index(flag)
        if i + 1 < len(sys.argv):
            return sys.argv[i + 1]
    return default


def main():
    if "--selftest" in sys.argv:
        return _selftest()
    if "--convert" in sys.argv:
        from PIL import Image
        src = _argval("--convert")
        out = _argval("--out", DEFAULT_OUT)
        fit = _argval("--fit", "contain")
        preset = _argval("--preset")
        # 先取预设，再让显式参数覆盖（显式优先）
        if preset:
            kw = preset_kwargs(preset)
        else:
            kw = dict(dither=None, threshold=128, level="raw", strength=1.0,
                      lo=100.0, hi=225.0, gamma=1.0)
        if _argval("--method") is not None:
            kw["dither"] = _argval("--method") or None
        if _argval("--level") is not None:
            kw["level"] = _argval("--level")
        if _argval("--strength") is not None:
            kw["strength"] = float(_argval("--strength"))
        if _argval("--threshold") is not None:
            kw["threshold"] = int(_argval("--threshold"))
        if _argval("--lo") is not None:
            kw["lo"] = float(_argval("--lo"))
        if _argval("--hi") is not None:
            kw["hi"] = float(_argval("--hi"))
        if _argval("--gamma") is not None:
            kw["gamma"] = float(_argval("--gamma"))
        trim = "--no-trim" not in sys.argv
        im = Image.open(src)
        data = to_strict_bytes(im, fit=fit, trim=trim, **kw)
        with open(out, "wb") as f:
            f.write(data)
        import hashlib
        print("生成: %s  %d bytes  sha256=%s"
              % (out, len(data), hashlib.sha256(data).hexdigest()))
        print("参数: fit=%s preset=%s dither=%s level=%s strength=%s threshold=%s "
              "trim=%s lo=%s hi=%s gamma=%s"
              % (fit, preset or "-", kw.get("dither"), kw.get("level"),
                 kw.get("strength"), kw.get("threshold"), trim,
                 kw.get("lo"), kw.get("hi"), kw.get("gamma")))
        ok, notes = check_format_strict(data)
        for n in notes:
            print("  " + n)
        if "--upload" in sys.argv:
            # 一条龙：转完直接走协议线上传（凭证同样从环境变量读）
            import subprocess
            env = dict(os.environ)
            env["MIXUE_IMG"] = out
            env["PYTHONIOENCODING"] = "utf-8"
            saver = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                                 "mixue_save_sticker.py")
            print("=== 上传（协议线）===")
            sys.stdout.flush()   # 别让父进程缓冲的日志排到子进程输出后面
            rc = subprocess.call([sys.executable, saver], env=env)
            print("=== 上传结束，退出码 %d ===" % rc)
            return rc
        return 0 if ok else 1
    out = DEFAULT_OUT
    if "--out" in sys.argv:
        out = sys.argv[sys.argv.index("--out") + 1]
    px = binarize(draw_content())
    png = add_phys(pack_1bit_png(px))
    with open(out, "wb") as f:
        f.write(png)
    print("生成: %s  %d bytes  sha256=%s"
          % (out, len(png), __import__("hashlib").sha256(png).hexdigest()))
    return 0 if verify(png) else 1


if __name__ == "__main__":
    sys.exit(main())
