# -*- coding: utf-8 -*-
"""弹出蜜雪「人机校验」窗口（阿里云验证码 2.0），用户过滑块后立刻用它发短信码。

协议全部来自蜜雪官方 H5（mxsa-h5.mxbc.net）的线上代码，非猜测：

  1) 校验页   https://mxsa-h5.mxbc.net/#/captcha?id=<SceneId>&h5Jump=1
     - chunk js/captcha-55c165e8.js：
         SceneId 默认 "1ok2es7s"；发码场景用 "8xxl6vw1"
         （changePhone-acc91b61.js：this.$router.push({path:"/captcha",
           query:{id:"8xxl6vw1",h5Jump:!0}})，即"切号/发码"场景）
         加载 https://o.alicdn.com/captcha-frontend/aliyunCaptcha/AliyunCaptcha.js
         window.initAliyunCaptcha({SceneId, prefix:"j1jwh5", mode:"embed", ...})
         captchaVerifyCallback(t) → h5Jump 时写 localStorage["captchaVerifyParam"] = t
       票据 t 是一段 JSON 字符串：
         {"sceneId":"8xxl6vw1","certifyId":"...","deviceToken":"...","..."}

  2) 发码接口 POST https://mxsa.mxbc.net/api/v1/app/captchaSms
     官方 H5 的原始请求体（changePhone-d2bc1557.js）：
         {
           sign: md5("captchaVerifyParam=" + t + "&mobilePhone=" + 手机号
                    + "&s=2" + "c274bac6493544b89d9c4f9d8d542b84"),
           mobilePhone: 手机号,
           captchaVerifyParam: t,
           s: 2
         }
     即字典序拼串 + 盐（盐 c274bac6493544b89d9c4f9d8d542b84），
     字段集固定、**没有 stamp**（所以必须走 post_raw，不能用 build_params）。
     官方请求头（js/index-7891ceed.js）：Content-Type、x-ssos-cid、
     Access-Token（已登录时）、withCredentials 带 cookie。

**人机验证由用户本人过**：本脚本只负责把官方校验页开出来、拿到用户过完的票据，
不破解、不自动拖动滑块。票据有时效，过关后必须立刻发码，脚本已按此设计。

--------------------------------------------------------------------------
**2026-12-19 起：PC 端已能完全自己产票 + 自己发码（实测 code:0）**

主脚本是 `tools/mixue_send_code.py`，它比本脚本多做三件事：
  1. **内核级移动仿真**（视口 377×820 / dpr 3.25 / is_mobile / has_touch），
     让阿里云 SDK 的控件定位正确；
  2. **注入 JS 伪装脚本**（platform / vendor / screen / userAgentData /
     WebGL UNMASKED_* / 删除 window.chrome）—— 少了这一层，服务端回 7041；
  3. HTTP 请求头 UA 用 App WebView 的精确串（JS 改 navigator.userAgent
     改不动请求头，必须用浏览器启动参数）。

三处细节的坑见 MIXUE_CUPSTICKER_API.md §24.3。

用法：
  $env:MIXUE_PHONE='13800138000'
  python mixue\\tools\\mixue_send_code.py
"""
import argparse
import base64
import json
import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mixue_sign import sign, SALT               # noqa: E402
from mixue_login import post_raw, redact          # noqa: E402
import _paths  # noqa: E402

H5 = "https://mxsa-h5.mxbc.net/"
SCENE_SMS = "8xxl6vw1"          # 官方"切号/发码"场景 SceneId
SCENE_DEFAULT = "1ok2es7s"      # 校验页自带默认值
PROFILE = _paths.BROWSER_PROFILE
SHOT_DIR = _paths.SHOTS

BROWSERS = [
    r"C:\Program Files\Google\Chrome\Application\chrome.exe",
    r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
    r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
    r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
]

