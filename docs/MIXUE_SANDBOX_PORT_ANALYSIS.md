# 蜜雪冰城小程序「PC 沙盒线」移植可行性分析

分析日期：2026-12-18
分析对象：`sticker_forge` 路线 A（沙盒替换线）能否搬到蜜雪冰城小程序
蜜雪小程序 appid：`wx7696c66d2245d107`（PC 微信图标 = 雪王，已核对）
蜜雪沙盒：`%APPDATA%\Tencent\xwechat\radium\users\0f4302757bb2b1f37feaee1b97f2d90a\applet\local\wx7696c66d2245d107`

> 证据分级：本报告把**实测观察**（本机文件/日志/图标）与**仓库既有记录**（README、研究脚本注释）
> 和**推断**分开标注。蜜雪代码包加密，无法做源码级验证，因此蜜雪侧结论一律止于"观察"层。

---

## 一、结论

**结论：沙盒线（换小程序沙盒文件）在蜜雪杯贴上没有落点；但目标本身可走改包/协议线达成。**

- ✅ **观察**：蜜雪小程序的 PC 沙盒**已建好**，目录结构与喜茶**同构**
  （`temp\` / `usr\` / `store\` / `mmkvadapterstorage\`）。沙盒线赖以工作的物理前提成立。
- ✅ **观察**：蜜雪小程序**有杯贴页面** `pages/activity/cup-sticker/index`（来自它自己的运行日志）。
- ✅ **代码 + 抓包**：该页是 **H5（web-view）**，画布在 web 容器里，图片直传 OSS 预签名 URL，
  只把 URL 交给服务端；**图片从不落进小程序沙盒**，草稿也存在 H5 的 localStorage。
- ⇒ 沙盒线的四个必要条件里，"图像落成沙盒文件"这一条**不满足** → **路线 A 在杯贴上用不了**。

用户已确认：蜜雪杯贴页**只能选模板 + 输文字**（没有手绘、没有相册上传）。
这本身不致命——沙盒线要的从来不是"应用支持上传图片"，而是"把应用自己合成好的那张文件换掉"；
喜茶的 DIY 也有"输入文字"分支，合成的结果同样是客户端 canvas 导出的一张图（仓库记录）。
**但对蜜雪来说，合成发生在 H5 而不是小程序里，所以那张文件不在沙盒里，替换无从下手。**

**2026-12-18 19:30–19:45 定性（抓包 + H5 前端包）：**
杯贴编辑器**不是小程序原生页，也不是服务端渲染**，而是一个 **H5（web-view）**：
`https://mxsa-h5.mxbc.net/#/cup-sticker?accessToken=…&platform=weixin&cid=…&needToken=2&uid=…&openid=…&source=checkout&category=custom&sessionId=…&shopId=…&orderType=1`
（标题「雪王贴贴」，另有路由 `/cup-sticker/create`「创作我的杯贴」）。

**代码级确证的保存链路**（`mxsa-h5.mxbc.net/js/common-cf46247f.js`）：

```
H5 canvas 合成 → 900×1230 PNG（黑白打印，有安全区；scale:3 超采样后按规格输出）
  → GET /v1/file/getSignedUrl?fileName=cup-sticker-preview.png&scene=2
  → PUT <预签名地址>  body = PNG 原始字节（xr.put(url, blob, {headers:{"Content-Type":""}})）
  → POST /v1/cupsticker/work/save  {"imageUrl": "…"}
```

**本地草稿**（用户说的"返回自动保存到本地缓存"）写在 **H5 的 localStorage**
（key `cup-sticker:draft:v1:…`，保存成功后删除），不在小程序沙盒 —— 这就解释了沙盒里为什么没有图。

所以：

- **沙盒线（换小程序沙盒文件）在蜜雪杯贴上没有落点**：图片从不在小程序沙盒里，
  观测窗口内也没有任何可替换的文件（**不能排除存在时间极短的瞬时文件**——探针 0.3s 轮询）；
