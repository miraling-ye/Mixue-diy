# -*- coding: utf-8 -*-
"""蜜雪杯贴：自建一张作品（协议线），带分层校验。

复刻 H5 的保存链路：
    GET  /v1/file/getSignedUrl?fileName=cup-sticker-preview.png&scene=2
    PUT  <预签名地址>                body = PNG 原始字节
    POST /v1/cupsticker/work/save     {"imageUrl": "…"}   (sign/s/stamp 同在 body 内)
    GET  /v1/cupsticker/work/list

分层校验（每层独立出 PASS / FAIL / SKIP）：
    L1a OSS 是否接受上传
    L1b OSS 存下的字节是否就是我们的字节（GET 回对象比 sha256）
    L2   work/save 是否收下这个 imageUrl
    L3   作品是否真的落库（work/list 里有同 imageUrl 的条目）
    L4   作品图是否就是我们那张（下载作品图比 sha256）

⚠️ 退出码：只要有任一层是 FAIL 或 SKIP（不可验证），退出码非 0。
   「跳过 / 不可读」不算通过——避免把"没验成"当成"验过了"。

⚠️ 默认模式会在你的蜜雪账号下真的生成一条作品（可再调 work/delete 删掉）。

环境变量：
    MIXUE_TOKEN        Access-Token (JWT)      必需
    MIXUE_CID          x-ssos-cid              可选（实测为空也能正常上传/读列表）
    MIXUE_IMG          要上传的 PNG 路径        默认 mixue\\work\\mixue_sticker_strict.png
                       （**必须严格符合小程序格式**，见下；不符合会被拒绝）
    MIXUE_ALLOW_NONCOMPLIANT=1  跳过格式预检（仅用于故意的反例探针）
    MIXUE_DRYRUN=1     只打印流程，到拿预签名地址为止（不 PUT、不 save）
    MIXUE_PUT_ONLY=1   PUT + 回读校验，但**不** work/save（不产生作品记录）
    MIXUE_PUT_MARKER=1 PUT 的是标记串而不是 PNG（探测"是否真有改包规则在生效"）
    MIXUE_CLEANUP=1    验完调 work/delete 把这条作品删掉
    MIXUE_EVIDENCE_DIR 存证图目录（默认 mixue\work，文件名 mixue_work_<id>.png）

自测（不联网、不动账号）：
    python mixue\\core\\mixue_save_sticker.py --selftest
"""
import hashlib
import json
import os
import struct
import sys
import urllib.error
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mixue_sign import BASE, build_params, headers   # noqa: E402
import _paths  # noqa: E402

DEFAULT_IMG = _paths.STRICT_IMG
FILE_NAME = "cup-sticker-preview.png"
SCENE = 2
MARKER = b"MIXUE_PROBE_MARKER_NOT_A_PNG"

# 小程序格式硬约束（见 mixue\docs\MIXUE_CUPSTICKER_API.md §10）
FMT_W, FMT_H = 900, 1230
FMT_PPM = 7992          # 203 DPI


def _open(req, timeout=30):
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except Exception as e:
        return -1, str(e).encode()


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def get_json(path, **extra):
    p = build_params(**extra)
    url = BASE + path + "?" + "&".join("%s=%s" % (k, v) for k, v in p.items())
    st, raw = _open(urllib.request.Request(url, headers=headers(), method="GET"))
    try:
        return st, json.loads(raw.decode("utf-8", "replace"))
    except Exception:
        return st, raw[:400]


def post_json(path, body):
    # 抓包确证：POST 的 sign/s/stamp 与业务参数同在 JSON body 内，URL 上没有 query
    p = build_params(**body)
    data = json.dumps(p).encode("utf-8")
    st, raw = _open(urllib.request.Request(BASE + path, data=data,
                                           headers=headers(), method="POST"))
    try:
        return st, json.loads(raw.decode("utf-8", "replace"))
    except Exception:
        return st, raw[:400]


def get_bytes(url):
    st, raw = _open(urllib.request.Request(url, headers={}, method="GET"))
    return st, raw


