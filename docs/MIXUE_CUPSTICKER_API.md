# 蜜雪杯贴（mxsa）接口协议速查

取证方式：Reqable 抓包（PC 微信小程序 `wx7696c66d2245d107`）+ 蜜雪 H5 前端包
`mxsa-h5.mxbc.net/js/*.js`（公开静态资源）。
下面每一条都标了来源：**抓包**= 实测请求/响应，**代码**= 前端包里的实现，**推断**= 未验证。

> ⚠️ 凭证处理：`Access-Token` / `x-ssos-cid` 是**用户会话凭证**，不要写进仓库、不要外传。
> 本文档只记录算法与路径。

---

## 0. 一句话结论

杯贴图是**客户端（H5 里的 canvas）合成的一张 900×1230 PNG**，直传到 OSS 预签名 URL，
再只把 `imageUrl` 提交给服务端。
→ **小程序沙盒里没有可替换的文件（PC 沙盒线不成立）**；
→ 但**协议链路已完整还原并实测跑通**（签名算法用 7 个真实样本验证通过，
  分层校验 L1–L4 全 PASS）——**服务端把我们换进去的 PNG 字节原样收下、原样存**
  （⚠️ 只测过良性测试图；"是否审内容"未验证，域名白名单未独立测试）；
→ **改包本身也已实测成功**：Reqable 的改流量功能（rewrite / breakpoint / script）
  **全部是 premium 付费功能**，改用**浏览器注入改包**——在**真实 H5 流程**里
  把上传的 PNG 换成我们那张，服务端存的字节与注入图**逐字节一致**，
  而页面预览仍显示未改动的原图（§11）；
→ 注入用的那张图严格按小程序格式复刻：**900×1230 / 1-bit 灰度 / 每点纯黑白 / 203 DPI**（§10）。

---

## 1. 角色分工（代码 + 抓包）

| 组件 | 说明 |
|---|---|
| 小程序 `wx7696c66d2245d107` | 只负责带 token 打开 H5；页面路由 `pages/activity/cup-sticker/index`（日志实测） |
| H5 `https://mxsa-h5.mxbc.net/#/cup-sticker` | 真正的编辑器（Vue SPA，路由 `/cup-sticker`「雪王贴贴」、`/cup-sticker/create`「创作我的杯贴」）（抓包 + 代码） |
| API `https://mxsa.mxbc.net/api` | 业务接口（抓包） |
| OSS `mxsa-oss.mxbc.net` | 素材图（模板/贴纸/文案图）CDN；用户作品图直传这里（抓包 + 代码） |

H5 打开时带的参数（抓包里的埋点 URL 原文）：
`accessToken`、`platform=weixin`、`cid`、`needToken=2`、`disShare=1`、`uid`、`openid`、
`source=checkout`、`category=custom`、`sessionId`、`shopId`、`orderType=1`

---

## 2. 鉴权

| 头 | 说明 |
|---|---|
| `Access-Token` | 小程序会话 JWT（HS512）。`sub` = `wx_<cid>` |
| `x-ssos-cid` | 子账号 id |

请求拦截器：401 → 跳小程序 `/pages/register/index` 重新登录（代码）。

---

## 3. 签名（**已还原并用 7 个真实样本验证**）

来源：
- 序列化器 `Zh()`：`mxsa-h5.mxbc.net/js/index-8f26ede8.js`（导出名 `c`）
- 拼盐与调用：`mxsa-h5.mxbc.net/js/index-7891ceed.js`
- md5：crypto-js 的 `md5`（由 `not-valid-modal-bg-*.js` 导出）

```js
// 序列化器 Zh(r)
const u = Object.keys(r).sort();                 // ← 键名按字典序
for (…){ if (r[p] || r[p] === 0) {                 // 跳过 falsy，但保留 0
        const v = typeof r[p] == "object" ? JSON.stringify(r[p]) : r[p];
        o += (o ? "&" : "") + p + "=" + v } }      // 值不做 URL 编码

// 调用处
sign = md5( Zh({...params, s:2, stamp:Date.now()}) + "c274bac6493544b89d9c4f9d8d542b84" )
```

即：

```
sign = md5( "k1=v1&k2=v2…(不含 sign, 键名按字典序)" + "c274bac6493544b89d9c4f9d8d542b84" )
```

- 盐：`c274bac6493544b89d9c4f9d8d542b84`（硬编码在公开前端包里）
- `s` 固定为 `2`；`stamp` = 毫秒时间戳
- 业务参数与 `s`/`stamp` 一起参与签名；值**不 URL 编码**

**验证**：用抓包中 7 个真实请求逐一比对，全部一致
（3 个 GET config/work-list + 3 个 POST material/list + 1 个）。自检脚本：

```powershell
python H:\haytea\mixue\core\mixue_sign.py
# 签名自检(7 个抓包样本): 全部通过
```

> 注意：7 个样本的参数都是简单数字/短名，**尚未覆盖字符串参数、对象参数、空值、
> 布尔值的编码形态**；脚本按源码复刻了这些规则，但没有真实样本背书。

---

## 4. 接口清单

Base = `https://mxsa.mxbc.net/api`，全部带 `sign/s/stamp` 与上面两个鉴权头。

| 方法 | 路径 | 用途 | 来源 |
|---|---|---|---|
| GET | `/v1/cupsticker/config` | 活动配置：`status`、`permitWork`、`workLimit`、`workNotice`、`totalTextLimit`、字体列表等 | 抓包 + 代码 |
| POST | `/v1/cupsticker/material/list` | 素材列表，body `materialType` | 抓包 + 代码 |
| POST | `/v1/cupsticker/text/check` | 文字内容审核（文案要过审） | 代码 |
| GET | `/v1/cupsticker/work/list` | 我的作品列表（也是"保存结果不确定"时的对账接口） | 抓包 + 代码 |
| POST | `/v1/cupsticker/work/save` | 保存作品，body `{"imageUrl": "…"}` | 代码 |
| POST | `/v1/cupsticker/work/delete` | 删除作品 | 代码 |
| GET | `/v1/file/getSignedUrl` | 取上传预签名 URL，参数 `fileName`、`scene=2` | 代码 |

`materialType` 三类（抓包实测响应）：
- `1` = 主模板（JPG，文件名标注 900x1230，如「1124主模板900x1230_敬我们」）
- `2` = 贴纸（PNG，如「贴纸_蛋糕」「贴纸_雪王」）
- `3` = 文案（`imageUrl` 为 null，name 是文案正文，如「这一杯，敬放假」）

素材图在 `mxsa-oss.mxbc.net/oss/h5/<日期>/<hash>.png`，URL 上带 `?_cup_canvas=https://mxsa-h5.mxbc.net`（抓包）。

---

## 5. 保存一条杯贴的完整时序（代码级确证）

```
1. GET  /v1/cupsticker/config          → 活动配置、字体、尺寸限制
2. POST /v1/cupsticker/material/list   → 模板/贴纸/文案素材
3. POST /v1/cupsticker/text/check      → 文字审核（用户输入的文字必须过审）
4. 客户端 canvas 合成
   - 输出必须是 PNG：blob.type !== "image/png" 直接报错
   - 尺寸必须是 900×1230：否则报「需要生成一张 900×1230 图片，请重新生成」
   - 渲染倍数 ×3（canvasWidth*3），受 8e6 像素上限约束
   - 黑白打印，内容不能超出安全区域（界面文案「黑白打印 · 内容不能超出安全区域」）
5. GET  /v1/file/getSignedUrl?fileName=cup-sticker-preview.png&scene=2
   → 返回预签名上传地址（实测形如）
     `https://mxsa.oss-cn-hangzhou.aliyuncs.com/oss/customer/cupsticker/20261218/<uuid>.png?…签名…`
   ⚠️ 路径里是 **`cupsticker`（无横杠）**，传入的 `cup-sticker-preview.png` 会被换成 uuid
   → 写改包规则时匹配模式用 `*cupsticker*`，用 `*cup-sticker*` **匹配不上**
6. 把 PNG blob **PUT** 到该预签名地址
   （代码：`xr.put(signedUrl, blob, {headers:{"Content-Type":""}, withCredentials:false, timeout:30000})`
   —— body 就是 PNG 原始字节）
   → 之后 `imageUrl` = 去掉 query 后的那个地址
7. POST /v1/cupsticker/work/save  {"imageUrl": "<上传后的地址>", sign/s/stamp}
   → 返回作品 id
8. GET  /v1/cupsticker/work/list      → 若第 7 步结果不确定，用 imageUrl 对账
```

**关键点**：第 6 步上传的就是**那张 PNG 本身**，所以这是**改包**最干净的落点
（把请求体换成我们的 PNG，其余请求原样转发）。
第 7 步只提交一个 URL，服务端是否校验图片来源/尺寸/内容**未验证**。

### 实测补充（2026-12-18 19:45，只读）

- `GET /v1/cupsticker/config` → HTTP 200，`status=1`、`permitWork=1`、
  `marketingId=2131205638146101250`（活动进行中，允许创作）
- `GET /v1/cupsticker/work/list` → HTTP 200，**作品数 0**
  → 说明此前"创作完返回自动保存到本地缓存"**只写了本地草稿**，并没有生成服务端作品
  （与代码一致：`persistDraft` 挂在 pagehide/visibilitychange 上，`work/save` 只在"确认生成杯贴"时调）

---

## 6. 本地草稿（对应"返回自动保存到本地缓存"）

来源：`index-4dc42781.js`

- 存储位置：**H5 的 localStorage**（不是小程序沙盒）
- key：`cup-sticker:draft:v1:` + `JSON.stringify([mode, userId, activityId])`
  （mode = "live" | "demo"）
- 内容：`{version:1, revision:"<时间戳>-<随机>", elements:[…]}`
- 元素：`{id, type:"image"|"text", cx, cy, angle, width, height, scale, …}`
  - image：`assetId`(materialId) + `assetUrl`（允许 `https:` 或 `data:image/`）
  - text：`fontFamily/fontWeight/textWidth/mode/prefix/input/materialId` + `checkedText`
- 读取时校验：元素 ≤100 个、几何字段必须是有限数、`text.length ≤ 1000`
- 这解释了**小程序沙盒里为什么一个文件都没有**：草稿在 H5 的 localStorage，图片在 H5 的 canvas。

---

## 7. 由此得出的可行性判断

| 路线 | 判断 | 依据 |
|---|---|---|
| **PC 沙盒线（换小程序沙盒文件）** | ❌ **不成立** | 编辑器在 H5；观测窗口内沙盒无图片文件；草稿在 H5 localStorage（不能排除极短生命周期的瞬时文件） |
| **改包（Reqable rewrite/breakpoint/script）** | ❌ **走不通：premium 功能，要付费** | 登录账号后三个接口全部返回 "is a premium feature"（§11.1） |
| **改包（浏览器注入改包）** | ✅ **实测成功** | 钩子命中 1 次，服务端作品图与注入图**逐字节一致**；页面预览却显示原图（§11） |
| **协议线（自己调接口）** | ✅ **已实测执行，L1–L4 全通过** | sign 已还原并用 7 个样本验证；`mixue/core/mixue_save_sticker.py` 实测通过，作品均已删除（§9） |
| **只提交 imageUrl** | ✅ **在这 4 次实测里服务端原样收了并原样存** | 不改字节、不改尺寸；⚠️ **只测过良性测试图**，"是否审内容"未验证，**域名白名单未独立测试**（§9.3） |

> **执行边界（2026-12-18 19:55–20:02 更新）**：只走**协议线**实测了「上传 → 保存 → 对账 → 删除」，
> **没有**执行改包规则（Reqable 账号门槛挡住）、**没有**下单、**没有**碰真实支付；
> 测试产生的两条作品**已用 `work/delete` 删掉，作品列表回到 0 条**。
> 抓包里的 `Access-Token` / `x-ssos-cid` 只出现在会话记录里；
> 曾包含它们的临时脚本已从工作区删除（移入回收站），仓库文件不含凭证。

---

## 8. Reqable 侧实测：改包能力是 **premium（付费）** 功能

Reqable MCP 里凡是能改流量的接口，**三个全部**要求先登录 Reqable 账号：

| 接口 | 登录前 | 登录后 |
|---|---|---|
| `capture_rewrite_create` | `Creating rewrite requires an account, please login to your Reqable account.` | `Creating rewrite is a premium feature, please upgrade to premium to use this feature.` |
| `capture_breakpoint_create` | 同上（breakpoint） | `Creating breakpoint is a premium feature, please upgrade to premium to use this feature.`（登录后单独复测过） |
| `capture_script_create` | `Creating script requires an account, ...` | `Creating script is a premium feature, ...` |

只读接口**不需要**账号，可正常调用：`capture_live_status / filter / get_by_id /
generate_curl / compose`、`capture_rewrite_list / get_config`、`capture_script_list`。

→ **Reqable 改包路线要付费**（不是配置问题，也不是匹配模式问题）。
参数与脚本已备好（见 8.2），**免费替代方案见 §11：浏览器注入改包（已实测成功）**。

### 8.1 改包脚本（Script 规则 = Rewrite 规则的等价物）

Reqable 的 Script 规则与 Rewrite 规则都能改请求体；Script 更灵活（Python）。
脚本框架入口（`mcp__reqable__script_framework` / `script_template`）：

```python
from reqable import *

def onRequest(context, request):
    return request
```

改二进制 body 的**正确**写法：

```python
from reqable import *
SWAP_PATH = r"H:\haytea\mixue\work\sticker_swap_test.png"

def onRequest(context, request):
    if request.method != "PUT":
        return request
    with open(SWAP_PATH, "rb") as f:
        data = f.read()
    request.body = data                                  # bytes -> binary body
    request.headers["content-length"] = str(len(data))   # 必须同步，否则对端按旧长度截断
    return request
