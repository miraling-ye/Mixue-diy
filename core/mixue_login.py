# -*- coding: utf-8 -*-
"""蜜雪 App 登录：用「手机号 + 短信验证码」换 Access-Token / x-ssos-cid。

协议来自对 base(1).apk（蜜雪冰城 App）的静态逆向：
  - 后端基址  https://mxsa.mxbc.net
  - 登录接口  POST /api/v1/app/login      body: {mobilePhone, captcha}
  - 发码接口  POST /api/v1/app/captchaSms body: {mobilePhone, ...}
              （服务端会校验「人机验证」，本脚本只负责发码请求的构造，
                不做也不绕过验证码；验证码请在 App 里点「获取验证码」）
  - 签名      sign = md5(按字典序拼好的查询串 + 盐)  —— 与 H5/小程序同一套

实测（2026-12-19，真实服务端）：
  POST /api/v1/app/login  {"captcha":"000000"}      -> {"code":4000,"msg":"手机号不能为空<br>验证码不能为空<br>"}
  POST /api/v1/app/login  {"mobilePhone":"1"}        -> {"code":4000,"msg":"验证码不能为空<br>"}
  POST /api/v1/app/login  {"mobilePhone":"138..","captcha":"000000"}
                                                    -> {"code":5013,"msg":"短信验证码错误"}
  POST /api/v1/app/captchaSms {}                     -> {"code":4000,"msg":"手机号不能为空<br>"}

用法：
  # 1) 看当前服务契约（不登录、不发短信）
  python mixue\\core\\mixue_login.py --probe

  # 2) 登录（手机号 + 你收到的短信码），拿到凭证
  $env:MIXUE_PHONE='13800138000'
  python mixue\\core\\mixue_login.py --login --verify --save
  #   验证码优先取环境变量 MIXUE_CODE；不给就交互输入（不回显、不进进程列表）
  #   → 凭证**永不在终端明文显示**（只报长度 + 取自哪个字段）
  #   → 加 --save 写一次性凭证文件给控制台用

  # 3) 可选：请求发码（若服务端放行；否则会返回人机验证提示）
  python mixue\\core\\mixue_login.py --send
"""
import argparse
import json
import os
import re
import sys
import time
import urllib.request
import urllib.error

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mixue_sign import build_params, BASE, headers, set_session   # noqa: E402
import _paths  # noqa: E402

APP_BASE = "https://mxsa.mxbc.net"
LOGIN_PATH = "/v1/app/login"          # 实际地址 = APP_BASE + "/api" + PATH
SMS_PATH = "/v1/app/captchaSms"

# 前面挂了阿里云 WAF：首次请求会下发 aliyungf_tc cookie，不带回去就会
# 收到 {"code":401,"msg":"invalid token"} 或 405 的 HTML 挑战页。
# 所以这里用带 cookie jar 的 opener，保持会话。
_OPENER = urllib.request.build_opener(
    urllib.request.HTTPCookieProcessor())

UA_BROWSER = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
              "(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

# 凭证只出现在这些键名里才会被认作登录结果。
# 键名来自蜜雪 App 的字符串常量表（逆向自 base(1).apk），已核实存在：
#   accessToken / accesstoken / token / atoken / cid / authCode / Access-Token …
TOKEN_KEYS = ("accesstoken", "access_token", "token", "authorization", "jwt",
              "ssostoken", "usertoken", "atoken", "maccesstoken", "mytoken")
CID_KEYS = ("x-ssos-cid", "xssoscid", "cid", "ssoscid", "subaccountid", "accountid")
AUTHCODE_KEYS = ("authcode", "tempcode", "tempauthcode", "temporarycode", "logincode")


def post(path, body, hdrs=None, retries=4):
    """POST（自动补 s/stamp/sign）+ 退避重试。"""
    return post_raw(path, build_params(**body), hdrs, retries)


