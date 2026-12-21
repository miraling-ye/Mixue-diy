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

  /* ---------- 热敏打印物理优化辅助函数 ---------- */

  // 整数倍缩放到物理热敏点阵（如 3x -> 300x410），采用 0.55*均值 + 0.45*最小值，
  // 既保留平滑灰阶，又防止细黑线条被均值冲淡消失。
  function downscaleLumaMinBiased(luma, w, h, scale) {
    var sw = Math.floor(w / scale), sh = Math.floor(h / scale);
    var out = new Float32Array(sw * sh);
    for (var sy = 0; sy < sh; sy++) {
      var y0 = sy * scale;
      for (var sx = 0; sx < sw; sx++) {
        var x0 = sx * scale;
        var sum = 0, minV = 255, cnt = 0;
        for (var dy = 0; dy < scale; dy++) {
          var row = (y0 + dy) * w;
          for (var dx = 0; dx < scale; dx++) {
            var v = luma[row + x0 + dx];
            sum += v;
            if (v < minV) minV = v;
            cnt++;
          }
        }
        out[sy * sw + sx] = 0.55 * (sum / cnt) + 0.45 * minV;
      }
    }
    return { luma: out, w: sw, h: sh };
  }

  function upscaleMaskNearest(small, sw, sh, w, h, scale) {
    var out = new Uint8Array(w * h);
    for (var y = 0; y < h; y++) {
      var sy = Math.floor(y / scale);
      if (sy >= sh) sy = sh - 1;
      var yw = y * w, syw = sy * sw;
      for (var x = 0; x < w; x++) {
        var sx = Math.floor(x / scale);
        if (sx >= sw) sx = sw - 1;
        out[yw + x] = small[syw + sx];
      }
    }
    return out;
  }

  // 清除孤立的 1px 黑色噪点，避免加粗后把灰尘放大成黑斑
  function despeckleMask(mask, w, h) {
    var out = new Uint8Array(mask);
    for (var y = 1; y < h - 1; y++) {
      var yw = y * w;
      for (var x = 1; x < w - 1; x++) {
        var idx = yw + x;
        if (!mask[idx]) continue;
        var nb = mask[idx - w - 1] + mask[idx - w] + mask[idx - w + 1] +
                 mask[idx - 1] + mask[idx + 1] +
                 mask[idx + w - 1] + mask[idx + w] + mask[idx + w + 1];
        if (nb <= 1) out[idx] = 0;
      }
    }
    return out;
  }

  // 圆形形态学膨胀（加粗黑线 1~3px），防止 1~2px 细线在热敏缩印后断线或消失
  function dilateBlackMask(mask, w, h, radius) {
    var r = Math.round(radius || 0);
    if (r <= 0) return mask;
    if (r > 3) r = 3;
    var offsets = [];
    var r2 = r * r + 1;
    for (var dy = -r; dy <= r; dy++) {
      for (var dx = -r; dx <= r; dx++) {
        if (dx * dx + dy * dy <= r2) offsets.push([dx, dy]);
      }
    }
    var out = new Uint8Array(w * h);
    var nOff = offsets.length;
    for (var y = 0; y < h; y++) {
      var yw = y * w;
      for (var x = 0; x < w; x++) {
        if (!mask[yw + x]) continue;
        for (var k = 0; k < nOff; k++) {
          var nx = x + offsets[k][0], ny = y + offsets[k][1];
          if (nx >= 0 && nx < w && ny >= 0 && ny < h) {
            out[ny * w + nx] = 1;
          }
        }
      }
    }
    return out;
  }

  /* ---------- 1. 黑白二值 ---------- */
  function applyBinaryThreshold(img, threshold, strokeBold, invert) {
    var limit = clampByte(Math.round(threshold));
    var w = img.width, h = img.height;
    var luma = extractLuma(img);
    var mask = new Uint8Array(w * h);
    for (var i = 0; i < luma.length; i++) {
      mask[i] = luma[i] < limit ? 1 : 0;
    }
    if (strokeBold > 0) mask = dilateBlackMask(mask, w, h, strokeBold);
    writeBinaryMask(img, mask, invert);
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

  function applyAtkinson(img, lo, hi, gamma, sharpen, thermalScale, strokeBold, invert) {
    var origW = img.width, origH = img.height;
    var scale = Math.max(1, Math.min(3, Math.round(thermalScale || 1)));
    var luma = extractLuma(img);
    var w = origW, h = origH;

    if (scale > 1) {
      var ds = downscaleLumaMinBiased(luma, origW, origH, scale);
      luma = ds.luma; w = ds.w; h = ds.h;
    }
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
        var err = (old - nw) * 0.125;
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
    if (scale > 1) {
      mask = upscaleMaskNearest(mask, w, h, origW, origH, scale);
    }
    if (strokeBold > 0) {
      mask = dilateBlackMask(mask, origW, origH, strokeBold);
    }
    writeBinaryMask(img, mask, invert);
  }

  /* ---------- 4. 智能线稿（Sauvola 自适应局部阈值 + Sobel 边缘增强 + 线条加粗 + 可选漫画点阵灰度） ---------- */
  function overlayScreentone(mask, luma, w, h, dotSize, cutoff, pattern) {
    var bs = Math.max(4, Math.min(24, Math.round(dotSize || 9)));
    var cut = (cutoff > 40 && cutoff <= 250) ? cutoff : 195;
    var pat = pattern || "circle";
    for (var y = 0; y < h; y += bs) {
      var bh = Math.min(bs, h - y);
      for (var x = 0; x < w; x += bs) {
        var bw = Math.min(bs, w - x);
        var count = bw * bh;
        var sum = 0;
        for (var oy = 0; oy < bh; oy++) {
          var row = (y + oy) * w;
          for (var ox = 0; ox < bw; ox++) sum += luma[row + x + ox];
        }
        var gray = sum / count;
        if (gray >= cut) continue;
        var darkness = (cut - gray) / cut;
        if (gray < 35) darkness = 1.0;
        else darkness *= 0.80;
        var blackPixels = Math.round(darkness * count);
        if (blackPixels <= 0) continue;
        var order = dotPatternOrder(bw, bh, pat);
        for (var i = 0; i < blackPixels && i < count; i++) {
          var local = order[i];
          var py = y + Math.floor(local / bw);
          var px = x + (local % bw);
          mask[py * w + px] = 1;
        }
      }
    }
  }

  function applySketch(img, radius, k, edgeBoost, strokeBold, sketchTone, toneCutoff, dotSize, dotPat, invert) {
    var w = img.width, h = img.height;
    var r = Math.max(3, Math.min(40, Math.round(radius || 15)));
    var kv = (k > 0) ? k : 0.20;
    var eb = (edgeBoost >= 0) ? edgeBoost : 0.55;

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
    mask = despeckleMask(mask, w, h);
    if (strokeBold > 0) mask = dilateBlackMask(mask, w, h, strokeBold);
    if (sketchTone) overlayScreentone(mask, luma, w, h, dotSize, toneCutoff, dotPat);
    writeBinaryMask(img, mask, invert);
  }

  /* ---------- 5. XDoG 漫画精修（归一化高斯差分 + 实黑暗部保留 + 可选漫画网点） ---------- */
  function gaussianBlurSep(src, w, h, sigma) {
    if (sigma <= 0.1) return new Float32Array(src);
    var rad = Math.max(1, Math.min(12, Math.ceil(sigma * 2.5)));
    var kern = new Float32Array(2 * rad + 1);
    var sumK = 0, inv2s2 = 1.0 / (2.0 * sigma * sigma);
    for (var i = -rad; i <= rad; i++) {
      var v = Math.exp(-(i * i) * inv2s2);
      kern[i + rad] = v;
      sumK += v;
    }
    for (var j = 0; j < kern.length; j++) kern[j] /= sumK;

    var tmp = new Float32Array(w * h);
    for (var y = 0; y < h; y++) {
      var row = y * w;
      for (var x = 0; x < w; x++) {
        var acc = 0;
        for (var k = -rad; k <= rad; k++) {
          var nx = x + k;
          if (nx < 0) nx = 0; else if (nx >= w) nx = w - 1;
          acc += src[row + nx] * kern[k + rad];
        }
        tmp[row + x] = acc;
      }
    }
    var out = new Float32Array(w * h);
    for (var y2 = 0; y2 < h; y2++) {
      for (var x2 = 0; x2 < w; x2++) {
        var acc2 = 0;
        for (var k2 = -rad; k2 <= rad; k2++) {
          var ny = y2 + k2;
          if (ny < 0) ny = 0; else if (ny >= h) ny = h - 1;
          acc2 += tmp[ny * w + x2] * kern[k2 + rad];
        }
        out[y2 * w + x2] = acc2;
      }
    }
    return out;
  }

  function applyXDoG(img, sigma, epsPct, darkFill, strokeBold, sketchTone, toneCutoff, dotSize, dotPat, invert) {
    var w = img.width, h = img.height;
    var s = (sigma > 0.3) ? sigma : 1.25;
    var thr = ((epsPct > 50 && epsPct < 100) ? epsPct : 92) / 100.0;
    var df = (darkFill >= 0) ? darkFill : 52;

    var luma = extractLuma(img);
    var ds = downscaleLumaMinBiased(luma, w, h, 2);
    var sw = ds.w, sh = ds.h, small = ds.luma;

    var g1 = gaussianBlurSep(small, sw, sh, s);
    var g2 = gaussianBlurSep(small, sw, sh, s * 2.2);

    var smallMask = new Uint8Array(sw * sh);
    for (var i = 0; i < sw * sh; i++) {
      var ratio = (g1[i] + 6.0) / (g2[i] + 6.0);
      smallMask[i] = (ratio < thr || small[i] < df) ? 1 : 0;
    }
    var mask = upscaleMaskNearest(smallMask, sw, sh, w, h, 2);
    mask = despeckleMask(mask, w, h);
    if (strokeBold > 0) mask = dilateBlackMask(mask, w, h, strokeBold);
    if (sketchTone) overlayScreentone(mask, luma, w, h, dotSize, toneCutoff, dotPat);
    writeBinaryMask(img, mask, invert);
  }

  /* ---------- 6. 蓝噪声热敏（Interleaved Gradient Blue-Noise + 3×物理点距 + 边缘锁定） ---------- */
  function applyBlueNoise(img, lo, hi, gamma, sharpen, edgeLock, thermalScale, strokeBold, invert) {
    var origW = img.width, origH = img.height;
    var scale = Math.max(1, Math.min(3, Math.round(thermalScale || 3)));
    var luma = extractLuma(img);
    var w = origW, h = origH;

    if (scale > 1) {
      var ds = downscaleLumaMinBiased(luma, origW, origH, scale);
      luma = ds.luma; w = ds.w; h = ds.h;
    }
    if (sharpen > 0) luma = unsharpMask(luma, w, h, sharpen);

    var span = Math.max(10, hi - lo);
    var useGamma = Math.abs(gamma - 1.0) > 0.01;
    for (var i = 0; i < luma.length; i++) {
      var t = (luma[i] - lo) / span;
      if (t < 0) t = 0; else if (t > 1) t = 1;
      if (useGamma) t = Math.pow(t, gamma);
      luma[i] = t * 255.0;
    }

    var el = (edgeLock >= 0) ? edgeLock : 0.45;
    var mask = new Uint8Array(w * h);
    for (var y = 0; y < h; y++) {
      var yw = y * w;
      var hasY = (y > 0 && y < h - 1);
      for (var x = 0; x < w; x++) {
        var val = luma[yw + x];
        if (el > 0 && hasY && x > 0 && x < w - 1) {
          var gx = -luma[(y - 1) * w + x - 1] + luma[(y - 1) * w + x + 1]
                 - 2 * luma[yw + x - 1] + 2 * luma[yw + x + 1]
                 - luma[(y + 1) * w + x - 1] + luma[(y + 1) * w + x + 1];
          var gy = -luma[(y - 1) * w + x - 1] - 2 * luma[(y - 1) * w + x] - luma[(y - 1) * w + x + 1]
                 + luma[(y + 1) * w + x - 1] + 2 * luma[(y + 1) * w + x] + luma[(y + 1) * w + x + 1];
          val -= Math.sqrt(gx * gx + gy * gy) * 0.25 * el;
        }
        var m1 = (0.06711056 * x + 0.00583715 * y) % 1.0;
        var ign = (52.9829189 * m1) % 1.0;
        if (val >= 252.0) mask[yw + x] = 0;
        else if (val <= 3.0) mask[yw + x] = 1;
        else mask[yw + x] = (val / 255.0) < ign ? 1 : 0;
      }
    }
    if (scale > 1) mask = upscaleMaskNearest(mask, w, h, origW, origH, scale);
    if (strokeBold > 0) mask = dilateBlackMask(mask, origW, origH, strokeBold);
    writeBinaryMask(img, mask, invert);
  }

  /* ---------- 7. 自研日漫原画引擎（MangaInk v4） ----------
   * 1) 双边保边去噪（清除低清图放大后的 JPEG 蚊式噪点与锯齿）
   * 2) 5 尺度四向对称窄谷检测 + 2px 跨距全彩边界（浅色白发丝不丢、厚重 Q 版粗线不空心、无双线伪影）
   * 3) 连通域面积与邻域净化（剔除废点与旧网点残渣，自动保留脸上独立美人痣/鼻尖点与瞳孔眼神光）
   * 4) 密度自适应智能控粗（细外轮廓自动加粗防热敏断墨，五官/睫毛/蕾丝高密度区自动 0 加粗绝不糊团）
   * 5) 非线稿隔离测灰 + 2px 撞线留白呼吸圈 + 45° 正统日漫旋转斜网点（零脸颊溢灰、零 1px 废点）
   */
  var bilateralRangeLUT = (function () {
    var lut = new Float32Array(256);
    var s2 = 2.0 * 26.0 * 26.0;
    for (var d = 0; d < 256; d++) lut[d] = Math.exp(-(d * d) / s2);
    return lut;
  })();

  function bilateralClean5x5(luma, w, h) {
    var n = w * h;
    var sp = [0.45, 0.85, 1.1, 0.85, 0.45];
    var tmp = new Float32Array(n);
    for (var y = 0; y < h; y++) {
      var row = y * w;
      for (var x = 0; x < w; x++) {
        var c = luma[row + x], ws = 0, vs = 0;
        for (var k = -2; k <= 2; k++) {
          var nx = x + k; if (nx < 0) nx = 0; else if (nx >= w) nx = w - 1;
          var v = luma[row + nx];
          var diff = Math.abs(v - c) | 0; if (diff > 255) diff = 255;
          var wt = sp[k + 2] * bilateralRangeLUT[diff];
          ws += wt; vs += wt * v;
        }
        tmp[row + x] = vs / ws;
      }
    }
    var out = new Float32Array(n);
    for (var y2 = 0; y2 < h; y2++) {
      var row2 = y2 * w;
      for (var x2 = 0; x2 < w; x2++) {
        var c2 = tmp[row2 + x2], ws2 = 0, vs2 = 0;
        for (var k2 = -2; k2 <= 2; k2++) {
          var ny = y2 + k2; if (ny < 0) ny = 0; else if (ny >= h) ny = h - 1;
          var v2 = tmp[ny * w + x2];
          var diff2 = Math.abs(v2 - c2) | 0; if (diff2 > 255) diff2 = 255;
          var wt2 = sp[k2 + 2] * bilateralRangeLUT[diff2];
          ws2 += wt2; vs2 += wt2 * v2;
        }
        out[row2 + x2] = vs2 / ws2;
      }
    }
    return out;
  }

  function applyMangaInk(img, valleyThr, inkBlack, maxBold, useTone, toneCutoff, pitch, invert) {
    var w = img.width, h = img.height, n = w * h, stride = w + 1;
    var rgba = img.data;
    var vThr = (valleyThr > 2) ? valleyThr : 15.0;
    var iBlk = (inkBlack >= 0) ? inkBlack : 64.0;
    var mBold = Math.max(0, Math.min(3, Math.round(maxBold !== undefined ? maxBold : 2)));
    var tCut = (toneCutoff > 60 && toneCutoff <= 248) ? toneCutoff : 223.0;
    var tPitch = (pitch >= 6) ? pitch : 10.0;

    var rawLuma = extractLuma(img);
    var clean = bilateralClean5x5(rawLuma, w, h);
    var smooth = gaussianBlurSep(clean, w, h, 1.35);

    var rawLine = new Uint8Array(n);
    var strongPeak = new Uint8Array(n);
    var catchlight = new Uint8Array(n);

    var dirs = [[1, 0], [0, 1], [1, 1], [1, -1]];
    var radii = [2, 4, 7, 11, 16];

    for (var y = 0; y < h; y++) {
      var yw = y * w;
      var inMargin = (y > 2 && y < h - 3);
      for (var x = 0; x < w; x++) {
        var idx = yw + x;
        var lv = smooth[idx];
        var rawLv = clean[idx];

        // 瞳孔眼神光保护
        if (rawLv >= 178 && inMargin && x > 2 && x < w - 3) {
          var minNb = 255;
          for (var dy = -2; dy <= 2; dy += 2) {
            var rnb = (y + dy) * w;
            for (var dx = -2; dx <= 2; dx += 2) {
              var vv = clean[rnb + x + dx];
              if (vv < minNb) minNb = vv;
            }
          }
          if (minNb < iBlk + 25 && (rawLv - minNb) > 55) {
            catchlight[idx] = 1;
            continue;
          }
        }

        // 5 尺度四向对称窄谷检测
        var bestValley = 0;
        for (var ri = 0; ri < 5; ri++) {
          var r = radii[ri];
          for (var di = 0; di < 4; di++) {
            var ddx = dirs[di][0] * r, ddy = dirs[di][1] * r;
            var x1 = x - ddx, y1 = y - ddy, x2 = x + ddx, y2 = y + ddy;
            if (x1 < 0 || x1 >= w || y1 < 0 || y1 >= h || x2 < 0 || x2 >= w || y2 < 0 || y2 >= h) continue;
            var v1 = smooth[y1 * w + x1], v2 = smooth[y2 * w + x2];
            var val = (v1 < v2 ? v1 : v2) - lv;
            if (val > bestValley) bestValley = val;
          }
        }

        // 2px 跨距抗锯齿阶跃轮廓 + 全彩异色边界检测
        var stepScore = 0;
        if (inMargin && x > 2 && x < w - 3) {
          var gx = clean[yw + x + 2] - clean[yw + x - 2];
          var gy = clean[(y + 2) * w + x] - clean[(y - 2) * w + x];
          var grad2 = Math.sqrt(gx * gx + gy * gy);
          var lap2 = (clean[yw + x - 2] + clean[yw + x + 2] + clean[(y - 2) * w + x] + clean[(y + 2) * w + x]) * 0.25 - rawLv;
          if (lap2 > 2.2 && grad2 > vThr * 1.6) {
            stepScore = grad2 * 0.46;
          }
          var oL = (yw + x - 2) * 4, oR = (yw + x + 2) * 4;
          var oU = ((y - 2) * w + x) * 4, oD = ((y + 2) * w + x) * 4;
          var dr = Math.abs(rgba[oR] - rgba[oL]) + Math.abs(rgba[oD] - rgba[oU]);
          var dg = Math.abs(rgba[oR + 1] - rgba[oL + 1]) + Math.abs(rgba[oD + 1] - rgba[oU + 1]);
          var db = Math.abs(rgba[oR + 2] - rgba[oL + 2]) + Math.abs(rgba[oD + 2] - rgba[oU + 2]);
          var maxC = Math.max(dr, dg, db) * 0.35;
          if (lap2 > 1.5 && maxC > stepScore) {
            stepScore = maxC * 0.55;
          }
        }

        var score = bestValley > stepScore ? bestValley : stepScore;
        if (score >= vThr || rawLv < iBlk) {
          rawLine[idx] = 1;
          if (bestValley >= vThr * 1.65 || rawLv < iBlk * 0.8) strongPeak[idx] = 1;
        }
      }
    }

    // 连通域微斑净化（剔除 JPEG 残渣与旧网点微粒，保留干净脸部独立美人痣/鼻尖点）
    var intPre = new Int32Array((h + 1) * stride);
    for (var yp = 0; yp < h; yp++) {
      var rsp = 0, ypw = yp * w, cRow = (yp + 1) * stride, pRow = yp * stride;
      for (var xp = 0; xp < w; xp++) {
        rsp += rawLine[ypw + xp];
        intPre[cRow + xp + 1] = intPre[pRow + xp + 1] + rsp;
      }
    }
    var visited = new Uint8Array(n);
    var queue = new Int32Array(4096);
    var comp = [];
    for (var i = 0; i < n; i++) {
      if (!rawLine[i] || visited[i]) continue;
      visited[i] = 1;
      var qHead = 0, qTail = 0;
      queue[qTail++] = i;
      comp.length = 0;
      var minX = i % w, maxX = minX, minY = (i / w) | 0, maxY = minY, hasStrong = false;
      while (qHead < qTail) {
        var cur = queue[qHead++];
        comp.push(cur);
        if (strongPeak[cur]) hasStrong = true;
        var cx = cur % w, cy = (cur / w) | 0;
        if (cx < minX) minX = cx; if (cx > maxX) maxX = cx;
        if (cy < minY) minY = cy; if (cy > maxY) maxY = cy;
        for (var oy = -1; oy <= 1; oy++) {
          var ny = cy + oy; if (ny < 0 || ny >= h) continue;
          var nyw = ny * w;
          for (var ox = -1; ox <= 1; ox++) {
            if (ox === 0 && oy === 0) continue;
            var nx = cx + ox; if (nx < 0 || nx >= w) continue;
            var ni = nyw + nx;
            if (rawLine[ni] && !visited[ni]) {
              visited[ni] = 1;
              if (qTail >= queue.length) {
                var bigger = new Int32Array(queue.length * 2);
                bigger.set(queue);
                queue = bigger;
              }
              queue[qTail++] = ni;
            }
          }
        }
      }
      var area = comp.length;
      var span = Math.max(maxX - minX + 1, maxY - minY + 1);
      if (area < 5) {
        for (var ci = 0; ci < area; ci++) rawLine[comp[ci]] = 0;
      } else if (area < 44 && span < 10) {
        var mcx = (minX + maxX) >> 1, mcy = (minY + maxY) >> 1;
        var wx0 = Math.max(0, mcx - 18), wx1 = Math.min(w - 1, mcx + 18);
        var wy0 = Math.max(0, mcy - 18), wy1 = Math.min(h - 1, mcy + 18);
        var nearCnt = intPre[(wy1 + 1) * stride + wx1 + 1] - intPre[wy0 * stride + wx1 + 1]
                    - intPre[(wy1 + 1) * stride + wx0] + intPre[wy0 * stride + wx0];
        var otherPx = nearCnt - area;
        var keep = (otherPx === 0 && area >= 6) || (hasStrong && otherPx <= 8 && area >= 12);
        if (!keep) {
          for (var cj = 0; cj < area; cj++) rawLine[comp[cj]] = 0;
        }
      }
    }

    // 密度自适应智能控粗（细外轮廓加粗防断墨，五官/睫毛/蕾丝高密度区 0 加粗）
    var intRaw = new Int32Array((h + 1) * stride);
    for (var yr = 0; yr < h; yr++) {
      var rsr = 0, yrw = yr * w, cr = (yr + 1) * stride, pr = yr * stride;
      for (var xr = 0; xr < w; xr++) {
        rsr += rawLine[yrw + xr];
        intRaw[cr + xr + 1] = intRaw[pr + xr + 1] + rsr;
      }
    }
    var boldLine = new Uint8Array(rawLine);
    if (mBold > 0) {
      var denRad = 6;
      for (var yb = 0; yb < h; yb++) {
        var ybw = yb * w;
        var dy0 = Math.max(0, yb - denRad), dy1 = Math.min(h - 1, yb + denRad);
        for (var xb = 0; xb < w; xb++) {
          if (!rawLine[ybw + xb]) continue;
          var dx0 = Math.max(0, xb - denRad), dx1 = Math.min(w - 1, xb + denRad);
          var dArea = (dx1 - dx0 + 1) * (dy1 - dy0 + 1);
          var cnt = intRaw[(dy1 + 1) * stride + dx1 + 1] - intRaw[dy0 * stride + dx1 + 1]
                  - intRaw[(dy1 + 1) * stride + dx0] + intRaw[dy0 * stride + dx0];
          var den = cnt / dArea;
          var rad = 0;
          if (den <= 0.16) rad = mBold;
          else if (den < 0.30) rad = mBold < 1 ? mBold : 1;
          if (rad <= 0) continue;
          var r2 = rad * rad + 1;
          for (var by = -rad; by <= rad; by++) {
            var nby = yb + by; if (nby < 0 || nby >= h) continue;
            var nbw = nby * w;
            for (var bx = -rad; bx <= rad; bx++) {
              if (bx * bx + by * by > r2) continue;
              var nbx = xb + bx;
              if (nbx >= 0 && nbx < w && !catchlight[nbw + nbx]) boldLine[nbw + nbx] = 1;
            }
          }
        }
      }
    }

    // 曲线填孔抗锯齿平滑
    var smoothed = new Uint8Array(boldLine);
    for (var ys = 1; ys < h - 1; ys++) {
      var ysw = ys * w;
      for (var xs = 1; xs < w - 1; xs++) {
        var sIdx = ysw + xs;
        if (catchlight[sIdx]) { smoothed[sIdx] = 0; continue; }
        if (!boldLine[sIdx]) {
          var nb = boldLine[sIdx - w - 1] + boldLine[sIdx - w] + boldLine[sIdx - w + 1]
                 + boldLine[sIdx - 1] + boldLine[sIdx + 1]
                 + boldLine[sIdx + w - 1] + boldLine[sIdx + w] + boldLine[sIdx + w + 1];
          if (nb >= 6) smoothed[sIdx] = 1;
        }
      }
    }
    boldLine = smoothed;

    if (!useTone) {
      writeBinaryMask(img, boldLine, invert);
      return;
    }

    // 45° 正统日漫旋转网点 + 非线稿隔离测灰 + 2px 撞线留白呼吸圈
    var intBold = new Int32Array((h + 1) * stride);
    var intToneSum = new Float64Array((h + 1) * stride);
    var intToneCnt = new Int32Array((h + 1) * stride);
    for (var yt = 0; yt < h; yt++) {
      var rb = 0, rCnt = 0, rSum = 0, ytw = yt * w;
      var ctRow = (yt + 1) * stride, ptRow = yt * stride;
      for (var xt = 0; xt < w; xt++) {
        var tidx = ytw + xt;
        if (boldLine[tidx]) rb++;
        if (!rawLine[tidx]) { rSum += clean[tidx]; rCnt++; }
        intBold[ctRow + xt + 1] = intBold[ptRow + xt + 1] + rb;
        intToneSum[ctRow + xt + 1] = intToneSum[ptRow + xt + 1] + rSum;
        intToneCnt[ctRow + xt + 1] = intToneCnt[ptRow + xt + 1] + rCnt;
      }
    }

    var out = new Uint8Array(boldLine);
    var toneWin = 6, haloRad = 2, invSqrt2 = 0.7071067811865475;
    var freq = (2.0 * Math.PI) / tPitch;
    var toneSpan = Math.max(20.0, tCut - iBlk);

    for (var yo = 0; yo < h; yo++) {
      var yow = yo * w;
      var hy0 = Math.max(0, yo - haloRad), hy1 = Math.min(h - 1, yo + haloRad);
      var ty0 = Math.max(0, yo - toneWin), ty1 = Math.min(h - 1, yo + toneWin);
      for (var xo = 0; xo < w; xo++) {
        var oidx = yow + xo;
        if (boldLine[oidx] || catchlight[oidx]) continue;

        var hx0 = Math.max(0, xo - haloRad), hx1 = Math.min(w - 1, xo + haloRad);
        var nearInk = intBold[(hy1 + 1) * stride + hx1 + 1] - intBold[hy0 * stride + hx1 + 1]
                    - intBold[(hy1 + 1) * stride + hx0] + intBold[hy0 * stride + hx0];
        if (nearInk > 0) continue;

        var tx0 = Math.max(0, xo - toneWin), tx1 = Math.min(w - 1, xo + toneWin);
        var tcnt = intToneCnt[(ty1 + 1) * stride + tx1 + 1] - intToneCnt[ty0 * stride + tx1 + 1]
                 - intToneCnt[(ty1 + 1) * stride + tx0] + intToneCnt[ty0 * stride + tx0];
        var regionLuma = tcnt > 0
          ? (intToneSum[(ty1 + 1) * stride + tx1 + 1] - intToneSum[ty0 * stride + tx1 + 1]
           - intToneSum[(ty1 + 1) * stride + tx0] + intToneSum[ty0 * stride + tx0]) / tcnt
          : clean[oidx];

        if (regionLuma >= tCut) continue;
        var darkness = (tCut - regionLuma) / toneSpan;
        if (darkness <= 0.05) continue;
        var duty = 0.22 + darkness * 0.32;
        if (duty > 0.54) duty = 0.54;

        var u = (xo + yo) * invSqrt2, v = (xo - yo) * invSqrt2;
        var spot = 0.5 - 0.25 * (Math.cos(freq * u) + Math.cos(freq * v));
        if (spot < duty) out[oidx] = 1;
      }
    }
    writeBinaryMask(img, out, invert);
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
    if (tone.toneMode === "manga") {
      applyMangaInk(out, tone.mangaDetail, tone.mangaInkBlack, tone.mangaBold,
        tone.mangaTone, tone.mangaToneCut, tone.mangaPitch, inv);
    } else if (tone.toneMode === "binary") {
      applyBinaryThreshold(out, tone.threshold, tone.binBold, inv);
    } else if (tone.toneMode === "dots") {
      applyDotMatrix(out, tone.density, tone.threshold, tone.pattern, inv);
    } else if (tone.toneMode === "atkinson") {
      applyAtkinson(out, tone.lo, tone.hi, tone.gamma, tone.sharpen, tone.thermalScale, tone.atkBold, inv);
    } else if (tone.toneMode === "sketch") {
      applySketch(out, tone.sketchRad, tone.sketchK, tone.edgeBoost, tone.sketchBold,
        tone.sketchTone, tone.sketchToneCut, tone.sketchDotSize, tone.sketchDotPat, inv);
    } else if (tone.toneMode === "xdog") {
      applyXDoG(out, tone.xdogSigma, tone.xdogEps, tone.darkFill, tone.xdogBold,
        tone.xdogTone, tone.sketchToneCut, tone.sketchDotSize, tone.sketchDotPat, inv);
    } else if (tone.toneMode === "bluenoise") {
      applyBlueNoise(out, tone.bnLo, tone.bnHi, tone.bnGamma, tone.bnSharp,
        tone.bnEdgeLock, tone.bnScale, tone.bnBold, inv);
    } else {
      applyBinaryThreshold(out, tone.threshold, tone.binBold, inv);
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
