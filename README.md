# 蜜雪冰城 · 杯贴 DIY

> **⛔ 严禁商用与免责声明**：本项目全部源代码与编译产物**仅供个人学习与技术研究使用，严禁任何形式的商业用途**（包括但不限于收费代做/代传、打包转售、引流变现、作为商业服务组件或批量滥用）。本项目与蜜雪冰城官方无任何关联，使用风险及上传内容版权均由使用者自负。使用前请先阅读完整 [开发者免责声明（DISCLAIMER.md）](./DISCLAIMER.md) 与 [许可协议（LICENSE）](./LICENSE)。

把任意图片做成蜜雪冰城「DIY 杯贴」（900×1230 / 1-bit 灰度 / 203 DPI），并上传到你自己的账号。

**PC 全链路自足**：登录（手机号 + 短信验证码）、出图、上传，全在这台电脑上完成，
不需要真机 App、不需要微信小程序会话。

> ⚠️ **人机验证（滑块）必须你本人过**。工具只负责「开页面 → 拿票 → 发码 → 换凭证 → 传图」，
> 不破解、不自动拖动滑块、不代过验证。

---

## 快速开始（Go 单文件版，推荐）

项目已提供完整的 Go 重写版（内嵌纯白极简 WebUI，无需 Python/Playwright 依赖）：

```powershell
# 编译单文件可执行程序
go build -o mixue.exe ./cmd/mixue

# 启动本地 Web 控制台（默认 http://127.0.0.1:8788/）
.\mixue.exe
```

### 支持的图片转换方案
- **Atkinson 艺术抖动**（`atkinson_hd`，推荐）：蛇形误差扩散 + 色阶拉伸 + 轮廓锐化，高光纯净不脏底，适合插画与人像照片
- **智能线稿**（`sketch`）：基于积分图的 Sauvola 自适应局部阈值 + Sobel 边缘增强，消除暗部黑块，热敏打印最清晰
- **黑白二值**（`threshold`）：经典全局阈值 + 大津法自动阈值
- **黑白点阵**（`dots`）：复古印刷半调网点（圆形 / 菱形 / 十字 / 网格）

### Go 命令行用法
```powershell
.\mixue.exe convert .\图.png --preset atkinson_hd    # 转图（Atkinson 艺术抖动）
.\mixue.exe convert .\图.png --preset sketch         # 转图（智能线稿）
.\mixue.exe send-code --phone 13800138000            # 弹浏览器过滑块并发送短信码
.\mixue.exe login --phone 13800138000 --code 123456 --save --verify
.\mixue.exe upload                                   # 5 层 SHA-256 校验上传
.\mixue.exe works                                    # 查看/删除账号作品
```

---

## 0. Python 原版环境准备（可选）

| 依赖 | 用途 | 检查 |
|---|---|---|
| Python 3.10+ | 全部脚本 | `python --version` |
| `Pillow` | 出图（PNG 编码/解码） | `pip install -r mixue\requirements.txt` |
| `numpy` | 抖动算法（灰阶 → 1bit） | 同上 |
| `playwright` | 打开官方校验页过滑块 | `pip install playwright` |
| Chrome 或 Edge | 校验页要真浏览器 | 默认路径，缺了会报错 |

```powershell
cd H:\haytea
pip install -r mixue\requirements.txt
```

---

## 1. 目录结构

```
mixue/
├── README.md             操作手册
├── requirements.txt      这条线的依赖（自包含）
├── core/     可复用模块（签名 / 登录 / 验证码 / 出图 / 上传）
│   ├── _paths.py            路径单一真相源（别在别处写死绝对路径）
│   ├── mixue_sign.py        H5/小程序家族签名：md5(字典序拼串 + 盐)
│   ├── mixue_login.py       手机号 + 短信码 → Access-Token
│   ├── mixue_captcha.py     官方校验页 / 票据 / 发码契约
│   ├── mixue_rsa.py         App 家族签名（服务端不校验，见下）
│   ├── mixue_make_sticker.py  图片 → 严格合规的 1bit PNG
│   ├── mixue_save_sticker.py   上传 + 合规自检
│   ├── device_profile.json  真机指纹档案（伪装用）
│   ├── app_contract.json    App 家族契约模板
│   └── app_webview_ua.txt   App WebView 的精确 UA
├── console/  本地 Web 控制台（出图 + 上传 + 登录）
│   ├── mixue_console.py
│   ├── mixue_console.html
│   └── start_console.py     启动器
├── tools/    命令行工具
│   ├── mixue_send_code.py     PC 产票 + 发码（主脚本）
│   ├── mixue_spoof.py         浏览器指纹伪装脚本生成器
│   ├── mixue_spoof_check.py   伪装的隔离验证（不连网）
│   └── mixue_delete_work.py   列出 / 删除你账号上的作品（只删点名的 id）
├── docs/     协议文档（逆向结论全在这里）
│   └── MIXUE_CUPSTICKER_API.md
└── work/     运行时产物（凭证 / profile / 截图），已 gitignore
```