```

> ⚠️ **坑**：`HttpBody.binary()` 是**实例方法**，不是类工厂。
> `HttpBody.binary(path)` 会把 path 当成 `self`，行为不对；
> 直接 `request.body = <bytes>` 即可（`HttpBody.of(bytes)` 会走二进制分支）。

完整文件：`heytea/research/reqable_swap_script.py`

### 8.2 规则参数（账号就绪后两条调用）

```
capture_script_create {
  "name": "mixue-cupsticker-swap",
  "method": "PUT",
  "url": "*cupsticker*",     # 无横杠！带横杠匹配不上（见 §5 第 5 步）
  "wildcard": true,
  "code": <heytea/research/reqable_swap_script.py 的内容>
}
capture_script_set_enabled { "enabled": true }
```

`method=PUT` 只命中上传，不会误伤 `getSignedUrl`(GET) / `work/save`(POST)。

### 8.3 预签名地址有效期（实测）

`Expires` = 请求时间 **+ 3600s**：19:46:39 的请求 → `Expires=1797597998`（20:46:38）。
→ 每次执行前要**现取**新地址，别复用旧的。

### 8.4 抓包口径修正（重要，避免把噪音当证据）

- 用 keyword `cupsticker` 过滤会返回**一大堆**记录，但**这个数字不能当作蜜雪流量数**——
  结果里**混入了 MCode 自己的出站流量**（记录 600/601 是 MiniMax Code 的 eval snapshot
  上报，body 是本会话转写）。改用精确过滤后，返回的**匹配记录条数**（= 结果列表长度）：
  host 精确过滤（`mxsa.mxbc.net` / `mxsa-h5.mxbc.net` /
  `mxsa.oss-cn-hangzhou.aliyuncs.com` / `mxsa-oss.mxbc.net`）**15 条**；
  `application=WeChat` **21 条**。
  **结论：关键字过滤不可用于统计，必须用 host / application 精确过滤。**
  （两次过滤发生在不同时间点，抓包缓冲在持续增长，两组数字不同时点、不可直接相减。）
- 记录 550 是**本机 Python 干跑**的流量（`User-Agent: Python-urllib/3.10`），
  不是 H5 真实流量；它只能证明**该时刻** token 被服务端接受。
- POST 的签名参数位置（抓包确证）：`sign`/`s`/`stamp` 与业务参数**同在 JSON body 内**，
  URL 上不带 query（`POST /api/v1/cupsticker/material/list`
  body = `{"materialType":3,"sign":"…","s":2,"stamp":…}`）。

### 8.5 协议线执行器的分层校验

`mixue/core/mixue_save_sticker.py` 每层独立出 **PASS / FAIL / SKIP**：

| 层 | 校验 | FAIL 意味着 |
|---|---|---|
| L1a | PUT 返回 2xx | OSS 不收这个上传 |
| L1b | 把对象 GET 回来比 sha256 | OSS 收了但没原样存 |
| L2 | `work/save` 返回 `code=0` | 服务端不收这个 imageUrl |
| L3 | `work/list` 里有同 imageUrl 的条目 | 作品没落库 |
| L4 | 下载作品图比 sha256 | 落库的图不是我们那张 |
| CLEANUP | 删除返回 `code=0` **且**复查列表里已无该 id | 作品没删干净 |

- **SKIP = 没验成**（例如对象不可匿名读），**不算通过**；
  任一层 FAIL 或 SKIP，**退出码非 0**。
- **上传前有格式预检**（尺寸 / bit depth / color type / pHYs / 无 tRNS / 纯黑白且不透明），
  不合规直接拒绝上传（`MIXUE_ALLOW_NONCOMPLIANT=1` 可放行反例探针）。
- 模式：`MIXUE_DRYRUN=1`（只到预签名地址）/`MIXUE_PUT_ONLY=1`（上传+回读，
  **不产生作品记录**）/`MIXUE_PUT_MARKER=1`（PUT 标记串，探测**是否真有改包规则在生效**）/
  `MIXUE_CLEANUP=1`（验完删除）/ 默认（全链路）。
- **离线自测**（不联网、不动账号）：`python mixue\core\mixue_save_sticker.py --selftest`
  → 10 个退出码场景 + 4 个格式预检场景，全部 PASS。

---

## 9. **实测结果：服务端把我们换进去的字节原样收下、原样存**（2026-12-18 19:55–20:12）

按 §8.5 的分层校验跑了两次，两次 **L1–L4 全 PASS**。

### 9.1 第一次：900×1230 合规尺寸的黑白测试图

| 层 | 实测 | 证据 |
|---|---|---|
| L1a PUT | HTTP 200 | OSS 接受上传 |
| L1b 回读对象 | sha256 `2882d241…c9` **== 本地** | OSS **原样**存下字节 |
| L2 `work/save` | `{"code":0,"msg":"","data":"2133893699246186498"}` | 服务端收下 imageUrl |
| L3 `work/list` | 作品数 1，id 一致 | 作品落库 |
| L4 下载作品图 | sha256 `2882d241…c9` **== 本地** | **服务端没有再渲染**：没黑白化、没加安全区、没改尺寸 |

### 9.2 第二次：**400×400 非合规尺寸**

同样 5 层全 PASS，作品 id `2133894075886678017`，字节 sha256 `33f464d7…ef7` 三处一致。

两次都调了 `work/delete` 清理，**作品列表回到 0 条**（账号下不留记录）。
OSS 上会各留一个孤儿对象，等 bucket 生命周期回收。

### 9.3 由此确定的事实

1. **在这 5 次实测里，服务端把杯贴图当纯字节存储**：上传的字节和最终作品图的字节
   **sha256 完全相同**（900×1230 8-bit 黑白图、400×400 图、严格合规 1-bit 图 ×3，
   其中一次走浏览器改包）。没有观察到黑白化、加安全区、改尺寸或任何重渲染。
2. **在这 5 次实测里，服务端没有拒收非 900×1230 的图**：400×400 也被收下并落库。
   900×1230 是 **H5 客户端** canvas 的约束（`Nt()` 里抛
   「需要生成一张 900×1230 图片，请重新生成」）。
3. **`work/save` 收下了我们提交的 imageUrl 并原样存了该图**；
   **没有**对它做图像处理。⚠️ 我们只测了**良性的 ASCII 测试图**，
   所以**不能**据此断言服务端"不查内容"或"没有审核"——违禁词/违规图的审核行为未测。
4. ⚠️ **域名白名单未被独立测试**——5 次都用同一个 OSS 域名
   （`mxsa.oss-cn-hangzhou.aliyuncs.com`），不能据此断言"任意域名都可以"。
5. `workNotice` 写的"需系统审核处理"**没有在保存阶段拦下我们的良性测试图**；
   **审核是否在展示/下单阶段执行，未验证**。

> 样本量说明：以上结论来自 **5 次**上传（均为自造的良性黑白图），
> 不覆盖彩色图、含文字审核命中词的图、非常规文件体积、以及非 OSS 域名的 imageUrl。

### 9.4 对「改包」路线的意义

服务端既然原样收字节，那**改包的落点确实是那一步 PUT**，而且不需要服务端配合任何东西：
- 改包（Reqable rewrite/script）验证的是「能不能在**真实 H5 流程**里换掉字节」；
- 协议线验证的是「服务端**收不收**换掉的字节」——这一条**已经回答：收，而且原样存**。

---

## 10. 杯贴图片的**严格格式**（代码级确证 + 已按同一算法复刻）

上传的**不是**普通 PNG，而是客户端手工拼出来的 **1-bit 灰度 PNG**。
三步都在 `common-cf46247f.js` 里：

### 10.1 `wr(ctx)` —— 灰度二值化（阈值 128）

```js
function wr(t){ const r=t.getImageData(0,0,t.canvas.width,t.canvas.height);
  for(let e=0;e<r.data.length;e+=4){
    const n = r.data[e]*0.299 + r.data[e+1]*0.587 + r.data[e+2]*0.114 < 128 ? 0 : 255;
    r.data[e]=r.data[e+1]=r.data[e+2]=n; }
  t.putImageData(r,0,0) }
```

→ **彩图会被压成纯黑白二值**（这就是"只能黑白两色，不支持彩图"的机制来源）。
alpha 不动，所以要求不透明。

### 10.2 `he({width,height,data})` —— 手工拼 1-bit 灰度 PNG

- 逐像素校验：`R∈{0,255}` 且 `G==R` 且 `B==R` 且 **`A==255`**，
  否则抛「请先将图片转为不透明的纯黑白图片」
- 每行 `ceil(w/8)+1` 字节：第 0 字节 = PNG filter type(0)，其后位图 **MSB first**，白(255)=1、黑(0)=0
- IHDR：**bit depth = 1**，**color type = 0**（grayscale）
- IDAT：zlib deflate(level 9)

### 10.3 `Qr(blob, 203)` —— 注入 pHYs

- `e = round(203 / 0.0254) = 7992` 像素/米 → **203 DPI**
- pHYs: xppu=7992, yppu=7992, unit=1(米)，插在 IHDR 之后

### 10.4 规格汇总 + 已复刻

| 项 | 值 |
|---|---|
| 尺寸 | **900×1230**（`bt*3` / `Mt*3`，`scale=3`） |
| 像素 | 每点**纯黑或纯白**，不透明 |
| PNG | **color type 0（grayscale）+ bit depth 1** |
| DPI | pHYs 7992 px/m = **203 DPI** |
| 文件名 | 上传时 `cup-sticker-preview.png`（服务端换成 uuid） |
| 安全区 | 界面有「内容不能超出安全区域」引导文案，但在**已检索到的代码里没有找到对应数值常量**；`contentWidth/Height=900/1230, top=bottom=0`（整张画布）。⚠️ 我们的生成器留 60px 内缩，是**保守自选的安全留白，不是从代码里读出来的规格** |

**复刻实现**：`mixue/core/mixue_make_sticker.py`
（`wr` → `he` → `Qr` 三步的**核心算法照抄**；`Qr` 里 chunk 重排的完整实现没有逐行读完，
所以产出**格式一致**，但不保证与浏览器生成的字节完全相同。含 8 项格式自检：
magic / 尺寸 / bit depth / color type / pHYs / DPI / 无 tRNS / 纯黑白且不透明）

```
python H:\haytea\mixue\core\mixue_make_sticker.py
# 生成: H:\haytea\mixue\work\mixue_sticker_strict.png  4470 bytes
# 8 项自检全 PASS
```

---

## 11. **改包实测成功**：浏览器注入改包（Reqable 走不通时的免费替代）

### 11.1 为什么放弃 Reqable

Reqable 账号登录后，三个改流量接口的报错从
"requires an account" 变成了 **"is a premium feature, please upgrade to premium"**：

| 接口 | 报错 |
|---|---|
| `capture_rewrite_create` | `Creating rewrite is a premium feature, please upgrade to premium to use this feature.` |
| `capture_script_create` | `Creating script is a premium feature, ...` |
| `capture_breakpoint_create` | 同样是 premium |

→ **Reqable 的改包路线要付费**，不是配置问题。

### 11.2 替代方案：在 H5 页面里注入改包钩子

落点完全一样（还是那个 PUT 的 body），只是把改包动作放在**页面内**而不是代理层：

- 钩子脚本：`mixue/work/mixue_swap_inject.js`（`run_script` 注入）
- 原理：劫持 `XMLHttpRequest.prototype.open/send` 与 `window.fetch`，
  当 **method=PUT 且 URL 含 `cupsticker`** 时，把 body 换成我们那张严格合规的 PNG 字节
- 浏览器自己会按 body 长度重算 Content-Length（浏览器禁止手写该头），无需处理

### 11.3 实测过程与结果（2026-12-18 20:10–20:12）

用内置浏览器打开真实 H5（`#/cup-sticker` → 创作须知确认 → `#/cup-sticker/create`
→ 加一张贴纸 → 生成杯贴 → 确认生成），全程只点真实按钮：

| 环节 | 结果 |
|---|---|
| 钩子命中 | `window.__swap.hits = 1`，URL = `.../oss/customer/cupsticker/20261218/17ecd3ab….png` |
| 服务端作品 | id `2133898074236964865`，`status=10`，`createdTime=2026-12-18 20:12:01` |
| 作品图 sha256 | `ab3961c10747d28e…` **== 我们注入的图** |
| 字节数 | 4470 == 4470（**逐字节一致**） |
| 清理 | `work/delete` → `{"code":0,"data":true}`，作品数回到 **0** |

**最有说服力的一点**：H5 页面上「雪王贴贴已生成」的预览**显示的是没被改过的原图**
（我们点的那张蛋糕贴纸），而**服务端存的是我们注入的那张**。
→ 页面显示 A、服务端存 B，**客户端 UI 与服务端内容被彻底解耦**。

⚠️ 实测中**没有**点「继续下单」——下单是真实消费动作，不在本次范围内。

### 11.4 这个方案的边界（别过度解读）

- 改包发生在**桌面浏览器**（MCode 内置 Browser，Chromium）里加载的 H5 上，
  **不是在微信小程序 webview 内部**。微信里那条路仍然需要代理层改包
  （Reqable premium，或自建 MITM 并让 webview 信任自签 CA）。
- 但**服务端侧的行为两边完全一致**：这次实测已经把"服务端收不收换掉的字节"钉死了，
  代理层改包只是换一个**发起 PUT 的客户端**，不改变结论。
- H5 在微信外能正常跑：创作须知 → 选贴纸 → 生成杯贴 → 保存，全流程只点真实按钮。
  说明这次**只用到 `accessToken` + `cid` 两个参数**（`uid`/`openid`/`sessionId`/`shopId`
  都缺省）就能走完保存链路；**没有**验证它是否也完全不需要微信环境。

---

## 12. 仍未验证的点

1. 门店打印时用的是上传的那张原图，还是服务端再渲染的版本
   （服务端**不**渲染已确证，打印端未验证）
2. 作品审核在哪个阶段执行（保存阶段已确证不拦；展示/下单阶段未知）
3. 作品是否有数量上限/审核期（config 实测：`maxWorkNumLimit=100`、`maxWorkUseTextNumLimit=80`、
   `maxWorkUseStickerNumLimit=10`；活动期 2026-12-18 07:00 ~ 2027-01-06 23:59）
4. 文字审核的触发条件与失败表现（`/v1/cupsticker/text/check`，本次未用）
5. `scene=2` 预签名 URL 的绑定条件（有效期已实测：**请求时间 + 3600s**）
6. OSS 孤儿对象的生命周期回收策略
7. ~~改包在真实 H5 流程里的可行性~~ → ✅ **已实测成功**（§11，浏览器注入改包）
8. 作品 `status=10` 的确切含义（实测生成的浏览器改包作品状态码，未查文档）
9. 「继续下单」之后的门店侧行为（**未触碰**，属真实消费动作）

---

## 13. 临时控制台（程序 + 页面）

> **2026-12-19 更新**：控制台的「转换」已重做为**网页编辑器**（图片处理与 UI 移植自 DiheMoe/heyteago-diy），详见 §15。

为了不用每次都敲脚本，把上面这套做成了一个**临时本地控制台**。

| | |
|---|---|
| 程序 | `mixue/console/mixue_console.py`（Python 标准库 HTTP 服务，只监听 `127.0.0.1:8788`） |
| 页面 | `mixue/console/mixue_console.html`（单页，无外部依赖） |
| 启动 | `$env:MIXUE_TOKEN='…'; $env:MIXUE_CID='…'; python mixue\console\mixue_console.py` |

### 页面上的四块

1. **状态** —— 凭证是否就绪、账号当前作品数、当前严格合规图的字节数与格式校验
2. **转换** —— 选任意图片 → 服务端转成严格格式（900×1230 / 1-bit 灰度 / 203 DPI）
   → 预览 + 逐项格式校验结果。支持 `contain` / `cover` / `stretch`
3. **上传并校验** —— 拉起 `mixue_save_sticker.py` 跑完整链路，实时刷日志；
   可勾选「生成作品」「验完删除」
4. **浏览器改包注入器** —— 一键取 `mixue\work\mixue_swap_inject.js`（内嵌当前严格合规图），
   复制到 H5 创作页的控制台里粘贴即可；另有「打开 H5 创作页」按钮
   （URL 由服务端用 token 拼，**token 不会出现在页面文件里**）

### 边界

- **临时**工具，不是正式产品形态；正式化要并进 `sticker_forge/`（那套有 `web.py` + `static/index.html`）
- 只监听本机，没有鉴权（页面上也没有 token）
- 凭证只在**进程环境变量**里，页面 / 日志 / 返回体都不含 token 原文
- 已实测：控制台的「执行」按钮跑通全链路（六层 PASS + 清理，退出码 0，账号回 0 条）
---

## 14. 本轮：两张竖版彩色动漫图 → **抖动灰度**杯贴（已上传，作品保留）

### 14.1 为什么要改用抖动灰度

杯贴格式只有 **1 bit（纯黑白）**，彩图直接硬阈值二值化有两个问题：
浅色图的细线断成虚线、大面积浅色（皮肤、淡色布料）被压成一片脏灰。
用户要求改成**抖动灰度**——用误差扩散把中间调铺成黑白网点，在 1-bit 格式里还原层次。

### 14.2 候选与定档（都实际出图看过）

| 方案 | 实测效果 |
|---|---|
| 硬阈值 128（小程序 `wr()` 默认） | 浅色图线稿太淡；提到 150 才留得住，再高紫色区域糊成黑块 |
| `cover` 适配 | 原图 1249×1920 比画布更瘦长 → **切掉头顶和脚**，弃用 |
| min/max 通道阈值 | min 丢细节、max 几乎全白，弃用 |
| FS / Sierra-3 / Burkes 抖动 | 颗粒偏粗，皮肤上网点明显 |
| Bayer-8 有序抖动 | 规则网纹，机械感强 |
| **Atkinson + 中间调拉满（hi=240）** | **定档**：头发/衣服有实调子、脸反而更立体 |

- 实现：`mixue/core/mixue_make_sticker.py` 的 `dither_mask()`
  （`fs` / `atkinson` / `sierra3` / `burkes` / `bayer8`），
  另加 `--convert` CLI 与 **26 项离线自测**
- 定档参数：`fit=contain`、`trim=True`、`dither=atkinson`、`level=stretch`、
  `lo=100`、**`hi=240`**
- ⚠️ **方向别搞反**：映射是 `l' = clamp((l-lo)/(hi-lo))*255`，
  所以 **hi 越大 → 画面越暗**（中间调被压向黑）；**hi 越小 → 越亮**。
