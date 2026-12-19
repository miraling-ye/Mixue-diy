# -*- coding: utf-8 -*-
"""蜜雪线的路径单一真相源。

目录约定：

    mixue/
      core/     ← 可复用模块（sign / login / rsa / captcha / save_sticker …）
      console/  ← 本地 Web 控制台
      tools/    ← 命令行工具（产票发码、伪装、取证）
      docs/     ← 协议文档
      work/     ← 临时工作区（浏览器 profile、截图、抓包、凭证）—— 已 gitignore

所有模块都从这里取路径，**不要在别处再写死绝对路径**。
"""
import os

# core/ 的上一级 = mixue/
MIXUE_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
# 仓库根（mixue/ 的上一级）
REPO_ROOT = os.path.dirname(MIXUE_ROOT)

# 子目录
CORE = os.path.join(MIXUE_ROOT, "core")
CONSOLE = os.path.join(MIXUE_ROOT, "console")
TOOLS = os.path.join(MIXUE_ROOT, "tools")
DOCS = os.path.join(MIXUE_ROOT, "docs")

# 临时工作区：可随时清空，不进版本库
WORK = os.path.join(MIXUE_ROOT, "work")
SECRETS = os.path.join(WORK, "secrets")
SHOTS = os.path.join(WORK, "shots")
CAPTURE = os.path.join(WORK, "capture")
BROWSER_PROFILE = os.path.join(WORK, "chrome_captcha")
INBOX = os.path.join(WORK, "inbox")
SNAPSHOTS = os.path.join(WORK, "upload_snapshots")

# 一次性凭证文件（读完即删）
CREDS_FILE = os.path.join(SECRETS, "mixue_creds.json")

# 严格合规成品
STRICT_IMG = os.path.join(WORK, "mixue_sticker_strict.png")


def ensure_dirs(*dirs):
    """确保目录存在。"""
    for d in dirs:
        os.makedirs(d, exist_ok=True)
    return True


def rel(path):
    """把绝对路径显示成相对仓库根的短路径（用于日志，避免泄露绝对路径）。"""
    try:
        return os.path.relpath(path, REPO_ROOT).replace("\\", "/")
    except ValueError:
        return path