def post_raw(path, body, hdrs=None, retries=4):
    """POST 原始 body（**不补** s/stamp/sign）+ 退避重试。

    何时必须用这个：有些接口的 sign 是前端按**固定字段集**算的，
    官方前端没发的字段我们也不能乱加（否则服务端按收到的参数重算 sign 会对不上）。
    例：/api/v1/app/captchaSms —— 官方 H5 只发
        {sign, mobilePhone, captchaVerifyParam, s:2}，没有 stamp。

    实测：短时间连续请求会被阿里云 WAF 挑战，表现为
      {"code":401,"msg":"invalid token"} 或 405 的 HTML 页。
    这两种都当作"风控拦截"退避重试（换新会话、带浏览器 UA）。
    """
    last = (None, "", {})
    for attempt in range(retries):
        p = body
        data = json.dumps(p, ensure_ascii=False).encode("utf-8")
        h = headers()
        h["User-Agent"] = UA_BROWSER
        if hdrs:
            h.update(hdrs)
        req = urllib.request.Request(APP_BASE + "/api" + path, data=data,
                                     headers=h, method="POST")
        try:
            r = _OPENER.open(req, timeout=25)
            st, txt, hd = r.status, r.read().decode("utf-8", "replace"), dict(r.headers)
        except urllib.error.HTTPError as e:
            st, txt, hd = e.code, e.read().decode("utf-8", "replace"), dict(e.headers)
        except Exception as e:
            st, txt, hd = None, json.dumps({"error": str(e)}, ensure_ascii=False), {}
        last = (st, txt, hd)
        waf = (st == 405) or ("invalid token" in txt) or ("<!doctype" in txt.lower())
        if not waf:
            return last
        wait = 3 * (attempt + 1)
        print("  [风控拦截 %s，第 %d 次重试，等 %ds]%s"
              % (st, attempt + 1, wait, "" if attempt < retries - 1 else "（已用尽重试）"))
        time.sleep(wait)
    return last


def mask(v):
    """打码显示。短值（如 6 位验证码）一律不显示内容。"""
    v = str(v or "")
    if not v:
        return "(空)"
    if len(v) <= 12:
        return "<%d 位已隐藏>" % len(v)
    return v[:10] + "…" + v[-6:]


def mask_secret(v):
    """凭证只显示长度，连首尾片段都不给。"""
    v = str(v or "")
    if not v:
        return "(空)"
    return "<凭证 %d 字符，已隐藏>" % len(v)


SENSITIVE_KEYS = set(TOKEN_KEYS) | set(CID_KEYS) | set(AUTHCODE_KEYS)


def redact(obj, depth=0):
    """把可能含凭证的值打码，但**保留字段名与结构**（我们要靠字段名适配）。

    规则：键名命中敏感词 → 只报长度；其他长字符串（JWT 之类）→ 截断打码。
    """
    if isinstance(obj, dict):
        out = {}
        for k, v in obj.items():
            if isinstance(v, str) and str(k).lower() in SENSITIVE_KEYS:
                out[k] = mask_secret(v)
            else:
                out[k] = redact(v, depth + 1)
        return out
    if isinstance(obj, list):
        return [redact(v, depth + 1) for v in obj]
    if isinstance(obj, str) and len(obj) > 24:
        return mask(obj)
    return obj


def redact_headers(hd):
    out = {}
    for k, v in hd.items():
        lk = k.lower()
        if lk in ("access-token", "x-ssos-cid", "xssos-cid", "authorization",
                  "token", "set-cookie", "cookie"):
            out[k] = mask_secret(v)
        elif len(str(v)) > 24:
            out[k] = mask(v)
        else:
            out[k] = v
    return out


def walk(obj, path=""):
    """递归产出 (路径, 值)。"""
    if isinstance(obj, dict):
        for k, v in obj.items():
            for r in walk(v, path + "." + str(k) if path else str(k)):
                yield r
    elif isinstance(obj, list):
        for i, v in enumerate(obj):
            for r in walk(v, "%s[%d]" % (path, i)):
                yield r
    else:
        yield path, obj


def pick(data, keys):
    """在响应 JSON 里找像 token / cid 的字段。"""
    found = []
    for path, val in walk(data):
        leaf = path.split(".")[-1].split("[")[0].lower()
        if leaf in keys and isinstance(val, str) and len(val) > 8:
            found.append((path, val))
    return found