---

## 2. 启动控制台

```powershell
cd H:\haytea
python mixue\console\start_console.py
```

打开 **http://127.0.0.1:8788/** ：

```
┌──────────────┬─────────────────────────────┐
│  登录（手机号 + 短信验证码）                    │
│    手机号 [____________]                       │
│    [发送验证码]  → 弹出浏览器，请本人拖滑块      │
│    验证码 [______]  [登录]                     │
├──────────────┼─────────────────────────────┤
│  出图：上传图片 → 选预设 → 生成                 │
├──────────────┼─────────────────────────────┤
│  上传：把生成的图挂到你的账号                   │
└──────────────┴─────────────────────────────┘
```

首次使用没有凭证是正常的 —— 直接用上面的登录卡片。

---

## 3. 登录（WebUI 里点两下）

### 3.1 点「发送验证码」

控制台会在后台跑 `tools/mixue_send_code.py`：

1. 弹出浏览器窗口，打开官方校验页 `https://mxsa-h5.mxbc.net/#/captcha?id=1ok2es7s`；
2. **你在弹出的窗口里手动拖动滑块**（这一步只能你本人做）；
3. 通过后脚本自动拿到票据，用 App 契约 POST `captchaSms` → 服务端 `code:0` → 短信发出；
4. 页面上的「发送验证码」按钮旁会变成 **「短信已发出」**。

> 页面弹出来后如果没反应，多半是滑块没通过 —— 重新点一次「发送验证码」。

### 3.2 填 6 位码 → 点「登录」

控制台调 `POST /api/v1/app/login`，拿到 Access-Token。

**凭证只存在控制台进程内存里**，不写盘、不进日志、不入库。控制台重启即失效，重新登录一次即可。

---

## 4. 出图

WebUI 里上传图片 → 选预设 → 生成。也可以命令行：

```powershell
python mixue\core\mixue_make_sticker.py --convert '图.png' --preset atkinson240
```

> 图放哪都行（WebUI 会拷到 `mixue\work\inbox\`）。
> **成品图不在版本库里**（`work/` 已 gitignore）：第一次出图会生成
> `mixue\work\mixue_sticker_strict.png`，它就是后面「上传」的默认输入。

产物必须满足蜜雪的硬约束（脚本会自动处理并自检）：

| 项 | 值 |
|---|---|
| 尺寸 | 900 × 1230 |
| 格式 | PNG，**位深 1**，纯灰度（无 tRNS） |
| 分辨率 | pHYs 7992/7992（203 DPI） |

预设（`--preset`）：
`atkinson240`（默认，实测最像）、`atkinson_raw`、`bayer8`、`fs240`、`threshold`、`threshold150`。

自检：

```powershell
python mixue\core\mixue_make_sticker.py --selftest
python mixue\core\mixue_save_sticker.py --selftest
```

---

## 5. 上传

WebUI 里点「上传」。命令行：

```powershell
$env:MIXUE_TOKEN='<你的 Access-Token>'      # 只在需要脚本化时手动给
$env:MIXUE_CID=''                          # 实测为空也能正常上传
python mixue\core\mixue_save_sticker.py
```

不想手动给 token 也行：**不给环境变量时，脚本会自动读一次性凭证文件**
（`mixue\work\secrets\mixue_creds.json`，读完即删）。

或在出图时一步到位：

```powershell
python mixue\core\mixue_make_sticker.py --convert '图.png' --preset atkinson240 --upload
```

上传成功后控制台的作品列表（`work/list`）会多一条。

想删掉某条作品（只删你点名的 id）：

```powershell
python mixue\tools\mixue_delete_work.py --list                 # 只看有哪些
python mixue\tools\mixue_delete_work.py <作品id>               # 删指定 id
```

---

## 6. 命令行全程（不用 WebUI）

```powershell
# 6.1 发码（弹浏览器，你本人拖滑块）
$env:MIXUE_PHONE='13800138000'
python mixue\tools\mixue_send_code.py

# 6.2 收到 6 位码 → 换凭证（token 不在终端明文显示）
$env:MIXUE_CODE='123456'
python mixue\core\mixue_login.py --login --verify --save
#   → mixue\work\secrets\mixue_creds.json（一次性凭证文件）

# 6.3 出图（默认写到 mixue\work\mixue_sticker_strict.png）
python mixue\core\mixue_make_sticker.py --convert '图.png' --preset atkinson240