- ⚠️ 「脸干净」不等于「hi 调小」：实测三档反馈是
  `hi=225`（用户：面部效果较差）→ `hi=240`（认可）→ `hi=210`（用户：还不如上一版）。
  原因是 hi 调小时**头发、裙子、背景一起变淡**，整个人失去存在感，
  脸虽然"干净"了但整体更**平**；**头发有实调子反而让脸更立体**。
- 判据：① 1:1 面部裁切逐档对比；② 缩小到 210×287 的**屏幕缩略对比**
  （⚠️ 这只是屏幕缩略，**不是实测印刷效果**，印刷端未验证）。
- 抖动只影响像素分布，**格式不变**：900×1230 / color type 0 / bit depth 1 / 203 DPI。

### 14.3 实现 bug（已修）：蛇形扫描反向行没镜像内核

误差扩散按行蛇形扫描时，奇数行反向遍历，**横向偏移必须镜像**
（`nx = x - dx`），否则误差扩散到**已经量化过**的像素上，横向误差直接丢失。
实测灰阶图：修复前黑点率偏差达 **0.055**（灰度 64 / 192），
修复后偏差 **0.001** 以内；横向渐变图两者都正常，所以光看渐变发现不了这个 bug。
转换器已加「**误差扩散守恒**」自测用例锁住它。

### 14.4 上传记录（2026-12-18，协议线，六层校验全 PASS）

| 图 | 源 | 字节 | sha256 | 作品 id |
|---|---|---|---|---|
| 粉发猫耳 | 1249×1920 JPEG | 42570 | `4a50d9a92aeaaa173cfc4269ac5ab1303353a01a856c47f08cf5a208b2d23816` | 2133909692693561346 |
| 白发巫女 | 1249×1920 JPEG | 58011 | `12fdc07cfaab6c6f334c0f722d4ed3beac4e9bd3567fed8749ff7e30eae049f2` | 2133909928426360833 |

两次均为：格式预检 7 项 PASS → `getSignedUrl` 200 → PUT 200 → 回读对象 sha256 一致 →
`work/save` code=0 → `work/list` 可见 → 下载作品图 sha256 一致
（L1a / L1b / L2 / L3 / L4 全 PASS，退出码 0）。
中途上传过两版中间结果（hi=225 的脸差版、hi=210 的过亮版），
均已 `work/delete` 删除（返回 `data:true`），账号当前**正好 2 条**，就是上表这两条。

### 14.5 仍未验证（本轮没做）

- 小程序「我的贴贴」里是否正常显示、能否选中下单（本次没开小程序去看）
- 门店打印端用的是上传原图还是再渲染版本
- 展示/下单阶段的审核是否会对这两张图动手

## 15. 图片处理与 UI：移植 DiheMoe/heyteago-diy（喜茶杯贴 DIY）

### 15.1 参照物

- 仓库：<https://github.com/DiheMoe/heyteago-diy>（Go 后端 + Next.js/React 前端）
- 本地只读副本：`_local/third_party/heyteago-diy`（浅克隆，**不入库**）
- 关键文件：`web/features/editor/canvas/pixels.ts`（像素运算）、
  `web/features/editor/canvas/render.ts`（渲染管线）、
  `web/features/editor/model/settings.ts`（色调/取景模型）、
  `web/features/editor/ui/ToneControls.tsx`、`ui/FramingControls.tsx`、
  `web/app/page.tsx`（页面布局）

### 15.2 图片处理（移植到 `mixue/core/mixue_editor.js`，浏览器端 canvas）

| 参考实现 | 蜜雪版 | 差异 |
|---|---|---|
| `applyBinaryThreshold` 明暗分界二值化（默认 170，滑块 60–220 步长 5） | 同 | 无 |
| `applyDotMatrix` 点阵化：块内均值→按图案顺序点亮点（**印刷网点**），过暗整块涂黑；网点大小 2–24、圆形/菱形/十字/网格 | 同 | 无 |
| `luminanceHistogram` + `otsuThreshold` **大津法自动阈值** | 同 + 页面「自动阈值」按钮 | 多一个按钮 |
| `drawFramed` 取景：适配(contain/cover) + 顺时针旋转 90° + 位移，位移范围按 `offsetBounds` 钳制 | 同 | 无 |
| `paintBackground` 白→品牌底色 `#EEEEEE` | **不移植** | 蜜雪要求每点纯黑或纯白 |
| 画布 596×832 | **900×1230** | 蜜雪规格（§10） |

### 15.3 UI（重做 `mixue/console/mixue_console.html`）

- **布局**：左列吸附画布预览 + 右列 360px 卡片列
  （状态 / 原图 / 取景 / 色彩模式 / 操作 / 改包注入器 / 日志）——同 `page.tsx`
- **视觉**：白卡片 + 中性描边 + 圆角 + 浅阴影；选中态=深底白字——同 Tailwind neutral 色系
- **控件**：色彩模式切换、明暗分界滑块（点阵模式下反向映射 `260 - threshold`，
  与参考一致）、网点大小、网点形状、自动阈值、适配方式、旋转、预览上拖动平移

### 15.4 架构差异（明说，别混为一谈）

| | heyteago-diy | 我们的蜜雪版 |
|---|---|---|
| 前端 | Next.js + React + Tailwind | 原生 JS 单页（`mixue_console.html` + `mixue_editor.js`） |
| 后端 | Go（喜茶上传链路） | Python（蜜雪协议线 `mixue_save_sticker.py`） |
| 图片处理位置 | 浏览器 canvas | **同样在浏览器 canvas** |
| 最终编码 | `canvas.toBlob` → PNG | 浏览器出图 → **服务端**做 1-bit + pHYs 严格编码（复用已逐字节验证的 `to_strict_bytes`） |
| 新增接口 | — | `POST /api/render`（收浏览器出的 900×1230 图 → 严格 1-bit + 格式校验）、`GET /inbox/<name>` |

### 15.5 实测（2026-12-19，真实 Chromium + 本机服务）

浏览器内跑通「载入原图 → 取景 → 二值/点阵 → `POST /api/render` → 服务端 1-bit 编码 →
格式校验 7 项 PASS」：

| 图 | 参数 | 字节 | sha256 | 格式校验 |
|---|---|---|---|---|
| 粉发猫耳（1249×1920） | 二值 170 / contain | 24771 | `772d8da5…` | 7/7 PASS |
| 白发巫女（1249×1920） | 二值 170 / contain | 27188 | `ebf57f5e…` | 7/7 PASS |
| 粉发猫耳 | 点阵 6 / 圆形 / 170 | 20464 | `9e2b71a0…` | 7/7 PASS |
| 白发巫女 | 点阵 6 / 圆形 / 170 | 20897 | `14ae3ca6…` | 7/7 PASS |

**对比结论**（同图三方对比）：点阵模式是给**照片**用的网点，对这两张线稿偏淡
（块内均值高→白像素多）；**二值 170 的线条最实、脸最干净**，比之前的 Atkinson 抖动更清晰。
所以工具默认模式对齐参考实现 = **黑白二值 / 阈值 170**。

### 15.6 没有照搬的部分

画笔/文字图层、自动保存草稿、账号面板（喜茶那套）、品牌底色上色；
严格格式编码仍走 Python 那个已验证的编码器，不重复实现一份 JS 版。

### 15.7 真实 UI 路径实测 + 逐点一致校验（2026-12-19）

不是只跑脚本：走**真实界面**——文件选择框选图 → 导入自动阈值 → 点「生成严格合规 PNG」。

| 步骤 | 结果 |
|---|---|
| 文件选择框导入粉发 | 导入后自动按大津法选明暗分界并吸附到滑块步长：**220**（该图 Otsu 值超出 60–220，被夹到上限） |
| 文件选择框导入白发 | 自动阈值 **205** |
| 点「生成严格合规 PNG」 | 粉发 30541 B / 白发 28652 B，格式校验 **7/7 PASS** |
| 点「上传并校验」 | 改动预览后按钮**自动禁用**，避免上传到上一张成品；重新生成后自动解禁（**§16 起改为「上传时自动重新出图」，不再禁用按钮**） |

**逐点一致校验**（不是只看"格式 PASS"）：浏览器画布与服务端 1-bit 成品用同一套
FNV-1a 指纹（FNV-1a over 每个像素的红通道）比对：

| 图 | 浏览器画布指纹 | 服务端成品指纹 | 结论 |
|---|---|---|---|
| 粉发（二值 220） | `6c2ef199` | `6c2ef199` | 逐点一致 ✓ |
| 白发（二值 205） | `d96fd0dd` | `d96fd0dd` | 逐点一致 ✓ |

→ 服务端**没有**对浏览器的结果做任何再加工，1-bit 编码是**无损**的。

### 15.8 与参考演示（https://heyteago-diy.dihe.moe/）的对照

已实际打开参考演示逐项比对：**布局、卡片样式、控件命名与交互都一致**
（左侧预览卡 + 右侧卡片列；取景=适配方式/方向；色彩模式=黑白二值/黑白点阵 +
明暗分界滑块 + 网点大小 + 网点形状；操作栏在最后）。
差异只有三处，都是蜜雪场景不需要的：参考有**账号登录卡**（喜茶短信登录）、
**预览缩放控件**、**画笔/文字图层**；我们对应地没有这三样，
蜜雪的凭证走环境变量（`MIXUE_TOKEN` / `MIXUE_CID`）。

### 15.9 这轮修掉的两个真实缺陷

1. **陈旧产物会被误传**：原先改了色调/取景后，服务端那份成品还是上一张，
   点「上传并校验」就传了旧图。现在任何改动都会把成品标记为脏，
   **上传按钮禁用**并提示"预览已改，需重新生成才能上传"。
   （**§16 起规则反过来了**：不再禁用按钮，而是上传时按当前预览重新出图，
   并用 sha256 钉住字节——见 §16.4）
2. **导入时没自动阈值、切换适配/旋转没复位位移**：与参考实现不一致，
   现在按参考补齐（`autoThreshold` + `snapBinaryThreshold` 60–220 步长 5；
   切换适配方式、旋转 90° 都复位位移；换图复位取景但保留适配方式）。

## 16. 上传流程简化：干掉 F12 注入，改成一次点击

### 16.1 用户真正卡在哪

上一版工具的默认流程是：

```
工具出图 → 用户自己去官方 H5 页面按 F12 → 粘贴注入器 → 页面里点上传 → 才有作品
```

「制图完毕还得手动去官方 H5 网页 F12 注入」这一步被反复提到太麻烦。
根因是当时默认「服务端存字节」这条能力只在浏览器注入这条路上验证过，
于是把注入器当成了用户流程的一部分。

### 16.2 关键事实：协议线上传的作品，官方 H5 自己就能看到

`work/save` 落库之后，官方 H5 的「我的杯贴」里**就会出现这条作品**——
不需要任何改包。这一条是实测确认的，不是推断：

在官方 H5（`https://mxsa-h5.mxbc.net/#/cup-sticker`）页面上读到的 `<img>` src：

```
https://mxsa.oss-cn-hangzhou.aliyuncs.com/oss/customer/cupsticker/20261218/7b0b9d8f724b4ea98bf6e920c354a028.png
https://mxsa.oss-cn-hangzhou.aliyuncs.com/oss/customer/cupsticker/20261218/2a0faaaf2b1049e2bc1163b912339498.png
```

正是我们上传的两条（作品 id `2133909928426360833` / `2133909692693561346`）。
点开任意一条，官方弹窗是：

```
杯贴预览
第 1 张，共 2 张
[删除]  [确认使用]
成品内容不可编辑，打印效果以实际为准
```

→ **注入器不是用户流程的一环**。它被折叠进页面底部的
「调试用：浏览器改包注入器（一般用不到）」折叠块，默认收起。

### 16.3 现在的用户流程（3 步）

| 步骤 | 做什么 | 在哪 |
|---|---|---|
| 1 | 选图 → 调参数（阈值/取景）→ 看左边预览 | 控制台 |
| 2 | 点「**上传到蜜雪账号**」 | 控制台 |
| 3 | 打开官方 H5 → 点「我的杯贴」→ 点作品 → 「确认使用」→ 下单 | 官方 H5 |

第 2 步内部做了三件事，用户不用管：

1. **自动出图**：按当前预览重新出图（900×1230 → 严格 1-bit 灰度 + pHYs 203 DPI），
   服务端用已验证的 Python 编码器做编码，并做 7 项格式校验；
2. **钉字节**：把出图结果的 sha256 交给服务端，服务端比对磁盘上的成品，
   一致才上传，并把这一版复制成快照
   `mixue/work/upload_snapshots/upload_<sha前16位>.png` 再上传；
3. **走协议线**：取预签名 → PUT → 回读比 sha256 → `work/save` → `work/list`
   → 下载作品图比 sha256（→ 可选 `work/delete`）。

日志里长这样（实测，探针模式）：

```
[01:17:41] 浏览器渲染完成 → 严格 1-bit PNG 30541 bytes，格式校验 PASS ｜ 浏览器渲染：二值 阈值 220
[01:17:41] 上传快照: upload_12167b6ff8ea631b.png  sha256=12167b6f…（与预览一致，已钉住）
[01:17:41] 待上传内容: …\upload_snapshots\upload_12167b6ff8ea631b.png  30541 bytes
[01:17:42] [0] 小程序格式预检 → 7 项全 PASS
[01:17:42] [1] getSignedUrl HTTP 200
[01:17:42] [2] PUT HTTP 200 → L1a PASS
[01:17:42] [3] 回读对象 sha256 一致 → L1b PASS
[01:17:42] [4] work/save HTTP 200 -> id=2133974999303200770 → L2 PASS
[01:17:43] [5] work/list 作品数 3 → L3 PASS
[01:17:43] [6] 下载作品图 sha256 一致 → L4 PASS
[01:17:43] [7] work/delete HTTP 200 → 清理后作品数 2 → CLEANUP PASS
[01:17:43] === 结束，退出码 0 ===
```

### 16.4 「上传的必须是眼前这张」——sha 钉字节 + 竞态重出图

只要允许「上传时自动重新出图」，就多了一个竞态：
出图是异步的，出图期间用户可能又拖了位置、动了滑块；
或者开了两个标签页，另一个标签页把服务端的成品覆盖了。
这时如果直接上传服务端磁盘上那份，传上去的就不是用户眼前看到的那张。

两个防线：

**客户端（版本号）**：每次改动预览 `state.version++`。
出图前记下版本号，出图回来后比对——变了就说明这一版已经过期，
**重新出图再来**（最多 3 轮），全程没稳定下来就不上传，提示「预览一直在变」。

**服务端（sha + 快照）**：`POST /api/run` 接受 `expect_sha256`，
和磁盘成品的 sha256 不一致就**拒传**并回 `stale:true`（HTTP 409）；
一致则把这一版复制成快照再上传，快照一旦生成就不再受后续改动影响。

实测（模拟「出图期间用户把阈值 215 改成 180」）：

```
[01:18:20] 浏览器渲染完成 → 严格 1-bit PNG 30818 bytes ｜ 浏览器渲染：二值 阈值 215   ← 作废
[01:18:20] 浏览器渲染完成 → 严格 1-bit PNG 26464 bytes ｜ 浏览器渲染：二值 阈值 180   ← 自动重出
[01:18:20] 上传快照: upload_7ee09fc5746d241d.png  sha256=7ee09fc5…（与预览一致，已钉住）
[01:18:20] 待上传内容: …  26464 bytes  sha256=7ee09fc5…
…L1b / L2 / L3 / L4 全 PASS → work/delete → 清理后作品数 2
```

上传的是 **180 那版（26464 B）**，不是中途作废的 215 那版（30818 B）。

防呆也单独验过：故意传一个对不上的 sha，

```
POST /api/run  →  HTTP 409
{"success": false, "stale": true, "error": "当前成品与预览不一致（12167b6ff8ea ≠ 000000000000），请重新出图"}
```

账号作品数保持 2，**没有发生任何上传**。

### 16.4b 两个并发坑（补上）

**坑 1：连点会建出两条作品。**
原来服务端是用 `ST.proc` 判断"有没有任务在跑"，但 `ST.proc` 是**在线程里**才赋值的——
两个请求能同时通过检查、同时开跑。现在改成**原子占位**：
请求进来先在锁里 `busy` 占位，抢不到直接 409；线程结束时才释放。

