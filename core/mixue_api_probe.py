# -*- coding: utf-8 -*-
"""蜜雪杯贴接口自检(只读): 验证签名 + token 是否还能用。

环境变量:
    MIXUE_TOKEN   Access-Token (JWT)
    MIXUE_CID     x-ssos-cid
"""
import json
import os
import sys
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mixue_sign import build_params, headers, BASE   # noqa: E402


def get(path, **extra):
    p = build_params(**extra)
    url = BASE + path + "?" + "&".join("%s=%s" % (k, v) for k, v in p.items())
    req = urllib.request.Request(url, headers=headers(), method="GET")
    try:
        with urllib.request.urlopen(req, timeout=15) as r:
            body = r.read().decode("utf-8", "replace")
            return r.status, body
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except Exception as e:
        return -1, str(e)


def main():
    if not os.environ.get("MIXUE_TOKEN"):
        print("缺少 MIXUE_TOKEN 环境变量")
        return 1
    st, body = get("/v1/cupsticker/config")
    print("[config] HTTP", st)
    try:
        d = json.loads(body)
        print("   code:", d.get("code"), "msg:", d.get("msg"))
        data = d.get("data") or {}
        for k in ("status", "permitWork", "workLimit", "marketingId", "activityId"):
            if k in data:
                print("   %s = %s" % (k, data[k]))
    except Exception:
        print("   body:", body[:400])

    st, body = get("/v1/cupsticker/work/list")
    print("[work/list] HTTP", st)
    try:
        d = json.loads(body)
        works = d.get("data") or []
        print("   code:", d.get("code"), " 作品数:", len(works))
        for w in works[:6]:
            print("   -", w.get("id"), w.get("imageUrl"))
    except Exception:
        print("   body:", body[:400])
    return 0


if __name__ == "__main__":
    sys.exit(main())
