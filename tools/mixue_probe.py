# -*- coding: utf-8 -*-
"""蜜雪小程序「杯贴」沙盒探针 —— 为移植可行性分析采集证据。

只读观察, 不改沙盒任何文件:
  1. 跟踪 usr\\miniprogramLog\\log* 的新增行(按整行边界消费, 处理截断/轮转),
     打印 wx.* API 调用与页面生命周期
  2. 轮询 temp\\ / usr\\ / store\\ 下的文件, 报告「新出现」和「已存在但被改写」两种变化;
     只有当文件大小稳定一段时间、且图片能被正常解析时���报告, 避免抓到写了一半的文件
  3. 打印蜜雪 appid / 沙盒路径 / 已下载代码包清单

用法:
    python mixue\\tools\\mixue_probe.py                # 一直观察, Ctrl+C 停止
    python mixue\\tools\\mixue_probe.py --seconds 300  # 观察 5 分钟
    python mixue\\tools\\mixue_probe.py --once         # 只打印一次现状
    python mixue\\tools\\mixue_probe.py --sandbox DIR   # 指定沙盒目录(自测用)
"""
import argparse
import os
import re
import sys
import time

from PIL import Image

MIXUE_APPID = "wx7696c66d2245d107"
IMG_EXT = (".png", ".jpg", ".jpeg", ".webp", ".bmp", ".gif")
INTEREST = ("canvas", "upload", "choose", "image", "file", "save", "preview",
            "compress", "crop", "draw", "media", "webview", "web-view")
LOG_DIR_PARTS = ("usr", "miniprogramLog")
API_RE = re.compile(r"\b(wx\.[A-Za-z0-9_]+)\s+api\s+invoke")


def log(msg):
    print("[%s] %s" % (time.strftime("%H:%M:%S"), msg), flush=True)


def _user_roots():
    appdata = os.environ.get("APPDATA") or os.path.expanduser("~")
    yield os.path.join(appdata, "Tencent", "xwechat", "radium", "users")
    yield os.path.join(appdata, "Tencent", "WeChat", "Applet")


def find_sandbox(appid=MIXUE_APPID):
    for root in _user_roots():
        if not os.path.isdir(root):
            continue
        for dirpath, dirnames, _ in os.walk(root):
            for d in list(dirnames):
                if d == appid:
                    p = os.path.join(dirpath, d)
                    if os.path.isdir(os.path.join(p, "temp")) or \
                       os.path.isdir(os.path.join(p, "usr")):
                        return p
    return None


def find_packages(appid=MIXUE_APPID):
    for root in _user_roots():
        for dirpath, dirnames, _ in os.walk(root):
            if os.path.basename(dirpath) == appid and \
               os.path.basename(os.path.dirname(dirpath)) == "packages":
                return dirpath
    return None


def describe(path):
    try:
        with Image.open(path) as im:
            return "%dx%d %s" % (im.size[0], im.size[1], im.mode)
    except Exception:
        return "(unreadable)"


def opens_cleanly(path):
    try:
        with Image.open(path) as im:
            im.load()
        return True
    except Exception:
        return False


def snapshot(sandbox):
    """{路径: (mtime, size)} —— 递归覆盖整个 appid 沙盒目录(含 mmkv 等本地缓存)"""
    out = {}
    for root, _dirs, files in os.walk(sandbox):
        if os.path.basename(root) == "miniprogramLog":
            continue
        for f in files:
            p = os.path.join(root, f)
            try:
                st = os.stat(p)
            except OSError:
                continue
            out[p] = (st.st_mtime, st.st_size)
    return out