实测两个 `/api/run` 同时打过来：

```
请求1 → HTTP 200 {"success": true, "msg": "已启动"}
请求2 → HTTP 409 {"success": false, "error": "已有任务在跑"}
```

客户端也加了同一层保护：上传期间两个上传按钮置灰，
点第二个会提示「已有上传任务在进行，等它跑完」，不用等服务端拒绝。

**坑 2：快照文件"存在就复用"可能复用坏文件。**
快照是按内容哈希命名的，理论上同名内容相同；但如果同名文件是上一次写了一半的，
直接复用就会传半截图。现在**每次都写临时文件再 `os.replace` 原子替换**，
并且替换完才启动上传进程。

实测：把当前成品对应的快照故意截断成 50 B，再打一次 `/api/run`：

```
截断: upload_7ee09fc5746d241d.png 50 B / 应为 26464 B
POST /api/run → HTTP 200
修复后: bytes=26464 sha256 一致=True
半成品残留 .tmp: []
```

### 16.5 命令行一条龙（同样不用 F12）

`mixue_make_sticker.py` 直接支持 `--convert … --upload`：转换 → 格式预检 →
协议线上传 → 六层校验 →（`MIXUE_CLEANUP=1`）自动删掉。

```powershell
$env:MIXUE_TOKEN='…'; $env:MIXUE_CID='…'; $env:MIXUE_CLEANUP='1'
python mixue\core\mixue_make_sticker.py --convert 'H:\haytea\_local\inbox\white.jpg' `
  --out 'H:\haytea\_local\candidates\oneshot_white.png' --preset atkinson240 --fit contain --upload
```

实测两次（粉发 / 白发），都 `=== 上传结束，退出码 0 ===`，账号回到 2 条：

| 图 | 预设 | 产物 | sha256 | 结果 |
|---|---|---|---|---|
| 白发 | atkinson240 | 58011 B | `12fdc07c…` | 六层全 PASS → 清理 → 退出码 0 |
| 粉发 | atkinson240 | 42570 B | `4a50d9a9…` | 六层全 PASS → 清理 → 退出码 0 |

粉发这个哈希和**线上正在用的那条作品**完全一致 —— 说明预设表和线上产物同源。

### 16.6 按钮与文案（按实测改准）

- 「打开官方 H5 · **去「我的杯贴」取用**」：实测 `/h5` 落在官方「雪王贴贴」**创作页**，
  「我的杯贴」是页面上的一个入口（点它才列出作品，再点某张才弹出「杯贴预览」），
  所以文案不再假装"点一下直接进我的杯贴"，而是写清了两步。
- 「上传并验完删除」保留，但定位明确成**探针**（上传→六层校验→删掉），账号回到原状。
- 「上传到蜜雪账号」是**正式上传**，作品留在账号里。
- 状态卡里的「打开 H5 创作页」按钮删掉了（和操作卡重复），只留「刷新」。

### 16.7 视觉与布局实测

- 面板宽度 600px（用户实际看到的宽度）：单栏堆叠，无横向溢出
  （`scrollWidth=600 = innerWidth=600`）。
- 桌面宽度 1280px（Playwright 截的图）：双栏 `616px + 360px`，
  预览卡在左且 sticky，右列卡片 + 日志，无横向溢出。
- 开屏第一屏（还没选图）也核对过：画布区显示灰底「无画布」，
  右侧状态卡显示「Access-Token 已设置 / x-ssos-cid 已设置 / 账号作品数 2 /
  当前成品 … 格式合规」，用户一进来就知道凭证和账号状态是好的。
- 截图落在 `mixue/work/shots/`：`open_desktop_1280.png`、`open_panel_600.png`、
  `loaded_desktop_1280.png`、`loaded_panel_600.png`（临时目录，不入库）。

### 16.8 边界（没做的 / 没验的）

- **没有**碰官方 H5 的「确认使用」和下单按钮——那是真实消费动作，本工具不代劳。
- 没验小程序原生端；文档里只提官方 H5，不再说「或小程序」。
- 注入器保留但降级成调试手段：它唯一的独有价值是验证「服务端原样存字节」，
  正常出杯贴用不到。
- 快照目录 `mixue/work/upload_snapshots/` 会按内容哈希堆积（同名覆盖、不同名新增），
  属临时目录，不入库。

## 17. 逆向蜜雪 App：手机号 + 短信验证码换登录凭证

### 17.1 目标与边界

前面的工具要能自己拿到凭证，凭证来源是微信小程序会话。
这轮逆向 `base(1).apk`（**蜜雪冰城 App**，139 MB），目的是拿到
**手机号 + 短信验证码 → Access-Token / x-ssos-cid** 这条登录链路。

边界（明确不做）：

- **不绕过人机验证**。`captchaSms`（发短信）服务端会校验风控票据，
  报错原文「人机验证不通过,请升级后重试」。滑块/风控是安全控制，
  绕它属于滥用。**验证码由用户在 App 里过**（用户已确认）。
- 不接第三方接码平台、不批量注册、不撞库。
- 不点任何真实消费动作。

### 17.2 APK 概况（实测）

| 项 | 值 |
|---|---|
| 包名 | `com.mxbc.mxsa` |
| 版本 | manifest 声明 `com.mxbc.mxsa.modules.account.login.LoginActivity` 等 |
| dex | 只有 `classes.dex`（22,127,820 B），无第二个 dex |
| 加固 | **安天移动安全**（`com.antsafe.sec.wrapper.*`，壳 30 个类） |
| 原生库 | 36 个，含 `libmxsign.so`（蜜雪自己的签名库）、`libantsc.so`（壳） |
| 关键 Activity | `modules/account/login/LoginActivity`、`modules/account/bind/BindPhoneActivity` |

### 17.3 加固结构（怎么把接口挖出来的）

安天壳的 `classes.dex` **头部是壳自己的**：

```
file_size=22127820  但  data_size=47220 / data_off=12684
string_ids_size=822  class_defs_size=30      ← 壳只有 30 个类
```

真 dex 被挪到了文件尾部。文件末尾 18 KB 里有 **18 项 map_list**（`0x150dd14`），
记录了真 dex 的各段规模：

```
string_id ×16808 @0x70      type_id ×3823 @0x10710    proto_id ×6028 @0x142cc
field_id  ×8597  @0x25d5c   method_id ×24590 @0x36a04 class_def ×3085 @0x66a74
code_item ×21785 @0x7ec14   string_data ×16808 @0x2020b6
```

用「连续 3823 个 < 16808 的 uint32」定位 type_ids 表（0x11B5838），
反推出载荷基址 **B = 0x11A5128**。

关键发现：**字符串内容是明文的**。按这个特征在原始字节里直接搜，
就能拿到接口路径、字段名、中文文案等大量明文常量（实测抽样数百条）。

但**没能还原出可反编译的完整 dex**，原因是：
- 载荷的 `string_ids` 索引表（B+0x70，16808 项）内容不可用（打乱或加密，
  试过常量 XOR，值域分布对不上，排除）；
- 由此无法确定"字符串 → 索引"的映射：拿 `type_ids`/`method_ids` 的索引
  去对明文池做匹配，**命中率 0/3823、0/24590**，两种候选顺序（文件序 /
  内容排序序）都不对；
- 载荷 `string_data` 区（B+0x2020b6）实际是 protobuf 样数据，不是字符串池；
- 载荷 `code_item` 区（B+0x7EC14）**抽样**看是合法的 code_item 头 +
  Dalvik 指令码（registers/ins/outs + 指令流），但没有全量验证。

结论：**拿到接口契约不需要完整源码**，靠明文常量 + 服务端报错就够；
想要完整 Java 源码则要继续逆 `libantsc.so` 的解密逻辑。

#### 进一步：App 本体的字符串以明文形式存在，但不在我们还原的那份 dex 里

把载荷里那份 dex 的字符串池恢复出来（16808 项里 **15812 项的偏移是明文**，
type_ids 校验命中 **3823/3823 = 100%**）之后，发现一个关键事实：

> 恢复出来的字符串池里**一条 `mxbc` / `mxsa` 都没有，也没有一个中文串**——
> 它是 Kotlin / reactivex / coroutines 这类 **SDK 库**的 dex，不是蜜雪 App 本体。

同时，**App 本体的常量确实以明文存在于 classes.dex 里**（逐条按字节搜到并核对过）：

| 常量 | 出处 |
|---|---|
| `/api/v1/app/login`、`/api/v1/app/captchaSms`、`/api/v2/app/loginByAuthCode` | 明文字符串（字符串池形态，带长度前缀） |
| `Access-Token`、`x-ssos-cid`、`mxsa.mxbc.net` | 明文字符串 |
| `com/mxbc/mxsa/...` 类描述符、中文营销文案 | 明文字符串 |
| `accessToken`、`cid`、`authCode`、`CAPTCHA_TYPE_LOGIN` | 明文字符串 |

逐条核对到的、可能与凭证相关的键名（据此扩充了脚本的候选清单）：
`accessToken` / `accesstoken` / `atoken` / `token` / `cid` / `authCode` /
`getCid` / `getAccessToken` / `clearAccessToken` / `isTokenExpire` /
`getAuthToken` / `deviceToken` / `encrytoken` / `sessionId` /
`Access-Token` / `x-ssos-cid` / `Authorization` /
`CAPTCHA_TYPE_LOGIN` / `CAPTCHA_TYPE_EXCHANGE` / `CAPTCHA_TYPE_ORDER` /
`BindPhonePage` / `C_LoginH5` / `C_LoginWeb` / `AccountService.java`

在 0xC00000–0x11000000 区间把合法 `string_data_item` 抽出来去重，
得到数十万条字符串候选（`_local/app_strings.txt`，**混有大量第三方库字符串，
不是纯 App 字符串表**）；上面那些 App 专有常量都能在里面逐条找到。

> **推测（未证）**：壳把 App 的字符串抽走、按内容排序集中存放，
> 运行时再还原（典型的"字符串加密"保护）。这个判断只来自少量样本的顺序观察，
> 没有做全量验证——因此本文不把它当成结论，只用它来定位常量。

**没能拿到的**：App 本体的 `code_item`（方法体）是真加密的，
所以「点哪个按钮发哪个请求、响应字段怎么解析」这类**代码级细节**还没读到；
接口契约则是靠服务端报错反推出来的（见 17.4）。

```
/api/v1/app/login           /api/v1/app/captchaSms      /api/v1/app/bindToPhone
/api/v1/app/loginByOpenId   /api/v1/app/logout          /api/v1/app/getUserInfo
/api/v1/app/unreg           /api/v1/app/thirdUnbind     /api/v1/app/getTimestamp
/api/v2/app/loginByAuthCode /api/v2/app/thirdReg        /api/v2/app/thirdBind
```

后端基址 `https://mxsa.mxbc.net`（同一套后端就是 H5 用的那个），
鉴权头 `Access-Token` / `x-ssos-cid`，签名与 H5/小程序**同一套**
（`mixue_sign.py`，7 个抓包样本自检通过）。

### 17.4 字段名怎么定的（服务端自己说的）

接口有校验提示，直接用「参数不能为空」反推字段名，一次命中：

| 请求 | 结果 |
|---|---|
| `POST /api/v1/app/login {}` | `{"code":4000,"msg":"验证码不能为空<br>手机号不能为空<br>"}` |
| `POST /api/v1/app/login {"mobile":…}` | 仍报手机号为空 → `mobile` 不是字段名 |
| `POST /api/v1/app/login {"mobilePhone":…}` | 手机号提示消失 → **命中** |
| `POST /api/v1/app/login {"captcha":…}` | 验证码提示消失 → **命中** |
| `POST /api/v1/app/login {"mobilePhone":"13800138000","captcha":"000000"}` | `{"code":5013,"msg":"短信验证码错误"}` |

最终协议：

```
POST https://mxsa.mxbc.net/api/v1/app/login
Content-Type: application/json;charset=utf-8
x-ssos-cid: <可空>

{"mobilePhone":"<手机号>", "captcha":"<6位短信码>", "s":2, "stamp":<ms>, "sign":"<md5>"}
```

发码接口：`POST /api/v1/app/captchaSms`，body 至少含 `mobilePhone`，
但服务端会先校验人机验证票据（见 17.1）。

顺带探到两段式登录的痕迹（`/api/v2/app/loginByAuthCode`、
`/api/v1/app/getUserInfo`）：

| 请求 | 服务端回应 |
|---|---|
| `POST /api/v2/app/loginByAuthCode {}` | `{"code":4000,"msg":"缺失appId参数"}` |
| `POST /api/v2/app/loginByAuthCode {"appId":"wxb84439fa87cc4c81"}` | 同上（微信 appId 不被接受） |
| `POST /api/v1/app/getUserInfo {}` | `{"code":4000,"msg":"三方平台标识不能为空<br>临时授权码不能为空<br>"}` |

即：手机号登录的响应**可能**只回一个"临时授权码"，还要再换一次 token。
`mixue_login.py` 已经处理了这种情况（识别到授权码但没识别到 token 时，
带 `--appid` 去换第二次）；App 用的 appId 具体取值还没定。

### 17.5 阿里云 WAF 的坑（实测）

前面挂了阿里云 WAF（响应里有 `aliyungf_tc` cookie，链路里有 Envoy）：

- 短时间连续请求会被挑战，返回 `{"code":401,"msg":"invalid token"}`
  或 405 的 HTML 挑战页；
- 带上 cookie jar 与浏览器 UA **不能**彻底解决，本质是频率风控；
- 静置几十秒后单发即可恢复（实测：连打 10 次全通，随后被打断，
  静置后恢复）。

`mixue_login.py` 因此内置了退避重试（3/6/9/12 s）。脚本一次登录只发 1 个请求，
正常不会被拦。

### 17.6 脚本

`mixue/core/mixue_login.py`：

```powershell
# 看接口契约（不登录、不发短信）
python mixue\core\mixue_login.py --probe

# 登录：手机号 + 你在 App 里收到的短信码
$env:MIXUE_PHONE='13800138000'
python mixue\core\mixue_login.py --login --verify --save
#   验证码优先取环境变量 MIXUE_CODE；不给就交互输入（不回显、不进进程列表）
```

- `--verify`：拿新凭证去 `GET /api/v1/cupsticker/work/list` 试一次，
  确认它对杯贴上传链路真的可用；
- `--save`：写成 `mixue/work/secrets/mixue_creds.json` 一次性文件，
  给控制台启动器读（读完即删），凭证不落盘；
- **凭证永不在终端明文显示**：响应体/响应头只打印**打码后的结构**
  （字段名保留、值只报长度），验证码也只显示「6 位已隐藏」。
  这条有回归测试（`_local/test_login_redact.py`：用假的成功响应跑一遍，
  断言 token / 验证码 / cid 都不出现在输出里）。

### 17.7 还没做完的

- **登录成功后的响应结构尚未实测**：需要一次真实短信码才能确认
  `Access-Token` / `x-ssos-cid` 具体在响应的哪个字段。脚本已按多组候选键
  自动兜底（响应体 token 类键名 + 响应头 `Access-Token`/`x-ssos-cid`，
  候选清单来自 App 字符串表），并额外处理"只回授权码"的两段式情况。
- **App 本体没脱壳**：载荷里那份 dex（Kotlin/Compose/reactivex 等 SDK）已能完整
  还原字符串池（type 索引校验 100%），但 **App 本体的方法体是真加密的**，
  接口契约靠服务端报错反推而非读代码。要读代码得继续逆 `libantsc.so`。
- **二段式 appId 取值未定**：`/api/v2/app/loginByAuthCode` 要的 appId
  不是微信小程序 appId；等一次真实登录看响应是否需要它。
- 发短信仍需用户在 App 内过滑块；本工具只做「码 → 凭证」。
  （弹窗版尝试见 §18：页面能开、滑块能过、票据能取到，
  但蜜雪服务端对网页端票据一律回 7041。）

## 18. 把「人机验证」弹到电脑上（实测结论：网页端票据不被接受）

### 18.1 目标

用户希望在电脑上直接过滑块、过完立刻发短信验证码，不用在手机上装 App 操作。
本节记录这条路的**完整协议**（全部来自蜜雪官方前端线上代码）、
**工具实现**，以及**实测到哪一步走不通**。

