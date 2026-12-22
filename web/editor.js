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
    var rad = Math.max(1, Math.min(22, Math.ceil(sigma * 2.6)));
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

  /* ---------- 7. 自研日漫原画引擎（MangaInk v7） ----------
   * 1) 2D 各向同性旧网点智能去网（自动融化原图自带网点不生杂线，不伤平行发丝与彩插）
   * 2) 书法墨线层（小尺度黑顶帽 + 锐边种子 Q 版宽色线双向迟滞填充 + 亚像素轮廓平滑）
   * 3) 多通道拮抗色结构张量 + 11 点曲线切向流场积分（ETF）+ 路径单调异色边界（补齐无描边白猫耳/花瓣边缘，焦点锐度门控剔除背景散景黑斑，零双线伪影）
   * 4) 亚像素 SVG 胶囊笔刷渲染（全角度等宽匀滑 + 发梢自然收尖）
   * 5) 墨迹隔离测灰 + 全阶深浅 [7.5%..90% -> 100%] 45° 正统日漫旋转斜网点
   */
  // O(1) 2-pass separable tent blur (box * box) for wide regional sigmas (>= 2.4): 15x faster than wide Gaussian!
  function fastBlurWide(src, w, h, sigma) {
    var r = Math.max(1, Math.round(sigma * 1.22));
    var n = w * h;
    var tmp = new Float32Array(n);
    var out = new Float32Array(n);
    var inv = 1.0 / (2 * r + 1);
    for (var pass = 0; pass < 2; pass++) {
      var inp = pass === 0 ? src : out;
      // Horizontal sliding sum
      for (var y = 0; y < h; y++) {
        var row = y * w;
        var sum = inp[row] * (r + 1);
        for (var ix = 1; ix <= r; ix++) sum += inp[row + (ix < w ? ix : w - 1)];
        for (var x = 0; x < w; x++) {
          tmp[row + x] = sum * inv;
          var addX = x + r + 1; if (addX >= w) addX = w - 1;
          var subX = x - r; if (subX < 0) subX = 0;
          sum += inp[row + addX] - inp[row + subX];
        }
      }
      // Vertical sliding sum
      for (var x2 = 0; x2 < w; x2++) {
        var sumY = tmp[x2] * (r + 1);
        for (var iy = 1; iy <= r; iy++) sumY += tmp[(iy < h ? iy : h - 1) * w + x2];
        for (var y2 = 0; y2 < h; y2++) {
          out[y2 * w + x2] = sumY * inv;
          var addY = y2 + r + 1; if (addY >= h) addY = h - 1;
          var subY = y2 - r; if (subY < 0) subY = 0;
          sumY += tmp[addY * w + x2] - tmp[subY * w + x2];
        }
      }
    }
    return out;
  }

  function clampRange(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  function bilerpJS(buf, w, h, fx, fy) {
    if (fx < 0) fx = 0; else if (fx > w - 1) fx = w - 1;
    if (fy < 0) fy = 0; else if (fy > h - 1) fy = h - 1;
    var x0 = fx | 0, y0 = fy | 0;
    var x1 = x0 + 1 < w ? x0 + 1 : w - 1;
    var y1 = y0 + 1 < h ? y0 + 1 : h - 1;
    var dx = fx - x0, dy = fy - y0;
    var r0 = y0 * w, r1 = y1 * w;
    var v0 = buf[r0 + x0] * (1 - dx) + buf[r0 + x1] * dx;
    var v1 = buf[r1 + x0] * (1 - dx) + buf[r1 + x1] * dx;
    return v0 * (1 - dy) + v1 * dy;
  }

  function slidingExtrema1D(src, w, h, r, horiz, isMax) {
    var out = new Float32Array(src.length);
    var length = horiz ? w : h;
    var lines = horiz ? h : w;
    var dq = new Int32Array(length);
    for (var ln = 0; ln < lines; ln++) {
      var head = 0, tail = 0, next = 0;
      var base = horiz ? ln * w : ln;
      var step = horiz ? 1 : w;
      for (var k = 0; k < length; k++) {
        var hi = k + r;
        if (hi > length - 1) hi = length - 1;
        while (next <= hi) {
          var v = src[base + next * step];
          if (isMax) {
            while (tail > head && v >= src[base + dq[tail - 1] * step]) tail--;
          } else {
            while (tail > head && v <= src[base + dq[tail - 1] * step]) tail--;
          }
          dq[tail++] = next;
          next++;
        }
        while (dq[head] < k - r) head++;
        out[base + k * step] = src[base + dq[head] * step];
      }
    }
    return out;
  }

  function morphMax(src, w, h, r) {
    return slidingExtrema1D(slidingExtrema1D(src, w, h, r, true, true), w, h, r, false, true);
  }

  function morphMin(src, w, h, r) {
    return slidingExtrema1D(slidingExtrema1D(src, w, h, r, true, false), w, h, r, false, false);
  }

  function morphClose(src, w, h, r) {
    return morphMin(morphMax(src, w, h, r), w, h, r);
  }

  function detectContentBoundsJS(rgba, luma, w, h) {
    var yTop = 0, yBot = h - 1, xLeft = 0, xRight = w - 1;
    for (var y = 0; y < h; y++) {
      var allW = true, row = y * w;
      for (var x = 0; x < w; x++) {
        var idx = row + x, o = idx * 4;
        if (luma[idx] < 253.5 || rgba[o] < 252 || rgba[o + 1] < 252 || rgba[o + 2] < 252) { allW = false; break; }
      }
      if (!allW) { yTop = y; break; }
    }
    for (var y2 = h - 1; y2 >= yTop; y2--) {
      var allW2 = true, row2 = y2 * w;
      for (var x2 = 0; x2 < w; x2++) {
        var idx2 = row2 + x2, o2 = idx2 * 4;
        if (luma[idx2] < 253.5 || rgba[o2] < 252 || rgba[o2 + 1] < 252 || rgba[o2 + 2] < 252) { allW2 = false; break; }
      }
      if (!allW2) { yBot = y2; break; }
    }
    for (var x3 = 0; x3 < w; x3++) {
      var allW3 = true;
      for (var y3 = yTop; y3 <= yBot; y3++) {
        var idx3 = y3 * w + x3, o3 = idx3 * 4;
        if (luma[idx3] < 253.5 || rgba[o3] < 252 || rgba[o3 + 1] < 252 || rgba[o3 + 2] < 252) { allW3 = false; break; }
      }
      if (!allW3) { xLeft = x3; break; }
    }
    for (var x4 = w - 1; x4 >= xLeft; x4--) {
      var allW4 = true;
      for (var y4 = yTop; y4 <= yBot; y4++) {
        var idx4 = y4 * w + x4, o4 = idx4 * 4;
        if (luma[idx4] < 253.5 || rgba[o4] < 252 || rgba[o4 + 1] < 252 || rgba[o4 + 2] < 252) { allW4 = false; break; }
      }
      if (!allW4) { xRight = x4; break; }
    }
    return { ax0: xLeft, ay0: yTop, ax1: xRight, ay1: yBot };
  }

  function pushQ(q, tail, val) {
    if (tail >= q.length) {
      var nb = new Int32Array(q.length * 2);
      nb.set(q);
      q = nb;
    }
    q[tail] = val;
    return q;
  }

  function applyMangaInk(img, detailThr, inkBlack, maxBold, useTone, toneCutoff, pitch, invert) {
    var w = img.width, h = img.height, n = w * h, stride = w + 1;
    var rgba = img.data;
    var dThr = (detailThr > 2) ? detailThr : 10.0;
    var iBlk = (inkBlack >= 0) ? inkBlack : 62.0;
    var mBold = Math.max(0, Math.min(3, Math.round(maxBold !== undefined ? maxBold : 2)));
    var tCut = (toneCutoff > 60 && toneCutoff <= 248) ? toneCutoff : 236.0;
    var tPitch = (pitch >= 6) ? pitch : 9.0;

    var luma = extractLuma(img);
    var bds = detectContentBoundsJS(rgba, luma, w, h);
    var ax0 = bds.ax0, ay0 = bds.ay0, ax1 = bds.ax1, ay1 = bds.ay1;
    var hasTopPad = ay0 > 8, hasBotPad = ay1 < h - 9, hasLeftPad = ax0 > 8, hasRightPad = ax1 < w - 9;

    // 1. 感知拮抗色通道 (L, Ca, Cb) + 彩线增强通道 (L_ink) + 动漫肤色留白保护
    var ca = new Float32Array(n);
    var cb = new Float32Array(n);
    var lInk = new Float32Array(n);
    var skinMask = new Float32Array(n);
    for (var p = 0, oi = 0; p < n; p++, oi += 4) {
      var r = rgba[oi], g = rgba[oi + 1], b = rgba[oi + 2];
      ca[p] = 0.5 * (r - g);
      cb[p] = 0.25 * (r + g - 2.0 * b);
      var minC = r < g ? (r < b ? r : b) : (g < b ? g : b);
      lInk[p] = 0.68 * luma[p] + 0.32 * minC;
      if (luma[p] >= 202.0 && r >= 220.0 && g >= 188.0 && b >= 180.0 && r >= g - 2.0 && (r - g) <= 34.0 && (b - r) <= 8.0 && (r - b) <= 50.0) {
        skinMask[p] = 1.0;
      }
    }
    var skinSmooth = fastBlurWide(skinMask, w, h, 3.0);

    function isPadSeam(x, y) {
      var idx = y * w + x;
      if (luma[idx] < 88.0 && (Math.abs(ca[idx]) + Math.abs(cb[idx])) < 7.0) return false;
      if (hasTopPad && y >= ay0 - 5 && y <= ay0 + 5) return true;
      if (hasBotPad && y >= ay1 - 5 && y <= ay1 + 5) return true;
      if (hasLeftPad && x >= ax0 - 5 && x <= ax0 + 5) return true;
      if (hasRightPad && x >= ax1 - 5 && x <= ax1 + 5) return true;
      return false;
    }

    var lToneFine = gaussianBlurSep(luma, w, h, 1.0);
    var lMid = gaussianBlurSep(luma, w, h, 1.8);
    var lDesc = fastBlurWide(luma, w, h, 3.0);
    var lAmb = fastBlurWide(luma, w, h, 7.5);
    var inkFine = gaussianBlurSep(lInk, w, h, 1.0);
    var inkDesc = fastBlurWide(lInk, w, h, 3.0);
    var cas = gaussianBlurSep(ca, w, h, 1.15);
    var cbs = gaussianBlurSep(cb, w, h, 1.15);

    // 2. 2D 各向同性旧网点精准去网器
    var tex = new Float32Array(n);
    var lJxx = new Float32Array(n);
    var lJyy = new Float32Array(n);
    var lJxy = new Float32Array(n);
    for (var y = 1; y < h - 1; y++) {
      var row = y * w;
      for (var x = 1; x < w - 1; x++) {
        var i = row + x;
        if (Math.abs(luma[i] - lMid[i]) > 4.0) tex[i] = 1.0;
        var dx = 0.5 * (lToneFine[i + 1] - lToneFine[i - 1]);
        var dy = 0.5 * (lToneFine[i + w] - lToneFine[i - w]);
        lJxx[i] = dx * dx; lJyy[i] = dy * dy; lJxy[i] = dx * dy;
      }
    }
    var texFrac = fastBlurWide(tex, w, h, 5.0);
    var isoJxx = fastBlurWide(lJxx, w, h, 4.2);
    var isoJyy = fastBlurWide(lJyy, w, h, 4.2);
    var isoJxy = fastBlurWide(lJxy, w, h, 4.2);

    var htRaw = new Float32Array(n);
    for (var hi2 = 0; hi2 < n; hi2++) {
      var idf = isoJxx[hi2] - isoJyy[hi2];
      var cohL = Math.sqrt(idf * idf + 4.0 * isoJxy[hi2] * isoJxy[hi2]) / (isoJxx[hi2] + isoJyy[hi2] + 1.0);
      var isoGate = clampRange((0.44 - cohL) / 0.16, 0.0, 1.0);
      var grayGate = clampRange((242.0 - lDesc[hi2]) / 14.0, 0.0, 1.0) * clampRange((lDesc[hi2] - 82.0) / 22.0, 0.0, 1.0);
      htRaw[hi2] = clampRange((texFrac[hi2] - 0.40) / 0.18, 0.0, 1.0) * grayGate * isoGate;
    }
    var htW = fastBlurWide(htRaw, w, h, 3.0);

    var ls = new Float32Array(n);
    var lsTone = new Float32Array(n);
    for (var li = 0; li < n; li++) {
      var wgt = clampRange(htW[li] * 1.35, 0.0, 1.0);
      ls[li] = inkFine[li] * (1.0 - wgt) + inkDesc[li] * wgt;
      lsTone[li] = lToneFine[li] * (1.0 - wgt) + lDesc[li] * wgt;
    }

    // 3. 多通道结构张量与流场方向
    var jxx = new Float32Array(n);
    var jxy = new Float32Array(n);
    var jyy = new Float32Array(n);
    var gradFine = new Float32Array(n);
    for (var yt = 1; yt < h - 1; yt++) {
      var rwt = yt * w;
      for (var xt = 1; xt < w - 1; xt++) {
        var ti = rwt + xt;
        var lx = 0.5 * (ls[ti + 1] - ls[ti - 1]);
        var ly = 0.5 * (ls[ti + w] - ls[ti - w]);
        var ax = 0.5 * (cas[ti + 1] - cas[ti - 1]);
        var ay = 0.5 * (cas[ti + w] - cas[ti - w]);
        var bx = 0.5 * (cbs[ti + 1] - cbs[ti - 1]);
        var by = 0.5 * (cbs[ti + w] - cbs[ti - w]);
        gradFine[ti] = Math.sqrt(lx * lx + ly * ly);
        jxx[ti] = lx * lx + 2.4 * (ax * ax + bx * bx);
        jxy[ti] = lx * ly + 2.4 * (ax * ay + bx * by);
        jyy[ti] = ly * ly + 2.4 * (ay * ay + by * by);
      }
    }
    var sxx = gaussianBlurSep(jxx, w, h, 1.95);
    var sxy = gaussianBlurSep(jxy, w, h, 1.95);
    var syy = gaussianBlurSep(jyy, w, h, 1.95);
    var mxx = fastBlurWide(jxx, w, h, 5.5);
    var mxy = fastBlurWide(jxy, w, h, 5.5);
    var myy = fastBlurWide(jyy, w, h, 5.5);

    var cohFine = new Float32Array(n);
    var macroCoh = new Float32Array(n);
    var nxArr = new Float32Array(n);
    var nyArr = new Float32Array(n);

    for (var ei = 0; ei < n; ei++) {
      var tr = sxx[ei] + syy[ei];
      var df = sxx[ei] - syy[ei];
      var disc = Math.sqrt(df * df + 4.0 * sxy[ei] * sxy[ei]);
      cohFine[ei] = disc / (tr + 12.0);

      var mtr = mxx[ei] + myy[ei];
      var mdf = mxx[ei] - myy[ei];
      var mdisc = Math.sqrt(mdf * mdf + 4.0 * mxy[ei] * mxy[ei]);
      macroCoh[ei] = mdisc / (mtr + 12.0);

      var uDf = df, uSxy = sxy[ei], uDisc = disc;
      if (htW[ei] > 0.30) { uDf = mdf; uSxy = mxy[ei]; uDisc = mdisc; }
      var vx = uDf + uDisc, vy = 2.0 * uSxy;
      if (Math.abs(vx) + Math.abs(vy) < 1e-6) { vx = 2.0 * uSxy; vy = -uDf + uDisc; }
      var mag = Math.sqrt(vx * vx + vy * vy);
      if (mag > 1e-8) { nxArr[ei] = vx / mag; nyArr[ei] = vy / mag; }
      else { nxArr[ei] = 1.0; nyArr[ei] = 0.0; }
    }

    // 3b. 深色服饰金纹/亮边留白保护 + 瞳孔眼神光保护
    var catchlight = new Uint8Array(n);
    for (var ybg = 3; ybg < h - 3; ybg++) {
      var rwbg = ybg * w;
      for (var xbg = 3; xbg < w - 3; xbg++) {
        var bgi = rwbg + xbg;
        var blv = lToneFine[bgi];
        if (luma[bgi] >= 180.0) {
          var minNb = 255.0;
          for (var dy = -2; dy <= 2; dy += 2) {
            var rnb = (ybg + dy) * w;
            for (var dx = -2; dx <= 2; dx += 2) {
              var vv = lsTone[rnb + xbg + dx];
              if (vv < minNb) minNb = vv;
            }
          }
          if (minNb < iBlk + 24.0 && (luma[bgi] - minNb) > 52.0) {
            catchlight[bgi] = 1;
            continue;
          }
        }
        if (lAmb[bgi] < 118.0 && blv > lAmb[bgi] + 24.0 && blv > 76.0) {
          var bnx = nxArr[bgi], bny = nyArr[bgi];
          var bvp = bilerpJS(lToneFine, w, h, xbg + 2.4 * bnx, ybg + 2.4 * bny);
          var bvm = bilerpJS(lToneFine, w, h, xbg - 2.4 * bnx, ybg - 2.4 * bny);
          if (blv - Math.max(bvp, bvm) > 10.0 || (blv - lAmb[bgi] > 36.0 && blv > 96.0)) {
            catchlight[bgi] = 1;
          }
        }
      }
    }

    // 4. 书法实墨层（深黑墨 + 小尺度黑顶帽 + 锐边种子 Q 版宽色线填充）
    var cSmall = morphClose(ls, w, h, 4);
    var cLarge = morphClose(ls, w, h, 16);
    var gNear4 = morphMax(gradFine, w, h, 4);

    var solidBody = new Uint8Array(n);
    var strokeInk = new Uint8Array(n);
    var queue = new Int32Array(16384);
    var qTail = 0;

    for (var ys = 4; ys < h - 4; ys++) {
      var rws = ys * w;
      for (var xs = 4; xs < w - 4; xs++) {
        var si = rws + xs;
        if (catchlight[si] || isPadSeam(xs, ys)) continue;

        var rv = ls[si], rt = lsTone[si], hw = htW[si];
        var sChroma = Math.abs(cas[si]) + Math.abs(cbs[si]);
        var effInk = (sChroma > 10.0 && lAmb[si] < 105.0) ? iBlk * 0.66 : iBlk;
        if (rt < effInk && hw < 0.25) {
          var sharpDark = rt < effInk * 0.62 || (lAmb[si] - rt) > 15.0 || cohFine[si] > 0.52;
          if (sharpDark) {
            solidBody[si] = 1;
            if ((lAmb[si] - rt) > 18.0) strokeInk[si] = 1;
            continue;
          }
        }

        var topS = cSmall[si] - rv;
        if (hw < 0.20 && rv < 145.0 && topS >= dThr * 2.6 && gNear4[si] >= topS * 0.25) {
          solidBody[si] = 1;
          strokeInk[si] = 1;
          continue;
        }

        var topL = cLarge[si] - rv;
        if (hw < 0.15 && rt < 116.0 && topL >= 46.0 && gNear4[si] >= 12.5) {
          solidBody[si] = 1;
          strokeInk[si] = 1;
          queue = pushQ(queue, qTail++, si);
        }
      }
    }

    while (qTail > 0) {
      var cur = queue[--qTail];
      var cx0 = cur % w, cy0 = (cur / w) | 0;
      for (var dy2 = -1; dy2 <= 1; dy2++) {
        var ny2 = cy0 + dy2;
        if (ny2 < 4 || ny2 >= h - 4) continue;
        var nyw2 = ny2 * w;
        for (var dx2 = -1; dx2 <= 1; dx2++) {
          var nx2 = cx0 + dx2;
          if (nx2 < 4 || nx2 >= w - 4) continue;
          var ni2 = nyw2 + nx2;
          if (!solidBody[ni2] && !catchlight[ni2] && htW[ni2] < 0.18 && lsTone[ni2] < 120.0 && (cLarge[ni2] - ls[ni2]) >= 34.0) {
            solidBody[ni2] = 1;
            strokeInk[ni2] = 1;
            queue = pushQ(queue, qTail++, ni2);
          }
        }
      }
    }

    // 清理微小碎斑 (< 16px) 并做亚像素轮廓平滑
    var visS = new Uint8Array(n);
    var comp = [];
    for (var ci0 = 0; ci0 < n; ci0++) {
      if (!solidBody[ci0] || visS[ci0]) continue;
      visS[ci0] = 1;
      qTail = 0;
      queue = pushQ(queue, qTail++, ci0);
      comp.length = 0;
      while (qTail > 0) {
        var ccur = queue[--qTail];
        comp.push(ccur);
        var ccx = ccur % w, ccy = (ccur / w) | 0;
        for (var cdy = -1; cdy <= 1; cdy++) {
          var cny = ccy + cdy; if (cny < 0 || cny >= h) continue;
          var cnyw = cny * w;
          for (var cdx = -1; cdx <= 1; cdx++) {
            if (cdx === 0 && cdy === 0) continue;
            var cnx = ccx + cdx; if (cnx < 0 || cnx >= w) continue;
            var cni = cnyw + cnx;
            if (solidBody[cni] && !visS[cni]) {
              visS[cni] = 1;
              queue = pushQ(queue, qTail++, cni);
            }
          }
        }
      }
      if (comp.length < 16) {
        for (var ck = 0; ck < comp.length; ck++) {
          solidBody[comp[ck]] = 0;
          strokeInk[comp[ck]] = 0;
        }
      }
    }

    var bodyF = new Float32Array(n);
    for (var bi = 0; bi < n; bi++) if (solidBody[bi]) bodyF[bi] = 1.0;
    var bodyBlur = gaussianBlurSep(bodyF, w, h, 0.95);
    for (var bi2 = 0; bi2 < n; bi2++) {
      solidBody[bi2] = (!catchlight[bi2] && bodyBlur[bi2] >= 0.45) ? 1 : 0;
    }

    var deepSolid = new Uint8Array(n);
    for (var yd = 2; yd < h - 2; yd++) {
      var rwd = yd * w;
      for (var xd = 2; xd < w - 2; xd++) {
        if (!solidBody[rwd + xd]) continue;
        var allS = 1;
        for (var ddy = -2; ddy <= 2 && allS; ddy++) {
          var drw = (yd + ddy) * w;
          for (var ddx = -2; ddx <= 2; ddx++) {
            if (!solidBody[drw + xd + ddx]) { allS = 0; break; }
          }
        }
        deepSolid[rwd + xd] = allS;
      }
    }

    // 5. 法向脊线 (FDoG) + 路径单调异色阶跃边缘
    var rawRidge = new Float32Array(n);
    var rawStep = new Float32Array(n);
    var sL = new Float32Array(7), sA = new Float32Array(7), sB = new Float32Array(7);

    for (var yr = 11; yr < h - 11; yr++) {
      var rwr = yr * w;
      for (var xr = 11; xr < w - 11; xr++) {
        var ri = rwr + xr;
        if (catchlight[ri] || deepSolid[ri] || isPadSeam(xr, yr)) continue;
        var nx = nxArr[ri], ny = nyArr[ri];
        var cf = cohFine[ri], mc = macroCoh[ri], hw2 = htW[ri];
        var effCoh = cf * (1.0 - hw2) + Math.min(cf, mc * 1.05) * hw2;

        var c0 = ls[ri];
        var p1 = bilerpJS(ls, w, h, xr + 1.6 * nx, yr + 1.6 * ny);
        var m1 = bilerpJS(ls, w, h, xr - 1.6 * nx, yr - 1.6 * ny);
        var p2 = bilerpJS(ls, w, h, xr + 3.0 * nx, yr + 3.0 * ny);
        var m2 = bilerpJS(ls, w, h, xr - 3.0 * nx, yr - 3.0 * ny);
        var p3 = bilerpJS(ls, w, h, xr + 4.6 * nx, yr + 4.6 * ny);
        var m3 = bilerpJS(ls, w, h, xr - 4.6 * nx, yr - 4.6 * ny);

        var surr = 0.22 * (p1 + m1) + 0.18 * (p2 + m2) + 0.10 * (p3 + m3);
        var dog = surr - c0;
        var sideP = Math.max(p1, p2, p3);
        var sideM = Math.max(m1, m2, m3);
        var symNarrow = Math.min(sideP, sideM) - c0;

        if (dog > 0.8 && symNarrow > 1.2) {
          var pWide = bilerpJS(ls, w, h, xr + 10.5 * nx, yr + 10.5 * ny);
          var mWide = bilerpJS(ls, w, h, xr - 10.5 * nx, yr - 10.5 * ny);
          var symWide = Math.min(Math.max(sideP, pWide), Math.max(sideM, mWide)) - c0;
          var ridgeFocus = clampRange((symNarrow / (symWide + 3.5) - 0.36) / 0.22, 0.0, 1.0);
          var cohBoost = clampRange((effCoh - 0.25) / 0.32, 0.0, 1.0);
          if (hw2 > 0.25 && mc < 0.42) cohBoost = 0.0;

          var q1 = bilerpJS(ls, w, h, xr - 2.8 * ny, yr + 2.8 * nx);
          var q2 = bilerpJS(ls, w, h, xr + 2.8 * ny, yr - 2.8 * nx);
          var isoDot = Math.min(q1, q2) - c0;
          if (isoDot > dThr * 1.25 && symNarrow > dThr * 1.25 && lAmb[ri] > 190 && hw2 < 0.08) {
            cohBoost = 1.0; ridgeFocus = 1.0;
          }
          rawRidge[ri] = Math.sqrt(dog * symNarrow) * ridgeFocus * cohBoost * (1.0 - 0.35 * hw2);
        }

        if (effCoh > 0.32 && hw2 < 0.22 && !solidBody[ri]) {
          var hasSolidNear = false;
          for (var k = -3; k <= 3; k++) {
            var offD = k * 1.6;
            var sx = xr + offD * nx, sy = yr + offD * ny;
            sL[k + 3] = bilerpJS(ls, w, h, sx, sy);
            sA[k + 3] = bilerpJS(cas, w, h, sx, sy);
            sB[k + 3] = bilerpJS(cbs, w, h, sx, sy);
            var ix = Math.round(sx), iy = Math.round(sy);
            if (ix >= 0 && ix < w && iy >= 0 && iy < h) {
              var sni = iy * w + ix;
              if (solidBody[sni] || (cSmall[sni] - ls[sni]) > dThr * 1.35) hasSolidNear = true;
            }
          }
          if (!hasSolidNear) {
            var fds = [-6.5, 6.5];
            for (var fi = 0; fi < 2; fi++) {
              var ix2 = Math.round(xr + fds[fi] * nx), iy2 = Math.round(yr + fds[fi] * ny);
              if (ix2 >= 0 && ix2 < w && iy2 >= 0 && iy2 < h && solidBody[iy2 * w + ix2]) {
                if (sL[3] > 235 || Math.max(sL[2], sL[4]) > 240) hasSolidNear = true;
              }
            }
          }
          if (hasSolidNear) continue;

          var dlF = sL[4] - sL[2], daF = sA[4] - sA[2], dbF = sB[4] - sB[2];
          var gFine = Math.sqrt(dlF * dlF + 2.8 * (daF * daF + dbF * dbF));

          var dlM = sL[6] - sL[0], daM = sA[6] - sA[0], dbM = sB[6] - sB[0];
          var gMid = Math.sqrt(dlM * dlM + 2.8 * (daM * daM + dbM * dbM));

          var dlB = bilerpJS(ls, w, h, xr + 9.5 * nx, yr + 9.5 * ny) - bilerpJS(ls, w, h, xr - 9.5 * nx, yr - 9.5 * ny);
          var daB = bilerpJS(cas, w, h, xr + 9.5 * nx, yr + 9.5 * ny) - bilerpJS(cas, w, h, xr - 9.5 * nx, yr - 9.5 * ny);
          var dbB = bilerpJS(cbs, w, h, xr + 9.5 * nx, yr + 9.5 * ny) - bilerpJS(cbs, w, h, xr - 9.5 * nx, yr - 9.5 * ny);
          var gBokeh = Math.sqrt(dlB * dlB + 2.8 * (daB * daB + dbB * dbB));

          var totalVar = 0.0;
          for (var kv = 1; kv <= 6; kv++) {
            var ddL = sL[kv] - sL[kv - 1], ddA = sA[kv] - sA[kv - 1], ddB = sB[kv] - sB[kv - 1];
            totalVar += Math.sqrt(ddL * ddL + 2.8 * (ddA * ddA + ddB * ddB));
          }
          var monoW = clampRange((gMid / (totalVar + 1.8) - 0.70) / 0.16, 0.0, 1.0);
          if (monoW <= 0) continue;

          var gRef = Math.max(gMid, gBokeh * 0.88);
          var focusW = clampRange((gFine / (gRef + 3.8) - 0.38) / 0.20, 0.0, 1.0);
          var cohW = clampRange((effCoh - 0.32) / 0.26, 0.0, 1.0);
          if (focusW > 0 && cohW > 0) {
            rawStep[ri] = gFine * 0.52 * monoW * focusW * cohW;
          }
        }
      }
    }

    // 6. 11 点曲线切向流场积分 (ETF) —— 空域跳过优化（零损失提速 10 倍）
    var rawAny = new Float32Array(n);
    for (var ai = 0; ai < n; ai++) rawAny[ai] = rawRidge[ai] + rawStep[ai];
    var nearActive = morphMax(rawAny, w, h, 5);

    var flowRidge = new Float32Array(n);
    var flowStep = new Float32Array(n);
    var tWeights = [1.0, 0.92, 0.76, 0.56, 0.36, 0.20];

    for (var yf = 8; yf < h - 8; yf++) {
      var rwf = yf * w;
      for (var xf = 8; xf < w - 8; xf++) {
        var fi2 = rwf + xf;
        if (nearActive[fi2] <= 0.2 || deepSolid[fi2] || isPadSeam(xf, yf)) continue;
        var accR = rawRidge[fi2], accS = rawStep[fi2], wSum = 1.0;
        for (var dir = -1.0; dir <= 1.0; dir += 2.0) {
          var cx = xf, cy = yf;
          var ptx = -nyArr[fi2] * dir, pty = nxArr[fi2] * dir;
          for (var st = 1; st <= 5; st++) {
            cx += ptx; cy += pty;
            var ix3 = Math.round(cx), iy3 = Math.round(cy);
            if (ix3 < 3 || ix3 >= w - 3 || iy3 < 3 || iy3 >= h - 3) break;
            var wt = tWeights[st];
            accR += bilerpJS(rawRidge, w, h, cx, cy) * wt;
            accS += bilerpJS(rawStep, w, h, cx, cy) * wt;
            wSum += wt;
            var ni3 = iy3 * w + ix3;
            var ntx = -nyArr[ni3], nty = nxArr[ni3];
            if (ntx * ptx + nty * pty < 0) { ntx = -ntx; nty = -nty; }
            ptx = ntx; pty = nty;
          }
        }
        flowRidge[fi2] = accR / wSum;
        flowStep[fi2] = accS / wSum;
      }
    }

    var combScore = new Float32Array(n);
    var ds3 = [1.6, 3.2, 4.8];
    for (var yc = 8; yc < h - 8; yc++) {
      var rwc = yc * w;
      for (var xc = 8; xc < w - 8; xc++) {
        var ci2 = rwc + xc;
        if (nearActive[ci2] <= 0.2) continue;
        var nx3 = nxArr[ci2], ny3 = nyArr[ci2];
        var r0 = flowRidge[ci2], rNear = r0;
        for (var di2 = 0; di2 < 3; di2++) {
          var d3 = ds3[di2];
          var rp = bilerpJS(flowRidge, w, h, xc + d3 * nx3, yc + d3 * ny3);
          var rm = bilerpJS(flowRidge, w, h, xc - d3 * nx3, yc - d3 * ny3);
          if (rp > rNear) rNear = rp;
          if (rm > rNear) rNear = rm;
        }
        var s0 = rNear > dThr * 0.42 ? 0.0 : flowStep[ci2];
        combScore[ci2] = s0 > r0 ? s0 : r0;
      }
    }

    // 7. 亚像素非极大值抑制 + 双阈值迟滞追踪 + 14px 切向断线桥接
    var skelPeak = new Float32Array(n);
    var tLow = dThr * 0.34;
    for (var yn = 8; yn < h - 8; yn++) {
      var rwn = yn * w;
      for (var xn = 8; xn < w - 8; xn++) {
        var ni4 = rwn + xn;
        var vn = combScore[ni4];
        if (vn < tLow || catchlight[ni4] || deepSolid[ni4]) continue;
        var nx4 = nxArr[ni4], ny4 = nyArr[ni4];
        var vp1 = bilerpJS(combScore, w, h, xn + 1.2 * nx4, yn + 1.2 * ny4);
        var vm1 = bilerpJS(combScore, w, h, xn - 1.2 * nx4, yn - 1.2 * ny4);
        var vp2 = bilerpJS(combScore, w, h, xn + 2.3 * nx4, yn + 2.3 * ny4);
        var vm2 = bilerpJS(combScore, w, h, xn - 2.3 * nx4, yn - 2.3 * ny4);
        if (vn >= vp1 && vn >= vm1 && vn >= vp2 * 0.97 && vn >= vm2 * 0.97) {
          skelPeak[ni4] = vn;
        }
      }
    }

    var skel = new Uint8Array(n);
    qTail = 0;
    for (var hi3 = 0; hi3 < n; hi3++) {
      if (skelPeak[hi3] >= dThr * (1.0 + 0.35 * htW[hi3])) {
        skel[hi3] = 1;
        queue = pushQ(queue, qTail++, hi3);
      }
    }
    while (qTail > 0) {
      var hcur = queue[--qTail];
      var hcx = hcur % w, hcy = (hcur / w) | 0;
      for (var hdy = -1; hdy <= 1; hdy++) {
        var hny = hcy + hdy; if (hny < 1 || hny >= h - 1) continue;
        var hnyw = hny * w;
        for (var hdx = -1; hdx <= 1; hdx++) {
          if (hdx === 0 && hdy === 0) continue;
          var hnx = hcx + hdx; if (hnx < 1 || hnx >= w - 1) continue;
          var hni = hnyw + hnx;
          if (!skel[hni] && skelPeak[hni] >= tLow * (1.0 + 0.5 * htW[hni])) {
            skel[hni] = 1;
            queue = pushQ(queue, qTail++, hni);
          }
        }
      }
    }

    var endpoints = [];
    for (var ye = 8; ye < h - 8; ye++) {
      var rwe = ye * w;
      for (var xe = 8; xe < w - 8; xe++) {
        var epi = rwe + xe;
        if (!skel[epi]) continue;
        var nb = 0;
        for (var edy = -1; edy <= 1; edy++) {
          var erw = (ye + edy) * w;
          for (var edx = -1; edx <= 1; edx++) {
            if ((edx !== 0 || edy !== 0) && (skel[erw + xe + edx] || solidBody[erw + xe + edx])) nb++;
          }
        }
        if (nb === 1) endpoints.push(epi);
      }
    }

    for (var ei2 = 0; ei2 < endpoints.length; ei2++) {
      var ep = endpoints[ei2];
      var ex = ep % w, ey = (ep / w) | 0;
      var prevX = ex, prevY = ey, curX = ex, curY = ey;
      for (var ws = 0; ws < 3; ws++) {
        var fnd = false;
        for (var wdy = -1; wdy <= 1 && !fnd; wdy++) {
          for (var wdx = -1; wdx <= 1 && !fnd; wdx++) {
            if (wdx === 0 && wdy === 0) continue;
            var wx2 = curX + wdx, wy2 = curY + wdy;
            if (wx2 === prevX && wy2 === prevY) continue;
            if (skel[wy2 * w + wx2] || solidBody[wy2 * w + wx2]) {
              prevX = curX; prevY = curY; curX = wx2; curY = wy2; fnd = true;
            }
          }
        }
        if (!fnd) break;
      }
      var tx = ex - curX, ty = ey - curY;
      var tlen = Math.sqrt(tx * tx + ty * ty);
      if (tlen > 0.5) { tx /= tlen; ty /= tlen; }
      else { tx = -nyArr[ep]; ty = nxArr[ep]; }

      var bestDist = 9999, bestIdx = -1;
      for (var bdy = -14; bdy <= 14; bdy++) {
        var ty2 = ey + bdy; if (ty2 < 4 || ty2 >= h - 4) continue;
        var ty2w = ty2 * w;
        for (var bdx = -14; bdx <= 14; bdx++) {
          var d2 = bdx * bdx + bdy * bdy;
          if (d2 < 4 || d2 > 196) continue;
          var tx2 = ex + bdx; if (tx2 < 4 || tx2 >= w - 4) continue;
          var dist = Math.sqrt(d2);
          var cosA = (bdx * tx + bdy * ty) / dist;
          if (cosA < (dist > 8.0 ? 0.86 : 0.75)) continue;
          var bni = ty2w + tx2;
          if (skel[bni] || solidBody[bni]) {
            if (dist > 7.0 && skel[bni]) {
              var ttx = -nyArr[bni], tty = nxArr[bni];
              if (Math.abs((bdx * ttx + bdy * tty) / dist) < 0.75) continue;
            }
            if (d2 < bestDist) { bestDist = d2; bestIdx = bni; }
          }
        }
      }
      if (bestIdx >= 0) {
        var bx2 = bestIdx % w, by2 = (bestIdx / w) | 0;
        var steps = Math.max(Math.abs(bx2 - ex), Math.abs(by2 - ey));
        for (var s = 1; s < steps; s++) {
          var mx = ex + Math.round(((bx2 - ex) * s) / steps);
          var my = ey + Math.round(((by2 - ey) * s) / steps);
          var mi = my * w + mx;
          if (!catchlight[mi] && !isPadSeam(mx, my)) {
            skel[mi] = 1;
            if (skelPeak[mi] < dThr * 0.85) skelPeak[mi] = dThr * 0.85;
          }
        }
      }
    }

    // 8. 滤除孤立短碎毛刺 (< 18px)，保留美人痣/鼻尖点
    var visited = new Uint8Array(n);
    for (var pi = 0; pi < n; pi++) {
      if (!skel[pi] || visited[pi]) continue;
      visited[pi] = 1;
      qTail = 0;
      queue = pushQ(queue, qTail++, pi);
      comp.length = 0;
      var touchesSolid = false, maxP = 0.0;
      var minX = pi % w, maxX = minX, minY = (pi / w) | 0, maxY = minY;
      while (qTail > 0) {
        var pcur = queue[--qTail];
        comp.push(pcur);
        if (skelPeak[pcur] > maxP) maxP = skelPeak[pcur];
        var pcx = pcur % w, pcy = (pcur / w) | 0;
        if (pcx < minX) minX = pcx; if (pcx > maxX) maxX = pcx;
        if (pcy < minY) minY = pcy; if (pcy > maxY) maxY = pcy;
        for (var pdy = -1; pdy <= 1; pdy++) {
          var pny = pcy + pdy; if (pny < 0 || pny >= h) continue;
          var pnyw = pny * w;
          for (var pdx = -1; pdx <= 1; pdx++) {
            if (pdx === 0 && pdy === 0) continue;
            var pnx = pcx + pdx; if (pnx < 0 || pnx >= w) continue;
            var pni = pnyw + pnx;
            if (solidBody[pni]) touchesSolid = true;
            if (skel[pni] && !visited[pni]) {
              visited[pni] = 1;
              queue = pushQ(queue, qTail++, pni);
            }
          }
        }
      }
      var pspan = Math.max(maxX - minX + 1, maxY - minY + 1);
      var mcx = (minX + maxX) >> 1, mcy = (minY + maxY) >> 1;
      var midI = mcy * w + mcx;
      if (!touchesSolid && comp.length < 16 && pspan < 14) {
        var isCleanDot = maxP >= dThr * 1.45 && lAmb[midI] > 195 && ls[midI] < 185 && htW[midI] < 0.08;
        if (!isCleanDot) {
          for (var pk = 0; pk < comp.length; pk++) skel[comp[pk]] = 0;
        }
      } else if (!touchesSolid && skinSmooth[midI] > 0.65 && pspan <= 15 && comp.length <= 40 && lsTone[midI] > 165.0) {
        for (var pk2 = 0; pk2 < comp.length; pk2++) skel[comp[pk2]] = 0;
      }
    }

    // 9. 平滑密度自适应亚像素 SVG 胶囊笔刷渲染（外轮廓扎实 + 全身小脸/五官/手指平滑收细不糊团）
    var skelF = new Float32Array(n);
    for (var sfi = 0; sfi < n; sfi++) if (skel[sfi]) skelF[sfi] = 1.0;
    var skelDen = fastBlurWide(skelF, w, h, 6.5);
    var tipDist = new Uint8Array(n);
    tipDist.fill(10);
    var epQ = new Int32Array(n);
    var eqHead = 0, eqTail = 0;
    for (var yt2 = 1; yt2 < h - 1; yt2++) {
      var rwt2 = yt2 * w;
      for (var xt2 = 1; xt2 < w - 1; xt2++) {
        var ti2 = rwt2 + xt2;
        if (!skel[ti2]) continue;
        var tnb = 0, hasSol = false;
        for (var tdy = -1; tdy <= 1; tdy++) {
          var trw = (yt2 + tdy) * w;
          for (var tdx = -1; tdx <= 1; tdx++) {
            if (tdx === 0 && tdy === 0) continue;
            var tni = trw + xt2 + tdx;
            if (skel[tni]) tnb++;
            if (solidBody[tni]) hasSol = true;
          }
        }
        if (tnb <= 1 && !hasSol) {
          tipDist[ti2] = 0;
          epQ[eqTail++] = ti2;
        }
      }
    }
    while (eqHead < eqTail) {
      var tcur = epQ[eqHead++];
      var td = tipDist[tcur];
      if (td >= 3) continue;
      var tcx = tcur % w, tcy = (tcur / w) | 0;
      for (var tdy2 = -1; tdy2 <= 1; tdy2++) {
        var tnyw = (tcy + tdy2) * w;
        for (var tdx2 = -1; tdx2 <= 1; tdx2++) {
          var tni2 = tnyw + tcx + tdx2;
          if (skel[tni2] && tipDist[tni2] > td + 1) {
            tipDist[tni2] = td + 1;
            epQ[eqTail++] = tni2;
          }
        }
      }
    }

    var smoothPeak = new Float32Array(n);
    for (var ysp = 1; ysp < h - 1; ysp++) {
      var rwsp = ysp * w;
      for (var xsp = 1; xsp < w - 1; xsp++) {
        var spi = rwsp + xsp;
        if (!skel[spi]) continue;
        var sumP = skelPeak[spi] * 2.0, cntP = 2.0;
        for (var sdy = -1; sdy <= 1; sdy++) {
          var srw = (ysp + sdy) * w;
          for (var sdx = -1; sdx <= 1; sdx++) {
            if ((sdx !== 0 || sdy !== 0) && skel[srw + xsp + sdx]) {
              sumP += skelPeak[srw + xsp + sdx];
              cntP += 1.0;
            }
          }
        }
        smoothPeak[spi] = sumP / cntP;
      }
    }

    var baseR = 1.68, strongR = 1.98;
    if (mBold === 0) { baseR = 1.05; strongR = 1.25; }
    else if (mBold === 1) { baseR = 1.35; strongR = 1.60; }
    else if (mBold >= 3) { baseR = 2.05; strongR = 2.40; }
    var minThermalR = baseR * 0.84;

    var inkField = new Float32Array(n);
    function stampDisk(scx, scy, rad) {
      var x0 = Math.max(0, Math.floor(scx - rad - 0.6));
      var x1 = Math.min(w - 1, Math.ceil(scx + rad + 0.6));
      var y0 = Math.max(0, Math.floor(scy - rad - 0.6));
      var y1 = Math.min(h - 1, Math.ceil(scy + rad + 0.6));
      for (var py = y0; py <= y1; py++) {
        var dy3 = py - scy, row3 = py * w;
        for (var px = x0; px <= x1; px++) {
          var dx3 = px - scx;
          var cov = rad + 0.5 - Math.sqrt(dx3 * dx3 + dy3 * dy3);
          if (cov > inkField[row3 + px]) inkField[row3 + px] = cov;
        }
      }
    }

    var capDirs = [[1, 1], [-1, 1], [1, 0], [0, 1]];
    for (var yk = 1; yk < h - 1; yk++) {
      var rwk = yk * w;
      for (var xk = 1; xk < w - 1; xk++) {
        var ki = rwk + xk;
        if (!skel[ki]) continue;
        var kt = clampRange((smoothPeak[ki] - dThr) / (dThr * 2.2), 0.0, 1.0);
        var krad = baseR + kt * (strongR - baseR);
        var denSlim = clampRange((skelDen[ki] - 0.06) / 0.14, 0.0, 1.0);
        krad *= 1.0 - 0.12 * denSlim;
        if (tipDist[ki] < 3) krad *= 0.84 + 0.055 * tipDist[ki];
        if (krad < minThermalR) krad = minThermalR;
        stampDisk(xk, yk, krad);
        for (var cdi = 0; cdi < 4; cdi++) {
          var knx = xk + capDirs[cdi][0], kny = yk + capDirs[cdi][1];
          if (skel[kny * w + knx]) {
            stampDisk(xk + 0.5 * capDirs[cdi][0], yk + 0.5 * capDirs[cdi][1], krad);
          }
        }
      }
    }

    var inkOut = new Uint8Array(n);
    var haloMask = new Uint8Array(n);
    for (var oi2 = 0; oi2 < n; oi2++) {
      if (catchlight[oi2]) continue;
      if (solidBody[oi2]) {
        inkOut[oi2] = 1;
        if (strokeInk[oi2]) haloMask[oi2] = 1;
      }
      if (inkField[oi2] >= 0.5) {
        inkOut[oi2] = 1;
        haloMask[oi2] = 1;
      }
    }

    if (!useTone) {
      writeBinaryMask(img, inkOut, invert);
      return;
    }

    // 10. 墨迹隔离测灰 + 全阶深浅 45° 正统日漫旋转斜网点
    var out = new Uint8Array(inkOut);
    var inkFringe = new Uint8Array(n);
    for (var yfr = 0; yfr < h; yfr++) {
      var rwfr = yfr * w;
      for (var xfr = 0; xfr < w; xfr++) {
        if (!inkOut[rwfr + xfr]) continue;
        for (var fdy = -2; fdy <= 2; fdy++) {
          var fny = yfr + fdy; if (fny < 0 || fny >= h) continue;
          var fnyw = fny * w;
          for (var fdx = -2; fdx <= 2; fdx++) {
            var fnx = xfr + fdx;
            if (fnx >= 0 && fnx < w) inkFringe[fnyw + fnx] = 1;
          }
        }
      }
    }

    var intHalo = new Int32Array((h + 1) * stride);
    var intTSum = new Float64Array((h + 1) * stride);
    var intTCnt = new Int32Array((h + 1) * stride);
    for (var yig = 0; yig < h; yig++) {
      var rh = 0, rc = 0, rs = 0.0, yigw = yig * w;
      var cRow = (yig + 1) * stride, pRow = yig * stride;
      for (var xig = 0; xig < w; xig++) {
        var igi = yigw + xig;
        if (haloMask[igi]) rh++;
        if (!inkFringe[igi]) { rs += lsTone[igi]; rc++; }
        intHalo[cRow + xig + 1] = intHalo[pRow + xig + 1] + rh;
        intTSum[cRow + xig + 1] = intTSum[pRow + xig + 1] + rs;
        intTCnt[cRow + xig + 1] = intTCnt[pRow + xig + 1] + rc;
      }
    }

    var invSqrt2 = 0.7071067811865475;
    var freq = (2.0 * Math.PI) / tPitch;
    var toneLow = iBlk * 0.65;
    var toneSpan = Math.max(30.0, tCut - toneLow);

    for (var yo = 0; yo < h; yo++) {
      var yow = yo * w;
      var hy0 = Math.max(0, yo - 1), hy1 = Math.min(h - 1, yo + 1);
      var ty0 = Math.max(0, yo - 5), ty1 = Math.min(h - 1, yo + 5);
      for (var xo = 0; xo < w; xo++) {
        var oidx = yow + xo;
        if (inkOut[oidx] || catchlight[oidx]) continue;
        if (skinSmooth[oidx] > 0.45 && lsTone[oidx] >= 202.0) continue;

        var tx0 = Math.max(0, xo - 5), tx1 = Math.min(w - 1, xo + 5);
        var tcnt = intTCnt[(ty1 + 1) * stride + tx1 + 1] - intTCnt[ty0 * stride + tx1 + 1]
                 - intTCnt[(ty1 + 1) * stride + tx0] + intTCnt[ty0 * stride + tx0];
        var surfL = tcnt > 0
          ? (intTSum[(ty1 + 1) * stride + tx1 + 1] - intTSum[ty0 * stride + tx1 + 1]
           - intTSum[(ty1 + 1) * stride + tx0] + intTSum[ty0 * stride + tx0]) / tcnt
          : lsTone[oidx];

        if (surfL > 125.0) {
          var hx0 = Math.max(0, xo - 1), hx1 = Math.min(w - 1, xo + 1);
          var nearHalo = intHalo[(hy1 + 1) * stride + hx1 + 1] - intHalo[hy0 * stride + hx1 + 1]
                       - intHalo[(hy1 + 1) * stride + hx0] + intHalo[hy0 * stride + hx0];
          if (nearHalo > 0) continue;
        }

        var chroma = Math.abs(cas[oidx]) + Math.abs(cbs[oidx]);
        var effCut = (chroma < 3.8 && htW[oidx] < 0.15) ? Math.min(tCut, 224.0) : tCut;
        if (surfL >= effCut) continue;

        var t = clampRange((effCut - surfL) / toneSpan, 0.0, 1.0);
        var tCurve = Math.pow(t, 1.32);
        if (tCurve < 0.045) continue;

        var duty = 0.145 + tCurve * 0.72;
        if (surfL < 38.0) { out[oidx] = 1; continue; }
        if (duty > 0.85) duty = 0.85;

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
