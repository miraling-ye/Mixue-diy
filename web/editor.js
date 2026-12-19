/* 蜜雪杯贴 · 编辑器算法层（浏览器端）
 *
 * 支持 4 种 1-bit 热敏杯贴转换方案：
 *   1) binary   黑白二值（全局阈值 + 大津法自动阈值）
 *   2) dots     黑白点阵（分块印刷网点：圆形 / 菱形 / 十字 / 网格）
 *   3) atkinson Atkinson 艺术抖动（蛇形误差扩散 + 色阶拉伸 + 锐化，亮部纯净不脏底）
 *   4) sketch   智能线稿（Sauvola 积分图自适应局部阈值 + Sobel 边缘增强）
 */
(function (global) {
  "use strict";

  var CUP_WIDTH = 900;
  var CUP_HEIGHT = 1230;
  var BINARY_THRESHOLD = { min: 60, max: 220, step: 5 };
  var MAX_WORKING_SHORT_SIDE = 2 * CUP_HEIGHT;

  function snapBinaryThreshold(value) {
    var min = BINARY_THRESHOLD.min, max = BINARY_THRESHOLD.max, step = BINARY_THRESHOLD.step;
    return Math.min(max, Math.max(min, Math.round(value / step) * step));
  }

  function clampByte(v) { return v < 0 ? 0 : v > 255 ? 255 : v; }
  function clamp01(v) { return v < 0 ? 0 : v > 1 ? 1 : v; }

  function luminanceAt(data, i) {
    return data[i] * 0.299 + data[i + 1] * 0.587 + data[i + 2] * 0.114;
  }

  function extractLuma(img) {
    var data = img.data;
    var n = img.width * img.height;
    var luma = new Float32Array(n);
    for (var p = 0, i = 0; p < n; p++, i += 4) {
      luma[p] = data[i] * 0.299 + data[i + 1] * 0.587 + data[i + 2] * 0.114;
    }
    return luma;
  }

  function writeBinaryMask(img, isBlack, invert) {
    var data = img.data;
    var n = img.width * img.height;
    for (var p = 0, i = 0; p < n; p++, i += 4) {
      var blk = invert ? !isBlack[p] : isBlack[p];
      var v = blk ? 0 : 255;
      data[i] = data[i + 1] = data[i + 2] = v;
      data[i + 3] = 255;
    }
  }

  /* ---------- 1. 黑白二值 ---------- */
  function applyBinaryThreshold(img, threshold, invert) {
    var limit = clampByte(Math.round(threshold));
    var data = img.data;
    for (var i = 0; i < data.length; i += 4) {
      var blk = luminanceAt(data, i) < limit;
      if (invert) blk = !blk;
      var v = blk ? 0 : 255;
      data[i] = data[i + 1] = data[i + 2] = v;
      data[i + 3] = 255;
    }
  }

  /* ---------- 2. 黑白点阵 ---------- */
  var patternCache = {};

  function dotPatternOrder(width, height, pattern) {
    var key = pattern + ":" + width + "x" + height;
    if (patternCache[key]) return patternCache[key];
    var cx = (width - 1) / 2, cy = (height - 1) / 2, entries = [];
    for (var y = 0; y < height; y++) {
      for (var x = 0; x < width; x++) {
        var dx = x - cx, dy = y - cy;
        var idx = y * width + x;
        if (pattern === "diamond") {
          entries.push({ index: idx, p1: Math.abs(dx) + Math.abs(dy), p2: Math.atan2(dy, dx), desc: false });
        } else if (pattern === "cross") {
          var adx = Math.abs(dx), ady = Math.abs(dy);
          entries.push({ index: idx, p1: Math.max(adx, ady), p2: Math.abs(adx - ady), desc: true });
        } else if (pattern === "grid") {
          entries.push({ index: idx, p1: Math.max(Math.abs(dx), Math.abs(dy)), p2: Math.atan2(dy, dx), desc: false });
        } else {
          entries.push({ index: idx, p1: dx * dx + dy * dy, p2: Math.atan2(dy, dx), desc: false });
        }
      }
    }
    entries.sort(function (a, b) {
      if (a.p1 !== b.p1) return a.p1 - b.p1;
      return a.desc ? b.p2 - a.p2 : a.p2 - b.p2;
    });
    var order = new Uint16Array(entries.length);
    for (var i = 0; i < entries.length; i++) order[i] = entries[i].index;
    patternCache[key] = order;
    return order;
  }

  function applyDotMatrix(img, density, threshold, pattern, invert) {
    var blockSize = Math.max(2, Math.min(32, Math.round(density)));
    var limit = clampByte(Math.round(threshold));
    var data = img.data, width = img.width, height = img.height;

    for (var y = 0; y < height; y += blockSize) {
      var bh = Math.min(blockSize, height - y);
      for (var x = 0; x < width; x += blockSize) {
        var bw = Math.min(blockSize, width - x);
        var count = bw * bh;
        if (!count) continue;
        var graySum = 0;
        for (var oy = 0; oy < bh; oy++) {
          for (var ox = 0; ox < bw; ox++) {
            graySum += luminanceAt(data, ((y + oy) * width + (x + ox)) * 4);
          }
        }
        var gray = graySum / count;
        if (255 - gray >= limit) {
          var vFill = invert ? 255 : 0;
          for (var oy2 = 0; oy2 < bh; oy2++) {
            for (var ox2 = 0; ox2 < bw; ox2++) {
              var idx2 = ((y + oy2) * width + (x + ox2)) * 4;
              data[idx2] = data[idx2 + 1] = data[idx2 + 2] = vFill;
              data[idx2 + 3] = 255;
            }
          }
          continue;
        }
        var whitePixels = Math.round(clamp01(gray / 255) * count);
        var order = dotPatternOrder(bw, bh, pattern);
        for (var i = 0; i < count; i++) {
          var local = order[i];
          var idx = ((y + Math.floor(local / bw)) * width + (x + (local % bw))) * 4;
          var blk = i >= whitePixels;
          if (invert) blk = !blk;
          var v = blk ? 0 : 255;
          data[idx] = data[idx + 1] = data[idx + 2] = v;
          data[idx + 3] = 255;
        }
      }
    }
  }

  /* ---------- 3. Atkinson 艺术抖动（方案一） ---------- */
  function unsharpMask(luma, w, h, amount) {
    if (amount <= 0) return luma;
    var out = new Float32Array(luma.length);
    for (var y = 0; y < h; y++) {
      var y0 = y > 0 ? y - 1 : 0;
      var y2 = y < h - 1 ? y + 1 : h - 1;
      var row0 = y0 * w, row1 = y * w, row2 = y2 * w;
      for (var x = 0; x < w; x++) {
        var x0 = x > 0 ? x - 1 : 0;
        var x2 = x < w - 1 ? x + 1 : w - 1;
        var blur = (
          luma[row0 + x0] + 2 * luma[row0 + x] + luma[row0 + x2] +
          2 * luma[row1 + x0] + 4 * luma[row1 + x] + 2 * luma[row1 + x2] +
          luma[row2 + x0] + 2 * luma[row2 + x] + luma[row2 + x2]
        ) * 0.0625;
        var v = luma[row1 + x] + amount * (luma[row1 + x] - blur);
        out[row1 + x] = v < 0 ? 0 : (v > 255 ? 255 : v);
      }
    }
    return out;
  }

  function applyAtkinson(img, lo, hi, gamma, sharpen, invert) {
    var w = img.width, h = img.height;
    var luma = extractLuma(img);
    if (sharpen > 0) luma = unsharpMask(luma, w, h, sharpen);

    var span = Math.max(10, hi - lo);
    var useGamma = Math.abs(gamma - 1.0) > 0.01;
    for (var i = 0; i < luma.length; i++) {
      var t = (luma[i] - lo) / span;
      if (t < 0) t = 0;
      else if (t > 1) t = 1;
      if (useGamma) t = Math.pow(t, gamma);
      luma[i] = t * 255.0;
    }

    var mask = new Uint8Array(w * h);
    for (var y = 0; y < h; y++) {
      var rev = (y & 1) === 1;
      var start = rev ? w - 1 : 0;
      var end = rev ? -1 : w;
      var step = rev ? -1 : 1;
      var yw = y * w;
      for (var x = start; x !== end; x += step) {
        var idx = yw + x;
        var old = luma[idx];
        var nw = old >= 128.0 ? 255.0 : 0.0;
        mask[idx] = nw === 0.0 ? 1 : 0;
        var err = (old - nw) * 0.125; // Atkinson diffuses 6/8 (each of 6 neighbors gets 1/8)
        if (err === 0) continue;
        var dir = rev ? -1 : 1;
        var x1 = x + dir, x2 = x + 2 * dir, xm1 = x - dir;
        if (x1 >= 0 && x1 < w) luma[yw + x1] += err;
        if (x2 >= 0 && x2 < w) luma[yw + x2] += err;
        if (y + 1 < h) {
          var ny1 = (y + 1) * w;
          if (xm1 >= 0 && xm1 < w) luma[ny1 + xm1] += err;
          luma[ny1 + x] += err;
          if (x1 >= 0 && x1 < w) luma[ny1 + x1] += err;
        }
        if (y + 2 < h) {
          luma[(y + 2) * w + x] += err;
        }
      }
    }
    writeBinaryMask(img, mask, invert);
  }

  /* ---------- 4. 智能线稿（方案二：Sauvola 积分图自适应局部阈值 + Sobel 边缘增强） ---------- */
  function applySketch(img, radius, k, edgeBoost, invert) {
    var w = img.width, h = img.height;
    var r = Math.max(3, Math.min(40, Math.round(radius || 15)));
    var kv = (k > 0) ? k : 0.22;
    var eb = (edgeBoost >= 0) ? edgeBoost : 0.35;

    var luma = extractLuma(img);
    var stride = w + 1;
    var intSum = new Float64Array((h + 1) * stride);
    var intSq = new Float64Array((h + 1) * stride);

    for (var y = 0; y < h; y++) {
      var rowSum = 0, rowSq = 0;
      var yw = y * w;
      var curRow = (y + 1) * stride;
      var prevRow = y * stride;
      for (var x = 0; x < w; x++) {
        var v = luma[yw + x];
        rowSum += v;
        rowSq += v * v;
        intSum[curRow + x + 1] = intSum[prevRow + x + 1] + rowSum;
        intSq[curRow + x + 1] = intSq[prevRow + x + 1] + rowSq;
      }
    }

    var mask = new Uint8Array(w * h);
    for (var y2 = 0; y2 < h; y2++) {
      var y1 = y2 - r; if (y1 < 0) y1 = 0;
      var y3 = y2 + r; if (y3 >= h) y3 = h - 1;
      var rowTop = y1 * stride;
      var rowBot = (y3 + 1) * stride;
      var yw2 = y2 * w;
      var hasY = (y2 > 0 && y2 < h - 1);
      for (var x2 = 0; x2 < w; x2++) {
        var x1 = x2 - r; if (x1 < 0) x1 = 0;
        var x3 = x2 + r; if (x3 >= w) x3 = w - 1;
        var area = (x3 - x1 + 1) * (y3 - y1 + 1);

        var s = intSum[rowBot + x3 + 1] - intSum[rowTop + x3 + 1] - intSum[rowBot + x1] + intSum[rowTop + x1];
        var sq = intSq[rowBot + x3 + 1] - intSq[rowTop + x3 + 1] - intSq[rowBot + x1] + intSq[rowTop + x1];

        var mean = s / area;
        var variance = (sq / area) - mean * mean;
        var std = variance > 0 ? Math.sqrt(variance) : 0;
        var thr = mean * (1.0 + kv * (std / 128.0 - 1.0));

        var val = luma[yw2 + x2];
        if (eb > 0 && hasY && x2 > 0 && x2 < w - 1) {
          var gx = -luma[(y2 - 1) * w + x2 - 1] + luma[(y2 - 1) * w + x2 + 1]
                 - 2 * luma[yw2 + x2 - 1] + 2 * luma[yw2 + x2 + 1]
                 - luma[(y2 + 1) * w + x2 - 1] + luma[(y2 + 1) * w + x2 + 1];
          var gy = -luma[(y2 - 1) * w + x2 - 1] - 2 * luma[(y2 - 1) * w + x2] - luma[(y2 - 1) * w + x2 + 1]
                 + luma[(y2 + 1) * w + x2 - 1] + 2 * luma[(y2 + 1) * w + x2] + luma[(y2 + 1) * w + x2 + 1];
          val -= Math.sqrt(gx * gx + gy * gy) * 0.25 * eb;
        }
        mask[yw2 + x2] = val < thr ? 1 : 0;
      }
    }
    writeBinaryMask(img, mask, invert);
  }

  /* ---------- 大津法自动阈值 ---------- */
  function luminanceHistogram(img) {
    var hist = new Uint32Array(256);
    var data = img.data;
    for (var i = 0; i < data.length; i += 4) hist[clampByte(Math.round(luminanceAt(data, i)))]++;
    return hist;
  }

  function otsuThreshold(hist) {
    var total = 0, sumAll = 0, v;
    for (v = 0; v < 256; v++) { total += hist[v]; sumAll += v * hist[v]; }
    var darkCount = 0, darkSum = 0, best = 0, first = -1, last = -1;
    for (var t = 0; t < 255; t++) {
      darkCount += hist[t];
      darkSum += t * hist[t];
      var lightCount = total - darkCount;
      if (darkCount === 0 || lightCount === 0) continue;
      var diff = darkSum / darkCount - (sumAll - darkSum) / lightCount;
      var between = darkCount * lightCount * diff * diff;
      if (first < 0 || between > best * (1 + 1e-9)) { best = between; first = last = t; }
      else if (between >= best * (1 - 1e-9)) { last = t; }
    }
    return first < 0 ? null : (first + last) / 2;
  }

  /* ---------- 取景 ---------- */
  function rotatedSize(image, rotate) {
    return rotate % 180 !== 0 ? { w: image.height, h: image.width } : { w: image.width, h: image.height };
  }

  function drawScale(image, view) {
    var s = rotatedSize(image, view.rotate);
    var base = view.fit === "cover"
      ? Math.max(CUP_WIDTH / s.w, CUP_HEIGHT / s.h)
      : Math.min(CUP_WIDTH / s.w, CUP_HEIGHT / s.h);
    return base * (view.zoom || 1);
  }

  function offsetBounds(image, view) {
    var s = rotatedSize(image, view.rotate);
    var scale = drawScale(image, view);
    return {
      maxX: Math.abs((s.w * scale - CUP_WIDTH) / 2) + 80,
      maxY: Math.abs((s.h * scale - CUP_HEIGHT) / 2) + 80
    };
  }

  function drawFramed(ctx, image, view) {
    var scale = drawScale(image, view);
    ctx.save();
    ctx.translate(CUP_WIDTH / 2 + view.offsetX, CUP_HEIGHT / 2 + view.offsetY);
    ctx.rotate((view.rotate * Math.PI) / 180);
    ctx.drawImage(image,
      (-image.width * scale) / 2, (-image.height * scale) / 2,
      image.width * scale, image.height * scale);
    ctx.restore();
  }

  var framedCache = null;

  function framedPixels(image, view) {
    var z = view.zoom || 1;
    if (framedCache && framedCache.image === image &&
        framedCache.view.fit === view.fit && framedCache.view.rotate === view.rotate &&
        framedCache.view.offsetX === view.offsetX && framedCache.view.offsetY === view.offsetY &&
        framedCache.view.zoom === z) {
      return framedCache.pixels;
    }
    var canvas = document.createElement("canvas");
    canvas.width = CUP_WIDTH;
    canvas.height = CUP_HEIGHT;
    var ctx = canvas.getContext("2d", { willReadFrequently: true });
    ctx.fillStyle = "#FFFFFF";
    ctx.fillRect(0, 0, CUP_WIDTH, CUP_HEIGHT);
    drawFramed(ctx, image, view);
    var pixels = ctx.getImageData(0, 0, CUP_WIDTH, CUP_HEIGHT);
    framedCache = {
      image: image,
      view: { fit: view.fit, rotate: view.rotate, offsetX: view.offsetX, offsetY: view.offsetY, zoom: z },
      pixels: pixels
    };
    return pixels;
  }

  function renderOriginal(image, view) {
    var src = framedPixels(image, view);
    return new ImageData(new Uint8ClampedArray(src.data), CUP_WIDTH, CUP_HEIGHT);
  }

  function renderBase(image, tone, view) {
    var src = framedPixels(image, view);
    var out = new ImageData(new Uint8ClampedArray(src.data), CUP_WIDTH, CUP_HEIGHT);
    var inv = !!tone.invert;
    if (tone.toneMode === "binary") {
      applyBinaryThreshold(out, tone.threshold, inv);
    } else if (tone.toneMode === "dots") {
      applyDotMatrix(out, tone.density, tone.threshold, tone.pattern, inv);
    } else if (tone.toneMode === "atkinson") {
      applyAtkinson(out, tone.lo, tone.hi, tone.gamma, tone.sharpen, inv);
    } else if (tone.toneMode === "sketch") {
      applySketch(out, tone.sketchRad, tone.sketchK, tone.edgeBoost, inv);
    } else {
      applyBinaryThreshold(out, tone.threshold, inv);
    }
    return out;
  }

  function autoThreshold(image, view) {
    var canvas = document.createElement("canvas");
    canvas.width = CUP_WIDTH / 4;
    canvas.height = CUP_HEIGHT / 4;
    var ctx = canvas.getContext("2d", { willReadFrequently: true });
    ctx.fillStyle = "#FFFFFF";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.scale(1 / 4, 1 / 4);
    drawFramed(ctx, image, view);
    var t = otsuThreshold(luminanceHistogram(ctx.getImageData(0, 0, canvas.width, canvas.height)));
    return t === null ? undefined : t + 1;
  }

  /* ---------- 原图导入 ---------- */
  function decodeImage(blob) {
    return new Promise(function (resolve, reject) {
      var url = URL.createObjectURL(blob);
      var img = new Image();
      img.onload = function () { URL.revokeObjectURL(url); resolve(img); };
      img.onerror = function () { URL.revokeObjectURL(url); reject(new Error("图片解码失败")); };
      img.src = url;
    });
  }

  function importImage(file) {
    return decodeImage(file).then(function (image) {
      var scale = MAX_WORKING_SHORT_SIDE / Math.min(image.width, image.height);
      if (scale >= 1) return image;
      var canvas = document.createElement("canvas");
      canvas.width = Math.round(image.width * scale);
      canvas.height = Math.round(image.height * scale);
      var ctx = canvas.getContext("2d");
      ctx.fillStyle = "#FFFFFF";
      ctx.fillRect(0, 0, canvas.width, canvas.height);
      ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
      return decodeImage(canvasToBlob(canvas, "image/jpeg", 0.92));
    });
  }

  function canvasToBlob(canvas, type, quality) {
    var base64 = canvas.toDataURL(type, quality).split(",")[1];
    return new Blob([Uint8Array.from(atob(base64), function (c) { return c.charCodeAt(0); })], { type: type });
  }

  global.MixueEditor = {
    CUP_WIDTH: CUP_WIDTH,
    CUP_HEIGHT: CUP_HEIGHT,
    BINARY_THRESHOLD: BINARY_THRESHOLD,
    snapBinaryThreshold: snapBinaryThreshold,
    drawScale: drawScale,
    offsetBounds: offsetBounds,
    renderOriginal: renderOriginal,
    renderBase: renderBase,
    autoThreshold: autoThreshold,
    importImage: importImage,
    canvasToBlob: canvasToBlob
  };
})(window);
