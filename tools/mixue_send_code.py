# -*- coding: utf-8 -*-
"""蜜雪 PC 端「自己产票 → 自己发码」主脚本。

实测结论（2026-12-19）：
  - PC 用 App WebView 的精确 UA + 真·移动仿真视口（377×820 / dpr 3.25 /
    is_mobile / has_touch）打开官方 H5 校验页 → **阿里云滑块通过** → 拿到票据。
  - 再叠加 mixue_spoof 的 JS 层伪装（platform / WebGL / screen / UA-CH…），
    服务端才肯认这张票：只改 UA + 视口 → `7041`，加上伪装 → **`code:0`**。
  - 票据用 App 契约 POST `captchaSms`（**没有 `s` 字段**）→ 短信真发出。

本脚本做三件事：
  1) 打开校验页（**滑块必须用户本人过**，脚本不代劳、不破解）
  2) 拿到票据
  3) 用 App 契约发码，并把**服务端返回原样落盘**到 work/pc_send_result.json

边界：
  - 只做「拿票 → 发码」，不点任何真实消费动作。
  - 手机号 / 票据 / 签名不打印明文，终端只显示长度与来源字段名。

用法：
    $env:MIXUE_PHONE='13800138000'
    python mixue\\tools\\mixue_send_code.py
"""
import io
import json
import os
import sys
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
CORE = os.path.join(os.path.dirname(HERE), "core")
sys.path.insert(0, CORE)
sys.path.insert(0, HERE)

import _paths                      # noqa: E402
import mixue_captcha as mc         # noqa: E402
from mixue_spoof import build_spoof, load_profile  # noqa: E402

TICKET_FILE = os.path.join(_paths.WORK, "pc_ticket.json")
RESULT_FILE = os.path.join(_paths.WORK, "pc_send_result.json")
CONTRACT_FILE = os.path.join(CORE, "app_contract.json")

PHONE = os.environ.get("MIXUE_PHONE", "")


def masked_phone(p):
    """手机号只显示后 4 位。"""
    p = str(p or "")
    return ("*" * (len(p) - 4) + p[-4:]) if len(p) > 4 else p


def app_contract_parts():
    """App 契约要素（appId / t / sign），来自 core/app_contract.json。

    说明：App 家族的 RSA `sign` 服务端**不校验**（实测：改坏甚至完全不带，
    nav 接口照样 code:0），所以这里沿用真机抓包里的那组值即可。
    """
    with io.open(CONTRACT_FILE, encoding="utf-8") as f:
        c = json.load(f)
    return c["appId"], str(c["t"]), c["sign"]