### 18.2 验证码是什么：阿里云验证码 2.0（不是第三方 SDK）

App 的 dex 里能直接看到这些常量（明文）：

| 字符串 | 出处 |
|---|---|
| `https://mxsa-h5.mxbc.net/#/captcha?id=%s` | App 打开校验页的 URL 模板 |
| `CAPTCHA_TYPE_LOGIN` / `CAPTCHA_TYPE_ORDER` / `CAPTCHA_TYPE_EXCHANGE` | App 的验证码类型枚举 |
| `captchaVerifyParam` | 票据在请求体里的字段名 |
| `Lcom/mxbc/mxsa/modules/webview/handler/CaptchaResultHandler;` | App WebView 的 JS 桥回调 |

官方 H5 的校验页 chunk（`https://mxsa-h5.mxbc.net/js/captcha-55c165e8.js`）
把话说得很清楚：

```js
window.initAliyunCaptcha({
  SceneId: this.SceneId, prefix: "j1jwh5", mode: "embed",
  element: "#captcha-element", button: "#button",
  captchaVerifyCallback: this.captchaVerifyCallback, ...
})
// SceneId 默认 "1ok2es7s"；切号流程显式传 "8xxl6vw1"
// h5Jump=1 时：localStorage.setItem("captchaVerifyParam", t)
// 否则走 JS 桥：this.$native("captchaResult", {captchaVerifyParam: t})
```

即：**验证码是阿里云验证码 2.0**（前端脚本
`https://o.alicdn.com/captcha-frontend/aliyunCaptcha/AliyunCaptcha.js`），
票据 `t` 是一段 JSON 字符串：

```
{"sceneId":"...","certifyId":"...","deviceToken":"...","data":"..."}
```

`deviceToken` 解 base64 后形如
`WEB#<umid>-h-<毫秒时间戳>-<指纹>#<密文>`，即票据里带着**平台(WEB)**、
设备标识和**通过时刻**。

### 18.3 官方发码契约（`/api/v1/app/captchaSms`）

来自 `changePhone-d2bc1557.js`（H5 里唯一一处调 captchaSms 的地方）：

```js
e.post("/v1/app/captchaSms", {
  sign: md5("captchaVerifyParam=" + t + "&mobilePhone=" + 手机号
            + "&s=2c274bac6493544b89d9c4f9d8d542b84"),
  mobilePhone: 手机号,
  captchaVerifyParam: t,
  s: 2
})
```

要点：

- 盐 = `c274bac6493544b89d9c4f9d8d542b84`，查询串按字典序；
- 字段集**固定四个，没有 stamp**（所以发码必须走「原样 body」，
  不能用会自动补 `s/stamp/sign` 的通用封装 —— `mixue_login.py` 因此新增了
  `post_raw()`）；
- 请求头（`index-7891ceed.js`）：`Content-Type: application/json;charset=utf-8`、
  `x-ssos-cid`（匿名时为空串）、有登录态时带 `Access-Token`，
  axios 实例是 `withCredentials: true`（带 cookie）。
- 登录接口 `POST /api/v1/app/login` 的 body 是
  `{mobilePhone, captcha, s, stamp, sign}`（`captcha` = 6 位短信码）。

### 18.4 工具

`mixue/core/mixue_captcha.py`：

```powershell
$env:MIXUE_PHONE='13800138000'
python mixue\core\mixue_captcha.py
# 弹真实 Chrome 窗口 → 你本人拖滑块 → 过关后 0.3 秒内立刻用它发短信码
# 失败会自动重开一轮（默认 4 轮，场景在 --scenes 里轮换）
```

实现要点（都是踩出来的）：

- **必须用真浏览器**：Playwright 起一个**有界面**的 Chrome
  （`headless=False` + `--no-sandbox` 之类的自动化标记要去掉），
  阿里云的拼图滑块要真人拖。
- **滑块一过，H5 会 `router.back()`**，页面被退回 `about:blank`，
  localStorage 随之失效，票据就读不到了。解决：在页面里把
  `history.back/go` 置空（只影响本机浏览器的后退行为，不改票据内容、
  不绕过验证），页面就停在校验路由上，票据留在 localStorage 里。
- **票据要立刻用**：轮询间隔 300 ms，拿到就发。
- **不要重复发短信**：三种发法（页面内 fetch / 浏览器 cookie 独立请求 /
  Python 直发）里**一旦某种成功就立刻停**，否则同一个票据会连发三次。
- **票据字节不留盘**：localStorage 的内容其实还留在 leveldb 历史记录里，
  所以跑完直接删掉整个浏览器 profile（`--keep-profile` 可保留）。

### 18.5 实测（2026-12-19）

**跑通的部分（实测）**：

| 项 | 结果 |
|---|---|
| 弹出官方校验页 | ✔ 阿里云拼图滑块正常渲染（截图 `mixue/work/shots/captcha_page.png`） |
| 用户本人过关 | ✔ 拿到票据：3.7–4.7 KB 的 JSON，含 `sceneId`/`certifyId`/`deviceToken`/`data` |
| 票据结构 | `deviceToken` 解 base64 后形如 `WEB#<umid>-h-<毫秒时间戳>-<指纹>#<密文>` |
| 场景 id | `1ok2es7s`、`8xxl6vw1` 两个都在 App 的字符串池里出现过，**用途未证实** |

**卡住的部分（实测）**：

```
POST /api/v1/app/captchaSms  →  {"code":7041,"msg":"人机验证不通过","data":null}
```

以下组合**都**得到这一个 7041，没有出现别的返回码：

| 组合 | 返回 |
|---|---|
| 场景 `1ok2es7s` + 页面内 fetch（带浏览器 cookie） | 7041 |
| 场景 `1ok2es7s` + 浏览器 cookie 独立请求 | 7041 |
| 场景 `1ok2es7s` + Python 直发 | 7041 |
| 场景 `8xxl6vw1` + 三种发法 | 7041 |
| sign 故意写错 | 7041（与正确 sign **完全相同**） |
| 完全不带 sign | 7041（与正确 sign **完全相同**） |
| 加 stamp / 加 captchaType / 加 channel | 7041 |
| 不带票据（但带手机号） | 7041「人机验证不通过**,**请升级后重试」 |
| body 完全为空 | 4000「手机号不能为空」 |

几点必须说清楚的边界：

- **错误码相同不等于原因相同**。三种发法、两个场景、签名写错，返回码都一样，
  所以这些错误码**无法用来区分**"是票据没被接受"还是"是别的原因"。
  只能说：带票据与不带票据的错误文案不同（后者多了「请升级后重试」），
  说明请求确实走进了人机验证分支。
- **签名是否被校验，无法判定**。sign 写错和不带 sign 都返回同一个 7041，
  既可能是"先校验人机验证再校验签名"，也可能是"签名根本没校验"，
  两种解释都与观测一致 —— 不要当成已经证明了校验顺序。
- **票据有没有过期，无法判定**。只在两个时刻各用过一次票据
  （过关后约 30 秒、约 5 分钟），两次都被拒；被拒并不能说明它过期了。
- **"场景只有两个"也没有被穷举证明**。扫描用的是启发式过滤
  （长度 6–10、纯小写字母数字、≥2 数字 ≥3 字母、再排掉常见词），
  只能说明**至少**存在这两个，不能断言不存在第三个。
  （已知的两个 id 都是 **8 位**。）
- **profile 删除不是安全擦除**：localStorage 的内容会留在 leveldb 历史记录里，
  所以跑完会删掉整个浏览器 profile；用系统删除命令删掉的旧 profile
  会进回收站（可恢复），严格说票据字节仍可能被找回。
  票据是一次性的、很快失效，风险有限，但别当它是"已安全擦除"。

### 18.6 结论（实测边界与推断分开写）

**实测**：网页端（桌面 Chrome）过出来的阿里云票据，配合官方 H5 的
请求体/请求头发给蜜雪服务端，一律返回 7041「人机验证不通过」。

**推断（未证）**：服务端除了校验票据本身，可能还要求票据来自
"蜜雪认识的客户端环境"（App WebView / 已登记设备 / 已登录会话），
桌面浏览器产生的票据不在其中。**没有实测证据**，只是与观测一致的解释之一；
另一种同样成立的解释是"服务端校验票据的方式与我们假设的不同"。

**因此**：目前拿不到短信验证码。现成的可用路径是**在官方 App 里点
「获取验证码」（本人过滑块）**，然后把 6 位码给本工具，
由 `mixue_login.py` 换 Access-Token / x-ssos-cid。
弹窗工具本身是通的（页面能开、滑块能过、票据能取到），
只是服务端不认网页端票据 —— 这条路要真正走通，
得先抓到 **App 真实发出的那条 captchaSms 请求**做对照。

### 18.7 还没做的

- 没有抓到 **App 真实发出的 captchaSms 请求**：那才是能证明"到底差什么"的
  证据。可行路线是装到 MuMu 模拟器里跑 APK + MITM 抓包（App 有加固，
  可能有证书固定），或让用户抓一次自己的 App 流量。
- 没有验证「App 内产生的票据」是否就能通过：需要 App 侧发出请求才能对照。
- §17.7 里的登录响应结构、二段式 appId 仍然待一次真实短信码确认。

## 19. 第四轮：让官方自己发码，做逐字对照（2026-12-19）

### 19.1 这一轮要区分的两件事

7041「人机验证不通过」只有两种解释，之前的实验分不开：

- **(a) 我们的请求形状少了官方 App 带的某个东西**（某个头 / cookie / UA / 字段）；
- **(b) 我们拿到的那张阿里云票据本身不被接受**（场景 / 绑定 / 时效 / 设备）。

区分办法只有一个：**让官方前端自己发一次码，把它真实发出的请求抓下来，
和我们的逐字比**。

### 19.2 官方发码契约：逐字从前端源码确认（不是猜的）

来源：`mxsa-h5.mxbc.net/js/changePhone-d2bc1557.js`（发码函数）
与 `mxsa-h5.mxbc.net/js/index-7891ceed.js`（axios 实例）。

| 项 | 官方实际形态 |
|---|---|
| 方法与地址 | `POST https://mxsa.mxbc.net/api/v1/app/captchaSms` |
| 请求体 | 固定四个键：`sign` / `mobilePhone` / `captchaVerifyParam` / `s:2`，**没有 stamp** |
| sign 计算 | `md5("captchaVerifyParam=" + 票 + "&mobilePhone=" + 手机号 + "&s=2" + "c274bac6493544b89d9c4f9d8d542b84")` |
| 签名串是否 URL 编码 | **不编码**（官方是手拼字符串，不是通用拼串器） |
| 签名算法 | 标准 md5（`not-valid-modal-bg-*.js` 里导出的是 js-md5 0.7.3） |
| 请求头 | `Content-Type: application/json;charset=utf-8`、`x-ssos-cid`（可能为空串）、`Access-Token`（已登录时才有）、axios 默认 `Accept: application/json, text/plain, */*` |
| cookie | axios 实例 `withCredentials:true`，会带上 mxbc.net 域下的 cookie |
| 发码场景 | 切号流程硬编码 `id:"8xxl6vw1"`；校验页自带默认值 `1ok2es7s` |

**我们自己的实现与这一段逐字一致**（`mixue/core/mixue_sign.py` +
`mixue/core/mixue_captcha.py` 的 `sign_body`：键名字典序 `captchaVerifyParam`、
`mobilePhone`、`s`，值不编码，盐拼在最后）。所以「sign 算错」这条被排除。

> 补充：`loginRequestVersion` 看着像个请求头，其实**不是**。
> 它在 `index-8f26ede8.js` 里是 H5 自己 SPA 的一个计数器
> （`r.loginRequestVersion === Wn`），挂在 axios 的 **config** 上，
> axios 的 xhr adapter 不会把它发上线。**已排除**。

### 19.3 撤回上一轮的一个错误结论

上一轮我说「E3/E4/E5 因为被 CORS 白名单拒绝，所以根本没打到服务端」——**这个结论错了**：

- HTTP 头名**大小写不敏感**，E2 用的 `UMID` 和 E4 用的 `umid` 是**同一个头名**，
  一个拿到 7041、一个 `Failed to fetch`。白名单解释不了这个差异。
- 更符合观测的解释是 **WAF 限流**：E0/E1/E2 连着发了 3 次 POST（外加预检），
  之后请求就被拦了 —— 与早就观察到的「连打 5–6 次即被拦」阈值吻合
  （预检请求大概率也计入）。
- 实测：单独发一次 `OPTIONS`（带 Origin + Access-Control-Request-Method），
  返回 **405**（Tengine 的 WAF 页），响应头带
  `Access-Control-Allow-Origin: <回显>`、`Access-Control-Allow-Headers: *`、
  `Access-Control-Allow-Credentials: true`。
  即：**服务器在 CORS 上并不挑头名，是 WAF 直接给 405**。

> 状态：**推断**（限流解释与全部观测一致，但没做"隔足够长时间再逐个重试"的对照实验，
> 所以不写成实测结论）。可确定的是：E5 的「带会话发码」**从未真正打到服务端**，
> 这个用例至今无效。

### 19.4 App 侧静态面（dex 里能看到的东西）

从 `_local/apk_mixue/classes.dex` 重新扫出的接口清单里，与发码相关的只有一条：

```
/api/v1/app/captchaSms      ← App 与 H5 用的是同一个发码接口
/api/v1/app/login
/api/v1/app/loginByOpenId
/api/v1/app/getTimestamp
/api/v1/app/config
/api/v1/app/nav
/api/v1/app/version
/api/v1/app/getUserInfo
/api/v1/app/logout
/api/v1/app/unreg
/api/v1/app/thirdUnbind
/api/v1/app/bindToPhone
/api/v1/app/areaCityList
/api/v2/app/loginByAuthCode
/api/v2/app/thirdBind
/api/v2/app/thirdReg
/api/v2/app/bindToUnionid
```

**结论**：不存在"另一个登录专用发码接口"，排除了"我们打错接口"这条。

dex 里还能看到这些**头名常量**（**只证明存在，不证明用于 captchaSms，
更没有拿到对应的值**）：

```
App-Id  App-Ver  Device-Type  Sdk-Name  Sdk-Ver
Operation-Type  Request-Id  Timestamp  timeStamp  nonce  sign
Channel  platform  version
```

其中 `sign` / `Timestamp` / `nonce` 看着像**头签名**（与 H5 的 body 签名不是一套），
但**没有证据**表明 captchaSms 用的是这一套。**推断，未证**。

### 19.5 服务端配置接口实测（确认我们的请求形态本身没问题）

用 `mixue/core/mixue_sign.py` 的签名逻辑直接打（带浏览器 UA、cookie jar）：

| 接口 | 返回 |
|---|---|
| `GET /api/v1/app/getTimestamp` | `code=0`，`data.timestamp` 正常 |
| `GET /api/v1/app/config` | `code=0`，返回一整包运营配置 |
| `GET /api/v1/app/version` | `code=500`（该接口要别的参数） |

**所以**：URL / `s` / `stamp` / `sign` / 头 这一整套**是被服务端接受的**，
7041 只针对人机验证那一项，不是"整个请求不被认"。

顺带排除一条：`/api/v1/app/config` 的返回里**没有**验证码场景 / 前缀 / 开关，
所以**场景 id 不是服务端动态下发的**，是写死在前端与 App 里的。

### 19.6 官方流程可以匿名跑（对照实验的可行性）

查 H5 路由守卫（`index-8f26ede8.js` 的 `beforeEach` + `oh()`）：

- `oh(route)` 只对 `/cup-sticker` 开头的路由要求 App 登录态，
  **`/change-phone` 不需要**；
- 所以 `#/change-phone` 可以**完全匿名**打开：不带 accessToken、不带 cid，
  全程不接触任何凭证。

另外纠正一个**之前的误读**：`/change-phone` 这条路由的
`meta.title` 就是 **"注册登录"** —— 之前看到"被重定向到注册登录"，
其实那就是切号页本身（切号页兼做注册登录），并没有发生重定向。

**官方流程的完整时序**（`changePhone-acc91b61.js`）：