# 拦截 initAliyunCaptcha，把回调原样参数存到 window.__captchaToken。
# 官方路径是 localStorage.captchaVerifyParam，这里多留一手，两边都读。
INIT_SCRIPT = r"""
(function(){
  var real = null;
  try {
    Object.defineProperty(window, 'initAliyunCaptcha', {
      configurable: true,
      get: function(){ return real; },
      set: function(fn){
        real = function(cfg){
          try {
            if (cfg && typeof cfg.captchaVerifyCallback === 'function') {
              var cb = cfg.captchaVerifyCallback;
              cfg.captchaVerifyCallback = function(res){
                try { window.__captchaToken = res; } catch(e){}
                return cb.apply(this, arguments);
              };
            }
          } catch(e){}
          return fn.apply(this, arguments);
        };
      }
    });
  } catch(e){}
  // 滑块一过，官方 H5 会 router.back() → history.back()，页面被退回 about:blank，
  // localStorage 也随之失效，票据就读不到了。这里把"后退"变成空操作，
  // 让页面停在校验路由上，方便把 localStorage 里的票据取走。
  // 只影响本机浏览器的后退行为，不改票据内容、不绕过验证。
  try { history.back = function(){}; } catch(e){}
  try { history.go = function(){}; } catch(e){}
})();
"""

READ_TOKEN = r"""() => {
  let ls = null, g = null;
  try { ls = localStorage.getItem('captchaVerifyParam'); } catch(e){}
  try { g = window.__captchaToken || null; } catch(e){}
  const el = document.querySelector('#captcha-element');
  return {
    ls: ls || null,
    g: (typeof g === 'string') ? g : (g ? JSON.stringify(g) : null),
    hasElement: !!el,
    aliyunReady: (typeof window.initAliyunCaptcha === 'function'),
    url: location.href
  };
}"""

CLEAR_TOKEN = r"""() => {
  try { localStorage.removeItem('captchaVerifyParam'); } catch(e){}
  try { window.__captchaToken = null; } catch(e){}
  return true;
}"""

# 在**页面里**发发码请求：和官方 H5 的 axios 一样，credentials:'include' 会带上
# 浏览器里 mxsa.mxbc.net 的 cookie（官方 axios 实例是 withCredentials:true）。
# 纯 Python 请求没有这些 cookie，服务端会判"人机验证不通过"。
SEND_IN_PAGE = r"""async (args) => {
  const body = {
    sign: args.sign,
    mobilePhone: args.phone,
    captchaVerifyParam: args.token,
    s: 2
  };
  const headers = Object.assign({
    'Content-Type': 'application/json;charset=utf-8',
    'x-ssos-cid': (sessionStorage.getItem('cid') || '')
  }, args.headers || {});
  try {
    const r = await fetch('https://mxsa.mxbc.net/api/v1/app/captchaSms', {
      method: 'POST',
      credentials: 'include',
      headers: headers,
      body: JSON.stringify(body)
    });
    const t = await r.text();
    return {ok: r.ok, status: r.status, text: t.slice(0, 800),
            sentHeaders: Object.keys(headers)};
  } catch (e) {
    return {error: String(e)};
  }
}"""


def pick_browser():
    for p in BROWSERS:
        if os.path.isfile(p):
            return p
    return None


def recover_token():
    """从浏览器 profile 的 localStorage 落盘文件里捞回已过完关的票据。

    兜底手段：滑块过了但页面被退回 about:blank（或脚本被中断）时，
    票据会留在
        <profile>/Default/Local Storage/leveldb/*.log
    里，键名 captchaVerifyParam，值是一段 JSON 字符串：
        {"sceneId":"8xxl6vw1","certifyId":"...","deviceToken":"...","..."}

    注意：票据是**一次性**的，过期后服务端会拒绝，需要重新过滑块。
    """
    ls = os.path.join(PROFILE, "Default", "Local Storage", "leveldb")
    if not os.path.isdir(ls):
        return None
    best = None
    for name in sorted(os.listdir(ls)):
        if not name.endswith(".log"):
            continue
        try:
            data = open(os.path.join(ls, name), "rb").read()
        except OSError:
            continue
        key = b'{"sceneId"'
        i = data.find(key)
        while i >= 0:
            depth, j, in_str, esc = 0, i, False, False
            while j < len(data):
                c = data[j:j + 1]
                if in_str:
                    if esc:
                        esc = False
                    elif c == b"\\":
                        esc = True
                    elif c == b'"':
                        in_str = False
                else:
                    if c == b'"':
                        in_str = True
                    elif c == b"{":
                        depth += 1
                    elif c == b"}":
                        depth -= 1
                        if depth == 0:
                            break
                j += 1
            blob = data[i:j + 1]
            try:
                obj = json.loads(blob.decode("utf-8"))
            except Exception:
                obj = None
            if isinstance(obj, dict) and obj.get("certifyId"):
                best = blob.decode("utf-8")
            i = data.find(key, i + 1)
    return best