class LogTail(object):
    """按整行边界消费日志。

    能处理: 文件被截断(长度变小则从头读)、日志目录里新增文件(轮转出的新文件)。
    不保证处理: 同名文件被整体替换成另一份内容且长度不变的情况(此时无法与追加区分)。
    """

    def __init__(self, logdir, from_start=False):
        self.dir = logdir
        self.pos = {}
        self.buf = {}
        if not from_start:
            for path in self.files():          # 只看新增
                try:
                    self.pos[path] = os.path.getsize(path)
                except OSError:
                    pass

    def files(self):
        if not os.path.isdir(self.dir):
            return []
        return sorted(os.path.join(self.dir, f) for f in os.listdir(self.dir)
                      if f.startswith("log"))

    def new_lines(self):
        out = []
        for path in self.files():
            try:
                size = os.path.getsize(path)
                start = self.pos.get(path, 0)
                if size < start:            # 被截断/重建
                    start = 0
                    self.buf[path] = b""
                if size == start:
                    continue
                with open(path, "rb") as fh:
                    fh.seek(start)
                    data = fh.read()
                self.pos[path] = start + len(data)
                data = self.buf.pop(path, b"") + data
                cut = data.rfind(b"\n")
                if cut < 0:
                    self.buf[path] = data
                    continue
                self.buf[path] = data[cut + 1:]
                for ln in data[:cut].split(b"\n"):
                    if ln.strip():
                        out.append(ln.decode("utf-8", "replace"))
            except OSError:
                continue
        return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--seconds", type=int, default=0, help="观察时长, 0=不限")
    ap.add_argument("--once", action="store_true", help="只打印一次现状")
    ap.add_argument("--sandbox", default="", help="指定沙盒目录(默认自动找蜜雪)")
    ap.add_argument("--settle", type=float, default=0.8,
                    help="文件大小需稳定多少秒才算写完(默认 0.8)")
    ap.add_argument("--max-wait", type=float, default=8.0,
                    help="图片一直解析不了时, 最多等这么久就照报(默认 8)")
    ap.add_argument("--from-start", action="store_true",
                    help="从日志开头开始读(默认只看新增行)")
    args = ap.parse_args()

    sandbox = args.sandbox or find_sandbox()
    if not sandbox or not os.path.isdir(sandbox):
        log("找不到沙盒目录 (appid=%s)" % MIXUE_APPID)
        log("请先在 PC 微信里打开一次蜜雪小程序")
        return 1

    log("沙盒: %s" % sandbox)
    pkgs = find_packages()
    if pkgs and not args.sandbox:
        for ver in sorted(os.listdir(pkgs)):
            vdir = os.path.join(pkgs, ver)
            if os.path.isdir(vdir):
                log("代码包 %s: %s" % (ver, ", ".join(sorted(os.listdir(vdir)))))

    logdir = os.path.join(sandbox, *LOG_DIR_PARTS)
    tail = LogTail(logdir, from_start=args.from_start)
    log("跟踪日志目录: %s" % logdir)

    now = time.time()
    files = {}
    for p, (mt, sz) in snapshot(sandbox).items():
        files[p] = {"size": sz, "mtime": mt, "changed_at": now,
                    "kind": "NEW", "reported": True}
    n_new = n_changed = 0
    log("沙盒现有 %d 个文件" % len(files))

    if args.once:
        for p, (mt, sz) in sorted(snapshot(sandbox).items()):
            log("  %-60s %8d  %s" % (os.path.relpath(p, sandbox), sz, describe(p)))
        return 0

    t0 = time.time()
    win = []          # 最近若干条 API 调用, 用于识别"创作缓存"序列
    try:
        while True:
            for line in tail.new_lines():
                low = line.lower()
                if "api invoke" in low or "have been invoked" in low:
                    if any(k in low for k in INTEREST) or "page " in low:
                        log("LOG  %s" % line.strip()[:180])
                if "api invoke" in low:
                    # 日志行格式: "2026-12-18 19:6:15 [log] wx.setStorageSync api invoke"
                    # 用正则取 API 名, 不要用 split()[1](那是时间戳)
                    m = API_RE.search(line)
                    name = m.group(1) if m else ""
                    if name:
                        win.append((time.time(), name))
                        win = win[-12:]
                        names = [w[1] for w in win]
                        # request → getStorageSync → setStorageSync: 小程序侧写缓存的特征序列
                        if (len(names) >= 3 and names[-1] == "wx.setStorageSync"
                                and names[-2] == "wx.getStorageSync"
                                and "wx.request" in names[:-2]):
                            log(">>> 缓存事件: wx.request → wx.getStorageSync → wx.setStorageSync")
                            win = []

            now = time.time()
            for p, (mt, sz) in sorted(snapshot(sandbox).items()):
                if os.path.join("usr", "miniprogramLog") in p:
                    continue                      # 日志自身不当作产物
                rec = files.get(p)
                if rec is None:
                    files[p] = {"size": sz, "mtime": mt, "changed_at": now,
                                "kind": "NEW", "reported": False}
                    continue
                if rec["size"] != sz or rec["mtime"] != mt:
                    # 大小变了 / 改了但大小一样(mtime 变) —— 都算"被改写"
                    if rec["reported"]:
                        rec["kind"] = "CHANGED"  # 已报告过的文件被改写
                    rec.update(size=sz, mtime=mt, changed_at=now, reported=False)
                    continue
                if rec["reported"]:
                    continue
                waited = now - rec["changed_at"]
                if waited < args.settle:
                    continue
                if p.lower().endswith(IMG_EXT) and not opens_cleanly(p):
                    if waited < args.max_wait:
                        continue                  # 还没写完, 下一轮再看
                rec["reported"] = True
                if rec["kind"] == "NEW":
                    n_new += 1
                else:
                    n_changed += 1
                log("%-7s %-50s %8d  %s" % (rec["kind"], os.path.relpath(p, sandbox),
                                            sz, describe(p)))

            if args.seconds and time.time() - t0 > args.seconds:
                break
            time.sleep(0.3)
    except KeyboardInterrupt:
        log("停止")
    log("结束: 观察 %.1f 秒, 新增 %d 个, 改写 %d 个"
        % (time.time() - t0, n_new, n_changed))
    return 0


if __name__ == "__main__":
    sys.exit(main())
