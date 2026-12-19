/* 蜜雪杯贴 · 编辑器算法层（浏览器端）
 *
 * 图片处理方式移植自 DiheMoe/heyteago-diy（喜茶杯贴 DIY）的
 * web/features/editor/canvas（pixels.ts / render.ts / model/settings.ts）：
 *   - 二值化：亮度 >= 明暗分界 → 白，否则黑
 *   - 点阵化：分块取平均亮度，按图案顺序点亮点（模拟印刷网点），过暗整块涂黑
 *   - 大津法：从亮度直方图自动选明暗分界
 *   - 取景：适配方式(contain/cover) + 顺时针旋转 90° + 位移
 *
 * 与参考实现只有两处差异，都是蜜雪格式的硬要求：
 *   1) 画布 900×1230（参考是 596×832）
 *   2) **不做品牌底色上色**：参考里 paintBackground 把白换成 #EEEEEE，
 *      蜜雪要求每点纯黑或纯白（1-bit 灰度 PNG），所以白就保持 255。
 */
(function (global) {
  "use strict";

  var CUP_WIDTH = 900;
  var CUP_HEIGHT = 1230;
  // 明暗分界滑块范围（参考实现一致）
  var BINARY_THRESHOLD = { min: 60, max: 220, step: 5 };
  // 原图短边超过它就缩成工作副本：画布上每个像素至少对应 2 个原图像素
  var MAX_WORKING_SHORT_SIDE = 2 * CUP_HEIGHT;

  // 明暗分界吸附到滑块步长（参考实现的 snapBinaryThreshold）
  function snapBinaryThreshold(value) {
    var min = BINARY_THRESHOLD.min, max = BINARY_THRESHOLD.max, step = BINARY_THRESHOLD.step;
    return Math.min(max, Math.max(min, Math.round(value / step) * step));
  }

  function clampByte(v) { return v < 0 ? 0 : v > 255 ? 255 : v; }
  function clamp01(v) { return v < 0 ? 0 : v > 1 ? 1 : v; }

  function luminance(data, i) {
    return data[i] * 0.299 + data[i + 1] * 0.587 + data[i + 2] * 0.114;
  }

  /* ---------- 像素运算 ---------- */

  // 二值化：亮度 >= 阈值的像素变白，其余变黑（alpha 不动）。
  function applyBinaryThreshold(img, threshold) {
    var limit = clampByte(Math.round(threshold));
    var data = img.data;
    for (var i = 0; i < data.length; i += 4) {
      var value = luminance(data, i) >= limit ? 255 : 0;
      data[i] = data[i + 1] = data[i + 2] = value;
    }
  }

  // 点阵化：按 blockSize 分块，块内平均亮度映射为白像素数量，
  // 按图案顺序点亮，模拟网点印刷效果。亮度低于阈值（过暗）整块涂黑。
  function applyDotMatrix(img, density, threshold, pattern) {
    var blockSize = Math.max(2, Math.min(32, Math.round(density)));
    var limit = clampByte(Math.round(threshold));
    var data = img.data, width = img.width, height = img.height;

    for (var y = 0; y < height; y += blockSize) {
      var blockHeight = Math.min(blockSize, height - y);
      for (var x = 0; x < width; x += blockSize) {
        var blockWidth = Math.min(blockSize, width - x);
        var pixelCount = blockWidth * blockHeight;
        if (!pixelCount) continue;

        var graySum = 0;
        for (var oy = 0; oy < blockHeight; oy++) {
          for (var ox = 0; ox < blockWidth; ox++) {
            graySum += luminance(data, ((y + oy) * width + (x + ox)) * 4);
          }
        }
        var gray = graySum / pixelCount;

        if (255 - gray >= limit) { fillBlock(data, width, x, y, blockWidth, blockHeight, 0); continue; }

        var whitePixels = Math.round(clamp01(gray / 255) * pixelCount);
        var order = dotPatternOrder(blockWidth, blockHeight, pattern);
        for (var i = 0; i < pixelCount; i++) {
          var local = order[i];
          var idx = ((y + Math.floor(local / blockWidth)) * width + (x + (local % blockWidth))) * 4;
          var value = i < whitePixels ? 255 : 0;
          data[idx] = data[idx + 1] = data[idx + 2] = value;
        }
      }
    }
  }

  function fillBlock(data, width, startX, startY, blockWidth, blockHeight, value) {
    for (var oy = 0; oy < blockHeight; oy++) {
      for (var ox = 0; ox < blockWidth; ox++) {
        var idx = ((startY + oy) * width + (startX + ox)) * 4;
        data[idx] = data[idx + 1] = data[idx + 2] = value;
      }
    }
  }

  // 亮度直方图：256 档
  function luminanceHistogram(img) {
    var hist = new Uint32Array(256);
    var data = img.data;
    for (var i = 0; i < data.length; i += 4) hist[clampByte(Math.round(luminance(data, i)))]++;
    return hist;
  }

  // 大津法：把像素按亮度分成暗(<= t)、亮(> t) 两类，取两类间方差最大的 t。
  // 多个 t 一样好时取它们的正中；只有一种亮度时返回 null。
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

  /* ---------- 网点图案 ---------- */

  var patternCache = {};

  // 块内像素点亮顺序：靠前的先变白
  function dotPatternOrder(width, height, pattern) {
    var key = pattern + ":" + width + "x" + height;
    if (patternCache[key]) return patternCache[key];
    var builder =
      pattern === "diamond" ? buildDiamond :
      pattern === "cross" ? buildCross :
      pattern === "grid" ? buildGrid : buildCircle;
    var order = builder(width, height);
    patternCache[key] = order;
    return order;
  }

  // 圆形网点：离圆心近的先点亮，同距按极角排序
  function buildCircle(width, height) {
    var cx = (width - 1) / 2, cy = (height - 1) / 2, entries = [];
    for (var y = 0; y < height; y++) {
      for (var x = 0; x < width; x++) {
        var dx = x - cx, dy = y - cy;
        entries.push({ index: y * width + x, dist: dx * dx + dy * dy, angle: Math.atan2(dy, dx) });
      }
    }
    entries.sort(function (a, b) { return a.dist === b.dist ? a.angle - b.angle : a.dist - b.dist; });
    return toOrder(entries);
  }

  // 菱形网点：曼哈顿距离近的先点亮
  function buildDiamond(width, height) {
    var cx = (width - 1) / 2, cy = (height - 1) / 2, entries = [];
    for (var y = 0; y < height; y++) {
      for (var x = 0; x < width; x++) {
        entries.push({
          index: y * width + x,
          priority: Math.abs(x - cx) + Math.abs(y - cy),
          angle: Math.atan2(y - cy, x - cx)
        });
      }
    }
    entries.sort(function (a, b) { return a.priority === b.priority ? a.angle - b.angle : a.priority - b.priority; });
    return toOrder(entries);
  }

  // 十字网点：切比雪夫距离分层，同层先点轴向位置
  function buildCross(width, height) {
    var cx = (width - 1) / 2, cy = (height - 1) / 2, entries = [];
    for (var y = 0; y < height; y++) {
      for (var x = 0; x < width; x++) {
        var dx = Math.abs(x - cx), dy = Math.abs(y - cy);
        entries.push({ index: y * width + x, radius: Math.max(dx, dy), axisBias: Math.abs(dx - dy) });
      }
    }
    entries.sort(function (a, b) { return a.radius === b.radius ? b.axisBias - a.axisBias : a.radius - b.radius; });
    return toOrder(entries);
  }

  // 方格网点：切比雪夫距离逐层外扩，同层按极角排序
  function buildGrid(width, height) {
    var cx = (width - 1) / 2, cy = (height - 1) / 2, entries = [];
    for (var y = 0; y < height; y++) {
      for (var x = 0; x < width; x++) {
        entries.push({
          index: y * width + x,
          radius: Math.max(Math.abs(x - cx), Math.abs(y - cy)),
          angle: Math.atan2(y - cy, x - cx)
        });
      }
    }
    entries.sort(function (a, b) { return a.radius === b.radius ? a.angle - b.angle : a.radius - b.radius; });
    return toOrder(entries);
  }

  function toOrder(entries) {
    var order = new Uint16Array(entries.length);
    for (var i = 0; i < entries.length; i++) order[i] = entries[i].index;
    return order;
  }

  /* ---------- 取景 ---------- */

  // 旋转后图像的逻辑尺寸（90/270 时宽高互换）
  function rotatedSize(image, rotate) {
    return rotate % 180 !== 0 ? { w: image.height, h: image.width } : { w: image.width, h: image.height };
  }

  // 原图画到画布上的缩放（cover 填满、contain 完整显示）
  function drawScale(image, view) {
    var s = rotatedSize(image, view.rotate);
    return view.fit === "cover"
      ? Math.max(CUP_WIDTH / s.w, CUP_HEIGHT / s.h)
      : Math.min(CUP_WIDTH / s.w, CUP_HEIGHT / s.h);
  }

  // 位移的合法范围：原图比画布大的方向平移不留白边，比画布小的方向不推出画布
  function offsetBounds(image, view) {
    var s = rotatedSize(image, view.rotate);
    var scale = drawScale(image, view);
    return {
      maxX: Math.abs((s.w * scale - CUP_WIDTH) / 2),
      maxY: Math.abs((s.h * scale - CUP_HEIGHT) / 2)
    };
  }

  // 按取景把原图画到画布坐标系：平移到中心+offset → 旋转 → 缩放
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

  // 取景后、二值化之前的画面（按原图和取景缓存）
  var framedCache = null;

  function framedPixels(image, view) {
    if (framedCache && framedCache.image === image &&
        framedCache.view.fit === view.fit && framedCache.view.rotate === view.rotate &&
        framedCache.view.offsetX === view.offsetX && framedCache.view.offsetY === view.offsetY) {
      return framedCache.pixels;
    }
    var canvas = document.createElement("canvas");
    canvas.width = CUP_WIDTH;
    canvas.height = CUP_HEIGHT;
    var ctx = canvas.getContext("2d", { willReadFrequently: true });
    ctx.fillStyle = "#FFFFFF";
    ctx.fillRect(0, 0, CUP_WIDTH, CUP_HEIGHT);   // 先铺白底，透明像素压平
    drawFramed(ctx, image, view);
    var pixels = ctx.getImageData(0, 0, CUP_WIDTH, CUP_HEIGHT);
    framedCache = { image: image, view: { fit: view.fit, rotate: view.rotate, offsetX: view.offsetX, offsetY: view.offsetY }, pixels: pixels };
    return pixels;
  }

  // 渲染底图：取景 → 二值或点阵（蜜雪不做品牌底色上色，白就保持 255）
  function renderBase(image, tone, view) {
    var src = framedPixels(image, view);
    var out = new ImageData(new Uint8ClampedArray(src.data), CUP_WIDTH, CUP_HEIGHT);
    if (tone.toneMode === "binary") {
      applyBinaryThreshold(out, tone.threshold);
    } else {
      applyDotMatrix(out, tone.density, tone.threshold, tone.pattern);
    }
    return out;
  }

  // 自动阈值：按取景后画面用大津法选明暗分界（亮度 >= 它的变白）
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

  // 解码用户选的图片；短边超过 MAX_WORKING_SHORT_SIDE 时换成缩小的工作副本
  function importImage(file) {
    return decodeImage(file).then(function (image) {
      var scale = MAX_WORKING_SHORT_SIDE / Math.min(image.width, image.height);
      if (scale >= 1) return image;
      var canvas = document.createElement("canvas");
      canvas.width = Math.round(image.width * scale);
      canvas.height = Math.round(image.height * scale);
      var ctx = canvas.getContext("2d");
      ctx.fillStyle = "#FFFFFF";       // 先铺白底（JPEG 没透明通道）
      ctx.fillRect(0, 0, canvas.width, canvas.height);
      ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
      return decodeImage(canvasToBlob(canvas, "image/jpeg", 0.92));
    });
  }

  // Chromium 的 toBlob 排在主线程空闲时才编码，页面忙时实测会拖过 5 秒 → 改用 toDataURL
  function canvasToBlob(canvas, type, quality) {
    var base64 = canvas.toDataURL(type, quality).split(",")[1];
    return new Blob([Uint8Array.from(atob(base64), function (c) { return c.charCodeAt(0); })], { type: type });
  }

  global.MixueEditor = {
    CUP_WIDTH: CUP_WIDTH,
    CUP_HEIGHT: CUP_HEIGHT,
    BINARY_THRESHOLD: BINARY_THRESHOLD,
    snapBinaryThreshold: snapBinaryThreshold,
    applyBinaryThreshold: applyBinaryThreshold,
    applyDotMatrix: applyDotMatrix,
    luminanceHistogram: luminanceHistogram,
    otsuThreshold: otsuThreshold,
    drawScale: drawScale,
    offsetBounds: offsetBounds,
    drawFramed: drawFramed,
    renderBase: renderBase,
    autoThreshold: autoThreshold,
    importImage: importImage,
    canvasToBlob: canvasToBlob
  };
})(window);