def build_sms_body(token, phone):
    """严格复刻官方 H5 的 captchaSms 请求体。"""
    p = {"captchaVerifyParam": token, "mobilePhone": phone, "s": 2}
    sig, qs = sign(p)          # 字典序拼串 + 盐（盐见 mixue_sign.SALT）
    return {"sign": sig, "mobilePhone": phone,
            "captchaVerifyParam": token, "s": 2}, qs


def run_battery2(token, phone, gap=20):
    """第二轮探针：少而准，间隔拉长（WAF 连打 5-6 次就会拦）。

    假设：
      H1 App 可能把票据放在 "captcha" 字段（App 池里 captcha / captchaVerifyParam
         都是独立字符串，H5 用的是后者）；
      H2 设备类请求头（um/deviceId/appVersion/...）可能是服务端要的；
      H3 服务端在看到顶层 certifyId/deviceToken/data 时走另一条分支
         （B3 实测文案不同）。
    """
    import hashlib

    def md5(s):
        return hashlib.md5(s.encode("utf-8")).hexdigest()

    def sign_body(p):
        qs = "&".join("%s=%s" % (k, p[k]) for k in sorted(p.keys()))
        out = dict(p)
        out["sign"] = md5(qs + SALT)
        return out

    umid = ticket_umid(token)
    obj = json.loads(token) if token.strip().startswith("{") else {}
    hdrs = {"Content-Type": "application/json;charset=utf-8", "x-ssos-cid": "",
            "um": umid, "deviceId": umid, "appVersion": "12.0.0",
            "appType": "app", "platform": "android", "clientType": "app",
            "channel": "app", "osVersion": "13", "source": "app",
            "sessionId": umid}

    base = {"mobilePhone": phone, "captchaVerifyParam": token, "s": 2}
    probes = [
        ("C0 基准", base, None),
        ("C1 票据放 captcha 字段",
         {"mobilePhone": phone, "captcha": token, "s": 2}, None),
        ("C2 captcha + captchaVerifyParam 都放",
         {"mobilePhone": phone, "captcha": token,
          "captchaVerifyParam": token, "s": 2}, None),
        ("C3 基准 + 顶层 certifyId",
         dict(base, certifyId=obj.get("certifyId")), None),
        ("C4 基准 + 设备类请求头", base, hdrs),
    ]

    print("\n== 探针扫描 第二轮 ==")
    results = []
    for name, p, h in probes:
        body = sign_body(p)
        st, txt, _ = post_raw("/v1/app/captchaSms", body, hdrs=h)
        v = classify(txt)
        print("  %-32s HTTP %s → %s  [%s]" % (name, st, brief(txt), v))
        results.append((name, brief(txt), v))
        if v == "sent":
            print("\n  ★ 这一形态被接受，短信应该已经发出。")
            return "sent"
        time.sleep(gap)

    print("\n  第二轮结果：")
    for n, b, v in results:
        print("    %-32s %s" % (n, b))
    return "verify_failed" if results and results[0][2] == "verify_failed" else "error"


