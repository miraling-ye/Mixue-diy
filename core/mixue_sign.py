# -*- coding: utf-8 -*-
"""蜜雪杯贴(mxsa)接口的签名与请求构造。

签名规则(由 H5 前端包 mxsa-h5.mxbc.net/js/index-7891ceed.js 反推,
并用抓包中 7 个真实样本逐一验证通过):

    sign = md5( 查询串 + "c274bac6493544b89d9c4f9d8d542b84" )

  查询串 = 参数按插入顺序拼成 "k=v" 用 "&" 连接, 不含 sign 本身
           (params 里先放业务参数, 再加 s=2, stamp=毫秒时间戳)

鉴权头:
    Access-Token: 小程序会话 JWT (x-ssos-cid 同一个子账号)
    x-ssos-cid:   子账号 id

**凭证不入库**: 下面两个值请从自己的抓包/小程序会话里取, 用环境变量传进来。
    环境变量: MIXUE_TOKEN / MIXUE_CID

用法：
    set MIXUE_TOKEN=...
    set MIXUE_CID=...
    python mixue\\core\\mixue_sign.py --list-config
"""
import hashlib
import json
import os
import time

SALT = "c274bac6493544b89d9c4f9d8d542b84"
BASE = "https://mxsa.mxbc.net/api"
S = 2


def build_params(**extra):
    """构造带 sign 的参数: 业务参数 + s + stamp + sign"""
    p = dict(extra)
    p["s"] = S
    p["stamp"] = int(time.time() * 1000)
    p["sign"], _ = sign(p)
    return p


def _keep(v):
    """对齐 JS 的 if(r[p] || r[p]===0): 0 保留, false/空串/null 跳过"""
    if v is False or v is None:
        return False
    if isinstance(v, (int, float)) and not isinstance(v, bool) and v == 0:
        return True
    return bool(v)


def _ser(v):
    """对齐 JS: 对象/数组 -> JSON.stringify(紧凑); 布尔 -> true/false"""
    if isinstance(v, bool):
        return "true" if v else "false"
    if isinstance(v, (dict, list)):
        return json.dumps(v, separators=(",", ":"), ensure_ascii=False)
    return str(v)


def sign(params):
    """md5(查询串 + 盐)。

    查询串严格复刻前端 Zh() 的实现(mxsa-h5.mxbc.net/js/index-8f26ede8.js):
      - 键名按 **字典序 sort()** 排列(不是插入顺序)
      - 值不做 URL 编码
      - 跳过 falsy 值, 但 0 保留; 对象/数组用 JSON.stringify
    """
    qs = "&".join("%s=%s" % (k, _ser(params[k]))
                  for k in sorted(params.keys())
                  if k != "sign" and _keep(params[k]))
    return hashlib.md5((qs + SALT).encode("utf-8")).hexdigest(), qs


def headers():
    """请求头。

    凭证来源优先级：**内存会话**（WebUI 登录后由 console 注入）→ 环境变量。
    内存优先是必须的：WebUI 登录的 token 只存在进程内存里、不落盘，
    如果这里只读环境变量，console 查询作品列表就会拿不到凭证（返回空列表）。
    """
    token = _session_token()
    cid = _session_cid()
    h = {"Content-Type": "application/json;charset=utf-8",
         "x-ssos-cid": cid}
    if token:
        h["Access-Token"] = token
    return h


# ---------------------------------------------------------------- 内存会话
# console 在 WebUI 登录成功后调用 set_session()，把凭证放进**进程内存**。
# 不落盘、不进日志；进程退出即失效。
_SESSION = {"token": "", "cid": ""}


def set_session(token, cid=""):
    """设置内存会话凭证（console 登录成功时调用）。"""
    _SESSION["token"] = token or ""
    _SESSION["cid"] = cid or ""


def clear_session():
    _SESSION["token"] = ""
    _SESSION["cid"] = ""