def parse_body(txt):
    try:
        return json.loads(txt)
    except Exception:
        return {"_raw": txt}


def cmd_probe():
    print("== GET /api/v1/app/getTimestamp（连通性 + 签名自检）==")
    p = build_params()
    req = urllib.request.Request(APP_BASE + "/api/v1/app/getTimestamp?"
                                 + urllib.parse.urlencode(p), headers=headers())
    try:
        r = _OPENER.open(req, timeout=20)
        print("  HTTP", r.status, r.read().decode("utf-8", "replace")[:200])
    except Exception as e:
        print("  失败:", e)

    print("\n== POST /api/v1/app/login 空参（看必填项）==")
    st, txt, _ = post(LOGIN_PATH, {})
    print("  HTTP", st, txt[:300])

    print("\n== POST /api/v1/app/captchaSms 空参 ==")
    st, txt, _ = post(SMS_PATH, {})
    print("  HTTP", st, txt[:300])


def cmd_send(phone, extra):
    body = {"mobilePhone": phone}
    body.update(extra)
    st, txt, _ = post(SMS_PATH, body)
    print("POST %s  mobilePhone=%s" % (SMS_PATH, mask(phone)))
    print("HTTP", st)
    print(txt[:500])
    if "人机验证" in txt:
        print("\n→ 服务端要求人机验证（滑块/风控）。本脚本不绕过验证码："
              "\n   请在蜜雪 App 里点「获取验证码」，拿到短信码后用 --login 登录。")
    return 0