def run_battery4(page, token, phone, gap=12):
    """第四轮：**浏览器内**发码，只改请求头。

    为什么在浏览器里发：浏览器有完整 TLS 指纹，Python 直发容易被阿里云 WAF
    按频率拦（实测连打 5-6 次就 405），而浏览器发几乎不受影响。

    变量只有一个：**请求头**。
      - umid：票据 deviceToken 里嵌着的阿里云 UMID（形如
        WEB#<umid>-h-<时间戳>-<指纹>#<密文>），
        App 池里有 KEY_HEADER_UMID / UMIDTOKEN_KEY_NAME / UmidSdkWrapper，
        说明 App 会带 UMID 头 —— 头名未知，这里把常见几种都试一遍。
      - 会话：Access-Token + x-ssos-cid（控制台当前那套小程序会话）。
    """
    import hashlib

    def md5(s):
        return hashlib.md5(s.encode("utf-8")).hexdigest()

    def sign_body(p):
        qs = "&".join("%s=%s" % (k, p[k]) for k in sorted(p.keys()))
        out = dict(p)
        out["sign"] = md5(qs + SALT)
        return out

    umid = ticket_umid(token)
    sess_token, sess_cid = console_session()
    body = sign_body({"mobilePhone": phone, "captchaVerifyParam": token, "s": 2})
    print("\n== 探针扫描 第四轮（浏览器内，只改请求头）==")
    print("  umid:", umid[:14] + "…" if umid else "(取不到)")
    print("  会话:", ("token %d / cid %d" % (len(sess_token or ""), len(sess_cid or "")))
          if sess_token else "(无)")

    cases = [
        ("E0 无额外头（基准）", {}),
        ("E1 头 um", {"um": umid}),
        ("E2 头 UMID", {"UMID": umid}),
        ("E3 头 x-um", {"x-um": umid}),
        ("E4 头 umid", {"umid": umid}),
        ("E5 um + 会话", {"um": umid, "Access-Token": sess_token or "",
                          "x-ssos-cid": sess_cid or ""}),
    ]

    results = []
    for name, hdrs in cases:
        if not any(hdrs.values()):
            hdrs = {}
        try:
            res = page.evaluate(SEND_IN_PAGE, {"sign": body["sign"],
                                                "phone": phone, "token": token,
                                                "headers": hdrs})
        except Exception as e:
            res = {"error": str(e)}
        txt = (res.get("text") or "") if isinstance(res, dict) else ""
        if not txt:
            print("  %-24s → 请求失败: %s" % (name, str(res)[:100]))
            time.sleep(gap)
            continue
        v = classify(txt)
        print("  %-24s → %s  [%s]" % (name, brief(txt), v))
        results.append((name, brief(txt), v))
        if v == "sent":
            print("\n  ★ 命中！短信应该已经发出。")
            return "sent"
        time.sleep(gap)

    print("\n  第四轮结果：")
    for n, b, v in results:
        print("    %-24s %s" % (n, b))
    return "verify_failed" if results and results[0][2] == "verify_failed" else "error"


def console_session():
    """取运行中控制台当前的会话（accessToken + cid），只在内存里用。

    控制台的 /h5 端点会 302 到带 accessToken/cid 的地址（小程序会话）。
    这里只用来做"带会话发码"的对照实验，值不打印、不落盘。
    """
    import urllib.error
    import urllib.parse

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, req, fp, code, msg, headers, newurl):
            return None

    op = urllib.request.build_opener(NoRedirect)
    loc = None
    try:
        r = op.open("http://127.0.0.1:8788/h5", timeout=15)
        loc = r.headers.get("Location")
    except urllib.error.HTTPError as e:
        loc = e.headers.get("Location")
    except Exception:
        return None, None
    if not loc:
        return None, None
    u = urllib.parse.urlparse(loc)
    q = urllib.parse.parse_qs(u.query)
    if "accessToken" not in q:
        f = urllib.parse.urlparse(u.fragment)
        q = urllib.parse.parse_qs(f.query)
    try:
        return q["accessToken"][0], q["cid"][0]
    except Exception:
        return None, None