def _session_token():
    if _SESSION.get("token"):
        return _SESSION["token"]
    t = os.environ.get("MIXUE_TOKEN", "")
    if t:
        return t
    _load_creds_file()
    return _SESSION.get("token", "")


def _session_cid():
    # 会话已建立（token 有了）时，cid 就是**这个会话的** cid —— 哪怕它是空的
    # （手机号登录的响应里就没有 cid）。这时绝不能再去读凭证文件，
    # 否则会把另一个账号的凭证读进来，把当前会话的 token 覆盖掉。
    if _SESSION.get("token"):
        return _SESSION.get("cid", "")
    c = os.environ.get("MIXUE_CID", "")
    if c:
        return c
    _load_creds_file()
    return _SESSION.get("cid", "")


def _creds_path():
    """一次性凭证文件的位置（work/secrets/mixue_creds.json）。"""
    try:
        import _paths  # noqa: E402
        return _paths.CREDS_FILE
    except Exception:
        here = os.path.dirname(os.path.abspath(__file__))
        return os.path.join(os.path.dirname(here), "work", "secrets",
                            "mixue_creds.json")


def _load_creds_file():
    """兜底凭证来源：读一次性凭证文件 → 放进内存 → **立即删掉文件**。

    这条通道让命令行流程也能用：
        mixue_login.py --login --verify --save   → 写 work/secrets/mixue_creds.json
        mixue_save_sticker.py                    → 读它（读完即删）→ 上传

    文件读一次就没了，所以控制台和命令行**只能二选一**先用它。

    已有内存会话时**不读、不覆盖** —— 免得把别的账号的凭证顶掉。
    """
    if _SESSION.get("token"):
        return False
    path = _creds_path()
    if not os.path.isfile(path):
        return False
    try:
        with open(path, "r", encoding="utf-8") as f:
            d = json.load(f)
    except Exception:
        return False
    try:
        os.remove(path)          # 一次性：读完即删
    except OSError:
        pass
    _SESSION["token"] = d.get("token", "") or ""
    _SESSION["cid"] = d.get("cid", "") or ""
    return bool(_SESSION["token"])


def curl_example(path, **extra):
    """打印一条可直接粘贴的 curl(不含真实凭证)"""
    p = build_params(**extra)
    return ("curl -X GET '%s%s?%s' \\\n"
            "  -H 'x-ssos-cid: $MIXUE_CID' \\\n"
            "  -H 'Access-Token: $MIXUE_TOKEN'"
            % (BASE, path, "&".join("%s=%s" % (k, v) for k, v in p.items())))


if __name__ == "__main__":
    # 自检: 用抓包样本验证签名公式
    samples = [
        ({"s": 2, "stamp": 1797593432120}, "a6a98a23a92bce1edc8e59c3d939ca19"),
        ({"s": 2, "stamp": 1797593436962}, "f025f3b347568291e77e5f4e13efbe55"),
        ({"s": 2, "stamp": 1797593432121}, "450eb9edbc669366dfd8b0c36b73348d"),
        ({"s": 2, "stamp": 1797593437446}, "03b88e0212299c6ddf289b393fcc38da"),
        ({"materialType": 1, "s": 2, "stamp": 1797593432674},
         "fa1a7f2b636fd5b91fbe28a9e380cdea"),
        ({"materialType": 2, "s": 2, "stamp": 1797593437282},
         "3f811a13e059b6b8c2e13993a4aa7f38"),
        ({"materialType": 3, "s": 2, "stamp": 1797593437283},
         "5e514463d272ee8d7fd40186daec586e"),
    ]
    ok = all(sign(p)[0] == want for p, want in samples)
    print("签名自检(7 个抓包样本):", "全部通过" if ok else "失败")
    # 额外演示: 键序按字典序, 与插入序不同的参数也正确
    demo = {"stamp": 1797593432120, "s": 2, "materialType": 2}
    print("字典序查询串:", sign(demo)[1])
    print(json.dumps(curl_example("/v1/cupsticker/config"), ensure_ascii=False))
