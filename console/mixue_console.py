# -*- coding: utf-8 -*-
"""蜜雪杯贴换图 —— **临时**本地控制台。

只监听 127.0.0.1，不对外暴露。凭证从**环境变量**读（MIXUE_TOKEN / MIXUE_CID），
页面和日志里都不会出现 token 原文。

功能：
    1. 状态：凭证是否就绪 / 账号当前作品数 / 当前严格合规图
    2. 转换：任意图片 → 小程序严格格式（900×1230 / 1-bit 灰度 / 203 DPI）并预览
       风格可选：硬阈值（小程序默认）/ **抖动灰度**（Atkinson、FS、Bayer…）
       —— 预设表在 mixue_make_sticker.PRESETS，与 CLI 同源
    3. 上传：调 core\\mixue_save_sticker.py 跑完整链路（五层校验 + 可选清理）
    4. 改包：取 work\\mixue_swap_inject.js（浏览器注入改包用；运行时生成，不入库）
    5. 打开 H5 创作页（带 token 的 URL 由服务端拼，不写进页面文件）

启动:
    $env:MIXUE_TOKEN='<jwt>'; $env:MIXUE_CID='<cid>'
    python mixue\\console\\mixue_console.py
    # 打开 http://127.0.0.1:8788/
"""
import base64
import json
import os
import re
import subprocess
import sys
import threading
import time
import urllib.parse
import webbrowser
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
CORE = os.path.join(os.path.dirname(HERE), "core")
sys.path.insert(0, HERE)
sys.path.insert(0, CORE)

import _paths  # noqa: E402
from mixue_make_sticker import PRESETS, preset_kwargs, to_strict_bytes   # noqa: E402
from mixue_save_sticker import check_format, get_json, sha256   # noqa: E402

HOST = "127.0.0.1"
PORT = int(os.environ.get("MIXUE_CONSOLE_PORT", "8788"))
WORK = _paths.WORK
INBOX = _paths.INBOX
OUT_IMG = _paths.STRICT_IMG
SNAP_DIR = _paths.SNAPSHOTS
PAGE = os.path.join(HERE, "mixue_console.html")
SAVER = os.path.join(CORE, "mixue_save_sticker.py")
TOOLS = _paths.TOOLS

H5_BASE = "https://mxsa-h5.mxbc.net/#/cup-sticker"

# ---------------------------------------------------------------- 改包钩子
# 只有这一份实现；独立版（粘 DevTools）和 run_script 版都从它生成，不会跑偏。
# 载荷放在 window.__mixueSwap.payload，**每次装载都会替换载荷**，
# 但补丁只装一次（__mixueSwapInstalled），所以换图后重新粘一次即可。
HOOK_SRC = r"""
function __mixueInstall(b64) {
  var bytes = Uint8Array.from(atob(b64), function (c) { return c.charCodeAt(0); });
  window.__mixueSwap = { payload: bytes, hits: 0, lastUrl: null, payloadBytes: bytes.length };
  if (!window.__mixueSwapInstalled) {
    window.__mixueSwapInstalled = true;
    var origOpen = XMLHttpRequest.prototype.open;
    XMLHttpRequest.prototype.open = function (m, u) {
      this.__m = m; this.__u = String(u);
      return origOpen.apply(this, arguments);
    };
    var origSend = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.send = function (b) {
      var sw = window.__mixueSwap;
      if (this.__m === "PUT" && /cupsticker/i.test(this.__u || "") && sw && sw.payload) {
        sw.hits++; sw.lastUrl = this.__u;
        return origSend.call(this, sw.payload.buffer);
      }
      return origSend.call(this, b);
    };
    var of = window.fetch;
    window.fetch = function (input, init) {
      var url = typeof input === "string" ? input : ((input && input.url) || "");
      var method = String(((init && init.method) || (input && input.method) || "GET")).toUpperCase();
      var sw = window.__mixueSwap;
      if (method === "PUT" && /cupsticker/i.test(url) && sw && sw.payload) {
        sw.hits++; sw.lastUrl = url;
        var o = {};
        if (init) { for (var k in init) o[k] = init[k]; }
        o.body = sw.payload.buffer;
        return of.call(this, input, o);
      }
      return of.call(this, input, init);
    };
  }
  return { installed: true, bytes: window.__mixueSwap.payloadBytes };
}
"""