def run_battery3(token, phone, gap=20):
    """第三轮探针（超集）：带会话、换字段、票据变形。

    撞到 WAF（405 HTML）立刻停，不再继续消耗。
    """
    import hashlib

    def md5(s):
        return hashlib.md5(s.encode("utf-8")).hexdigest()

    def sign_body(p):
        qs = "&".join("%s=%s" % (k, p[k]) for k in sorted(p.keys()))
        out = dict(p)
        out["sign"] = md5(qs + SALT)
        return out

    umid = ticket_umid(token)
    obj = json.loads(token) if token.strip().startswith("{") else {}
    sess_token, sess_cid = console_session()
    print("\n== 探针扫描 第三轮 ==")
    print("  会话:", ("可用 token %d 字符 / cid %d 字符" % (len(sess_token or ""),
                                                        len(sess_cid or "")))
          if sess_token else "（控制台不可用，匿名）")

    dev = {"um": umid, "deviceId": umid, "appVersion": "12.0.0",
           "appType": "app", "platform": "android", "clientType": "app",
           "channel": "app", "osVersion": "13", "source": "app",
           "sessionId": umid}
    base = {"mobilePhone": phone, "captchaVerifyParam": token, "s": 2}
    no_data = dict(obj)
    no_data.pop("data", None)
    swap_scene = dict(obj)
    swap_scene["sceneId"] = "8xxl6vw1" if obj.get("sceneId") != "8xxl6vw1" else "1ok2es7s"

    probes = [
        ("D0 基准", base, {}),
        ("D1 带会话(token+cid)", base,
         {"Access-Token": sess_token or "", "x-ssos-cid": sess_cid or ""}),
        ("D2 只带 x-ssos-cid", base, {"x-ssos-cid": sess_cid or ""}),
        ("D3 票据放 captcha 字段", {"mobilePhone": phone, "captcha": token, "s": 2}, {}),
        ("D4 加 stamp", dict(base, stamp=int(time.time() * 1000)), {}),
        ("D5 加设备类请求头", base, dev),
        ("D6 票据去掉 data", {"mobilePhone": phone,
                            "captchaVerifyParam": json.dumps(no_data), "s": 2}, {}),
        ("D7 票据换场景", {"mobilePhone": phone,
                         "captchaVerifyParam": json.dumps(swap_scene), "s": 2}, {}),
    ]

    results = []
    for name, p, h in probes:
        body = sign_body(p)
        hdrs = {"Content-Type": "application/json;charset=utf-8", "x-ssos-cid": ""}
        hdrs.update({k: v for k, v in h.items() if v})
        st, txt, _ = post_raw("/v1/app/captchaSms", body, hdrs=hdrs)
        if st == 405 or txt.strip().startswith("<"):
            print("  %-30s → 撞上 WAF（405），停止本轮" % name)
            break
        v = classify(txt)
        print("  %-30s HTTP %s → %s  [%s]" % (name, st, brief(txt), v))
        results.append((name, brief(txt), v))
        if v == "sent":
            print("\n  ★ 这一形态被接受，短信应该已经发出。")
            return "sent"
        time.sleep(gap)

    print("\n  第三轮结果：")
    for n, b, v in results:
        print("    %-30s %s" % (n, b))
    return "verify_failed" if results and results[0][2] == "verify_failed" else "error"


def classify(resp_text):
    """把服务端响应判成 sent / verify_failed / error。

    只认**顶层** code == 0（或顶层 success == true）才算发码成功；
    嵌套在 data 里的 "code":0 不算（否则 {"code":7041,"data":{"code":0}}
    会被误判成成功）。
    """
    try:
        j = json.loads(resp_text or "")
    except Exception:
        return "error"
    if not isinstance(j, dict):
        return "error"
    code = j.get("code")
    if code is not None:
        try:
            if int(code) == 0:
                return "sent"
        except (TypeError, ValueError):
            pass
    # 纪律：成功判定**只认顶层 code == 0**。不认 success/successData 之类的
    # 旁路字段（实测有些响应里嵌套 success:true 但 code 仍是 7041）。
    msg = str(j.get("msg") or "")
    if "人机验证" in msg:
        return "verify_failed"
    return "error"


def brief(resp_text):
    """响应只打印 code/msg，别的字段不落地。"""
    try:
        j = json.loads(resp_text or "")
        if isinstance(j, dict):
            return "code=%s msg=%s" % (j.get("code"), str(j.get("msg") or "")[:60])
    except Exception:
        pass
    return "(非 JSON 响应)"


def ticket_umid(token):
    """从票据里取出阿里云的 umid（deviceToken 解 base64 后第 2 段）。"""
    try:
        obj = json.loads(token)
        dt = obj.get("deviceToken") or ""
        raw = base64.b64decode(dt + "===")
        seg = raw.decode("utf-8", "replace").split("#")
        if len(seg) >= 2:
            return seg[1].split("-")[0]
    except Exception:
        pass
    return ""