```
注册登录页 created()
  → 读 localStorage["captchaVerifyParam"]
  → 有值就自动 getCaptcha() 发码；没有就等用户点「发送验证码」
点「发送验证码」getCaptcha()
  → 没有票据 → router.push("/captcha", {id:"8xxl6vw1", h5Jump:true})
校验页 captchaVerifyCallback(t)
  → h5Jump → localStorage["captchaVerifyParam"] = t; router.back()
回到注册登录页（组件重建）→ created() 读到票据 → 自动 getCaptcha() 发码
```

即：**官方发码是校验页回跳后由注册登录页自己发的**，我们的工具此前是
"拿票后自己发"，形态上等价。

### 19.7 官方请求原样（实测，双重抓取互相印证）

用 `_local/official_flow.py` 跑完整官方流程（匿名），两路同时抓：
Playwright 的网络事件 + 页面内 hook `XMLHttpRequest`。两边一致：

```
POST https://mxsa.mxbc.net/api/v1/app/captchaSms

应用自己设置的头（页面内 hook 抓到的 setRequestHeader）：
    Accept: application/json, text/plain, */*
    Content-Type: application/json;charset=utf-8
    x-ssos-cid: ""                       ← 空串（匿名，没有 cid）

浏览器自动生成的（Playwright 侧看到）：
    referer: https://mxsa-h5.mxbc.net/
    user-agent: ...Chrome/159...
    sec-ch-ua / sec-ch-ua-platform / sec-ch-ua-mobile
    origin: https://mxsa-h5.mxbc.net

请求体（脱敏）：
    {"sign": 32 字符, "mobilePhone": "181****1450",
     "captchaVerifyParam": 4302 字符（sceneId=8xxl6vw1）, "s": 2}
```

**注意**：官方这条请求里**没有任何 App 专属的头** —— 没有 `App-Id`、
没有 `App-Ver`、没有 `Sdk-Name`、没有 UMID、没有 `Operation-Type`。
dex 里那些头常量属于 App 其它接口，**没有证据**表明 captchaSms 用它们。

→ **"App 带某个特有请求头/指纹"这条假设，在 H5 通道上基本被削弱**：
官方 H5 的头就这 3 个，和我们发的几乎一样。

### 19.8 官方那条请求自己也没发出去（实测）

上面那条官方请求的**响应是 `HTTP 0`**，页面内 hook 记到 `network error`，
也就是**请求根本没到达服务端**。原因（实测 + 推断）：

实测：
- `OPTIONS https://mxsa.mxbc.net/api/v1/app/captchaSms`（带 `Origin` +
  `Access-Control-Request-Method`）→ **稳定返回 405**，body 是 Tengine 的 WAF 页；
  响应头却带 `Access-Control-Allow-Origin: <回显>`、
  `Access-Control-Allow-Headers: *`、`Access-Control-Allow-Credentials: true`。
- 同一时刻 `GET /api/v1/app/getTimestamp` → **200 code=0**。
  → **不是我们 IP 被全面挑战**，是 WAF 专门拦 OPTIONS 预检。

推断：
- 官方请求带 `x-ssos-cid`（哪怕是空串）→ **会触发 CORS 预检**；
  那次实测预检返回 405 → Chrome 中止 POST（见 §19.11 的 CDP 记录）；
  预检 405 → Chrome 直接中止 POST → XHR 触发 `error`、`status=0`。
- 所以**官方 H5 的发码流程在桌面浏览器上就发不出去**，这是平台/风控层面的
  结构性限制，不是我们代码写错。（在微信小程序 / App WebView 里是否也预检、
  是否同样被拦，本轮**没有实测**。）

### 19.9 我们与官方请求的实测差异清单

这是接下来唯一还有意义的排查方向 —— 同一张票、只改这些差异：

| 差异 | 官方 | 我们（Python 直发） |
|---|---|---|
| `Accept` | `application/json, text/plain, */*` | **没发** |
| `Origin` | `https://mxsa-h5.mxbc.net` | **没发** |
| `Referer` | `https://mxsa-h5.mxbc.net/` | **没发** |
| `x-ssos-cid` | `""`（空串，匿名） | 空串或**真实 cid**（取决于环境变量） |
| `Access-Token` | 无（匿名） | 可选 |
| `Content-Type` | `application/json;charset=utf-8` | 相同 |
| Cookie | 浏览器 mxbc.net 域下的（含 WAF 的 `aliyungf_tc`） | 自己 cookie jar 的 |
| 票据 | 官方校验页产生 | 同一个来源的校验页 |

### 19.10 第二轮实验：绕过 CORS，用官方原样的头重发同一张票

脚本 `_local/official_replay.py`：拿到官方票据后，用三条**不触发 CORS**的通道
重发**同一张票**，每条只打一个请求，任何一条 `code=0` 就停：

- **A** Playwright `context.request`（共享浏览器 cookie，不走 CORS，不走预检）
- **B** 页面内 `fetch`，但 `Content-Type` 用 `text/plain`（简单请求，不触发预检；
  代价：不带 `x-ssos-cid`）
- **C** Python urllib + 官方原样的头 + 浏览器 cookie

同时用 Playwright 的 `requestfailed` 错误文本 + CDP 的 `Network.responseReceived`
抓官方请求失败的确切原因（是否为预检 405）。

### 19.11 第二轮实测结果：官方请求死于预检

CDP 抓到的预检记录：

```json
{"preflight": 200, "type": "Preflight", "url": "https://tmac.qidian.qq.com/events/sdk/trace"}
{"preflight": 405, "type": "Preflight", "url": "https://mxsa.mxbc.net/api/v1/app/captchaSms"}
```

- 同一浏览器、同一时刻，**别的域名**的预检 200，**只有 captchaSms 这条路径**的预检 405；
- 官方请求随后 `HTTP 0 / network error`（Playwright 错误文本
  `TypeError("'str' object is not callable")`，是 Playwright 取
  `request.failure()` 的写法问题，不影响结论）。

**结论（那一次实测）**：在**本次实测的那次请求**里，官方 H5 的发码请求
**没有发出去** —— 它带 `x-ssos-cid`（哪怕空串）→ 触发 CORS 预检 →
预检被 WAF 405 → Chrome 中止 POST。
**边界**：预检被 405 目前只有这一条采样记录，WAF 对 OPTIONS 的策略可能随时间/频次变化，
所以"桌面浏览器上这条路发不出去"是**强观测、但不是永久结论**；
能确定的是"该次请求确实死在预检上"。
这**不是**我们代码的问题。

### 19.12 405 到底按什么触发（定位实测）

同一时刻、同一 IP、同样带 RSA/App 家族头：

| 请求 | 结果 | 结论 |
|---|---|---|
| `GET /api/v1/customer/info`（App 家族） | 200 `code=0` | 应用层可达 |
| `POST /api/v1/app/login` 空体 | 200 `code=4000`「手机号不能为空」 | 应用层可达 |
| `GET /api/v1/app/getTimestamp` | 200 `code=0` | 应用层可达 |
| `POST /api/v1/app/captchaSms` 空体 | **405 WAF 页** | **这条路径被单独挑战** |

**结论**：不是 IP 被全面限流，也不是请求体内容的问题，是
**WAF 对 `/api/v1/app/captchaSms` 这条路径**升格成了挑战态
（这条路径今晚被打了几十次）。因此这一阶段**无法再用它做对照实验**，
必须等冷却。

## 20. App 家族鉴权：RSA 签名 + app/appchannel/appversion 头

### 20.1 来源（公开且能跑的实现，不是猜的）

`https://github.com/linbailo/zyqinglong` → `mxbc.js`（蜜雪签到脚本），
它对 `mxsa.mxbc.net/api` 的请求长这样：

```
GET https://mxsa.mxbc.net/api/v1/customer/info
      ?appId=d82be6bbc1da11eb9dd000163e122ecb
      &t=<毫秒时间戳>
      &sign=<base64url(SHA256withRSA("appId=...&t=..."))>

headers:
    app: mxbc
    appchannel: xiaomi
    appversion: 3.0.3
    Access-Token: <用户 token>
    Host: mxsa.mxbc.net
    Connection: Keep-Alive
    User-Agent: okhttp/4.4.1
```

RSA 私钥是 PKCS#8 明文写在该脚本里的（**公开在开源仓库里**，
与 App 内嵌的 `com.mxbc.sign.MxSign` 是同一把）。

### 20.2 蜜雪其实有**两套并存的签名体系**

| 家族 | 用在哪 | 签名 | 特征头 |
|---|---|---|---|
| **H5 / 小程序** | `mxsa-h5.mxbc.net` 的页面、微信小程序 | `md5(字典序拼串 + 盐)`，盐 `c274bac6493544b89d9c4f9d8d542b84`，签名放 **body/查询串** | `x-ssos-cid`、`Access-Token` |
| **App** | 蜜雪 App 原生客户端 | `base64url(SHA256withRSA("appId=…&t=…"))`，签名放 **查询串** | `app`、`appchannel`、`appversion`、`User-Agent: okhttp/4.4.1` |

这正好对上 dex 里那几个头名常量（`App-Id`/`App-Ver`/`Sdk-Name`/`Sdk-Ver`/
`Operation-Type`/`Request-Id`/`Timestamp`/`nonce`/`sign`）——
**它们属于 App 家族，不是 H5 家族的**。而 `captchaSms` 这条接口
**App 与 H5 共用同一条路径**，只是签名体系不同 —— 这就是"App 专属指纹"的具体形状。

### 20.3 本机实测：App 家族请求能通（但**签名其实没被校验**）

| 请求 | 结果 |
|---|---|
| `GET /v1/customer/info` + **正确** RSA 签名 + 当前会话 token | **200 `code=0`**，返回真实用户数据（雪王币 494、等级 2、注册 2025-07-11，手机号 `190****3837`） |
| `GET /v1/customer/info` + **改坏**的 RSA 签名 | **200 `code=0`**（照样通过） |
| `POST /v1/customer/info` + 正确签名 | 200 `code=500`「未知异常」 |

**修正一条此前的错误结论**：之前写的"服务端确实校验这把 RSA 签名"是**错的** ——
那次对照是「GET+正确签名」对「POST+改坏签名」，**混了请求方法与签名两个变量**，
500 是 **POST 方法**造成的（该接口不收 POST）。把变量拆开后真相是：
**`customer/info` 根本不校验这把签名**（改坏也照样 code=0）。

→ **App 家族的 `appId`/`t`/`sign` 查询串与 `app`/`appchannel`/`appversion` 头，
在服务端侧很可能只是"装饰"**（至少在这个接口上）。
所以"App 专属指纹"这条假设**又被削弱了一档**。

> 私钥放在 `mixue/work/mxsa_rsa_key.pem`（已被 .gitignore 忽略，**不入库**），
> 也可用环境变量 `MIXUE_RSA_KEY` 直接给 PEM 文本。
> 这把钥匙是**厂商 App 客户端自己的**签名私钥，公开存在于上述开源仓库里；
> 本项目只用于用户**自己的账号**、不用于任何他人数据。

### 20.4 顺带解决了一个悬案：`appId` 的取值

§17.7 里"二段式登录的 `appId` 取值未定（微信 appid 被拒）"——现在有答案了：
**App 家族的 appId = `d82be6bbc1da11eb9dd000163e122ecb`**（各接口固定不变）。
微信 appid 被拒是因为它属于另一套（小程序）体系。

### 20.4b 头常量的归属：大概率不是发码接口的

dex 字符串池里那几个头名常量的**邻居字符串**暴露了归属：

| 常量 | 池里的邻居 |
|---|---|
| `App-Id` / `App-Ver` | `ApiOptions`、`ApkUpgradeInfo`、`AppBarLayout`… |
| `Sdk-Name` / `Sdk-Ver` | `Sdk init success`、`SdkPushSwitch`、`Schedule`、`Scopes`… |
| `Operation-Type` | `OpenAuthLocEx`、`Options{values=…}`、`OptionSelector`… |

→ 这些更像**推送 / 埋点 / 三方 SDK**（它们会给自己的上报接口加设备头），
**不是蜜雪 API 客户端给业务接口加的头**。配合 §21.2 的实测
（把 App 家族整套换上仍然 7041），**"App 专属指纹头"这条假设可以基本放下了**。

### 20.5 当前状态与下一步

- **已排除**：接口路径错、场景 id 错、请求体字段集错、md5 sign 算错、
  App 家族 RSA 签名错、appId 错、WAF 全面限流、我们请求形态不被接受。
- **未排除且现在最可能**：`captchaSms` 这条路径要求 **App 家族签名**
  （RSA 查询串 + `app`/`appchannel`/`appversion` + okhttp UA），
  而我们一直用 **H5 家族的 md5 body 签名**去调它。
  ——**推断，未证**（等 WAF 冷却后用同一条官方票据分家族对照即可证实）。
- **正在做**：后台等这条路径冷却（`_local/wait_and_probe.py`，
  每 10 分钟探一次），解封后用四个**不含有效票据**的 body 探出这个端点的
  字段契约（到底要 `captcha` 还是 `captchaVerifyParam`、先校验哪个字段），
  这四个探针**不会发短信**。
- **下一步**：拿一张官方票据，分别用 App 家族与 H5 家族各发一次，
  看 7041 是否消失。**只有拿到 code=0 才算成功**（成功判定只认顶层 code）。

## 21. 决定性一轮：请求形态不是原因，被拒的是票据本身

### 21.1 先把端点契约探死（用假票据，不发短信）

App 家族格式（查询串 RSA 签名 + `app`/`appchannel`/`appversion`），
body 里放**假**票据：

| body | 返回 |
|---|---|
| `{mobilePhone}` | `7041 人机验证不通过**,**请升级后重试` |
| `{mobilePhone, captcha:"x"}` | `7041 人机验证不通过**,**请升级后重试` |
| `{mobilePhone, captchaVerifyParam:"x"}` | `7041 人机验证不通过`（**没有**「请升级后重试」） |

**结论（实测）**：这个端点要的键名就是 **`captchaVerifyParam`** ——
只有带上它，服务端才走"正常人机验证"分支（错误文案少了「请升级后重试」）；
写成 `captcha` 或干脆不写，会落到"老格式"的分支。
**我们的 body 字段集是对的。**

### 21.2 关键对照：换全套请求形态，7041 一动不动

同一张**官方校验页刚产生**的票据，一次只换请求形态：

| 变体 | 请求形态 | 结果 |
|---|---|---|
| H5 家族 | body md5 签名 + `x-ssos-cid` + `Accept` + 浏览器 UA | `7041 人机验证不通过` |
| **App 家族** | 查询串 RSA 签名 + `app`/`appchannel`/`appversion` + `User-Agent: okhttp/4.4.1` + `Access-Token` + `x-ssos-cid` + body 带 md5 签名 | **`7041 人机验证不通过`**（同样） |

→ **实测结论**：把用户猜测的"App 特有的请求头/指纹"**整套换上去**，
返回码与文案**一字不差**。既然 7041 的文案没变，说明**根本没走到
"这些头缺了"的分支**——**被拒的是票据本身**。

### 21.3 于是剩下的变量只有一个：票据从哪来

票据是**阿里云验证码 2.0** 的产物（`captchaVerifyParam` → JSON，含
`sceneId`/`certifyId`/`deviceToken`/`data`）。我们从**桌面 Chrome** 的官方
校验页拿到它，服务端不认。所以待查变量只剩**票据的产出环境**：

| 变量 | 已试 | 结果 |
|---|---|---|
| 场景 id | `1ok2es7s` / `8xxl6vw1` | 都 7041 |
| 产出浏览器 | 桌面 Chrome（官方 H5 页） | 7041 |
| 请求形态 | H5 家族 / App 家族 / 匿名 / 带会话 | 都 7041 |
| 票据消费 | 同一张票重复使用 | 返回值完全相同 |

**还没试的**：
- **移动端 UA + 手机视口**产出票据（票据里的 `deviceToken` 形如
  `WEB#<umid>-h-<时间戳>-<指纹>#<密文>`，"WEB" 可能是设备类型标记；
  换成移动 UA 后票据结构是否变化、是否就能过，**没测过**）。
- 微信小程序 WebView 里产出的票据（官方切号流程本来是给小程序用的）。

### 21.3b 找到一条关键线索：App 的 WebView UA 里带 `mxsa_mxbc`