# ------------------------------------------------------------ 格式预检
def check_format(data):
    """按小程序格式校验上传物。返回 (ok, [说明])。

    依据（H5 前端包 common-cf46247f.js）：
        900×1230 / PNG color type 0（grayscale）/ bit depth 1 / pHYs 7992 px/m（203 DPI）
    """
    notes = []
    ok = True

    def bad(msg):
        nonlocal ok
        ok = False
        notes.append("FAIL  " + msg)

    if not data.startswith(b"\x89PNG\r\n\x1a\n"):
        bad("不是 PNG")
        return ok, notes
    notes.append("PASS  PNG magic")
    i = 8
    chunks = {}
    while i + 8 <= len(data):
        ln = struct.unpack(">I", data[i:i + 4])[0]
        typ = data[i + 4:i + 8]
        chunks.setdefault(typ, []).append(data[i + 8:i + 8 + ln])
        i += 12 + ln
    if b"IHDR" not in chunks:
        bad("缺少 IHDR")
        return ok, notes
    w, h, depth, ctype = struct.unpack(">IIBB", chunks[b"IHDR"][0][:10])
    if (w, h) != (FMT_W, FMT_H):
        bad("尺寸 %dx%d ≠ %dx%d" % (w, h, FMT_W, FMT_H))
    else:
        notes.append("PASS  尺寸 %dx%d" % (w, h))
    if depth != 1:
        bad("bit depth %d ≠ 1（小程序上传的是 1-bit 灰度图）" % depth)
    else:
        notes.append("PASS  bit depth 1")
    if ctype != 0:
        bad("color type %d ≠ 0（应为 grayscale）" % ctype)
    else:
        notes.append("PASS  color type 0 (grayscale)")
    if b"pHYs" not in chunks:
        bad("缺少 pHYs（小程序带 203 DPI）")
    else:
        xp, yp, unit = struct.unpack(">IIB", chunks[b"pHYs"][0])
        if (xp, yp, unit) != (FMT_PPM, FMT_PPM, 1):
            bad("pHYs %d/%d unit=%d ≠ 7992/7992/1（203 DPI）" % (xp, yp, unit))
        else:
            notes.append("PASS  pHYs 7992/7992 unit=1 (203 DPI)")
    # 透明通道：灰度 PNG 可以带 tRNS → 必须拒绝（小程序要求 A==255）
    if b"tRNS" in chunks:
        bad("含 tRNS 块（灰度图可能带透明），小程序要求完全不透明")
    else:
        notes.append("PASS  无 tRNS 块")
    # 解码确认：每点纯黑/纯白且不透明
    try:
        import io
        from PIL import Image
        im = Image.open(io.BytesIO(data)).convert("RGBA")
        (rmin, rmax), (gmin, gmax), (bmin, bmax), (amin, amax) = im.getextrema()
        vals = (rmin, rmax, gmin, gmax, bmin, bmax)
        if not all(v in (0, 255) for v in vals):
            bad("像素灰度值不是纯 0/255（实际 R %d..%d / G %d..%d / B %d..%d）"
                % (rmin, rmax, gmin, gmax, bmin, bmax))
        elif not (rmin == gmin == bmin and rmax == gmax == bmax):
            bad("像素不是灰度（R/G/B 通道不一致）")
        elif not (amin == amax == 255):
            bad("存在非不透明像素（alpha %d..%d）" % (amin, amax))
        else:
            notes.append("PASS  像素为纯黑白且完全不透明")
    except ImportError:
        bad("缺少 Pillow，无法校验像素（装 pillow 后重试）")
    except Exception as e:
        bad("像素校验失败：%s" % e)
    return ok, notes


def _expires_of(signed):
    from urllib.parse import urlparse, parse_qs
    q = parse_qs(urlparse(signed).query)
    return q.get("Expires", ["?"])[0]