# 注入器是**运行时产物**（内嵌当前图的 base64 载荷），落在 work/ 里：
# 每次出图都会重写，所以不进版本库（也不把用户自己的图 base64 进 git）。
INJ_BROWSER = os.path.join(WORK, "mixue_swap_browser.js")
INJ_RUNSCRIPT = os.path.join(WORK, "mixue_swap_inject.js")


def mask_phone(p):
    """手机号只显示后 4 位（凭证纪律：终端/页面不出现明文手机号）。"""
    p = str(p or "")
    return ("*" * (len(p) - 4) + p[-4:]) if len(p) > 4 else p


def injector_sources(b64):
    """返回 (独立版 JS, run_script 版 JS)。"""
    nbytes = len(base64.b64decode(b64))
    browser = (
        "// 蜜雪杯贴 · 浏览器改包注入器（独立版，直接粘进 DevTools Console 执行）\n"
        "// 载荷 %d bytes；重复粘贴会**替换**载荷，补丁不会重复安装\n"
        "(function () {\n%s\n  window.__mixueInstall = __mixueInstall;\n"
        "  var r = window.__mixueInstall(\"%s\");\n"
        "  console.log('[mixue] 改包钩子已装载，载荷', r.bytes, 'bytes；'\n"
        "    + '之后把 PUT 到 /cupsticker/ 的请求体换成这张图');\n"
        "})();\n" % (nbytes, HOOK_SRC, b64))
    runscript = (
        "// MCode run_script 体：把上面那份独立版注入器装进页面\n"
        "const r = await page.evaluate((b64) => {\n%s\n"
        "  window.__mixueInstall = __mixueInstall;\n"
        "  return window.__mixueInstall(b64);\n}, \"%s\");\n"
        "return r;\n" % (HOOK_SRC, b64))
    return browser, runscript


def write_injector_files(b64):
    """把两份注入器落盘，保证磁盘上的文件与当前图一致。"""
    browser, runscript = injector_sources(b64)
    os.makedirs(WORK, exist_ok=True)
    for path, src in ((INJ_BROWSER, browser), (INJ_RUNSCRIPT, runscript)):
        with open(path, "w", encoding="utf-8") as f:
            f.write(src)
    return len(browser), len(runscript)


class State:
    def __init__(self):
        self.lock = threading.Lock()
        self.run_lock = threading.Lock()   # 专门给"上传任务占位"用
        self.busy = False                  # 有上传任务在跑（原子占位，避免并发重复建作品）
        self.log = []
        self.proc = None
        self.current = {"path": OUT_IMG, "info": None, "preview": None}
        # —— 登录会话：token 只留在**内存**，不落盘、不进日志
        self.token = ""
        self.cid = ""
        self.login = {"phone": "", "code_sent": False, "sent_at": "",
                      "logged_in": False, "error": "", "busy": False}
        os.makedirs(INBOX, exist_ok=True)
        if os.path.isfile(OUT_IMG):
            try:
                raw = open(OUT_IMG, "rb").read()
                ok, notes = check_format(raw)
                self.current["info"] = {
                    "path": OUT_IMG, "bytes": len(raw), "sha256": sha256(raw),
                    "compliant": ok, "notes": notes,
                }
            except Exception:
                pass

    def add(self, line):
        with self.lock:
            self.log.append({"t": time.strftime("%H:%M:%S"), "s": line})
            if len(self.log) > 400:
                self.log.pop(0)

    def logs(self):
        with self.lock:
            return list(self.log)

    def set_login(self, **kw):
        with self.lock:
            self.login.update(kw)


ST = State()


def creds():
    """当前凭证：**内存会话优先**，环境变量兜底。

    WebUI 登录拿到的 token 存在 ST.token（内存），进程退出即消失；
    环境变量 MIXUE_TOKEN / MIXUE_CID 仍然支持（给脚本化用法）。
    """
    token = ST.token or os.environ.get("MIXUE_TOKEN", "")
    cid = ST.cid or os.environ.get("MIXUE_CID", "")
    return token, cid