- "把自定义图放上杯贴"另有两条更直接的路：**改包**（把第 4 步 PUT 的 PNG 换掉）
  与 **协议线**（签名算法已还原并用 7 个真实样本验证通过）——详见 `MIXUE_CUPSTICKER_API.md`；
- 上一版写的"图片以 base64/dataURL 提交""服务端渲染"**均已撤回**：前者来自分享/埋点代码，
  后者被前端包证伪。

**尚未验证的**（不要当成结论）：服务端是否接受替换后的图（域名白名单？尺寸？黑白化？内容审核？）；
`work/save` 提交的 `imageUrl` 是否被校验；门店打印用的是不是上传的那张原图。

> 行业参照（公开报道，非本机取证）：喜茶 DIY 喜贴支持"选模板 + 上传手绘 + 编辑文字"，
> 提交后 1–3 天生成；奈雪定制杯贴为"五款固定模板、暂不支持自定义"。
> 蜜雪是"模板 + 文字"，其合成发生在 **H5 客户端**（canvas），与服务端渲染无关。

---

## 二、已核实的事实

### 2.1 蜜雪侧（本机实测）

| # | 事实 | 取证方式 |
|---|---|---|
| 1 | appid = `wx7696c66d2245d107` | `applet\icon\wx7696c66d2245d107_*.png` = 雪王图标，肉眼比对 |
| 2 | 沙盒目录存在且与喜茶同构 | `applet\local\wx7696c66d2245d107\{temp,usr,store,mmkvadapterstorage}` |
| 3 | 有杯贴页 `pages/activity/cup-sticker/index` | `usr\miniprogramLog\log1`：`page pages/activity/cup-sticker/index onLoad/onShow/onReady/onResize/onRouteDone` |
| 4 | 本次会话访问过的页面 | `pages/menu/index`、`pages/goods/index`、`pages/order_detail/cart/index`、`pages/activity/cup-sticker/index` |
| 5 | 沙盒**目前没有导出图片** | `temp\` 0 个文件；`store\images` 仅 2 个 140×140 图标 |
| 6 | 会话内**无** canvas/upload/choose 类 API | 日志 API 清单：`wx.request`×70、`wx.getStorageSync`×160、`wx.navigateTo`×3 等 |
| 7 | 代码包已下载但**加密** | `packages\wx7696c66d2245d107\332\`：`__APP__`(3.9MB) + `_pages_activity_.wxapkg`(826KB) 等；文件头 `V1MMWX` |
| 8 | 小程序**当前在运行** | 19:13:37 日志新增 `pages/activity/cup-sticker/index onResize` |
| 9 | **杯贴页的形态：只能选模板 + 输文字**（无手绘、无相册上传） | **用户现场观察**（2026-12-18）——这是本报告唯一的非本机取证 |
| 10 | 日志里两次出现 `wx.request` → `wx.getStorageSync` → `wx.setStorageSync`（19:16:02、19:26:02，**正好相隔 10 分钟，可能是定时刷新而非两次创作——未确证**） | 日志实测 |
| 11 | **在观测窗口内，沙盒里没有出现过任何图片文件**（小程序启动后除日志外无写入） | 19:04:30 之后 `temp\`/`usr\`/`store` 只有 140×140 图标；新建文件 0 个。**注意**：探针 0.3s 轮询，**无法排除存在时间极短的瞬时文件** |
| 12 | **全程无文件类 API**：无 `uploadFile`/`saveFile`/`getFileSystemManager`/`getImageInfo` | 日志 API 清单（736 行全量） |
| 13 | 杯贴页是 **H5（web-view）**，URL `https://mxsa-h5.mxbc.net/#/cup-sticker?accessToken=…&cid=…&openid=…&sessionId=…&shopId=…` | **Reqable 抓包实测**（WeChatAppEx 发出的请求 `Origin/Referer = mxsa-h5.mxbc.net`） |
| 14 | 业务接口在 `mxsa.mxbc.net/api/v1/cupsticker/*`，统一头 `x-ssos-cid` + `Access-Token`(JWT)，参数带 `sign`/`s=2`/`stamp` | 抓包 + 前端包实测 |
| 15 | **签名算法已还原**：序列化器 `Zh()` 按**键名字典序**排序、值不 URL 编码、falsy 跳过但保留 0；`sign = md5(查询串 + "c274bac6493544b89d9c4f9d8d542b84")` | 前端包 `index-8f26ede8.js`(序列化器) + `index-7891ceed.js`(拼盐) + `not-valid-modal-bg`(crypto-js md5)；`mixue\core\mixue_sign.py` 用 7 个真实样本自检通过 |
| 16 | 素材三类：`materialType=1` 主模板（JPG，文件名标注 900x1230）、`=2` 贴纸(PNG)、`=3` 文案 | 抓包实测（`material/list` 响应体） |
| 17 | 保存链路：canvas 合成 **900×1230 PNG** → `GET /v1/file/getSignedUrl(scene=2)` → **PUT（body = PNG 原始字节）** → `POST /v1/cupsticker/work/save {"imageUrl"}` | 前端包 `common-cf46247f.js`：`xr.put(url, blob, {headers:{"Content-Type":""}})` |
| 18 | 本地草稿写 **H5 的 localStorage**（key `cup-sticker:draft:v1:…`），保存成功后清理；sessionStorage 只用于取 userId/uid/openid 兜底 | 前端包 `index-4dc42781.js`：`Qt(window.localStorage, …)` / `vt(window.localStorage, …)` |

