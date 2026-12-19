# -*- coding: utf-8 -*-
"""蜜雪杯贴控制台启动器。

凭证来源（按优先级）：
  1) 环境变量 MIXUE_TOKEN / MIXUE_CID
  2) 一次性文件 mixue/work/secrets/mixue_creds.json —— **读完立刻删掉**，
     凭证只留在进程环境变量里，不长期落盘

另外：**WebUI 里登录成功后，凭证只存在服务进程内存里**，不写盘、不进日志。

用法：
  python mixue\\console\\start_console.py
  → http://127.0.0.1:8788/
"""
import io
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
MIXUE_ROOT = os.path.dirname(HERE)
CONSOLE = os.path.join(HERE, "mixue_console.py")
CREDS = os.path.join(MIXUE_ROOT, "work", "secrets", "mixue_creds.json")
PORT = int(os.environ.get("MIXUE_CONSOLE_PORT", "8788"))


def port_busy(host="127.0.0.1", port=PORT):
    """端口是否已被占用。"""
    import socket
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(1.0)
        return s.connect_ex((host, port)) == 0


# —— 先探端口，**再**动凭证文件。
# 顺序很重要：Windows 上两个实例可以绑同一个端口（SO_REUSEADDR），
# 如果先读再删凭证文件，第二个实例会把待用的凭证吃掉又起不来 —— 凭证就没了。
if port_busy():
    print("端口 %d 已经被占用 —— 可能已经有一个控制台在跑了。" % PORT)
    print("请先关掉那个（它自己的窗口按 Ctrl+C，或任务管理器结束对应 python.exe），")
    print("或者换端口：$env:MIXUE_CONSOLE_PORT=8790; python mixue\\console\\start_console.py")
    print("（一次性凭证文件没有被读走，仍然留在：%s）" % CREDS)
    sys.exit(1)

token = os.environ.get("MIXUE_TOKEN", "")
cid = os.environ.get("MIXUE_CID", "")
if not token and os.path.isfile(CREDS):
    with io.open(CREDS, encoding="utf-8") as f:
        d = json.load(f)
    token = d.get("token", "")
    cid = d.get("cid", "") or cid
    os.remove(CREDS)          # 一次性：读完即删
    print("已用一次性凭证文件启动，文件已删除")
if not token:
    print("提示：没有现成凭证 —— 直接在 WebUI 的「登录」卡片里用手机号 + 短信码登录即可。")

os.environ["MIXUE_TOKEN"] = token
os.environ["MIXUE_CID"] = cid
os.environ.setdefault("MIXUE_CONSOLE_NO_BROWSER", "1")
os.environ["PYTHONIOENCODING"] = "utf-8"

sys.path.insert(0, HERE)
sys.path.insert(0, os.path.join(MIXUE_ROOT, "core"))
sys.argv = [CONSOLE]
with io.open(CONSOLE, encoding="utf-8") as f:
    code = compile(f.read(), CONSOLE, "exec")
exec(code, {"__name__": "__main__", "__file__": CONSOLE})