DEFAULT_PRESET = "atkinson240"


def convert_params(qs, preset=None):
    """把 query/body 里的风格参数整理成 to_strict_bytes 的 kwargs。

    预设来自 mixue_make_sticker.PRESETS（**单一配方表**，与 CLI 同源）；
    显式给出的 method/level/lo/hi/gamma/threshold 覆盖预设。
    """
    preset = preset or DEFAULT_PRESET
    if preset in PRESETS:
        kw = preset_kwargs(preset)
    else:
        kw = dict(dither=None, threshold=128, level="raw", strength=1.0,
                  lo=100.0, hi=225.0, gamma=1.0)
    if "method" in qs:
        m = (qs["method"][0] if isinstance(qs["method"], list) else qs["method"]) or ""
        kw["dither"] = m.strip() or None
    if "level" in qs:
        v = qs["level"][0] if isinstance(qs["level"], list) else qs["level"]
        kw["level"] = v
    for key, cast in (("lo", float), ("hi", float), ("gamma", float),
                      ("strength", float), ("threshold", int)):
        if key not in qs:
            continue
        v = qs[key][0] if isinstance(qs[key], list) else qs[key]
        try:
            kw[key] = cast(v)
        except (TypeError, ValueError):
            pass
    return kw, preset


def params_label(kw):
    if not kw.get("dither"):
        return "硬阈值 %s" % kw.get("threshold")
    return "%s / %s lo=%s hi=%s γ=%s" % (
        kw.get("dither"), kw.get("level"), kw.get("lo"), kw.get("hi"), kw.get("gamma"))


def h5_url():
    token, cid = creds()
    q = urllib.parse.urlencode({
        "accessToken": token, "platform": "weixin", "cid": cid,
        "needToken": "2", "source": "checkout", "category": "custom",
        "orderType": "1",
    })
    return H5_BASE + "?" + q