# 6.4 上传（自动读 6.2 那份一次性凭证文件，读完即删）
python mixue\core\mixue_save_sticker.py
```

> **一次性凭证文件只能被用一次**（谁先读谁拿走，读完即删）：
> 要走控制台，就**别先跑 6.4**，直接 `python mixue\console\start_console.py`
> —— 控制台启动器会读它、读进内存、然后删掉。
>
> 控制台是**前台进程**，会占住当前终端；要同时跑别的命令行步骤，
> 就**另开一个终端**（凭证在内存里，两个进程不共享）。
> 想让两个进程都有凭证，就手动设 `MIXUE_TOKEN` 环境变量。

---

## 7. 关键实现细节（踩过的坑，改代码前先读）

### 7.1 为什么 PC 能自己产票

服务端判「人机验证是否通过」，看的是**客户端自报的浏览器指纹**。实测对照（同一台 PC、同一出口、同一套请求契约，只改一个变量）：

| 伪装 JS 脚本 | 服务端返回 |
|---|---|
| 不注入（只有 UA 串 + 视口仿真） | `code:7041 人机验证不通过` |
| 注入 | **`code:0`，短信真发出** |

所以三层东西必须同时到位：

1. **内核级移动仿真** —— 视口 377×820、`device_scale_factor=3.25`、`is_mobile`、`has_touch`。
   只用 JS 改 `screen.*` **不够**：阿里云 SDK 会按 spoof 后的尺寸定位控件，控件会跑到
   可视区外，滑块根本不显示。
2. **JS 层伪装** —— `platform` / `vendor` / `screen` / `dpr` / `userAgentData` /
   WebGL `UNMASKED_*` / 删掉 `window.chrome` / `webdriver=false`。见 `tools/mixue_spoof.py`。
3. **HTTP 请求头 UA** —— 必须是 App WebView 的精确串
   （`…Chrome/150.0.7871.181 Mobile Safari/537.36mxsa_mxbc`）。
   JS 改 `navigator.userAgent` **改不动 HTTP 请求头**，必须用浏览器启动参数
   （Playwright 的 `user_agent=`）。

### 7.2 WebGL 常量

`UNMASKED_VENDOR_WEBGL` / `UNMASKED_RENDERER_WEBGL` 的正确值是 **`0x9245` / `0x9246`**。
写错时 `getParameter` 原样返回，自检里看到的是 PC 的 `ANGLE (NVIDIA, … D3D11)`，
**看起来像"整个伪装都没执行"** —— 其实只有这两个常量失效。这个坑让当时误判过一次。

改完伪装，用这个脚本**离线**验证（不连网、不碰蜜雪接口）：

```powershell
python mixue\tools\mixue_spoof_check.py
```

### 7.3 绝不能自己新建 WebGL 上下文

`createElement('canvas').getContext('webgl')` 每调一次就新建一个上下文 →
Chrome 报 `Too many active WebGL contexts. Oldest context will be lost.` 刷几百条 →
旧上下文被丢 → 阿里云 widget 渲染直接崩、滑块加载不出来。

**只在原型层 patch `getParameter`**，一个上下文都不自己建。

### 7.4 签名

- **H5 / 小程序家族**：`sign = md5(字典序拼串 + 盐)`，见 `core/mixue_sign.py`。
- **App 家族**：`sign = SHA256withRSA → base64url`，见 `core/mixue_rsa.py`。
  实测**服务端根本不校验**（改坏甚至完全不带，`/api/v1/app/nav` 照样 `code:0`），
  所以不必去挖 App 的私钥 —— `core/app_contract.json` 里存一组真机抓包的值直接复用。

### 7.5 凭证纪律

- Access-Token / `x-ssos-cid` **不入库**：WebUI 登录时只在内存；命令行时走一次性文件
  （`work/secrets/mixue_creds.json`，读完即删）。
- 手机号 / 票据 / 签名**不打印明文**，终端只显示长度与来源字段名。
- 成功判定**只认顶层 `code == 0`**。

### 7.6 边界

- 人机验证**永远由本人过**，工具不破解、不自动拖动。
- 只做「拿票 → 发码 → 换凭证 → 传图」，**不点任何真实消费动作**。
- 抓包仅限**自己的一台测试设备 + 自己的账号**，用于协议研究。
- `canvas` 指纹**未复刻**（Windows 与 Android 字体光栅化必然不同）。
  实测服务端没有因此判负，但这是**推断**不是实测结论。

---

## 8. 文档

- `docs/MIXUE_CUPSTICKER_API.md` —— 完整协议逆向记录：
  接口契约、签名体系、人机验证机制、四组对照实验、指纹链路、所有踩过的坑。
- `docs/MIXUE_SANDBOX_PORT_ANALYSIS.md` —— 杯贴接口的端口/通道分析。

---

## 9. 许可与开发者免责声明

- **严禁商用**：本项目仅供个人学习与技术研究使用，严禁任何形式的商业用途、转售或批量滥用（详见 [LICENSE](./LICENSE)）。
- **免责声明**：本项目与蜜雪冰城官方无任何关联，按“现状”（AS IS）提供，不作任何担保。因使用本项目导致的账号风控、第三方平台条款冲突、打印效果差异或上传内容版权纠纷，均由使用者自行承担全部责任。完整条款请参阅 [DISCLAIMER.md](./DISCLAIMER.md)。