def main():
    if "--selftest" in sys.argv:
        return selftest()

    token = os.environ.get("MIXUE_TOKEN")
    cid = os.environ.get("MIXUE_CID", "")
    if not token:
        print("缺少 MIXUE_TOKEN 环境变量"
              "（MIXUE_CID 可为空：实测 2026-12-19 用手机号登录拿到的 token，"
              "在 x-ssos-cid 为空时杯贴接口照样 code=0 并能读到作品列表）")
        return 1
    img = os.environ.get("MIXUE_IMG", DEFAULT_IMG)
    dry = os.environ.get("MIXUE_DRYRUN") == "1"
    put_only = os.environ.get("MIXUE_PUT_ONLY") == "1"
    marker = os.environ.get("MIXUE_PUT_MARKER") == "1"
    allow_bad = os.environ.get("MIXUE_ALLOW_NONCOMPLIANT") == "1"
    if not marker and not os.path.isfile(img):
        print("图片不存在:", img)
        return 1

    png = open(img, "rb").read() if not marker else b""
    body = MARKER if marker else png
    local_sha = sha256(body)
    print("待上传内容: %s  %d bytes  sha256=%s"
          % ("<标记串>" if marker else img, len(body), local_sha))

    # 0) 格式预检
    if not marker:
        ok_fmt, notes = check_format(body)
        print("[0] 小程序格式预检")
        for n in notes:
            print("    " + n)
        if not ok_fmt and not allow_bad:
            print("    → 不符合小程序格式，拒绝上传。"
                  "确需上传反例请设 MIXUE_ALLOW_NONCOMPLIANT=1")
            return 1
        if not ok_fmt:
            print("    → 已通过 MIXUE_ALLOW_NONCOMPLIANT 放行（这是一次故意的反例探针）")

    # 1) 取预签名上传地址（这一请求不写任何东西）
    st, d = get_json("/v1/file/getSignedUrl", fileName=FILE_NAME, scene=SCENE)
    print("[1] getSignedUrl HTTP", st)
    if st != 200 or not isinstance(d, dict) or not d.get("data"):
        print("    失败:", d)
        return 1
    signed = d["data"]
    image_url = signed.split("?")[0]
    print("    上传地址:", image_url)
    print("    预签名有效期: Expires=%s" % _expires_of(signed))

    if dry:
        print("[dryrun] 不上传、不保存。去掉 MIXUE_DRYRUN=1 再跑。")
        return 0

    # 2) PUT 字节
    st, raw = _open(urllib.request.Request(signed, data=body, method="PUT",
                                           headers={"Content-Type": ""}))
    print("[2] PUT HTTP", st, raw[:120])
    ok_put = st in (200, 201, 204)
    print("    L1a OSS 接受上传:", "PASS" if ok_put else "FAIL")

    # 3) 把对象 GET 回来比 sha256（L1b）
    ok_l1b = None
    st, back = get_bytes(image_url)
    back_sha = sha256(back) if st == 200 else None
    print("[3] 回读对象 HTTP", st, "sha256=%s" % back_sha)
    if st == 200:
        ok_l1b = (back_sha == local_sha)
        print("    L1b OSS 存下的就是我们的字节:", "PASS" if ok_l1b else "FAIL")
    else:
        print("    L1b SKIP：回读失败（HTTP %s），该层未验证" % st)

    if put_only:
        print("[PUT_ONLY] 不做 work/save，不产生作品记录。")
        print("[结果] " + ("全部已测层通过" if (ok_put and ok_l1b is True)
                          else "存在未通过或未验证的层"))
        return 0 if (ok_put and ok_l1b is True) else 1

    # 4) 保存作品（只提交 URL）
    st, d = post_json("/v1/cupsticker/work/save", {"imageUrl": image_url})
    work_id = d.get("data") if isinstance(d, dict) else None
    print("[4] work/save HTTP", st, "->", d)
    ok_save = st == 200 and isinstance(d, dict) and d.get("code") == 0
    print("    L2 服务端收下 imageUrl:", "PASS" if ok_save else "FAIL")

    # 5) 作品列表对账（L3）
    st, d = get_json("/v1/cupsticker/work/list")
    works = []
    if isinstance(d, dict):
        works = d.get("data") or []
    hit = None
    for w in works:
        if isinstance(w, dict) and (w.get("imageUrl") or "").split("?")[0] == image_url:
            hit = w
            break
    ok_l3 = hit is not None
    print("[5] work/list HTTP", st, " 作品数:", len(works))
    print("    L3 列表里有我们这条:", "PASS" if ok_l3 else "FAIL",
          ("id=%s" % hit.get("id")) if hit else "")
    for w in works[:5]:
        if isinstance(w, dict):
            print("    -", w.get("id"), w.get("imageUrl"))

    # 6) 下载作品图比 sha256（L4）+ 落盘存证
    ok_l4 = None
    if hit and hit.get("imageUrl"):
        st, raw = get_bytes(hit["imageUrl"])
        h = sha256(raw) if st == 200 else None
        print("[6] 下载作品图 HTTP", st, "sha256=%s" % h)
        if st == 200:
            ok_l4 = (h == local_sha)
            print("    L4 作品图就是我们那张:", "PASS" if ok_l4 else "FAIL")
            out_dir = os.environ.get("MIXUE_EVIDENCE_DIR", _paths.WORK)
            os.makedirs(out_dir, exist_ok=True)
            fn = os.path.join(out_dir, "mixue_work_%s.png" % (hit.get("id") or "unknown"))
            with open(fn, "wb") as f:
                f.write(raw)
            print("    存证图:", fn)
        else:
            print("    L4 SKIP：作品图下载失败（HTTP %s），该层未验证" % st)
    else:
        print("[6] 没有可下载的作品图，L4 SKIP")

    # 7) 清理：work/delete {id}（抓包/代码确证：POST /v1/cupsticker/work/delete）
    ok_cleanup = None
    if os.environ.get("MIXUE_CLEANUP") == "1":
        wid = work_id or (hit.get("id") if hit else None)
        ok_cleanup = False
        if wid:
            st, d = post_json("/v1/cupsticker/work/delete", {"id": wid})
            good = (st == 200 and isinstance(d, dict) and d.get("code") == 0
                    and d.get("data") is not False)
            print("[7] work/delete id=%s HTTP %s -> %s  %s"
                  % (wid, st, d, "PASS" if good else "FAIL"))
            ok_cleanup = good
        else:
            print("[7] 没拿到作品 id，删除未执行  FAIL")
        # 复核：重新取列表，确认目标 id 不在里面（不能只看列表长度）
        st, d = get_json("/v1/cupsticker/work/list")
        if st == 200 and isinstance(d, dict):
            works = d.get("data") or []
            still = [w for w in works
                     if isinstance(w, dict) and w.get("id") == wid] if wid else []
            print("    清理后作品数: %d | 目标 id 仍在列表: %s"
                  % (len(works), bool(still)))
            ok_cleanup = bool(ok_cleanup) and not still
        else:
            print("    清理后列表复核失败 HTTP %s  FAIL" % st)
            ok_cleanup = False
        print("    CLEANUP:", "PASS" if ok_cleanup else "FAIL")

    # 退出码：FAIL 或 SKIP 都算没验成
    layers = {"L1a": ok_put, "L1b": ok_l1b, "L2": ok_save, "L3": ok_l3, "L4": ok_l4}
    if ok_cleanup is not None:
        layers["CLEANUP"] = ok_cleanup
    bad = [k for k, v in layers.items() if v is not True]
    if bad:
        print("[结果] 未全部通过（%s）。SKIP = 未验证，不等于通过" % ", ".join(bad))
        return 1
    print("[结果] 全部已测层通过")
    return 0


