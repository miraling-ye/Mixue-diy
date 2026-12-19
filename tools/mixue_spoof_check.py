# -*- coding: utf-8 -*-
"""伪装脚本的**隔离验证**：不连网、不碰蜜雪接口，直接看页面里的实际取值。

为什么需要它：伪装写错时，控制台自检里看到的是 PC 的
`ANGLE (NVIDIA, … D3D11)`，很容易误判成"整个 init script 都没执行"。
实际多数情况只是**某几个常量写错了**（踩过：WebGL 的 UNMASKED 常量
应为 0x9245/0x9246，写成 0x8B5C/0x8B5D）。

跑法：
    python mixue\\tools\\mixue_spoof_check.py
"""
import io
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
CORE = os.path.join(os.path.dirname(HERE), "core")
sys.path.insert(0, CORE)
sys.path.insert(0, HERE)

from mixue_spoof import build_spoof, load_profile  # noqa: E402

JS_OUT = os.path.join(HERE, "generated_spoof.js")

EXPECT = {
    "platform": "Linux armv81",
    "webgl_vendor": "WebKit",
    "webgl_renderer": "WebKit WebGL",
    "webgl_unmasked_vendor": "Google Inc. (Qualcomm)",
    "webgl_unmasked_renderer": "ANGLE (Qualcomm, Adreno (TM) 730, OpenGL ES 3.2)",
    "screen": "377,820",
    "dpr": "3.25",
    "hasChrome": "undefined",
}


def main():
    profile = load_profile()
    spoof = build_spoof(profile)
    with io.open(JS_OUT, "w", encoding="utf-8") as f:
        f.write(spoof)
    print("已生成:", JS_OUT, len(spoof), "字节")

    from playwright.sync_api import sync_playwright
    import mixue_captcha as mc
    exe = mc.pick_browser()
    if not exe:
        print("没找到 Chrome/Edge")
        return 3

    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=exe, headless=False,
                                    args=["--no-first-run", "--window-position=200,200"])
        ctx = browser.new_context()
        errors = []
        ctx.add_init_script(script=spoof)
        page = ctx.new_page()
        page.on("pageerror", lambda e: errors.append(str(e)[:200]))
        page.goto("data:text/html,<h1>probe</h1>")
        page.wait_for_timeout(800)

        got = {
            "platform": page.evaluate("() => navigator.platform"),
            "userAgent": page.evaluate("() => navigator.userAgent"),
            "vendor": page.evaluate("() => navigator.vendor"),
            "maxTouchPoints": page.evaluate("() => navigator.maxTouchPoints"),
            "hwConcurrency": page.evaluate("() => navigator.hardwareConcurrency"),
            "languages": page.evaluate("() => JSON.stringify(navigator.languages)"),
            "uaData": page.evaluate(
                "() => navigator.userAgentData ? JSON.stringify(navigator.userAgentData.toJSON()) : 'null'"),
            "screen": page.evaluate("() => [screen.width, screen.height].join(',')"),
            "dpr": page.evaluate("() => String(window.devicePixelRatio)"),
            "orientation": page.evaluate(
                "() => screen.orientation ? screen.orientation.type : 'null'"),
            "hasChrome": page.evaluate("() => typeof window.chrome"),
            "webdriver": page.evaluate("() => navigator.webdriver"),
            "webgl_vendor": page.evaluate("""() => {
                try { var c=document.createElement('canvas'); var gl=c.getContext('webgl');
                  return gl.getParameter(gl.VENDOR); } catch(e){ return 'ERR'; } }"""),
            "webgl_renderer": page.evaluate("""() => {
                try { var c=document.createElement('canvas'); var gl=c.getContext('webgl');
                  return gl.getParameter(gl.RENDERER); } catch(e){ return 'ERR'; } }"""),
            "webgl_unmasked_vendor": page.evaluate("""() => {
                try { var c=document.createElement('canvas'); var gl=c.getContext('webgl');
                  var e=gl.getExtension('WEBGL_debug_renderer_info');
                  return e ? gl.getParameter(e.UNMASKED_VENDOR_WEBGL) : null; } catch(e){ return 'ERR'; } }"""),
            "webgl_unmasked_renderer": page.evaluate("""() => {
                try { var c=document.createElement('canvas'); var gl=c.getContext('webgl');
                  var e=gl.getExtension('WEBGL_debug_renderer_info');
                  return e ? gl.getParameter(e.UNMASKED_RENDERER_WEBGL) : null; } catch(e){ return 'ERR'; } }"""),
        }
        print("\n-- 实际取值 --")
        for k in got:
            print("  %-24s %s" % (k, str(got[k])[:90]))
        print("\n  pageerror:", errors[:3] if errors else "(无)")

        print("\n-- 与真机档案比对 --")
        bad = []
        for k, want in EXPECT.items():
            got_v = str(got.get(k))
            ok = want in got_v
            print("  %-26s %s  (期望含 %r)" % (k, "PASS" if ok else "FAIL", want))
            if not ok:
                bad.append(k)
        ctx.close()
        browser.close()

    if bad:
        print("\n  FAIL:", ", ".join(bad))
        return 1
    print("\n  全部通过：伪装已生效")
    return 0


if __name__ == "__main__":
    sys.exit(main())