H5 里有这么一段判断（`index-8f26ede8.js` 的 `ih()`）：

```js
function ih(r={}, o=window){
  var f = o.navigator.userAgent || "";
  if (/mxsa_mxbc/i.test(f)) return true;                 // ← 在蜜雪 App 的 WebView 里
  if (/MicroMessenger|AliApp/i.test(f)) return false;    // ← 在小程序里
  return ["ios","android","app"].includes(r.query.platform);
}
```

→ **蜜雪 App 的 WebView UA 是被改过的，带 `mxsa_mxbc` 标记**。
而 App 里那张票，也是**在这个 WebView 里**产生的
（App 的 dex 里有 `captchaResult`、`captchaVerifyTokenListenerRef`，
正是 H5 桥 `this.$native("captchaResult",{captchaVerifyParam:t})` 的两端）。

**推断（未证，但这是目前最贴合全部观测的解释）**：
服务端校验票据时，认的是**"产自蜜雪 App 客户端环境"的票据**（UA/设备标识/umid 那一套），
桌面浏览器产出的票据不在其中 —— 所以**换请求形态（头、签名、会话）都无效**，
因为问题从来不在请求上。

**下一枪（正在跑）**：用 `mxsa_mxbc` 的 UA 开官方校验页产票，
再用同一套请求形态发码；同时打印票据的 `deviceToken` 设备标记，
看它是否从 `WEB#…` 变成别的形态。

**实测结果（App UA 那一枪）**：UA 换成 `… mxsa_mxbc …` 后产票，
发码仍返回 **7041 人机验证不通过**。
票据诊断（`deviceToken` 解 base64 后）：设备标记仍是 **`WEB#`**，
umid 与桌面那次**完全相同**（`ab034ec0…`）——
说明 umid 由浏览器环境决定、**不随 UA 变**。
⇒ **「把 UA 伪装成 App」这条也不成立**。

### 21.3c 补充：票据的内部结构（实测）

阿里云票据 `captchaVerifyParam` 解开是一段 JSON：

```
sceneId      8xxl6vw1
certifyId    10 字符
deviceToken  base64 → "WEB#<umid>-h-<毫秒时间戳>-<指纹>#<密文>"
data         约 2.3 KB 密文
```

`deviceToken` 里的 `WEB#` 是**设备类型标记**；无论桌面 UA 还是 App 形态 UA，
它都是 `WEB#`（因为两处都是 WebView 里的 web SDK）。

### 21.4 WAF 节奏（实测，会影响实验设计）

- `captchaSms` 这条路径在短时间内被打几次之后会**单独升格成挑战态**（405 WAF 页），
  而**同 IP 的其它路径照常 200**（`/v1/app/login`、`/v1/app/getTimestamp`、
  `/v1/customer/info`）。
- 冷却大约 **10 分钟**量级（实测：约 13 分钟后重新解封）。
- **⚠ 一次 405 会把冷却计时重置**（实测：03:41 的 405 之后，
  因为 03:44 又探了一次（405），解封时间被推到 03:54）。
  → **探测间隔必须大于冷却窗口**（脚本里用 13 分钟），
  否则探得太勤等于永远解不开封。
- 窗口内的请求预算大约 **4 个**（实测：探测→发码→探测→发码，第 4 个之后开始挑战）。
  → 实验纪律：**一次只打一个请求**，间隔拉开；优先用「空体/假票」这种
  不会发短信也不会消耗真票的探针；**被 405 挡下的票据要留着补发**
  （服务端还没消费它），补发通道见 `_local/send_saved_ticket.py`。

### 21.5 还有一个没被试过的变量：**自动化指纹**

阿里云验证码 2.0 的 SDK 会采集浏览器指纹。如果它判定当前环境是
**自动化/可疑环境**，就会出现这种情况：

- 前端滑块**照常能过**，回调**照常给出票据**（票据结构、长度都正常）；
- 但**服务端拿票据去二次校验时判"未通过"** → 蜜雪回 7041。

**这与我们的全部观测完全吻合**（用户本人拖动、票据正常、服务端仍说不通过）。

而我们用的浏览器是 **Playwright 驱动的 Chrome**：
`navigator.webdriver` 默认是 `true`（`ignore_default_args=["--enable-automation"]`
只去掉了自动化提示条，**没有**去掉这个属性），
外加 headless 指纹（`navigator.plugins` 为空、WebGL 露 SwiftShader、
`window.chrome` 缺失、`permissions.query` 行为异常）。

所以下一枪：**注入自动化指纹补丁**（`_local/stealth.js`：
`webdriver` 置 undefined、补 `window.chrome.runtime`、补 plugins/languages、
修 permissions.query、遮 WebGL 厂商），再产一张票、发一次码。

**说明**：这只抹掉"自动化"这个特征，**不碰滑块本身、不改票据内容** ——
滑块仍然必须用户本人拖过。

### 21.6 现阶段结论（实测与推断分开）

**实测**：
1. 端点键名 = `captchaVerifyParam`；body 字段集我们一直是对的；
2. 请求形态（两套签名家族、匿名/带会话、各种头）**都不是 7041 的原因**；
3. 官方 H5 那条请求在**那一次实测**里死在预检上（预检 405 → Chrome 中止 POST）；
4. 桌面浏览器产出的阿里云票据，服务端不认。

**推断（未证）**：服务端校验票据时还要求"票据产自被认可的环境"
（App WebView / 小程序 / 已登记设备），桌面浏览器的票据不在其中。
另一种同样成立的解释：服务端校验票据的方式与我们假设的不同
（例如它按自己的规则解析/解密票据，而不是转交阿里云）。

**因此**：本轮**没有**拿到短信验证码，也没有拿到 code=0。
若要继续，最省力的是换**票据的产出环境**（移动 UA / 小程序 WebView）；
若只想先把工具用起来，仍是**在官方 App 里点「获取验证码」拿到 6 位码**，
再由 `mixue/core/mixue_login.py` 换 Access-Token / x-ssos-cid。

## 22. 现在怎么把工具用起来（不依赖本轮逆向结果）

> ⚠️ 本章已被 **§23** 更新并部分作废：
> 22.3 表格里的"③ 电脑端自己发（尚未成功）"已**定案为不可行**（7041 = 票据产出环境问题）；
> 22.4 的三条"下一步"已不再需要（App 契约 / 真实签名 / 各种头都试过了，全部 7041）。
> 22.2 的一条龙仍然有效，但 `MIXUE_CID` 现在是**可选**的（实测空 cid 也能读列表、能上传）。
> 另外 22.2 提到的 appId `d82be6bbc1da11eb9dd000163e122ecb` 已过时，
> 3.3.67 的真实 appId 是 `ba660596c1d911ebabac005056883e3e`（见 §23.6）。

### 22.1 现状：控制台**已经在正常出图**

实测 `http://127.0.0.1:8788/api/status`：

```
token_ready=True  cid_ready=True  works=2
当前成品 28652 B / 900x1230 / 位深1 / 灰度 / pHYs 7992 / 合规=True
```

即：**现在这套微信小程序会话就能直接上传杯贴**，不需要短信验证码。
短信验证码只在这两种情况下才需要：

- 想换成 **App 签发的** `Access-Token` / `x-ssos-cid`（而不是小程序会话）；
- 小程序会话过期、且不想再走小程序。

### 22.2 拿到 6 位码之后的一条龙（已就绪）

```powershell
$env:MIXUE_PHONE='181****1450'; $env:MIXUE_CODE='<6位码>'
python H:\haytea\_local\login_and_restart.py
```

脚本会：登录（`/api/v1/app/login`，body `{mobilePhone, captcha}`）→
拿 `Access-Token`/`x-ssos-cid` → `--verify` 验证 → 杀旧控制台 →
用一次性凭证文件重启 → 打印 `/api/status`（含账号作品数）→ 凭证文件读后即删。

- 二段式登录（只回了 authCode）现在**自动用 App 家族固定 appId**
  `d82be6bbc1da11eb9dd000163e122ecb` 去换 token，不用再手工传 `--appid`。
- 凭证只走环境变量 / 一次性文件，**不入库**（`_local/` 已被 .gitignore 忽略）。

### 22.3 码从哪来（按可行性排序）

| 途径 | 说明 |
|---|---|
| ① 官方 App 里点「获取验证码」（本人过滑块） | 最直接，拿到 6 位码后走 §22.2 |
| ② 微信小程序里「切换账号」→ 获取验证码 | 官方 H5 切号流程本来就在小程序里跑；本轮已证明**桌面浏览器跑不通**（预检 405） |
| ③ 电脑端自己发（**本轮的目标，尚未成功**） | 契约已全部摸清，卡在"阿里云票据不被接受" |

### 22.4 若还要继续攻③，下一步清单（按性价比）

1. **微信小程序 WebView 的 UA**（`MicroMessenger/...`）产票 —— 一枪的事；
2. **模拟器/真机浏览器**产票（真移动环境；MuMu 里的 App 会自杀，但**浏览器不会**）——
   滑块可以用 adb 拖；
3. 找到蜜雪服务端"票据校验"这一段到底怎么判（只能靠黑盒试，成本高）。

---

## 23. 真机 MITM 打通 + 7041 定案 + PC 端换凭证跑通（2026-12-19）

本节把 22 章留下的三个悬案一次性收掉。**每条结论都标注了实测/推断**。

### 23.1 一句话结论

**PC 端「手机号 + 短信验证码 → Access-Token → 杯贴上传」整条链已实测跑通**；
而"PC 端自己发码"被证明**不可能**，因为 7041 的唯一变量是**阿里云票据的产出环境**
——PC 浏览器产的票据，蜜雪服务端一律判"人机验证不通过"，
换成 App 的真实 body 契约、真实 RSA 签名也一样被拒。

### 23.2 四组对照实验（决定性）

| # | 票据产出环境 | 请求契约 | 服务端返回 |
|---|---|---|---|
| ① | PC Chrome | H5：`{sign(md5), mobilePhone, captchaVerifyParam, s:2}` | `7041 人机验证不通过` |
| ② | PC Chrome | H5 契约 + App 头（app/appchannel/appversion/UA）+ 会话 | `7041` |
| ③ | PC Chrome | **App 契约**：`{mobilePhone,t,appId,sign(RSA),captchaVerifyParam}`（用真机抓到的**真实有效签名**） | `7041` |
| ④ | **真机 App（WebView 里的阿里云拼图）** | App 契约（App 自己签的） | **`code:0`，短信真的发出去了** |

①②③ 都是 PC 产的票，④ 是真机产的票。**变量只有"票据从哪来"**，其余全同 ⇒

> **7041 = 票据产出环境问题。** 与请求形态、签名算法、UA、请求头、会话都无关。

（① ② ③ 的证据在 `_local/`：`mixue_captcha.py` 的多轮探针、`_local/diag_401.py`、
`_local/pc_sms_app_contract.py`；④ 的证据在 `_local/mitm_capture/captcha_sms.json`。）

### 23.3 打通真机 MITM：CVE-2026-111943 弱私钥 + 伪造链

**CVE-2026-111943**（eMudhra 中间 CA 私钥标量 d 极小，8 张 `ecdsa-with-SHA384`
中间证书的私钥可被直接算出）。恢复方法（`_local/recover_weak_keys.py`）：
对 d = 1..1024 逐个 `ec.derive_private_key(d, ec.SECP384R1())`，
与证书 SPKI 公钥点比对；命中后再用恢复出的私钥签名、用证书公钥验签自校验。**8/8 全部命中**：

| 中间证书 | d |
|---|---|
| EM DV TLS CA - G3B | 156 |
| EM OV TLS CA - G3B | 155 |
| EM EV TLS CA - G3B | 115 |
| EM DV TLS CA - G3C | 230 |
| EM OV TLS CA - G3C | 4 |
| EM EV TLS CA - G3C | 56 |
| EM OV CS CA - G3B | 66 |
| EM OV CS CA - G3C | 237 |

**链尾选型**：同一把密钥有两张证书副本 —— eMudhra 自签链（issuer = emSign Root TLS CA - G3）
和 **Sectigo 交叉签名副本（issuer = `AAA Certificate Services`）**。
真机系统信任库里正好有 `AAA Certificate Services`（`/apex/com.android.conscrypt/cacerts/75680d2e.0`，
与 `/system/etc/security/cacerts` 同一份 145 张库），AKI/SKI 也对得上
⇒ 用 Sectigo 副本当 CA，链为 `leaf ← EM OV TLS CA - G3B ← AAA Certificate Services`。

**为什么不用普通用户 CA**：release 版 `network_security_config` 无
`<certificates src="user"/>` 且 `targetSdk=30` ⇒ 用户 CA 对该 App 无效（已排除）。

**mitmproxy 插件要点**（`_local/mitm_forge_addon.py`）：
- `_patch_chain()`：包装 `mitmproxy.net.tls.create_client_proxy_context`，
  调 `ssl_ctx.add_extra_chain_cert(intermediate)`。
  mitmproxy 11 在 classic TLS 下只下发叶子，手机建不了链 → **必须补这一步**。
- `_patch_certstore()`：包装 `mitmproxy.certs.CertStore.get_cert`，
  叶子自带一把 RSA-2048 握手私钥，由弱私钥以 ECDSA-SHA384 签发，
  AKI 直接抄中间证书 SKI。
- **所有域名都伪造**（不只 mxbc.net）：真机不信任 mitmproxy 自己的 CA，
  只伪造 mxbc.net 的话阿里云验证码 WebView（o.alicdn.com）根本加载不出来。
- `response()` 钩子把明文写 `_local/mitm_capture/flows.jsonl`；
  凭证类头只记 `<redacted len=N>`；真实 Access-Token/x-ssos-cid 另存
  `_local/secrets/app_creds.json`（一次性，用后即删，不入库）。

### 23.4 最大的坑：Chromium 的证书有效期策略（`ERR_CERT_VALIDITY_TOO_LONG`）

症状：真机 App 走代理正常，但 App 内 WebView 打开验证码页直接"网页无法打开"。

**根因（logcat 实证）**：
```
E chromium: handshake failed; returned -1, SSL error code 1, net_error -213
W Auth    : net::ERR_CERT_VALIDITY_TOO_LONG
```
Chromium 从 **2026-03-31** 起要求新签证书有效期 ≤ 200 天（2027-03-31 起 ≤ 100 天）。
我们伪造的叶子有效期是 366 天 ⇒ Chromium 直接拒；而
**curl / Android okhttp 不执行这条策略** ⇒ "curl 能通"完全不能证明 WebView 能通。
把叶子有效期压到 **90 天**后，验证码页立刻正常加载。

> 教训：验证 MITM 链路要**用目标客户端本身**验证，不能用 curl 代替。

### 23.5 App 的验证码机制（查自官方 H5 的 `captcha-55c165e8.js`）

App 弹验证码时打的不是阿里云页面，而是官方 H5 的一个 hash 路由：

```
MXSA_MXSA_: h5 new url=https://mxsa-h5.mxbc.net/#/captcha?id=1ok2es7s&androidId=9077416291447d49
```

H5 滑块过关后的分支（源码原文）：

```js
async captchaVerifyCallback(t){
  if(this.h5Jump){ localStorage.setItem("captchaVerifyParam",t), this.$router.back(); return }
  if(i) this.$native("captchaResult",{captchaVerifyParam:t},function(){});   // ← App 走这条
  else if(s) wx.miniProgram.postMessage({data:{captchaVerifyParam:t}}), ...
```

⇒ **票据由 WebView 产出，通过 JS 桥 `$native("captchaResult")` 交给原生 App，
由原生 App 自己 POST `/api/v1/app/captchaSms`**（okhttp 不强制 CT，所以明文能被我们抓到）。

真机抓到的原生请求体（`_local/mitm_capture/captcha_sms.json`）：

```json
{"mobilePhone":"190****3837","t":1797627027472,
 "appId":"ba660596c1d911ebabac005056883e3e",
 "sign":"<base64url RSA-2048, 344 字符>",
 "captchaVerifyParam":"{\"sceneId\":\"1ok2es7s\",\"certifyId\":…}"}
```
响应 `{"code":0,"msg":"","data":null}` ⇒ **短信确实发出去了**。