# ---------------------------------------------------------------- 离线自测
def selftest():
    """用 mock 替换网络层，验证退出码逻辑；不联网、不动账号。"""
    import mixue_save_sticker as self_mod
    self_mod = sys.modules[__name__]
    # 防止 main() 再次进入 selftest
    while "--selftest" in sys.argv:
        sys.argv.remove("--selftest")

    strict = _paths.STRICT_IMG
    png = open(strict, "rb").read() if os.path.isfile(strict) else None
    if png is None:
        print("自测需要严格合规样本:", strict)
        return 1

    good_png = png
    other = bytearray(good_png)
    other[-1] ^= 0xFF                      # 造一个"字节不一样"的图

    class Fake:
        """按场景 mock 网络层。

        注意：回读上传对象（L1b）与下载作品图（L4）的 URL 形态可能完全一样，
        所以**不能靠 URL 区分**，只能靠调用顺序（第 1 次 / 第 2 次）。
        """
        def __init__(self, put_ok=True, obj_status=200, save_code=0,
                     list_has=True, work_status=200,
                     obj_bytes=None, work_bytes=None,
                     delete_code=0, still_after_delete=False):
            self.put_ok = put_ok
            self.obj_status = obj_status
            self.save_code = save_code
            self.list_has = list_has
            self.work_status = work_status
            self.obj_bytes = obj_bytes
            self.work_bytes = work_bytes
            self.delete_code = delete_code
            self.still_after_delete = still_after_delete
            self.n_get = 0
            self.n_list = 0

    def install(fake, sent):
        def _open2(req, timeout=30):
            if req.get_method() == "PUT":
                sent["put_body"] = req.data
                return (200, b"") if fake.put_ok else (403, b"denied")
            return 200, b""
        def get_json2(path, **extra):
            if path.endswith("getSignedUrl"):
                return 200, {"code": 0, "data":
                              "https://x/oss/customer/cupsticker/20261218/a.png?Expires=1"}
            if path.endswith("work/list"):
                fake.n_list += 1
                # 第 1 次 = L3 对账（作品还在）；之后 = 删除后复核
                has = fake.list_has if fake.n_list == 1 else fake.still_after_delete
                if has:
                    return 200, {"code": 0, "data": [
                        {"id": "w1", "imageUrl": "https://x/oss/customer/cupsticker/20261218/a.png"}]}
                return 200, {"code": 0, "data": []}
            return 200, {"code": 0, "data": None}
        def post_json2(path, body):
            if path.endswith("work/save"):
                return 200, {"code": fake.save_code, "msg": "",
                             "data": "w1" if fake.save_code == 0 else None}
            if path.endswith("work/delete"):
                if fake.delete_code != 0:
                    return 200, {"code": fake.delete_code, "msg": "denied", "data": False}
                return 200, {"code": 0, "msg": "", "data": True}
            return 200, {"code": 0, "data": None}
        def get_bytes2(url):
            fake.n_get += 1
            if fake.n_get == 1:                      # L1b 回读上传对象
                if fake.obj_status != 200:
                    return fake.obj_status, b""
                return 200, (fake.obj_bytes if fake.obj_bytes is not None else good_png)
            if fake.work_status != 200:              # L4 下载作品图
                return fake.work_status, b""
            return 200, (fake.work_bytes if fake.work_bytes is not None else good_png)
        self_mod._open = _open2
        self_mod.get_json = get_json2
        self_mod.post_json = post_json2
        self_mod.get_bytes = get_bytes2

    os.environ["MIXUE_TOKEN"] = "t"
    os.environ["MIXUE_CID"] = "c"
    os.environ["MIXUE_IMG"] = strict
    os.environ.pop("MIXUE_DRYRUN", None)
    os.environ.pop("MIXUE_PUT_ONLY", None)
    os.environ.pop("MIXUE_PUT_MARKER", None)
    os.environ.pop("MIXUE_ALLOW_NONCOMPLIANT", None)
    os.environ["MIXUE_CLEANUP"] = "1"

    cases = [
        ("全通过（含清理）", Fake(), 0),
        ("PUT 失败", Fake(put_ok=False), 1),
        ("L1b 回读不可用", Fake(obj_status=403), 1),
        ("L1b 字节不符", Fake(obj_bytes=bytes(other)), 1),
        ("L2 work/save 失败", Fake(save_code=500), 1),
        ("L3 列表里没有", Fake(list_has=False), 1),
        ("L4 作品图不可读", Fake(work_status=404), 1),
        ("L4 作品图字节不符", Fake(work_bytes=bytes(other)), 1),
        ("清理 delete 失败", Fake(delete_code=500), 1),
        ("清理后 id 仍在列表", Fake(still_after_delete=True), 1),
    ]
    allok = True
    print("=== 退出码逻辑自测（离线 mock，不联网）===")
    for name, fake, want in cases:
        sent = {}
        install(fake, sent)
        rc = main()
        good = (rc == want)
        allok = allok and good
        print("  %s  %-18s 退出码=%s（期望 %s）" % ("PASS" if good else "FAIL",
                                                  name, rc, want))
        print()
    # 格式预检自测
    print("=== 格式预检自测 ===")
    ok, notes = check_format(good_png)
    print("  %s  严格合规图被接受" % ("PASS" if ok else "FAIL"))
    allok = allok and ok
    bad_png = bytearray(good_png)
    bad_png[24] = 8        # 改 IHDR 里的 bit depth
    ok2, _ = check_format(bytes(bad_png))
    print("  %s  bit depth=8 被拒绝" % ("PASS" if not ok2 else "FAIL"))
    allok = allok and not ok2
    # 注入 tRNS 块（透明通道）
    import zlib as _z
    def _chunk(t, d):
        return (struct.pack(">I", len(d)) + t + d
                + struct.pack(">I", _z.crc32(t + d) & 0xFFFFFFFF))
    trns = _chunk(b"tRNS", struct.pack(">H", 0))
    i = 8
    body = good_png[8:]
    out = bytearray(good_png[:8])
    injected = False
    while i < len(good_png):
        ln = struct.unpack(">I", good_png[i:i + 4])[0]
        typ = good_png[i + 4:i + 8]
        out += good_png[i:i + 12 + ln]
        if typ == b"IHDR":
            out += trns
            injected = True
        i += 12 + ln
    ok3, _ = check_format(bytes(out))
    print("  %s  带 tRNS（透明通道）的图被拒绝" % ("PASS" if not ok3 else "FAIL"))
    allok = allok and not ok3
    # 8-bit 灰阶图（含中间灰）
    try:
        from PIL import Image
        import io as _io
        g = Image.new("L", (900, 1230), 255)
        g.putpixel((10, 10), 128)
        buf = _io.BytesIO()
        g.save(buf, format="PNG")
        ok4, notes4 = check_format(buf.getvalue())
        print("  %s  8-bit 灰阶图被拒绝（%s）"
              % ("PASS" if not ok4 else "FAIL",
                 " / ".join(n for n in notes4 if n.startswith("FAIL"))[:80]))
        allok = allok and not ok4
    except Exception as e:
        print("  SKIP  8-bit 灰阶图用例未跑：%s" % e)
    print("=== 自测%s ===" % ("通过" if allok else "未通过"))
    return 0 if allok else 1


if __name__ == "__main__":
    sys.exit(main())
