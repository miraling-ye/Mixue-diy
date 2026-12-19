# -*- coding: utf-8 -*-
"""蜜雪 App 侧的请求签名（RSA），以及 App 家族接口的请求头。

来源（**真机抓包实测**，蜜雪 App 3.3.67 / HONOR LGE-AN00 Android 15）：
  抓包文件在 `mixue/work/capture/`（2026-12-19 真机 MITM）
  其请求形如：
      GET https://mxsa.mxbc.net/api/v1/app/config
          ?appId=ba660596c1d911ebabac005056883e3e
          &t=<毫秒时间戳>
          &sign=<base64url(SHA256withRSA(...))>
      headers:
          app: mxbc
          appchannel: mxbc
          appversion: 3.3.67
          Access-Token: <用户 token>
          x-ssos-cid: <cid>
          User-Agent: HONOR LGE-AN00 Android15 API35

实测结论（2026-12-19，直接影响本模块怎么用）：

1) **服务端的 RSA `sign` 并不校验**。把抓到的签名改坏、甚至完全不带签名，
   `GET /api/v1/app/nav` 依旧返回 `{"code":0,...}` 且数据完全一致。
   ⇒ `rsa_sign()` 只用于"长得像 App"，**不用于**通过校验。

2) **签名只覆盖 (appId, t)**：抓包里 `/api/v1/app/nav` 与 `/api/v1/groupcart/info`
   在同一个 t 下签名一模一样，同路径不同 t 签名就变
   ⇒ 路径与请求体不参与签名。

3) **App 真实私钥拿不到，也不必拿**：App 经阿里聚安全加固，`classes.dex` 只有
   30 个类（`com.antsafe.sec.wrapper.*`），真实代码运行时解密；
   签名实现确在 `libmxsign.so`（JNI `com.mxbc.sign.MxSign.mxSign`，
   base64 解码私钥 → mbedtls_pk_parse_key → SHA256 → PKCS1 → base64url），
   但私钥不在 APK 明文里。既然 sign 不被校验，就无需继续挖。

**这与 H5/小程序家族是两套签名**：
  - H5/小程序：md5(字典序拼串 + 盐 c274bac6493544b89d9c4f9d8d542b84)，见 mixue_sign.py
  - App：SHA256withRSA(PKCS#1 v1.5) → base64url
  两者共存；实测 H5 家族那套（md5）同样能打通登录/杯贴接口。

**私钥不入库**：放在 `mixue/work/mxsa_rsa_key.pem`（已被 .gitignore 忽略），
也可���环境变量 `MIXUE_RSA_KEY` 直接给 PEM 文本。

用法:
    from mixue_rsa import app_headers, app_url, rsa_sign
    url = app_url("/v1/customer/info")
    hdr = app_headers()          # 含 Access-Token（从 MIXUE_TOKEN 读，不打印）
"""
import base64
import json
import os
import time
import urllib.error
import urllib.request

APP_ID = "ba660596c1d911ebabac005056883e3e"   # 真机实测（App 3.3.67）
APP_BASE = "https://mxsa.mxbc.net/api"

# App 侧固定头（"指纹"）—— 全部来自真机抓包，不是猜的
APP_FIXED_HEADERS = {
    "app": "mxbc",
    "appchannel": "mxbc",
    "appversion": "3.3.67",
    "User-Agent": "HONOR LGE-AN00 Android15 API35",
    "Host": "mxsa.mxbc.net",
    "Connection": "Keep-Alive",
}

DEFAULT_KEY_FILE = os.path.join(_paths.WORK, "mxsa_rsa_key.pem")


def _load_key():
    """从环境变量或 work/ 的 pem 文件读私钥。"""
    from cryptography.hazmat.primitives import serialization
    pem = os.environ.get("MIXUE_RSA_KEY")
    if not pem:
        path = DEFAULT_KEY_FILE
        if not os.path.exists(path):
            raise FileNotFoundError(
                "找不到 RSA 私钥：把 PEM 放到 %s，或设环境变量 MIXUE_RSA_KEY" % path)
        with open(path, "rb") as f:
            pem = f.read()
    if isinstance(pem, str):
        pem = pem.encode("utf-8")
    return serialization.load_pem_private_key(pem, password=None)


def b64u(raw: bytes) -> str:
    """base64url 无填充（对齐 jsrsasign 的 hextob64u）"""
    return base64.urlsafe_b64encode(raw).decode("ascii").rstrip("=")


def rsa_sign(content: str) -> str:
    """SHA256withRSA 签名 → base64url"""
    from cryptography.hazmat.primitives import hashes
    from cryptography.hazmat.primitives.asymmetric import padding
    key = _load_key()
    sig = key.sign(content.encode("utf-8"),
                   padding.PKCS1v15(), hashes.SHA256())
    return b64u(sig)


def app_headers(token=None) -> dict:
    """App 家族请求头；token 优先取参数，其次取环境变量 MIXUE_TOKEN。"""
    h = dict(APP_FIXED_HEADERS)
    tok = token if token is not None else os.environ.get("MIXUE_TOKEN", "")
    if tok:
        h["Access-Token"] = tok
    return h


def app_query(path=None, extra=None, t=None) -> str:
    """生成 appId / t / sign 三元组（查询串）。"""
    t = int(time.time() * 1000) if t is None else int(t)
    q = "appId=%s&t=%d" % (APP_ID, t)
    if extra:
        q += "&" + "&".join("%s=%s" % (k, v) for k, v in extra.items())
    q += "&sign=" + rsa_sign(q)
    return q


def app_url(path, extra=None, t=None) -> str:
    return APP_BASE + path + "?" + app_query(path, extra, t)


def app_request(path, extra=None, body=None, token=None, method=None, timeout=25):
    """按 App 家族发一次请求，返回 (status, text, headers)。"""
    url = app_url(path, extra)
    data = json.dumps(body, ensure_ascii=False).encode("utf-8") if body is not None else None
    h = app_headers(token)
    if data is not None:
        h["Content-Type"] = "application/json;charset=utf-8"
    req = urllib.request.Request(url, data=data, headers=h,
                                 method=method or ("POST" if data is not None else "GET"))
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read().decode("utf-8", "replace"), dict(r.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace"), dict(e.headers)
    except Exception as e:  # noqa: BLE001
        return None, json.dumps({"error": str(e)}, ensure_ascii=False), {}


if __name__ == "__main__":
    q = "appId=%s&t=1" % APP_ID
    print("签名自检:", rsa_sign(q)[:24], "...", "长度", len(rsa_sign(q)))
    print("示例 URL:", app_url("/v1/customer/info"))
