# -*- coding: utf-8 -*-
"""蜜雪 PC 端「伪装成手机」的指纹伪装脚本生成器。

背景（2026-12-19 实测）：
  - 服务端判定人机验证是否通过，看的是**客户端自报的浏览器指纹**；
  - 只改 UA 字符串 + 视口仿真 → 服务端回 `7041 人机验证不通过`；
  - 再叠加本模块的 JS 层伪装 → 服务端回 **`code:0`**，短信真发出。

所以「PC 自己产票」能成立的关键就是这层伪装。

覆盖字段：
  navigator.platform / vendor / userAgent / appVersion / languages /
  language / maxTouchPoints / hardwareConcurrency / deviceMemory /
  userAgentData（含 getHighEntropyValues）
  screen.width/height/avail*/colorDepth/pixelDepth/orientation
  window.devicePixelRatio / innerWidth / innerHeight / outerWidth / outerHeight
  WebGL UNMASKED_VENDOR_WEBGL / UNMASKED_RENDERER_WEBGL
  window.chrome（移动端 Chromium 没有）、navigator.webdriver

**两个必须记住的坑**：

1. WebGL 的 UNMASKED 常量是 **0x9245 / 0x9246**（不是 0x8B5C / 0x8B5D）。
   写错时 `getParameter` 原样返回，自检里看到的是 PC 的
   `ANGLE (NVIDIA, ... D3D11)`，**看起来像"整个伪装都没执行"** —— 其实只有
   这两个常量失效。（这个坑让当时误判过一次。）

2. **绝不能自己 `createElement('canvas').getContext('webgl')`**。
   每调一次就新建一个上下文 → Chrome 报
   `Too many active WebGL contexts. Oldest context will be lost.` 刷几百条
   → 旧上下文被丢 → 阿里云 widget 渲染直接崩、滑块加载不出来。
   正确做法：**只在原型层 patch `getParameter`**，一个上下文都不自己建。

用法：
    from mixue_spoof import build_spoof, load_profile
    js = build_spoof(load_profile())
"""
import io
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
CORE = os.path.join(os.path.dirname(HERE), "core")
sys.path.insert(0, CORE)

PROFILE_FILE = os.path.join(CORE, "device_profile.json")
UA_FILE = os.path.join(CORE, "app_webview_ua.txt")

DEFAULT_UA = ("Mozilla/5.0 (Linux; Android 15; LGE-AN00 Build/HONORLGE-AN00; wv) "
              "AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 "
              "Chrome/150.0.7871.181 Mobile Safari/537.36mxsa_mxbc")


def load_profile():
    """真机指纹档案（core/device_profile.json）。"""
    if not os.path.isfile(PROFILE_FILE):
        return {}
    with io.open(PROFILE_FILE, encoding="utf-8") as f:
        return json.load(f)


def load_ua():
    """App WebView 的精确 UA（core/app_webview_ua.txt）。"""
    if os.path.isfile(UA_FILE):
        with io.open(UA_FILE, encoding="utf-8") as f:
            return f.read().strip() or DEFAULT_UA
    return DEFAULT_UA