def post_app_contract(phone, ticket, appid, t, sign):
    """用 App 契约发码；返回 (http_status, body_text)。"""
    hdrs = {
        "app": "mxbc",
        "appchannel": "mxbc",
        "appversion": "3.3.67",
        "User-Agent": "HONOR LGE-AN00 Android15 API35",
        "Accept": "*/*",
        "Content-Type": "application/json; charset=UTF-8",
    }
    body = {"mobilePhone": phone, "t": int(t), "appId": appid,
            "sign": sign, "captchaVerifyParam": ticket}
    data = json.dumps(body, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request("https://mxsa.mxbc.net/api/v1/app/captchaSms",
                                 data=data, headers=hdrs, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, r.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except Exception as e:
        return None, "ERR %s" % e


def classify(txt):
    """成功判定**只认顶层 code == 0**（不认嵌套 code、也不认 success 字段）。"""
    try:
        j = json.loads(txt or "")
    except Exception:
        return "error"
    if not isinstance(j, dict):
        return "error"
    code = j.get("code")
    try:
        if code is not None and int(code) == 0:
            return "sent"
    except (TypeError, ValueError):
        pass
    msg = str(j.get("msg") or "")
    if "人机验证" in msg:
        return "verify_failed"
    return "error"


def main():
    if not PHONE:
        print("需要环境变量 MIXUE_PHONE")
        return 2
    _paths.ensure_dirs(_paths.WORK, _paths.SHOTS)

    ua_file = os.path.join(CORE, "app_webview_ua.txt")
    ua = io.open(ua_file, encoding="utf-8").read().strip() if os.path.isfile(ua_file) else \
        ("Mozilla/5.0 (Linux; Android 15; LGE-AN00 Build/HONORLGE-AN00; wv) "
         "AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 "
         "Chrome/150.0.7871.181 Mobile Safari/537.36mxsa_mxbc")

    appid, t, sign = app_contract_parts()
    print("App 契约要素: appId=%s t=%s sign=%d 字符（来源：core/app_contract.json）"
          % (appid, t, len(sign or "")))
    print("目标手机号:", masked_phone(PHONE))

    from playwright.sync_api import sync_playwright
    exe = mc.pick_browser()
    if not exe:
        print("没找到 Chrome/Edge")
        return 3

    with sync_playwright() as pw:
        # ★ 真·移动仿真：视口 / DPR / 触摸都由浏览器**内核原生**对齐。
        #   只用 JS 改 screen.* 属性不够 —— 阿里云 SDK 会按 spoof 后的尺寸
        #   定位控件，控件跑到可视区外，滑块根本不显示。
        ctx = pw.chromium.launch_persistent_context(
            mc.PROFILE + "_send", executable_path=exe, headless=False,
            ignore_default_args=["--enable-automation"],
            user_agent=ua,
            viewport={"width": 377, "height": 820},
            device_scale_factor=3.25,
            is_mobile=True,
            has_touch=True,
            args=["--no-first-run", "--no-default-browser-check",
                  "--window-size=460,980", "--window-position=40,40"])
        try:
            ctx.add_init_script(script=mc.INIT_SCRIPT)
            # ★ 伪装脚本必须一起注入：少了这一层，服务端回 7041（实测对照）。
            ctx.add_init_script(script=build_spoof(load_profile()))
            print("  已注入伪装脚本（platform/WebGL/screen/UA-CH 等）")

            page = ctx.pages[0] if ctx.pages else ctx.new_page()
            for pg in list(ctx.pages):
                if pg is not page:
                    try:
                        pg.close()
                    except Exception:
                        pass
            page.on("pageerror", lambda e: print("   [页面异常]", str(e)[:160], flush=True))
            page.goto("%s#/captcha?id=%s&h5Jump=1" % (mc.H5, mc.SCENE_DEFAULT),
                      wait_until="domcontentloaded", timeout=45000)
            page.evaluate(mc.CLEAR_TOKEN)
            page.bring_to_front()
            page.wait_for_timeout(2500)
            print("\n  校验页已打开（UA 已设为 App WebView 精确串）。")
            print("  == 请在弹出的浏览器窗口里手动拖动滑块通过 ==\n")
            tok = mc.wait_token(page, timeout=300)
            if not tok:
                print("没拿到票据（滑块未通过或超时）")
                return 1
            print("== 票据到手（%d 字符，来源 localStorage/window.__captchaToken）==" % len(tok))
            with io.open(TICKET_FILE, "w", encoding="utf-8") as f:
                json.dump({"ticket": tok, "len": len(tok),
                           "ts": time.strftime("%Y-%m-%d %H:%M:%S")}, f)
            print("已存:", _paths.rel(TICKET_FILE))
        finally:
            try:
                ctx.close()
            except Exception:
                pass

    st, txt = post_app_contract(PHONE, tok, appid, t, sign)
    verdict = classify(txt)
    rec = {"ts": time.strftime("%Y-%m-%d %H:%M:%S"), "status": st,
           "resp": txt, "verdict": verdict,
           "phone_tail": PHONE[-4:], "ticket_len": len(tok)}
    with io.open(RESULT_FILE, "w", encoding="utf-8") as f:
        json.dump(rec, f, ensure_ascii=False, indent=1)
    print("\n== 发码结果 ==")
    print("  HTTP", st, "→ 判定:", verdict)
    print("  响应:", txt[:300])
    print("  已留档:", _paths.rel(RESULT_FILE))
    if verdict == "sent":
        print("\n  ★ code:0，短信应已发出。")
        print("  下一步（把 6 位码填进去）：")
        print("    $env:MIXUE_PHONE='<刚才那个手机号>'; $env:MIXUE_CODE='<验证码>'")
        print("    python mixue\\core\\mixue_login.py --login --verify --save")
    elif verdict == "verify_failed":
        print("\n  ⚠ 服务端判人机验证不通过 —— 通常是伪装脚本没注入或滑块没过。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