> 抓包里的 `Access-Token` / `x-ssos-cid` 是**用户会话凭证**：分析过程中曾出现在临时脚本里，
> 这些脚本已从工作区删除（移入回收站）；仓库内文件不含凭证，脚本改用环境变量取值。

### 2.2 喜茶侧（对照；注意区分实测与仓库记录）

| # | 事实 | 来源 |
|---|---|---|
| 9 | 喜茶沙盒 `temp\` 现存 12 张 PNG，**全部 596×832 RGBA** | **实测**。与本工具输出尺寸一致，**很可能已是替换产物**；仓库文档记录的页面原生导出尺寸是 658×918 |
| 10 | 喜茶运行日志里出现过 `wx.uploadFile` / `wx.getFileSystemManager` / `wx.saveFile` / `wx.getImageInfo` / `wx.downloadFile` | **实测**（喜茶日志 1MB） |
| 11 | `canvasToTempFilePath` / `chooseMedia` / `readFile` / `writeFile` | **不是**喜茶运行日志里的调用。它们出现在①微信框架编译缓存 `codecache\<pid>\*AppContext.js` / `*ServiceMainContext.js` 里（框架 API 清单），②仓库 README 与 `heytea/research/auto_swap.py` 注释描述的流程 |
| 12 | 喜茶 DIY 流程：导出 → readFile 算 SHA256 → 云函数签名 → uploadFile | **仓库既有记录**（README、`sandbox.py` 文档字符串），非本次实测 |

> 第 11/12 条要特别注意：**框架里有 ≠ 喜茶调了**。喜茶这条链的具体细节目前只有仓库记录支撑，
> 本次没有重新验证。

### 2.3 未能完成的取证

- **蜜雪小程序包解密失败**：`V1MMWX` 头，试了 5 组密钥派生 × 6 组 IV × 17 个偏移，
  没有一组能解析出合法的 wxapkg 文件名表（校验标准是能解析出文件数与文件名，不是"搜到一个 0xBE"）。
  故**无法静态读蜜雪页面代码**。
- **页面界面没能看到**：本机截图显示微信窗口不在前台，无 GUI 操作工具可用，
  杯贴页**到底提供哪些操作**（手绘？模板选择？相册上传？文字输入？）目前未知。

---

## 三、沙盒线到底依赖什么

路线 A 成立，需要目标小程序同时满足四个条件：

| 条件 | 含义 | 喜茶 | 蜜雪（已定性） |
|---|---|---|---|
| **A** | 用户图像能落成沙盒里的**文件** | 仓库记录：canvas 导出写 `temp\` | ❌ **不满足**：合成在 H5 的 canvas，图直传 OSS，**不进小程序沙盒** |
| **B** | 落盘发生在**上传之前** | 仓库记录：画一笔 → 导出 → 提交 | —（A 不满足，后续条件无意义） |
| **C** | 上传读的是**这个文件路径**，不是内存对象或已上传 URL | 仓库记录：readFile → SHA256 → 云函数签名 → uploadFile | — |
| **D** | 服务端接受替换后的字节（尺寸/格式/内容） | README 标注"已验证成功" | **未验证**（改包/协议线的成败取决于它） |

关键机制（**注意适用边界**）：
喜茶的上传签名由微信云函数在**读取文件之后**现算，所以换掉文件后签名依然对应新内容。
这只能保证**签名自洽**，**不等于**服务端会接受 —— 尺寸、格式、内容校验仍可能被拒。

> 对蜜雪而言，这套判据的落点不在"沙盒文件"而在**网络层**：
> 上传那一步是 `PUT <预签名地址>` 且 **body 就是 PNG 字节**，
> 所以"换内容"这件事在改包层是成立的；剩下的未知只有服务端收不收。

---

## 四、如果要走沙盒线，这些是必改的点（逐条，带行号）

> 前提：杯贴这条路已经判定不走沙盒线。本节留着，是因为**蜜雪小程序里可能还有别的功能**
> 会把用户图像落成文件再上传（头像、评价晒单、活动投稿…），那时这套改造就要用上；
> 另外将来若蜜雪把杯贴改成小程序原生页，也同样适用。

`sticker_forge` 现在是**喜茶专用**的，参数写死在多处：

### 1. appid 硬编码 + 找错沙盒会静默兜底（最危险）
- `sticker_forge/core.py:57-75` `find_sandboxes()`：只收**目录名以 `wx` 开头且长度 ≥18**、且含 `temp\` 或 `usr\` 的目录
- `sticker_forge/core.py:79-85` `find_sandbox()`：**匹配不到喜茶 appid 时返回 `cands[0]`**
  → 蜜雪没开时会静默盯上**另一个 wx 开头的微信小程序沙盒**（本机就有 12 个），全程无报错
- 同样写死的还有 `sandbox.py:25`、`gui.py:25-27 / 271-285`、`cli.py:44 / 172-178`、
  `web.py:30 / 45 / 275 / 281`

→ appid 必须参数化；**找不到目标 appid 时必须报错退出**，不能兜底到别人家小程序上。

### 2. 画布尺寸 / 比例硬编码
- `core.py:35-41` `CANVAS_W, CANVAS_H = 596, 832`、`CANVAS_RATIO`、`UPLOAD_W/H`
- `core.py:158`、`core.py:325` 识别判据 `w>=400 and h>=400 and abs(w/h - RATIO) < 0.06`
- `core.py:129` `detect_canvas_size` 兜底值也是 (596, 832)
- `gui.py:67 / 139`、`cli.py:58 / 110` 输出尺寸恒为 596×832

→ 蜜雪的**导出尺寸**与**上传声明尺寸**是两个不同的值（喜茶据仓库记录为 658×918 导出 / 596×832 声明），
两者都要实测：导出尺寸看沙盒文件，声明尺寸看上传请求的 formData。
替换文件与声明尺寸不一致时，服务端可能拉伸或拒绝 —— 这一点目前**只是推测，没有实测**。

### 3. 持久化状态不按 appid 分区
- `core.py:97` `STATE_JSON = ROOT/forge_state.json`；`core.py:116-162` `detect_canvas_size` 优先读它；
  `core.py:165-167` `remember_canvas_size` 写它
→ 喜茶记下的尺寸会污染蜜雪，需按 appid 分区。

### 4. 文件发现只扫顶层、只认 .png
- `core.py:305-317` `Replacer._snap()` 用 `os.listdir`，不递归；扩展名只留 `.png`
→ 蜜雪若把导出写进子目录、或用 `.jpg`/`.webp`，会整个漏掉。

### 5. 只对"新路径"反应（最可能踩的坑）
- `core.py:355-377` `_run()`：`if p in self.known: continue`
→ 页面若复用同一个临时文件名（很可能），路径不变、内容变了，**替换永不触发**。
必须改成比对 `(mtime, size)` 的变化，而不只是"路径是否新增"。

### 6. 半写文件风险
- `core.py:363-372` 发现即换：可能抓到正在写的 PNG，换进去的是半张图
→ 需要"大小稳定 + 图片能正常解析"再替换（`mixue/tools/mixue_probe.py` 已按此实现并通过样例自测）。

### 7. 时序窗口
- 喜茶是"画一笔 →（人为间隔）→ 提交"，50ms 轮询够用
- 蜜雪若是 `exportToTemp` 紧接 `uploadFile`，窗口可能是毫秒级 → 需要目录通知
  （`ReadDirectoryChangesW`）或紧轮询 + 写入稳定判定

### 8. 备份目录（**核对后不是问题**）
- `core.py:296` `self.backup = os.path.join(sandbox, "_orig_backup")` —— 备份目录建在**各自沙盒内**，
  不同 appid 天然隔离，不会互相覆盖。
  真正要改的只是第 1 条（沙盒选错）—— 一旦选中正确的蜜雪沙盒，备份/恢复逻辑可以照用。

---

## 五、可能的落地形态（**判据尚未验证，不要当结论**）

| 形态 | 观察特征 | 对沙盒线的含义 |
|---|---|---|
| **① 原生画布** | 沙盒出现新图片文件 + 日志有 `wx.uploadFile` | 可能可用；仍需实测两个尺寸 |
| **② 数据直传** | 日志只有 `wx.request`，请求体里带编码后的图像数据 | 沙盒无文件可换 → 沙盒线不成立，走协议线 |
| **③ H5 / web-view** | 请求打到外部 H5 域名 | 画布在 web 容器里；但 **web-view 也可能把文件交回小程序落地再上传**，所以不能仅凭"是 H5"就判死 |
| **④ 模板/服务端出图** | 只有模板选择，没有图像处理痕迹 | 没有可替换对象 → 走协议线 |

> **实测已定性为 ③（H5 / web-view）**：抓包 + 前端包都证明杯贴页由 `mxsa-h5.mxbc.net` 提供，
> 渲染在 web 容器的 canvas 内完成，图片直传 OSS 预签名 URL，只把 URL 提交给服务端。
> 这解释了"沙盒里零文件"——不是没有画布，而是**画布不在小程序沙盒里**。
> 对沙盒线的含义：**没有可替换的文件 → 路线 A 在杯贴上不成立**；
> 但"把自定义图放上去"可走**改包**或**协议线**（见第六节与 `MIXUE_CUPSTICKER_API.md`）。

无论哪种，都需要一次**抓包**确认蜜雪创建接口
（Reqable 已装在本机）：URL、请求体字段、是否带签名。
这一步是协议线唯一的入口。

> 关于 `mxsa-oss.mxbc.net`：实测它是**模板/贴纸图的 CDN**（带 `?_cup_canvas=` 参数），
> 上传接口不在这里。

---

## 六、下一步：两条可执行路线（选一条即可，不再需要"再抓一次"）

### 已完成的部分

- ✅ 杯贴页形态：选模板 + 输文字（用户现场观察）
- ✅ 编辑器实现：**H5（web-view）**，canvas 合成 900×1230 PNG → PUT 到 OSS 预签名 URL → `work/save {imageUrl}`
- ✅ 沙盒零文件 → **沙盒线在杯贴上不成立**（已定性）
- ✅ 接口路径、鉴权头、素材结构、草稿存储位置
- ✅ **签名算法已还原并用 7 个真实样本验证通过**（`mixue\core\mixue_sign.py` 自检）

### 两条路线

| 路线 | 做法 | 成本 | 风险 |
|---|---|---|---|
| **A. 改包**（最快见效） | Reqable 对「PUT 预签名地址」那个请求做 rewrite/breakpoint，把请求体里的 PNG 换成我们的图 | 最低 | 需要服务端接受我们这张图（尺寸 900×1230、黑白打印、内容审核） |
| **B. 协议线** | 用抓到的 token/cid + 自己算的 sign 走完 5 步：config → material/list → text/check → getSignedUrl → PUT PNG → work/save | 中 | 同上；另外 token 会过期，要能续 |

两条路线都还**没有实测过服务端是否接受替换后的图**（是否校验域名、尺寸、黑白化、内容审核）。

### 本次没有做的事（只读分析）

没有执行任何改包规则、没有上传、没有下单。凭证（`Access-Token` / `x-ssos-cid`）只存在于抓包记录里，
**未写入仓库**；`mixue\core\mixue_sign.py` 只保留公开的盐常量，token/cid 走环境变量。

### 探针现状

`mixue\tools\mixue_probe.py`（只读）监控整棵沙盒目录 + 小程序 API 日志，
用于复现"沙盒零文件"这一事实；事件检测器已用真实日志格式做过自测（三连触发一次、噪声不触发）。
现在主力工具是抓包，探针作为佐证保留。

```powershell
python H:\haytea\mixue\tools\mixue_probe.py            # 实时观察(Ctrl+C 停)
python H:\haytea\mixue\tools\mixue_probe.py --once     # 只打印一次现状
```

---

## 七、备用章节：万一将来蜜雪加了"上传图片"

如果哪天蜜雪的杯贴页支持上传图片（像喜茶那样），届时要改的代码点见第四节，
其中三个是最容易踩的：**appid 参数化**（core.py:46,57-85）、**尺寸实测**
（core.py:35-41,158,325）、**同名覆盖不触发**（core.py:355-377）。

---

## 八、边界与风险

- 喜茶侧"上传后需人工审核 1–3 天"是喜茶的事实，蜜雪是否审核**未知**；蜜雪是不同主体，
  风控与审核规则要单独评估。
- 签名自洽 ≠ 服务端接受。尺寸、格式、内容校验都可能让替换失败。
- 自动化第三方平台接口通常违反其服务条款，请自行评估风险，不要用于商业或批量操作。
- 蜜雪侧未做代码级验证（包加密）。所有关于蜜雪页面行为的判断都来自运行日志与沙盒实况，
  属于强观察但非源码级证据。

---

## 附录 A：`mixue/tools/mixue_probe.py`（只读探针）

用途：在你操作小程序时，自动记录蜜雪沙盒的文件变化与小程序 API 调用。

- 只读，不改沙盒任何文件
- 日志按整行边界消费：半行日志不会被误报；能处理日志被截断与目录里新增文件，
  但**同名同长度的整体替换**无法与追加区分（属已知限制）
- 文件变化分 `NEW`（新出现）/ `CHANGED`（同路径被改写）两类，判据是 **大小或 mtime 变化**
- 只有当文件大小稳定 ≥0.8s 且图片能正常解析时才报告，避免抓到写了一半的文件
- 已用固定样例自测通过：半行日志延迟到换行才报、半截 PNG 不报、完整后报 NEW 且尺寸正确、
  同名改写报 CHANGED、**同尺寸（字节数完全相同、仅 mtime 变）改写也能报出**、计数器正确

```
python mixue\tools\mixue_probe.py                # 实时观察(Ctrl+C 停)
python mixue\tools\mixue_probe.py --once         # 只打印一次现状
python mixue\tools\mixue_probe.py --seconds 600  # 观察 10 分钟
```

## 附录 B：路径速查

```
蜜雪沙盒   %APPDATA%\Tencent\xwechat\radium\users\0f4302757bb2b1f37feaee1b97f2d90a\applet\local\wx7696c66d2245d107
蜜雪日志   <沙盒>\usr\miniprogramLog\log1
蜜雪代码包 %APPDATA%\Tencent\xwechat\radium\users\0f4302757bb2b1f37feaee1b97f2d90a\applet\packages\wx7696c66d2245d107\332\
喜茶沙盒   ...\applet\local\wx696a42df4f2456d3        （对照：temp\ 里 12 张 596×832）
```