class Handler(BaseHTTPRequestHandler):
    server_version = "MixueConsole/1.0"

    def log_message(self, *a):
        return

    def _json(self, data, code=200):
        body = json.dumps(data, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def _body(self):
        n = int(self.headers.get("Content-Length", 0) or 0)
        return self.rfile.read(n) if n > 0 else b""

    def _multipart(self, raw, ctype):
        """解析 multipart/form-data，返回 {字段名: (文件名, 内容)}。"""
        out = {}
        m = re.search(r"boundary=([^;]+)", ctype)
        if not m:
            return out
        boundary = m.group(1).strip().strip('"').encode()
        for part in raw.split(b"--" + boundary):
            if b"\r\n\r\n" not in part:
                continue
            head, _, body = part.partition(b"\r\n\r\n")
            body = body.rstrip(b"\r\n")
            nm = re.search(rb'name="([^"]*)"', head)
            fn = re.search(rb'filename="([^"]*)"', head)
            if not nm:
                continue
            out[nm.group(1).decode("utf-8", "replace")] = (
                fn.group(1).decode("utf-8", "replace") if fn else "",
                body)
        return out

    def _static(self, fname, ctype):
        # 静态资源可能在 core/（mixue_editor.js 整理后归到 core/），
        # 也可能留在 console/ 本目录 —— 两处都找。
        path = os.path.join(CORE, fname)
        if not os.path.isfile(path):
            path = os.path.join(HERE, fname)
        if not os.path.isfile(path):
            return self.send_error(404)
        raw = open(path, "rb").read()
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(raw)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(raw)

    def _inbox(self, name):
        """把 work\\inbox 里的原图喂给浏览器（只允许该目录下的文件名）。"""
        safe = os.path.basename(name)
        path = os.path.join(INBOX, safe)
        if not os.path.isfile(path):
            return self.send_error(404)
        raw = open(path, "rb").read()
        ctype = "image/png" if safe.lower().endswith(".png") else "image/jpeg"
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(raw)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        p = urllib.parse.urlparse(self.path).path
        if p in ("/", "/index.html"):
            return self._page()
        if p == "/api/status":
            return self._status()
        if p == "/api/log":
            return self._json({"log": ST.logs()})
        if p == "/api/injector":
            return self._injector()
        if p == "/api/preview":
            return self._preview()
        if p == "/mixue_editor.js":
            return self._static("mixue_editor.js", "application/javascript; charset=utf-8")
        if p.startswith("/inbox/"):
            return self._inbox(p[len("/inbox/"):])
        if p == "/h5":
            self.send_response(302)
            self.send_header("Location", h5_url())
            self.end_headers()
            return
        self.send_error(404)

    def do_POST(self):
        p = urllib.parse.urlparse(self.path).path
        if p == "/api/convert":
            return self._convert()
        if p == "/api/render":
            return self._render()
        if p == "/api/run":
            return self._run()
        if p == "/api/login/send_code":
            return self._login_send_code()
        if p == "/api/login/verify":
            return self._login_verify()
        self.send_error(404)

    # ---------- 登录：发码（本人过滑块）+ 换凭证
    def _login_send_code(self):
        """在 PC 上开浏览器让**本人**过滑块，拿到票后由 PC 发码。

        滑块必须人本人过 —— 脚本只负责开页面、拿票、发码，不代劳、不破解。
        """
        try:
            j = json.loads(self._body().decode("utf-8") or "{}")
        except Exception:
            j = {}
        phone = str(j.get("phone") or "").strip()
        if not re.fullmatch(r"\d{11}", phone):
            return self._json({"success": False, "error": "请填写 11 位手机号"}, 400)
        if ST.login.get("busy"):
            return self._json({"success": False, "error": "上一轮还在进行中"}, 409)

        script = os.path.join(TOOLS, "mixue_send_code.py")
        if not os.path.isfile(script):
            return self._json({"success": False, "error": "找不到 mixue_send_code.py"}, 500)

        ST.set_login(busy=True, error="", phone=phone, code_sent=False,
                     sent_at="", logged_in=False)
        ST.add("=== 登录：开始发码（浏览器会弹出，请本人拖动滑块）===")

        env = dict(os.environ)
        env["MIXUE_PHONE"] = phone
        env["PYTHONIOENCODING"] = "utf-8"

        def pump():
            try:
                p = subprocess.Popen(
                    [sys.executable, "-u", script], env=env,
                    stdout=subprocess.PIPE, stderr=subprocess.STDOUT, cwd=TOOLS)
                ST.proc = p
                for line in p.stdout:
                    ST.add(line.decode("utf-8", "replace").rstrip())
                p.wait()
                ok = (p.returncode == 0)
                sent = False
                res = os.path.join(WORK, "pc_send_result.json")
                if os.path.isfile(res):
                    try:
                        sent = json.load(open(res, encoding="utf-8")).get("verdict") == "sent"
                    except Exception:
                        pass
                ST.set_login(busy=False, code_sent=sent,
                             sent_at=time.strftime("%H:%M:%S") if sent else "")
                ST.add("=== 发码%s ===" % ("完成，短信应已发出" if sent else "未成功"))
            except Exception as e:
                ST.set_login(busy=False, error=str(e))
                ST.add("发码失败: %s" % e)
            finally:
                ST.proc = None

        threading.Thread(target=pump, daemon=True).start()
        self._json({"success": True,
                    "msg": "浏览器窗口已弹出，请本人拖动滑块；通过后短信会发到你手机"})

    def _login_verify(self):
        """手机号 + 6 位码 → Access-Token（存内存，不落盘）。"""
        try:
            j = json.loads(self._body().decode("utf-8") or "{}")
        except Exception:
            j = {}
        phone = str(j.get("phone") or ST.login.get("phone") or "").strip()
        code = str(j.get("code") or "").strip()
        if not phone or not code:
            return self._json({"success": False, "error": "手机号或验证码为空"}, 400)

        import mixue_login as ml
        try:
            st, txt, hd = ml.post(ml.LOGIN_PATH, {"mobilePhone": phone, "captcha": code})
        except Exception as e:
            return self._json({"success": False, "error": "请求失败: %s" % e}, 502)

        try:
            data = json.loads(txt)
        except Exception:
            data = {}
        code_v = data.get("code")
        if code_v is not None and int(code_v) != 0:
            msg = str(data.get("msg") or "").replace("<br>", " ").strip()
            ST.set_login(error=msg or ("code=%s" % code_v))
            return self._json({"success": False, "error": msg or ("code=%s" % code_v),
                               "code": code_v}, 400)

        # 取 token：优先响应体 data.accessToken
        d = data.get("data") if isinstance(data.get("data"), dict) else {}
        token = ""
        for k in ("accessToken", "access_token", "token"):
            v = d.get(k)
            if isinstance(v, str) and len(v) > 20:
                token = v
                break
        if not token:
            hdr = {k.lower(): v for k, v in (hd or {}).items()}
            token = hdr.get("access-token") or hdr.get("token") or ""
        if not token:
            ST.set_login(error="响应里没找到 Access-Token")
            return self._json({"success": False, "error": "响应里没找到 Access-Token"}, 502)

        cid = ""
        for k in ("cid", "xSsosCid", "x-ssos-cid"):
            v = d.get(k)
            if isinstance(v, str) and v:
                cid = v
                break
        if not cid:
            hdr = {k.lower(): v for k, v in (hd or {}).items()}
            cid = hdr.get("x-ssos-cid") or hdr.get("xssos-cid") or ""

        ST.token = token
        ST.cid = cid
        # ★ 注入 core 的内存会话：core 的请求头函数（headers()）也要能用到
        #   这枚 token，否则 console 查询作品列表会拿到空结果（凭证只在内存，
        #   不落盘 → 环境变量里没有）。
        try:
            import mixue_sign as ms
            ms.set_session(token, cid)
        except Exception as e:
            ST.add("内存会话注入失败: %s" % e)
        ST.set_login(logged_in=True, error="",
                     token_len=len(token), cid_len=len(cid))
        ST.add("登录成功：Access-Token %d 字符（内存保存，不落盘），cid %d 字符"
               % (len(token), len(cid)))
        self._json({"success": True, "token_len": len(token), "cid_len": len(cid)})

    # ---------- 页面
    def _page(self):
        if not os.path.isfile(PAGE):
            return self.send_error(500, "mixue_console.html missing")
        raw = open(PAGE, "rb").read()
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    # ---------- 状态
    def _refresh_current(self):
        """每次都从磁盘重读当前图，避免显示与实际文件不一致。"""
        p = ST.current.get("path") or OUT_IMG
        if not os.path.isfile(p):
            return
        try:
            raw = open(p, "rb").read()
            ok, notes = check_format(raw)
            info = ST.current.get("info") or {}
            info.update({"path": p, "bytes": len(raw), "sha256": sha256(raw),
                         "compliant": ok, "notes": notes})
            ST.current["path"] = p
            ST.current["info"] = info
        except Exception:
            pass

    def _status(self):
        self._refresh_current()
        token, cid = creds()
        works = None
        if token:
            try:
                st, d = get_json("/v1/cupsticker/work/list")
                if st == 200 and isinstance(d, dict):
                    works = len(d.get("data") or [])
            except Exception as e:
                works = "ERR:%s" % e
        self._json({
            "token_ready": bool(token),
            "cid_ready": bool(cid),
            "works": works,
            "current": ST.current["info"],
            "presets": sorted(PRESETS),
            "default_preset": DEFAULT_PRESET,
            "running": bool(ST.proc and ST.proc.poll() is None),
            "port": PORT,
            "login": {
                "phone": mask_phone(ST.login.get("phone", "")),
                "busy": bool(ST.login.get("busy")),
                "code_sent": bool(ST.login.get("code_sent")),
                "sent_at": ST.login.get("sent_at", ""),
                "logged_in": bool(ST.login.get("logged_in")),
                "error": ST.login.get("error", ""),
            },
        })

    # ---------- 注入器（按**当前图**动态生成，保证载荷一致）
    def _injector(self):
        self._refresh_current()
        cur = ST.current.get("path")
        payload = b""
        if cur and os.path.isfile(cur):
            payload = open(cur, "rb").read()
        b64 = base64.b64encode(payload).decode("ascii")
        browser, runscript = injector_sources(b64)
        mode = urllib.parse.parse_qs(
            urllib.parse.urlparse(self.path).query).get("mode", ["browser"])[0]
        code = runscript if mode == "run_script" else browser
        self._json({"success": True, "code": code, "mode": mode,
                    "payload_bytes": len(payload),
                    "bytes": len(code.encode("utf-8"))})

    # ---------- 预览当前严格图
    def _preview(self):
        p = ST.current.get("path")
        if not p or not os.path.isfile(p):
            return self._json({"success": False, "error": "还没有图"}, 404)
        import base64
        raw = open(p, "rb").read()
        self._json({"success": True,
                    "b64": base64.b64encode(raw).decode("ascii"),
                    "bytes": len(raw), "sha256": sha256(raw)})

    # ---------- 转换任意图片
    def _convert(self):
        import base64
        from PIL import Image
        import io
        ctype = self.headers.get("Content-Type", "")
        raw = self._body()
        fit = "contain"
        name = "upload"
        qs = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
        try:
            if "multipart/form-data" in ctype:
                m = re.search(r"boundary=([^;]+)", ctype)
                boundary = m.group(1).strip().strip('"').encode()
                for part in raw.split(b"--" + boundary):
                    if b"filename=" in part:
                        head, _, body = part.partition(b"\r\n\r\n")
                        body = body.rstrip(b"\r\n")
                        fn = re.search(rb'filename="([^"]*)"', head)
                        name = (fn.group(1).decode("utf-8", "replace") if fn else "upload")
                        raw = body
                        break
                fit = qs.get("fit", ["contain"])[0]
            elif "application/json" in ctype:
                j = json.loads(raw.decode("utf-8"))
                fit = j.get("fit", "contain")
                # JSON 里的风格字段也走同一套解析
                for k in ("preset", "method", "level", "lo", "hi", "gamma",
                          "strength", "threshold"):
                    if k in j:
                        qs[k] = [str(j[k])]
                b64 = j.get("data", "")
                if "," in b64:
                    b64 = b64.split(",", 1)[1]
                raw = base64.b64decode(b64)
                name = j.get("filename", "upload")
            else:
                fit = qs.get("fit", ["contain"])[0]
            im = Image.open(io.BytesIO(raw))
        except Exception as e:
            return self._json({"success": False, "error": "解析图片失败: %s" % e}, 400)

        kw, preset = convert_params(qs, (qs.get("preset") or [None])[0])
        try:
            png = to_strict_bytes(im, fit=fit, trim=True, **kw)
        except Exception as e:
            return self._json({"success": False, "error": "转换失败: %s" % e}, 500)

        os.makedirs(INBOX, exist_ok=True)
        src_path = os.path.join(INBOX, "%s.png" % name.replace(".", "_"))
        open(src_path, "wb").write(raw)
        open(OUT_IMG, "wb").write(png)
        # 注入器载荷跟着当前图走
        write_injector_files(base64.b64encode(png).decode("ascii"))
        ok, notes = check_format(png)
        ST.current = {"path": OUT_IMG, "info": {
            "path": OUT_IMG, "src": src_path, "bytes": len(png),
            "sha256": sha256(png), "compliant": ok, "notes": notes,
            "src_size": [im.width, im.height], "fit": fit,
            "preset": preset, "params": kw, "params_label": params_label(kw)}}
        ST.add("已转换 %s (%d×%d, fit=%s) → 严格合规 PNG %d bytes，格式校验 %s ｜ 风格 %s"
               % (name, im.width, im.height, fit, len(png),
                  "PASS" if ok else "FAIL", params_label(kw)))
        self._json({"success": True, "bytes": len(png), "sha256": sha256(png),
                    "compliant": ok, "notes": notes,
                    "preset": preset, "params": kw,
                    "params_label": params_label(kw),
                    "b64": base64.b64encode(png).decode("ascii")})

    # ---------- 浏览器渲染好的图 → 严格 1-bit 编码（图片处理在浏览器端做）
    def _render(self):
        """浏览器按参考算法（二值/点阵 + 取景）画好 900×1230 的图，这里只做
        **严格格式编码**：1-bit 灰度 PNG + pHYs 203 DPI，并做格式校验。
        服务端这一步与 CLI 用的是同一个编码器（mixue_make_sticker.to_strict_bytes）。
        """
        import base64
        from PIL import Image
        import io
        raw = self._body()
        ctype = self.headers.get("Content-Type", "")
        if "multipart/form-data" not in ctype:
            return self._json({"success": False, "error": "需要 multipart/form-data"}, 400)
        parts = self._multipart(raw, ctype)
        if "file" not in parts:
            return self._json({"success": False, "error": "没有文件"}, 400)
        png_in = parts["file"][1]
        params = {}
        if "params" in parts:
            try:
                params = json.loads(parts["params"][1].decode("utf-8"))
            except Exception:
                params = {}
        try:
            im = Image.open(io.BytesIO(png_in))
        except Exception as e:
            return self._json({"success": False, "error": "解析图片失败: %s" % e}, 400)
        if (im.width, im.height) != (900, 1230):
            return self._json({"success": False,
                               "error": "尺寸应为 900×1230，实收 %d×%d" % (im.width, im.height)}, 400)
        try:
            # fit=stretch + trim=False：浏览器已经排好版，这里只做逐像素编码，不二次缩放
            png = to_strict_bytes(im, fit="stretch", trim=False, threshold=128)
        except Exception as e:
            return self._json({"success": False, "error": "编码失败: %s" % e}, 500)

        open(OUT_IMG, "wb").write(png)
        write_injector_files(base64.b64encode(png).decode("ascii"))
        ok, notes = check_format(png)
        tone = params.get("tone") or {}
        view = params.get("view") or {}
        label = "浏览器渲染：%s" % (
            ("点阵 %s/%s 阈值 %s" % (tone.get("density"), tone.get("pattern"), tone.get("threshold")))
            if tone.get("toneMode") == "dots"
            else ("二值 阈值 %s" % tone.get("threshold")))
        ST.current = {"path": OUT_IMG, "info": {
            "path": OUT_IMG, "bytes": len(png), "sha256": sha256(png),
            "compliant": ok, "notes": notes, "params_label": label,
            "preset": "browser", "params": {"tone": tone, "view": view}}}
        ST.add("浏览器渲染完成 → 严格 1-bit PNG %d bytes，格式校验 %s ｜ %s"
               % (len(png), "PASS" if ok else "FAIL", label))
        self._json({"success": True, "bytes": len(png), "sha256": sha256(png),
                    "compliant": ok, "notes": notes, "params_label": label,
                    "b64": base64.b64encode(png).decode("ascii")})

    # ---------- 跑上传链路
    def _run(self):
        raw = self._body()
        try:
            j = json.loads(raw.decode("utf-8")) if raw else {}
        except Exception:
            j = {}
        cleanup = j.get("cleanup", True)
        save = j.get("save", True)
        expect = str(j.get("expect_sha256") or "").strip().lower()

        # —— 先原子占位：两个请求同时进来时只能有一个真的开跑，
        #    否则会重复建作品（ST.proc 要到线程里才赋值，光查它挡不住）。
        with ST.run_lock:
            if ST.busy:
                return self._json({"success": False, "error": "已有任务在跑"}, 409)
            ST.busy = True

        def release():
            with ST.run_lock:
                ST.busy = False

        handed_off = False
        try:
            token, cid = creds()
            if not token:
                release()
                return self._json({"success": False,
                                   "error": "缺少 MIXUE_TOKEN（MIXUE_CID 可为空）"}, 400)
            img = ST.current.get("path") or OUT_IMG
            if not os.path.isfile(img):
                release()
                return self._json({"success": False, "error": "没有可上传的图"}, 400)

            # —— 钉字节：确认要上传的就是浏览器刚看到的那一版，
            #    然后原子写一份快照（后续预览再变也不影响这次上传）。
            raw_img = open(img, "rb").read()
            actual = sha256(raw_img)
            if expect and actual != expect:
                release()
                return self._json({
                    "success": False, "stale": True,
                    "error": "当前成品与预览不一致（%s ≠ %s），请重新出图"
                             % (actual[:12], expect[:12])}, 409)
            os.makedirs(SNAP_DIR, exist_ok=True)
            snap = os.path.join(SNAP_DIR, "upload_%s.png" % actual[:16])
            tmp = snap + ".tmp"
            with open(tmp, "wb") as fh:
                fh.write(raw_img)
                fh.flush()
                os.fsync(fh.fileno())
            os.replace(tmp, snap)     # 原子替换：不会读到写了一半的快照
            img = snap
            ST.add("上传快照: %s  sha256=%s%s"
                   % (os.path.basename(snap), actual,
                      "（与预览一致，已钉住）" if expect else ""))

            env = dict(os.environ)
            env["MIXUE_TOKEN"] = token
            env["MIXUE_CID"] = cid
            env["MIXUE_IMG"] = img
            env["PYTHONIOENCODING"] = "utf-8"
            if cleanup:
                env["MIXUE_CLEANUP"] = "1"
            else:
                env.pop("MIXUE_CLEANUP", None)
            if not save:
                env["MIXUE_PUT_ONLY"] = "1"
            else:
                env.pop("MIXUE_PUT_ONLY", None)
            env.pop("MIXUE_DRYRUN", None)
            env.pop("MIXUE_PUT_MARKER", None)
            env.pop("MIXUE_ALLOW_NONCOMPLIANT", None)

            ST.add("=== 开始执行 mixue_save_sticker.py（cleanup=%s save=%s）==="
                   % (cleanup, save))

            def pump():
                try:
                    p = subprocess.Popen([sys.executable, "-u", SAVER], env=env,
                                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                         cwd=HERE)
                    ST.proc = p
                    for line in p.stdout:
                        ST.add(line.decode("utf-8", "replace").rstrip())
                    p.wait()
                    ST.add("=== 结束，退出码 %s ===" % p.returncode)
                finally:
                    ST.proc = None
                    release()

            threading.Thread(target=pump, daemon=True).start()
            handed_off = True
            self._json({"success": True, "msg": "已启动"})
        except Exception as e:
            if not handed_off:
                release()
            return self._json({"success": False, "error": "启动失败: %s" % e}, 500)


def _port_busy(host, port):
    """端口是否已经被别人占着。"""
    import socket
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(1.0)
        return s.connect_ex((host, port)) == 0


def main():
    os.makedirs(INBOX, exist_ok=True)
    # —— 端口占用预检。
    # Windows 上 HTTPServer.allow_reuse_address=1（SO_REUSEADDR）允许**两个实例
    # 绑同一个端口**，后来的会把请求抢走一部分 —— 表现是「一半请求打到没有凭证
    # 的那个实例上」（登录状态、token 都不对），极难排查。所以这里直接拒绝启动。
    if _port_busy(HOST, PORT):
        print("端口 %d 已经被占用 —— 可能已经有一个控制台在跑了。" % PORT)
        print("请先关掉那个（它自己的窗口按 Ctrl+C，或任务管理器结束对应 python.exe），")
        print("或者换端口：$env:MIXUE_CONSOLE_PORT=8790; python mixue\\console\\start_console.py")
        return 1
    # 启动时把注入器和当前图对齐
    if os.path.isfile(OUT_IMG):
        try:
            write_injector_files(base64.b64encode(
                open(OUT_IMG, "rb").read()).decode("ascii"))
        except Exception as e:
            print("注入器生成失败:", e)
    token, cid = creds()
    srv = ThreadingHTTPServer((HOST, PORT), Handler)
    print("蜜雪杯贴临时控制台: http://%s:%d/" % (HOST, PORT))
    print("凭证: MIXUE_TOKEN=%s  MIXUE_CID=%s"
          % ("已设置" if token else "缺失", "已设置" if cid else "缺失"))
    print("按 Ctrl+C 停止")
    if os.environ.get("MIXUE_CONSOLE_NO_BROWSER") != "1":
        try:
            webbrowser.open("http://%s:%d/" % (HOST, PORT))
        except Exception:
            pass
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    srv.server_close()
    return 0


if __name__ == "__main__":
    sys.exit(main() or 0)