def run_battery(token, phone, gap=8):
    """用同一张票据扫一轮请求形态，看服务端会不会给出**不同的**返回码。

    注意：如果服务端把票据一次性消费掉（第一次 CheckVerify 就用掉 certifyId），
    后续探针都会失效 —— 所以第一、二个探针故意完全相同：
      B0 基准 → B1 原样重复
    两次返回一样 = 票据没被消费，后面的探针才有意义。
    """
    import hashlib

    def md5(s):
        return hashlib.md5(s.encode("utf-8")).hexdigest()

    def sign_body(p):
        qs = "&".join("%s=%s" % (k, p[k]) for k in sorted(p.keys()))
        out = dict(p)
        out["sign"] = md5(qs + SALT)
        return out

    umid = ticket_umid(token)
    obj = json.loads(token) if token.strip().startswith("{") else {}
    print("\n== 探针扫描（同一张票据，逐个形态）==")
    print("  票据 umid:", umid[:12] + "…" if umid else "(取不到)")

    base = {"mobilePhone": phone, "captchaVerifyParam": token, "s": 2}
    kitchen = {"um": umid, "deviceId": umid, "appVersion": "12.0.0",
               "appType": "app", "platform": "android", "clientType": "app",
               "channel": "app", "osVersion": "13", "model": "mumu",
               "brand": "netease", "source": "app", "nonce": "1",
               "timestamp": str(int(time.time() * 1000)), "uuid": umid,
               "sessionId": umid}

    probes = [
        ("B0 基准（官方字段集）", base, {}),
        ("B1 原样重复（看票据是否一次性）", base, {}),
        ("B2 票据改成嵌套对象", {"mobilePhone": phone,
                               "captchaVerifyParam": obj, "s": 2}, {}),
        ("B3 票据字段拍平到顶层",
         {"mobilePhone": phone, "s": 2,
          "sceneId": obj.get("sceneId"), "certifyId": obj.get("certifyId"),
          "deviceToken": obj.get("deviceToken"), "data": obj.get("data")}, {}),
        ("B4 加 captchaType / type",
         dict(base, captchaType=1, type=1), {}),
        ("B5 加设备类请求头", base, {k: v for k, v in kitchen.items() if v}),
        ("B6 票据对象 + 设备类请求头",
         {"mobilePhone": phone, "captchaVerifyParam": obj, "s": 2},
         {k: v for k, v in kitchen.items() if v}),
    ]

    results = []
    for name, p, hdrs in probes:
        body = sign_body(p)
        st, txt, _ = post_raw("/v1/app/captchaSms", body,
                              hdrs={"Content-Type": "application/json;charset=utf-8",
                                    "x-ssos-cid": "", **hdrs} if hdrs else None)
        v = classify(txt)
        print("  %-34s HTTP %s → %s  [%s]" % (name, st, brief(txt), v))
        results.append((name, brief(txt), v))
        if v == "sent":
            print("\n  ★ 这一形态被接受，短信应该已经发出。")
            return "sent"
        time.sleep(gap)

    print("\n  所有形态返回一致：")
    for n, b, v in results:
        print("    %-34s %s" % (n, b))
    return "verify_failed" if results and results[0][2] == "verify_failed" else "error"



def send_sms(token, phone, page=None):
    """用票据请求短信验证码。返回 'sent' / 'verify_failed' / 'error'。

    发法（**一旦某一种成功就立刻停**，避免同一个票据重复发短信把手机号刷爆）：
      1) 页面内 fetch：带浏览器 cookie（官方 axios 是 withCredentials:true），
         UA/Origin 也和官方一致；
      2) 浏览器 cookie + 独立请求：同一套 cookie，但不受 CORS 限制；
      3) Python 直发：没有 cookie，作为对照。
    """
    body, qs = build_sms_body(token, phone)
    print("\n== POST /api/v1/app/captchaSms ==")
    print("  请求体字段:", ", ".join(sorted(body.keys())),
          "（签名前串 %d 字符，不显示内容）" % len(qs))

    def verdict(txt, how):
        v = classify(txt)
        if v == "sent":
            print("\n  → 短信已经发出（%s 成功），去手机上看 6 位验证码。" % how)
        return v

    if page is not None:
        try:
            res = page.evaluate(SEND_IN_PAGE, {"sign": body["sign"],
                                               "phone": phone, "token": token})
        except Exception as e:
            res = {"error": str(e)}
        txt = (res.get("text") or "") if isinstance(res, dict) else ""
        if txt:
            print("  [页面内 fetch] ", brief(txt))
        else:
            print("  [页面内 fetch] 失败:", str(res)[:120])
        v = verdict(txt, "页面内 fetch")
        if v == "sent":
            return v

        # 同一套 cookie，但走 Playwright 的请求上下文（不受 CORS 限制）
        try:
            r = page.context.request.post(
                "https://mxsa.mxbc.net/api/v1/app/captchaSms",
                data=body,
                headers={"Content-Type": "application/json;charset=utf-8",
                         "x-ssos-cid": ""})
            rtxt = r.text()
            print("  [浏览器 cookie + 独立请求] HTTP", r.status, brief(rtxt))
            v = verdict(rtxt, "浏览器 cookie 请求")
            if v == "sent":
                return v
        except Exception as e:
            print("  [浏览器 cookie + 独立请求] 失败:", e)

    st, ptxt, _ = post_raw("/v1/app/captchaSms", body)
    print("  [Python 直发] HTTP", st, brief(ptxt))
    v = verdict(ptxt, "Python 直发")
    if v == "sent":
        return v
    if v == "verify_failed":
        print("\n  → 服务端判定人机验证不通过（三种发法都试过了）。")
    return v