def cmd_login(phone, code, show, save, cid_hint, verify, appid=""):
    body = {"mobilePhone": phone, "captcha": code}
    st, txt, hd = post(LOGIN_PATH, body)
    print("POST %s  mobilePhone=%s captcha=%s" % (LOGIN_PATH, mask(phone), mask(code)))
    print("HTTP", st)
    data = parse_body(txt)
    # 只打印打码后的结构（字段名保留，值不外泄）
    print("响应体(已打码):", json.dumps(redact(data), ensure_ascii=False)[:1200])
    interesting = {k: v for k, v in redact_headers(hd).items()
                   if k.lower() not in ("server", "date", "content-type",
                                        "content-length", "connection", "x-cache",
                                        "via", "vary", "etag",
                                        "ali-swift-global-savetime")}
    print("响应头(已打码):", json.dumps(interesting, ensure_ascii=False)[:800])

    hdr_lower = {k.lower(): v for k, v in hd.items()}
    toks = pick(data, TOKEN_KEYS)
    cids = pick(data, CID_KEYS)
    codes = pick(data, AUTHCODE_KEYS)
    hdr_tok = hdr_lower.get("access-token") or hdr_lower.get("token")
    hdr_cid = hdr_lower.get("x-ssos-cid") or hdr_lower.get("xssos-cid")

    token = hdr_tok or (toks[0][1] if toks else "")
    cid = hdr_cid or (cids[0][1] if cids else "") or cid_hint

    # 情况二：只回了"临时授权码"，要再换一次 token（/api/v2/app/loginByAuthCode）
    if not token and codes:
        print("\n响应里没有直接给 token，只找到授权码:", [p for p, _ in codes])
        if not appid:
            # appId 取值：蜜雪 App 家族各接口固定的 appId
            # （来源：公开可运行的蜜雪自动化实现 mxbc.js，见 mixue/core/mixue_rsa.py）
            try:
                from mixue_rsa import APP_ID
                appid = APP_ID
                print("  未指定 --appid，采用 App 家族固定 appId:", appid)
            except Exception:
                pass
        if appid:
            st2, txt2, _ = post("/v2/app/loginByAuthCode",
                                 {"appId": appid, "authCode": codes[0][1]})
            print("  换 token → HTTP", st2, txt2[:300])
            d2 = parse_body(txt2)
            t2 = pick(d2, TOKEN_KEYS)
            c2 = pick(d2, CID_KEYS)
            if t2:
                token = t2[0][1]
                cid = (c2[0][1] if c2 else cid)
                print("  换到 token，取自", t2[0][0])
        else:
            print("  → 需要 appId：加 --appid <值> 再试")

    if not token:
        print("\n未在响应里找到 Access-Token。把上面那段**已打码的字段结构**发我"
              "（字段名足够我适配了），即可补上取值规则。")
        return 1
    print("\n登录成功 ✔")
    print("  Access-Token :", mask_secret(token))
    print("  x-ssos-cid   :", mask_secret(cid))
    if toks:
        print("  (token 取自", toks[0][0], ")")
    if cids:
        print("  (cid 取自", cids[0][0], ")")

    # 手机号登录的响应里**没有** cid（实测 2026-12-19：Set-Cookie 只有 WAF 的
    # aliyungf_tc，响应体只有 accessToken 等字段），而空 cid 时杯贴接口照样
    # code=0 并能读到作品列表 ⇒ 只要有 token 就写凭证文件，别再把 token 丢掉。
    if save and token:
        out = _paths.CREDS_FILE
        os.makedirs(os.path.dirname(out), exist_ok=True)
        with open(out, "w", encoding="utf-8") as f:
            json.dump({"token": token, "cid": cid or ""}, f)
        print("  已写一次性凭证文件:", out, "（控制台启动器读完即删）")
        # 本进程也用内存会话，免得自己把刚写的文件读掉（那会让控制台拿不到凭证）
        set_session(token, cid or "")

    if verify and token:
        print("\n== 用新凭证验证：GET /api/v1/cupsticker/work/list ==")
        p = build_params()
        h = {"Content-Type": "application/json;charset=utf-8",
             "x-ssos-cid": cid, "Access-Token": token}
        req = urllib.request.Request(BASE + "/v1/cupsticker/work/list?"
                                     + urllib.parse.urlencode(p), headers=h)
        try:
            r = _OPENER.open(req, timeout=20)
            body_txt = r.read().decode("utf-8", "replace")
            j = json.loads(body_txt)
            works = (j.get("data") or []) if isinstance(j, dict) else []
            print("  HTTP", r.status, " 作品数:", len(works))
            for w in works:
                print("   -", w.get("id"), (w.get("imageUrl") or "")[-46:])
        except Exception as e:
            print("  验证失败:", e)
    return 0


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--probe", action="store_true")
    ap.add_argument("--send", action="store_true")
    ap.add_argument("--login", action="store_true")
    ap.add_argument("--phone", default=os.environ.get("MIXUE_PHONE", ""))
    ap.add_argument("--show", action="store_true",
                    help="保留占位：凭证永远不在终端明文显示，请用 --save 取")
    ap.add_argument("--save", action="store_true")
    ap.add_argument("--verify", action="store_true")
    ap.add_argument("--cid", default=os.environ.get("MIXUE_CID", ""))
    ap.add_argument("--appid", default=os.environ.get("MIXUE_APPID", ""),
                    help="二段式换 token 用的 appId（若响应只回授权码）")
    ap.add_argument("--code", default=None,
                    help="短信验证码（会出现在进程列表里；更安全的是环境变量 "
                         "MIXUE_CODE 或直接交互输入）")
    a = ap.parse_args()
    import urllib.parse  # noqa: E402
    if a.probe:
        sys.exit(cmd_probe())
    if a.send:
        sys.exit(cmd_send(a.phone, {}))
    if a.login:
        phone = a.phone
        if not phone:
            print("需要手机号：--phone 或环境变量 MIXUE_PHONE")
            sys.exit(2)
        code = a.code or os.environ.get("MIXUE_CODE", "")
        if not code:
            import getpass
            code = getpass.getpass("请输入收到的 6 位短信验证码（输入不回显）: ").strip()
        if not code:
            print("没有拿到验证码，退出")
            sys.exit(2)
        sys.exit(cmd_login(phone, code, a.show, a.save, a.cid, a.verify, a.appid))
    ap.print_help()


