# -*- coding: utf-8 -*-
"""删除你自己账号上的蜜雪杯贴作品（**只删你点名的那几条**）。

凭证来源（与其它脚本一致）：
    1) 环境变量 MIXUE_TOKEN（可选 MIXUE_CID）
    2) 一次性凭证文件 mixue\\work\\secrets\\mixue_creds.json（读完即删）
       —— 由 `python mixue\\core\\mixue_login.py --login --verify --save` 写出

用法：
    # 只看当前有哪些作品（不删任何东西）
    python mixue\\tools\\mixue_delete_work.py --list

    # 删指定作品（可给多个 id）
    python mixue\\tools\\mixue_delete_work.py <作品id>

安全约定：
    - **不给 id 就不删**（只有 --list）
    - 成功判定**只认顶层 code == 0**
    - 删完立刻回查 work/list，把剩余作品列出来
"""
import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(
    os.path.abspath(__file__))), "core"))

from mixue_save_sticker import get_json, post_json   # noqa: E402
import mixue_sign                                      # noqa: E402


def list_works():
    st, d = get_json("/v1/cupsticker/work/list")
    if st != 200 or not isinstance(d, dict) or d.get("code") != 0:
        print("读作品列表失败: HTTP %s %s" % (st, d))
        return None
    return d.get("data") or []


def main():
    args = [a for a in sys.argv[1:] if not a.startswith("-")]
    only_list = "--list" in sys.argv

    if not (args or only_list):
        print(__doc__)
        return 2

    if not mixue_sign._session_token():
        print("没有凭证。先准备其中一种：")
        print("  $env:MIXUE_TOKEN='<Access-Token>'")
        print("  python mixue\\core\\mixue_login.py --login --verify --save"
              "   # 写一次性凭证文件")
        return 2

    works = list_works()
    if works is None:
        return 1
    print("当前作品数: %d" % len(works))
    for w in works:
        print("  - %s  %s" % (w.get("id"), w.get("imageUrl")))

    if only_list or not args:
        return 0

    rc = 0
    for wid in args:
        st, d = post_json("/v1/cupsticker/work/delete", {"id": wid})
        ok = (st == 200 and isinstance(d, dict) and d.get("code") == 0
              and d.get("data") is not False)
        print("delete id=%s HTTP %s -> %s  %s"
              % (wid, st, d, "PASS" if ok else "FAIL"))
        if not ok:
            rc = 1

    left = list_works()
    if left is not None:
        print("剩余作品数: %d" % len(left))
        for w in left:
            print("  - %s  %s" % (w.get("id"), w.get("imageUrl")))
    return rc


if __name__ == "__main__":
    sys.exit(main())