def build_spoof(profile):
    """按真机实测值生成伪装脚本。"""
    ua = load_ua()
    scr = profile.get("screen") or {}
    w = scr.get("w") or 377
    h = scr.get("h") or 820
    dpr = profile.get("dpr") or 3.25
    gl = profile.get("webgl") or {}
    langs = profile.get("languages") or ["zh-CN", "zh"]
    platform = profile.get("platform") or "Linux armv81"
    vendor = profile.get("vendor") or "Google Inc."
    return r"""
(function(){
  var UA = %s;
  var W = %d, H = %d, DPR = %s;
  function def(obj, name, value){
    try {
      Object.defineProperty(obj, name, {get: function(){ return value; },
                                         configurable: true});
    } catch(e){ try { obj[name] = value; } catch(e2){} }
  }
  function fakeUAData(mobile){
    var brands = [{brand:'Chromium', version:'150'},
                  {brand:'Google Chrome', version:'150'},
                  {brand:'Not?A_Brand', version:'24'}];
    return {
      brands: brands, mobile: mobile, platform: 'Android',
      getHighEntropyValues: function(hints){
        return Promise.resolve({
          architecture: 'arm', bitness: '64', model: 'LGE-AN00',
          platform: 'Android', platformVersion: '15.0.0',
          uaFullVersion: '150.0.7871.181', fullVersionList: brands,
          wow64: false, mobile: mobile, formFactors: ['Mobile']
        });
      },
      toJSON: function(){ return {brands: brands, mobile: mobile, platform:'Android'}; }
    };
  }
  // ---- navigator ----
  def(navigator, 'userAgent', UA);
  def(navigator, 'appVersion', UA.replace(/^Mozilla\/5\.0 /, ''));
  def(navigator, 'platform', %s);
  def(navigator, 'vendor', %s);
  def(navigator, 'maxTouchPoints', %d);
  def(navigator, 'hardwareConcurrency', %d);
  def(navigator, 'deviceMemory', %d);
  try { Object.defineProperty(navigator, 'languages', {get: function(){ return %s; }, configurable: true}); } catch(e){}
  try { Object.defineProperty(navigator, 'language', {get: function(){ return '%s'; }, configurable: true}); } catch(e){}
  try { Object.defineProperty(navigator, 'userAgentData', {get: function(){ return fakeUAData(true); }, configurable: true}); } catch(e){}
  // ---- screen / viewport ----
  def(screen, 'width', W); def(screen, 'height', H);
  def(screen, 'availWidth', W); def(screen, 'availHeight', H);
  def(screen, 'colorDepth', %d); def(screen, 'pixelDepth', %d);
  def(window, 'devicePixelRatio', DPR);
  def(window, 'innerWidth', W); def(window, 'innerHeight', H);
  def(window, 'outerWidth', W); def(window, 'outerHeight', H);
  try { Object.defineProperty(screen, 'orientation',
      {get: function(){ return {type:'portrait-primary', angle:0}; }, configurable: true}); } catch(e){}
  // ---- WebGL ----
  // 只在**原型层**改 getParameter；**绝不**自己新建 canvas/context
  // （每次新建都会让 Chrome 报 "Too many active WebGL contexts" 并丢旧上下文，
  //   阿里云 widget 的渲染会直接崩掉 —— 实测踩过）
  var GL_VENDOR = %s, GL_RENDERER = %s, GL_UNV = %s, GL_UNR = %s;
  (function(){
    if (window.__glPatched) return;
    window.__glPatched = true;
    function patch(proto){
      if(!proto || proto.__glPatched) return;
      proto.__glPatched = true;
      var getP = proto.getParameter;
      proto.getParameter = function(p){
        try {
          if (p === 0x1F00) return GL_VENDOR;          // VENDOR
          if (p === 0x1F01) return GL_RENDERER;        // RENDERER
          if (p === 0x9245) return GL_UNV;             // UNMASKED_VENDOR_WEBGL
          if (p === 0x9246) return GL_UNR;             // UNMASKED_RENDERER_WEBGL
        } catch(e){}
        return getP.apply(this, arguments);
      };
    }
    patch(window.WebGLRenderingContext && window.WebGLRenderingContext.prototype);
    patch(window.WebGL2RenderingContext && window.WebGL2RenderingContext.prototype);
  })();
  // ---- 其它移动端特征 ----
  try { Object.defineProperty(navigator, 'webdriver', {get: function(){ return false; }, configurable: true}); } catch(e){}
  // 移动端 Chromium 没有 window.chrome（实测真机两个浏览器都没有），删掉
  try { delete window.chrome; } catch(e){}
  try { Object.defineProperty(window, 'chrome', {get: function(){ return undefined; }, configurable: true}); } catch(e){}
})();
""" % (json.dumps(ua), w, h, json.dumps(dpr),
       json.dumps(platform), json.dumps(vendor),
       profile.get("maxTouchPoints", 5),
       profile.get("hardwareConcurrency", 8),
       profile.get("deviceMemory", 8),
       json.dumps(langs), langs[0] if langs else "zh-CN",
       scr.get("colorDepth", 24), scr.get("pixelDepth", 24),
       json.dumps(gl.get("vendor", "WebKit")),
       json.dumps(gl.get("renderer", "WebKit WebGL")),
       json.dumps(gl.get("unmaskedVendor", "Qualcomm")),
       json.dumps(gl.get("unmaskedRenderer", "Adreno (TM) 730")))


if __name__ == "__main__":
    js = build_spoof(load_profile())
    out = os.path.join(HERE, "generated_spoof.js")
    with io.open(out, "w", encoding="utf-8") as f:
        f.write(js)
    print("已生成:", out, len(js), "字节")
