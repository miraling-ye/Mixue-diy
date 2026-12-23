<div align="center">

# 泠宝的雪王贴贴显影魔法

<sub>✦ 星泠的魔法铺 · 编号 `Mixue-diy` · 像素点阵与热敏杯贴小物件 ✦</sub>

<p>
来自 <a href="https://github.com/miraling-ye"><b>星泠的魔法铺（miraling-ye）</b></a> 的第二件趣味藏品。
</p>

</div>

> **⛔ 严禁商用与免责声明**：本项目全部源代码与编译产物**仅供个人学习与技术研究使用，严禁任何形式的商业用途**（包括但不限于收费代做/代传、打包转售、引流变现、作为商业服务组件或批量滥用）。本项目与蜜雪冰城官方无任何关联，使用风险及上传内容版权均由使用者自负。使用前请先阅读完整 [开发者免责声明（DISCLAIMER.md）](./DISCLAIMER.md) 与 [许可协议（LICENSE）](./LICENSE)。

---

在魔法铺靠窗的那张木桌上，放着一台只吃黑白星尘的小小显影机。  
无论是喜欢的角色立绘、随手拍下的光影，还是心里偷偷藏着的小涂鸦，只要轻轻放进托盘里，泠宝就会用细密的像素星点与柔顺的素描线条替它重新描边，定格成一张刚刚好 `900×1230` 的素白印记——然后悄悄贴在你手里的那杯甜甜奶茶上。

*(小提示：推开显影门的那道滑块封印，始终需要你亲自伸手划开哦。)*

> **直接取用小物件**：前往右侧 [**Releases**](../../releases) 可直接下载已打包好的 `mixue-windows-amd64.exe` 或 `mixue-android.apk`。

---

<details>
<summary>掀开羊皮纸 · 查看现实技术说明与使用手册</summary>

<br />

### 1. 项目简介

把任意图片转换为符合蜜雪冰城「DIY 杯贴」规格的 **1-bit 黑白灰度 PNG**（`900×1230` / `203 DPI`），并支持在 PC 上完成「登录（手机号 + 短信验证码）→ 出图 → 上传 → 作品管理」全链路操作。

> ⚠️ **人机验证原则**：滑块验证**必须由使用者本人手动完成**。本工具仅负责页面唤起、票据回传、出图转换与上传，不破解、不自动拖动滑块、不代过验证。

### 2. 快速开始（Go 单文件版，推荐）

项目提供完整的 Go 重写版（内嵌纯白极简 WebUI，无 Python / Playwright 依赖），也可直接从 [**Releases**](../../releases) 下载预编译产物：

```powershell
# 编译单文件可执行程序
go build -o mixue.exe ./cmd/mixue

# 启动本地 Web 控制台（默认 http://127.0.0.1:8788/）
.\mixue.exe
```

#### 支持的图片转换方案
- **Atkinson 艺术抖动**（`atkinson_hd`，推荐）：蛇形误差扩散 + 色阶拉伸 + 轮廓锐化，高光纯净不脏底，适合插画与人像照片
- **智能线稿**（`sketch`）：基于积分图的 Sauvola 自适应局部阈值 + Sobel 边缘增强，消除暗部黑块，热敏打印最清晰
- **黑白二值**（`threshold`）：经典全局阈值 + 大津法自动阈值
- **黑白点阵**（`dots`）：复古印刷半调网点（圆形 / 菱形 / 十字 / 网格）

#### Go 命令行用法
```powershell
.\mixue.exe convert .\图.png --preset atkinson_hd    # 转图（Atkinson 艺术抖动）
.\mixue.exe convert .\图.png --preset sketch         # 转图（智能线稿）
.\mixue.exe send-code --phone 13800138000            # 弹浏览器手动过滑块并发送短信码
.\mixue.exe login --phone 13800138000 --code 123456 --save --verify
.\mixue.exe upload                                   # 5 层 SHA-256 校验上传
.\mixue.exe works                                    # 查看 / 删除账号作品
```

### 3. 杯贴输出规格

| 项目 | 规格 |
|---|---|
| 尺寸 | `900 × 1230` |
| 格式 | PNG，位深 `1`，纯灰度（无 `tRNS`） |
| 分辨率 | `pHYs 7992/7992`（`203 DPI`） |

### 4. 安全与隐私纪律

- **凭证不落盘**：WebUI 模式下 Access-Token 仅保存在进程内存中，重启即失效；命令行模式下采用一次性凭证文件，读取后立即销毁。
- **不打印明文敏感信息**：终端日志不输出完整手机号、票据与签名。
- **操作边界**：仅提供个人杯贴转换与作品管理，不涉及任何消费、下单或批量自动化行为。

### 5. 目录与进阶文档

- `cmd/mixue` / `internal/` / `web/`：Go 单文件版核心与内嵌 WebUI
- `android/`：Android 客户端源码
- `core/` / `console/` / `tools/`：Python 原版实现（需 Python 3.10+、`Pillow`、`numpy`、`playwright`）
- `docs/`：协议与规格参考文档
- [DISCLAIMER.md](./DISCLAIMER.md) & [LICENSE](./LICENSE)：完整免责声明与非商用许可协议

</details>

---

<div align="center">
  <sub>✧ 返回 <a href="https://github.com/miraling-ye">星泠的魔法铺</a> 查看更多藏品 ✧</sub>
</div>