def wait_token(page, exclude=None, timeout=300):
    """轮询等用户过关。返回票据字符串或 None。

    只认**本轮滑块**刚产生的票据（页面里读 localStorage / window.__captchaToken）。
    不去磁盘上翻旧票据：历史票据多半已被用过，拿来发只会得到 7041。
    """
    t0 = time.time()
    last = 0.0
    while time.time() - t0 < timeout:
        tok = None
        try:
            st = page.evaluate(READ_TOKEN)
            tok = st.get("ls") or st.get("g")
        except Exception:
            st = {}
        if tok and tok != exclude:
            return tok
        el = time.time() - t0
        if el - last >= 8:
            last = el
            print("  [%3.0fs] 等待滑块… 元素=%s 阿里云SDK=%s"
                  % (el, st.get("hasElement"), st.get("aliyunReady")))
        page.wait_for_timeout(300)
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--phone", default=os.environ.get("MIXUE_PHONE", ""))
    ap.add_argument("--timeout", type=int, default=300, help="每轮等待用户过关的秒数")
    ap.add_argument("--rounds", type=int, default=4, help="最多试几轮（票据过期就再来一轮）")
    ap.add_argument("--scenes", default=SCENE_DEFAULT + "," + SCENE_SMS,
                    help="按顺序尝试的阿里云 SceneId 列表，逗号分隔")
    ap.add_argument("--recover", action="store_true",
                    help="不开窗口，直接用 profile 里已存下的票据发码")
    ap.add_argument("--keep-profile", action="store_true",
                    help="保留浏览器 profile（默认跑完删掉，避免票据字节留在磁盘）")
    ap.add_argument("--battery", action="store_true",
                    help="拿到票据后扫一轮请求形态（找服务端到底要什么），不只发一次")
    ap.add_argument("--battery2", action="store_true",
                    help="第二轮探针（少而准：captcha 字段 / 顶层 certifyId / 设备头）")
    ap.add_argument("--battery3", action="store_true",
                    help="第三轮探针（超集：带会话 / 换字段 / 票据变形）")
    ap.add_argument("--battery4", action="store_true",
                    help="第四轮探针（浏览器内发码，只改请求头：UMID 头名 / 会话）")
    a = ap.parse_args()

    if not a.phone:
        print("需要手机号：--phone 或环境变量 MIXUE_PHONE")
        return 2

    if a.recover:
        tok = recover_token()
        if not tok:
            print("profile 里没有找到 captchaVerifyParam，请先过一遍滑块"
                  "（去掉 --recover 再跑一次）")
            return 1
        print("== 从浏览器 profile 里恢复票据（%d 字符，不显示内容）==" % len(tok))
        return 0 if send_sms(tok, a.phone) == "sent" else 1

    exe = pick_browser()
    if not exe:
        print("没找到 Chrome/Edge，请装一个或改 BROWSERS 列表")
        return 3

    try:
        from playwright.sync_api import sync_playwright
    except ImportError:
        print("需要 playwright：pip install playwright")
        return 3

    os.makedirs(SHOT_DIR, exist_ok=True)

    print("== 打开蜜雪人机校验窗口 ==")
    print("  浏览器:", exe)
    print("  校验页:", "%s#/captcha?id=<SceneId>&h5Jump=1" % H5)
    print("  滑块由你本人拖动；一过关就立刻用它请求短信验证码。\n")

    last_token = None
    stale = recover_token()      # 磁盘上可能留着上一轮用过的旧票据，别误用
    if stale:
        print("  （profile 里有上一轮的旧票据，本次不使用）")
    try:
        with sync_playwright() as pw:
            ctx = pw.chromium.launch_persistent_context(
                PROFILE, executable_path=exe, headless=False,
                # 去掉自动化标记，减少被风控判为机器的概率
                ignore_default_args=["--enable-automation"],
                args=["--no-first-run", "--no-default-browser-check",
                      "--window-size=1180,860", "--window-position=80,60"])
            try:
                ctx.add_init_script(script=INIT_SCRIPT)
                page = ctx.pages[0] if ctx.pages else ctx.new_page()
                for pg in list(ctx.pages):      # 只留一个标签，窗口里就是校验页
                    if pg is not page:
                        try:
                            pg.close()
                        except Exception:
                            pass

                scenes = [s.strip() for s in a.scenes.split(",") if s.strip()]
                if not scenes:
                    print("--scenes 是空的，没什么可试")
                    return 2
                for rnd in range(1, a.rounds + 1):
                    # 场景轮换。已知的两个阿里云 SceneId（1ok2es7s、8xxl6vw1）
                    # 都在 App 的字符串池里出现过，用途未证实；两个都实测被服务端拒。
                    scene = scenes[(rnd - 1) % len(scenes)]
                    page_url = "%s#/captcha?id=%s&h5Jump=1" % (H5, scene)
                    page.goto(page_url, wait_until="domcontentloaded", timeout=45000)
                    page.evaluate(CLEAR_TOKEN)  # 清掉上一轮的旧票据
                    page.bring_to_front()       # 把窗口提到前面
                    page.wait_for_timeout(2500)

                    if rnd == 1:
                        shot = os.path.join(SHOT_DIR, "captcha_page.png")
                        try:
                            page.screenshot(path=shot)
                            print("  页面截图:", shot)
                        except Exception as e:
                            print("  截图失败:", e)

                    print("\n---- 第 %d/%d 轮（场景 %s）：窗口已就绪，请拖动滑块 ----"
                          % (rnd, a.rounds, scene))
                    tok = wait_token(page, exclude=last_token or stale,
                                     timeout=a.timeout)
                    if not tok:
                        print("  这一轮没等到票据。")
                        continue
                    last_token = tok
                    print("\n== 校验通过 ✔ 取到票据（%d 字符，不显示内容）==" % len(tok))
                    if a.battery4:
                        res = run_battery4(page, tok, a.phone)
                    elif a.battery3:
                        res = run_battery3(tok, a.phone)
                    elif a.battery2:
                        res = run_battery2(tok, a.phone)
                    elif a.battery:
                        res = run_battery(tok, a.phone)
                    else:
                        res = send_sms(tok, a.phone, page=page)
                    if res == "sent":
                        return 0
                    if res == "error" and not a.battery:
                        print("\n  其它错误，先停在这里，避免把手机号刷爆。")
                        return 1
            finally:
                try:
                    for pg in ctx.pages:
                        pg.evaluate(CLEAR_TOKEN)  # 别把票据留在浏览器 profile 里
                except Exception:
                    pass
                ctx.close()
    finally:
        # 无论成功、失败还是异常，都走这里清理。
        # localStorage 的内容其实还留在 leveldb 的历史记录里，删掉整个 profile
        # 才能保证票据字节不在磁盘上残留。
        if not a.keep_profile:
            try:
                import shutil
                shutil.rmtree(PROFILE, ignore_errors=True)
                print("\n已清理浏览器 profile（票据字节不留盘）")
            except Exception as e:
                print("\n清理 profile 失败:", e)

    print("\n几轮都没成功，请确认手机号是否正确，或稍后再试。")
    return 1


if __name__ == "__main__":
    sys.exit(main())