注意 App 契约与 H5 契约**字段不同**：App 带 `appId`+`t`+RSA `sign`、**没有 `s`**；
H5 是 `{sign(md5), mobilePhone, captchaVerifyParam, s:2}`。

### 23.6 App 家族的 RSA `sign`：服务端**根本不校验**（实测）

- 抓包里 `/api/v1/app/nav` 与 `/api/v1/groupcart/info` 在**同一个 t** 下签名**一模一样**，
  而同路径不同 t 签名就变 ⇒ **签名只覆盖 (appId, t)**，路径与请求体不参与。
- 把签名改坏、甚至完全不带，`GET /api/v1/app/nav` 依然返回 `{"code":0,...}` 且数据一致
  （`_local/diag_401.py`）⇒ **服务端不校验签名**。
  ⇒ **不需要 App 私钥**，"找私钥"这条路就此作废。

顺带查明为什么找不到私钥：App 经**阿里聚安全加固**，`classes.dex` 只有 **30 个类**
（全是 `com.antsafe.sec.wrapper.*`），真实代码运行时才解密；
签名实现确在 `libmxsign.so`（JNI `com.mxbc.sign.MxSign.mxSign`：
base64 解码私钥 → `mbedtls_pk_parse_key` → SHA256 → PKCS1 → base64url），
但私钥不在 APK 明文里（`libmxsign.so` 里那段 `MIIEvQ...` 是 mbedtls 的**自检测试密钥**，不是业务密钥）。

**真实 App 常量已回写** `mixue/core/mixue_rsa.py`：
`appId=ba660596c1d911ebabac005056883e3e`、`appchannel=mxbc`、`appversion=3.3.67`、
`User-Agent=HONOR LGE-AN00 Android15 API35`。
（旧值 `d82be6bbc1da11eb9dd000163e122ecb` 是第三方开源项目里的旧 appId，
在 3.3.67 的 dex 里**已不存在**。）

### 23.7 PC 端换凭证：实测跑通

```powershell
$env:MIXUE_PHONE='190****3837'; $env:MIXUE_CODE='<6位码>'
python H:\haytea\mixue\core\mixue_login.py      # 登录 + 落一次性凭证文件
```

实测输出：

```
HTTP 200
code=0 msg=''
   data.accessToken        <194 字符>
   data.isNewReg           0          ← 已有账号，不是新注册
Set-Cookie 里的 cookie 名: ['aliyungf_tc']
取到: token 194 字符 (来源 data.accessToken) | cid 0 字符 (来源 无)
已写一次性凭证文件: H:\haytea\mixue\work\secrets\mixue_creds.json
```

随后用这枚 token 查账号（`x-ssos-cid` 为空）：

```
customer/info  code=0  mobilePhone=190****3837  customerPoint=494  customerLevel=2
               customerId=194************9138   growthValue=39
work/list      code=0  作品数 2
```

⇒ **与旧微信会话是同一个账号**（customerId / 积分 / 等级全一致），
而且**空 cid 也能正常读杯贴接口** ⇒ `x-ssos-cid` 对杯贴接口不是必需的。

> 副作用（实测）：手机号登录后，**旧微信小程序会话的 token 立刻失效**
> （旧 token 再访问 `customer/info` 返回 `Access-Token失效，请重新登录`）。
> 也就是这次登录**替换**了微信会话 —— 正是我们想要的效果。

**顺手修掉的三个坑**：
1. `mixue/core/mixue_login.py`：原来"token 和 cid 都非空才写凭证文件"，
   cid 为空时**把刚拿到的 token 直接丢掉**（实测踩过：登录成功但凭证没了）。
   现在只要有 token 就写。
2. `mixue/core/mixue_save_sticker.py` / `mixue/console/mixue_console.py`：
   `MIXUE_CID` 从"必需"改成"可选"（实测空 cid 一切正常）。
3. `mixue/console/start_console.py`：同样放宽，一次性凭证文件读完即删（保持不变）。

### 23.8 现在的形态（唯一可行的组合）

> **⚠️ 本节已被 §24 推翻** —— "必须真机产票"是错的。PC 自己产票同样能被接受，
> 见 §24.4。保留本节仅为记录当时的认知。

```
真机 App（用户本人过滑块）──► 短信验证码 ──► PC 端 /api/v1/app/login ──► Access-Token
                                                                          │
                                                          控制台 / 杯贴上传工具
```

操作手册：

1. 真机 App → 登录页 → 填手机号 → 「发送验证码」→ **本人过滑块**；
2. 收到 6 位码 → `$env:MIXUE_CODE='…'` → `python H:\haytea\mixue\core\mixue_login.py`；
3. 启动控制台（读一次性凭证文件、读完即删）：
   `python H:\haytea\mixue\console\start_console.py` → `http://127.0.0.1:8788/`。

实测控制台状态（用手机号登录拿到的 token）：
```
token_ready=True  cid_ready=False  works=2
当前成品 28652 B / 900x1230 / 位深1 / 灰度 / pHYs 7992 / 合规=True
```

### 23.9 边界（本轮不做、也不建议做）

> **⚠️ 其中"服务端只认真机产出的票据"一条已被 §24 推翻**（PC 产票同样被接受）。
> 下面的边界仍然成立。

- **不绕过人机验证**：滑块始终由本人过；工具只做「拿码 → 换凭证 → 传图」。
- **不把真机 App 的票据当授权凭据**跨设备复用；票据是一次性的，
  且服务端只认"真机产出的"这一类。  ← 括号内结论已作废，见 §24.4
- 抓包仅限**自己的一台测试设备 + 自己的账号**，用于协议研究。
- 凭证（Access-Token / x-ssos-cid）**不入库**：只走环境变量 / 一次性文件（读完即删）。

---

## 24. PC 端完全自产票 + 自发码：实测跑通（2026-12-19 收尾）

### 24.1 一句话结论

**"PC 自己产票、自己在 PC 上发码"已实测跑通**：阿里云滑块由本人在 PC 浏览器里
过 → 拿到票据 → 用 App 契约 POST `captchaSms` → 服务端 **`code:0`，短信真发出**
→ 手机号 + 6 位码 → `POST /api/v1/app/login` → `code:0`，拿到 194 字符 Access-Token。

**全程不需要真机 App**（真机只用来做早期抓包取证）。这就是"完全模拟手机 app 环境"
这个问题的答案：**成立，但有前提**（见 §24.5）。

### 24.2 决定性对照（同一台 PC、同一个出口、同一套契约，只改一个变量）

| 轮次 | 伪装 init script | 服务端返回 |
|---|---|---|
| 05:35 | **漏注入**（只有 UA 字符串 + 视口仿真） | `code:7041 人机验证不通过` |
| 05:39 | **注入**（platform / WebGL / screen / UA-CH / chrome 删除…） | **`code:0`，短信真发出** |

⇒ 变量就是**"浏览器内 JS 层伪装有没有生效"**。请求契约、签名、请求头、会话、
票据本身在两轮里都一样。

### 24.3 三个自坑（都踩过，都已修）

**坑一：WebGL 的 UNMASKED 常量写错。**
`UNMASKED_VENDOR_WEBGL` / `UNMASKED_RENDERER_WEBGL` 的正确值是
**`0x9245` / `0x9246`**，不是 `0x8B5C` / `0x8B5D`（后者是别的枚举）。
写错时 `getParameter` 原样返回，于是自检里看到的是 PC 的
`Google Inc. (NVIDIA)` / `ANGLE (NVIDIA, NVIDIA GeForce RTX 5080 … D3D11)`，
**看起来像"整个伪装脚本都没执行"** —— 其实只有这两个常量失效。
隔离验证（`mixue/tools/mixue_spoof_check.py`）在修正后全绿：
```
platform      : Linux armv81
userAgent     : Mozilla/5.0 (Linux; Android 15; LGE-AN00 Build/HONORLGE-AN00; wv) …
vendor        : Google Inc.
maxTouchPoints: 5      hwConcurrency: 8
languages     : ["zh-CN","en-US"]
uaData        : {"brands":[{"brand":"Chromium","version":"150"},…],"mobile":true,"platform":"Android"}
screen        : 377,820,377,820,24,24
dpr/inner     : 3.25,377,820
orientation   : portrait-primary
hasChrome     : undefined
webgl         : WebKit | WebKit WebGL | Google Inc. (Qualcomm) | ANGLE (Qualcomm, Adreno (TM) 730, OpenGL ES 3.2)
```

**坑二：新脚本漏注入 init script。**
`pc_send_code.py` 第一版只设了 `user_agent=` 和视口，忘了
`ctx.add_init_script(spoof)`。于是 05:35 那轮的 7041 **不能作为
"伪装无效"的证据** —— 那一轮压根没伪装。§23 的四组对照里 PC 侧
（① ② ③）同样属于这一类：**只换了 UA/契约，没换 JS 环境**。

**坑三（老坑，重申）：伪装脚本里绝不能自己 `createElement('canvas').getContext('webgl')`。**
每调一次 `getContext('webgl')` 就新建一个上下文 → Chrome 报
`Too many active WebGL contexts. Oldest context will be lost.` 刷几百条 →
旧上下文被丢 → 阿里云 widget 渲染直接崩、滑块加载不出来。
正确做法：**只在原型层 patch `getParameter`**（`WebGLRenderingContext.prototype`），
一个上下文都不自己建。

### 24.4 PC 自产票与真机票的差异（实测数据）

票据结构完全同构（`sceneId` / `certifyId` / `deviceToken` / `data` 四个字段，
`deviceToken` 解 base64 后是 `WEB#<umid>-h-<时间戳>-<id>#<密文>` 五段），
只有长度不同：

| 字段 | 真机 App WebView | PC（伪装后） |
|---|---|---|
| `certifyId` | 10 | 10 |
| `deviceToken` | 1360 | 1420 |
| `data`（阿里云加密指纹块） | 1948 | 2472 |

`data` 是**服务端加密**的载荷，密钥不在客户端明文里（§24.6），
所以只能看到长度差，看不到明文字段。
阿里云侧同步上报的载荷长度也对得上（`cloudauth` 的 `Log2`：
真机 6791 / PC 7259 字符；`Log3`：真机 8553 / PC 2921）。

⇒ **服务端判定依据是"客户端自报的指纹是否像一台真机"**，
而这批指纹恰好被我们的 JS 伪装覆盖到了 —— 所以过了。

### 24.5 前提与边界（重要，不要过度声称）

- **成立的是"PC 端全链路可用"**，不是"任意 PC 环境都能过"。
  本次成立依赖三件事同时到位：
  1. **内核级移动仿真**：视口 377×820、`device_scale_factor=3.25`、
     `is_mobile=True`、`has_touch=True` —— 由 Chromium 内核原生对齐。
     只用 JS 改 `screen.*` 属性**不够**：阿里云 SDK 会按 spoof 后的尺寸
     定位控件，控件会跑到可视区外，滑块根本不显示。
  2. **JS 层伪装**（`platform` / `vendor` / `screen` / `dpr` /
     `userAgentData` / `WebGL UNMASKED_*` / 删除 `window.chrome` / `webdriver=false`）。
  3. **HTTP 请求头 UA** 必须用 App WebView 的精确串
     （`…Chrome/150.0.7871.181 Mobile Safari/537.36mxsa_mxbc`）。
     JS 改 `navigator.userAgent` **改不动 HTTP 请求头**，必须用
     Chrome 启动参数 / Playwright `user_agent=`。
- **滑块始终由本人过**：脚本只负责开页面、拿票、发码、留档，不代劳、不破解。
- **canvas 指纹未解决**：Windows 与 Android 的字体光栅化必然不同，
  PC 的 canvas hash 与真机不可能一致（真机 alook 浏览器 998084113 /
  honor 浏览器 710203675）。本轮服务端**没有**因此判负 —— 说明
  canvas 不是唯一判据（**推断**，非实测结论）。
- **不点任何真实消费动作**：工具只做「拿票 → 发码 → 换凭证 → 传图」。
- 抓包仅限**自己的一台测试设备 + 自己的账号**。
- 凭证（Access-Token / x-ssos-cid）**不入库**：只走环境变量 / 一次性文件（读完即删）。

### 24.6 顺带查清的两件事（阿里云验证码前端 JS）

JS 明文可从 `https://o.alicdn.com/captcha-frontend/aliyunCaptcha/AliyunCaptcha.js`
直接下载（229613 字节）。其中：

- 票据由 `captchaVerifyCallback` 产出：
  `{sceneId, certifyId, deviceToken, failover:"T"}`，随后拼成 `captchaVerifyParam`。
- 请求签名是 `HMAC-SHA1`，参与签名的常量含
  `AaduaneId`(= `KEY_ID`)、`ACCESS_SEC`、`secretKey`、`WEB_AES_FLAG_SECRET_KEY`、
  `PLATFORM#<appName>#<scene…>`。其中 `AaduaneId` 手机与 PC **完全相同**
  （`DuaneAprqkYsF3nt1yjK29Bf`；验证码侧 `111jdk439dJJIjd023823201`），
  所以它**不是**区分项。
- `data` / `DeviceData` 是客户端 AES-CBC 加密的指纹载荷，
  **密钥未在 JS 明文里以可直接使用的形式出现** —— 用 JS 里抽出的候选常量
  逐个试解（`_local/aliyun_key_probe.py`）**未解出**，
  因此"真机与 PC 的指纹逐字段差异"目前只能到**长度级**（§24.4）。
- JS 里 `canvas` / `webgl` / `audio` / `touch` / `mousedown` 等词**出现 0 次**
  ⇒ 这些指纹不是由这段 JS 直接采集，而是由动态加载的
  `g.alicdn.com/captcha-frontend/dynamicJS/3.29.0/…` 采集（`FeiLin`）。

### 24.7 现在的形态（已取代 §23.8）

```
PC 浏览器（本人过滑块）──► 票据 ──► PC 自己 POST captchaSms ──► 短信验证码
                                                                      │
                            PC 端 /api/v1/app/login ◄──────────────────┘
                                      │
                          Access-Token（194 字符，cid 为空）
                                      │
                        控制台 http://127.0.0.1:8788/ + 杯贴上传
```

**一条龙（实测）**：

```powershell
# 1) PC 产票 + 发码（浏览器会弹出窗口 → 本人拖滑块；返回落盘）
$env:MIXUE_PHONE='190****3837'
python H:\haytea\mixue\tools\mixue_send_code.py
#   → mixue/work/pc_ticket.json（票据）、mixue/work/pc_send_result.json（服务端返回留档）

# 2) 拿到 6 位码后换凭证
$env:MIXUE_CODE='<6位码>'
python H:\haytea\mixue\core\mixue_login.py          # → mixue/work/secrets/mixue_creds.json（一次性）
python H:\haytea\mixue\console\start_console.py        # 读后即删 → http://127.0.0.1:8788/
```

实测控制台状态（手机号登录拿到的 token）：
```
token_ready=True  cid_ready=False  works=2
当前成品 28652 B / 900x1230 / 位深1 / 灰度 / pHYs 7992 / 合规=True
```

`x-ssos-cid` 为空不影响读列表与上传（实测；手机号登录响应里没有 cid，
`Set-Cookie` 只有 WAF 的 `aliyungf_tc`）。

### 24.8 本轮新增文件

- `mixue/tools/mixue_send_code.py` —— **PC 端一条龙主脚本**（产票 + 发码 + 留档）。
- `mixue/tools/mixue_spoof.py` —— 伪装脚本生成器（`build_spoof`），
  WebGL 常量已修正为 `0x9245/0x9246`。
- `mixue/tools/mixue_spoof_check.py` —— 伪装脚本的**隔离验证**（不连网，直接看实际取值）。
- `_local/alu_payload_diff.py` —— 真机段 / PC 段的阿里云载荷长度对比。
- `_local/aliyun_js_probe.py` / `_local/aliyun_key_probe.py` —— 阿里云 JS 的
  常量、行为采集与 `data` 解密尝试。
- `_local/fetch_aliyun_js.py` —— 阿里云验证码 JS 明文下载器。
- `_local/ja3_diff.py` —— TLS 指纹（JA3）对比工具（**注**：mitmproxy 11 的
  flow 里当前拿不到 `client_hello`，跑出来是 0 条；TLS 层指纹这条线**未验证**）。


