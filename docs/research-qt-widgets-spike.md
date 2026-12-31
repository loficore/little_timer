# Qt Widgets (MIQT) Linux 内存 Spike 结论

> 结论先行：**Qt Widgets（Go + MIQT，Qt 6.4.2）在本 spike 的最小窗口形态下满足 Linux 桌面 <100 MB 目标**：
> xcb 稳态 **PSS 39.0 MB**（+ 后端 25 MB = **64.0 MB**），offscreen **PSS 34.2 MB**（总账 **59.2 MB**）。
> 但这是最小窗口、单进程、无 GPU/无 CJK 字体的结果，不等于完整 Little Timer UI 的最终数字；下一步需要用真实组件/真实 Go 后端复测，并继续按 issue #83 与 Gio/Fyne 对比。

相关 issue：[#83](https://github.com/loficore/little_timer/issues/83)（跨平台 UI 选型 / 内存栈研究）；前序报告：`docs/research-ui-runtime-memory.md`。

## 1. 环境与口径

| 项 | 值 |
|---|---|
| 构建/运行容器 | `localhost/lt-qt6-dev:bookworm`（`spike/qt-widgets/Containerfile`，Debian 12） |
| Qt | Qt 6.4.2（Debian `qt6-base-dev` + `qt6-qpa-plugins`） |
| Go | 1.26.5（宿主 GOROOT 挂载进容器） |
| 绑定 | `github.com/mappu/miqt v0.15.0`（包名 `qt6`，import 别名 `qt`） |
| 程序 | `spike/qt-widgets/main.go`：800×600 最小窗口，QLCDNumber + 开始按钮 + 3 行标签；单进程 |
| 显示 | Xvfb `:98`，1280×800×24（xcb）；offscreen 模式不需要 X |
| 宿主环境 | 容器无 GPU（软件/光栅渲染），无 CJK 字体 |
| 内存口径 | `/proc/<pid>/smaps_rollup` 的 `Pss:`（KB→MB）+ `/proc/<pid>/status` 的 `VmRSS:`，与 `scripts/measure-webview-memory.sh` 同口径；只统计 `qt-spike` 进程自身（不含 Xvfb，Xvfb 是宿主虚拟显示服务） |
| 采样 | 2s / 5s / 10s / 15s / 20s 五次，取末 3 次（10/15/20s）中位数 |

> 构建注意：容器里首次编译 MIQT `qt6` 包非常大（338 个生成 C++ 文件 + 一个巨型 Go 包），默认编译峰值约 6 GB，在 11 GB 宿主上被 OOM killer 杀掉。可用低内存参数：
> `GOGC=20 GOMEMLIMIT=2GiB GOMAXPROCS=1 go build -p 1 -gcflags=all=-c=1 -ldflags "-s -w" -o bin/qt-spike .`
> 首次构建约需数十分钟（GOCACHE 复用后增量构建很快）。另外宿主 Go 经 `~/.asdf` 软链到 unlabeled_t 路径，`run.sh` 用 `readlink -f` 解析后挂到容器 `/opt/go`，并加 `--security-opt label=disable`。

## 2. 实测数字

原始输出（`spike/qt-widgets/measure.sh`）：

| 模式 | 稳态 PSS | 稳态 RSS | + Go 后端 25 MB（24–29 MB 区间） |
|---|---|---|---|
| `xcb`（Xvfb） | **39.0 MB** | 40.2 MB | **64.0 MB**（63.0–68.0 MB） |
| `offscreen` | **34.2 MB** | 35.3 MB | **59.2 MB**（58.2–63.2 MB） |

采样明细（末 3 次）：

- `xcb`：PSS 40002 / 39974 / 39972 KB（t=10/15/20）；t=2s 时 26376 KB，约 5s 后完成首次绘制/初始化升到 ~40 MB 并稳定；RSS 41148 KB。
- `offscreen`：PSS 34998 / 34998 / 35016 KB；RSS 36104 KB；启动后很快稳定。

总账：

- 目标线：Linux 桌面总内存 < 100 MB（`docs/research-ui-runtime-memory.md` 的后端实测 24–29 MB）。
- xcb 总账 64.0 MB，**余量 ~36 MB**（按 25 MB 后端计）；即使按 29 MB 后端算也仅 68 MB。
- 对照：当前 webview 形态 263–278 MB（WebKit 引擎地板 ~212 MB）；headless server 24–29 MB；浏览器 tab 边际 ~27 MB。
- **判定：Qt Widgets 路线在本 spike 上满足 <100 MB 目标，且显著低于 webview 形态。**

## 3. 限制与未做项（不要把 39 MB 当成最终结论）

1. **只是最小窗口**：只有 LCD 数字、按钮和 3 行标签；没有 Little Timer 的 10 个页面、列表、图表、i18n、主题/样式、图片、复杂布局，也没有长时间运行/频繁切换后的内存行为。真实 UI 的 PSS 一定会更高，需用代表页面（L1 空壳 / L2 计时器页 / L3 列表+图表+动画）复测。
2. **单进程口径**：没有把 Go 后端进程并入同一次测量；64 MB 是「窗口 PSS + 前序实测后端 25 MB」的加法估算，实际如果同进程嵌入（Go + Qt 动态库同一进程）或跨进程，口径要重新定义。
3. **容器/软件渲染环境**：无 GPU、无 CJK 字体（截图中中文显示为方块，只是渲染占位，不代表视觉验收）；未包含 Xvfb 自身内存；换真桌面/真 GPU 栈数字会不同。
4. **Qt 版本与 MIQT 覆盖**：测的是 Debian 12 的 Qt 6.4.2 + MIQT v0.15.0；Qt Widgets 只是 Qt 的桌面组件路线，Android 上 Qt Widgets/QML 的可行性与体验未测；MIQT 只绑定了一部分 Qt API，复杂控件需确认覆盖。
5. **LGPLv3 合规**：本 spike 只验证技术可行性，动态链接/Qt 声明/源码要约/可替换库等合规台账还没做；见 issue #83。

## 4. 无头环境下的视觉调试

已验证可行，流程与现有 `scripts/webview-headless.sh` 思路一致：

```bash
./spike/qt-widgets/visual-check.sh /mnt/cache/tmp/opencode/qt-spike
```

脚本做的事：

1. 宿主起 `Xvfb :98 -screen 0 1280x800x24 -ac`；
2. `run.sh` 用 `DISPLAY=:98` 启动容器里的 `bin/qt-spike`（xcb 平台插件）；
3. `xdotool search --name "Little Timer"` 等窗口出现（≤10s），`getwindowgeometry` 取位置/尺寸；
4. `ffmpeg -f x11grab -draw_mouse 0` 截 `shot-before.png`；
5. `xdotool mousemove/click` 点「开始」按钮（当前布局按钮中心约在窗口高度 27% 处：800×600 窗口下坐标 400,162），等 0.5s 截 `shot-after.png`；
6. PIL 断言：1280×800、非全黑、前后像素差 >0（实测 diff 26077 像素，bbox 含 LCD 顶部区域，确认数字从 `00:00` 变为 `00:01`、状态文案变化）。

注意点：

- **`-draw_mouse 0`**：否则 `xdotool` 移动光标本身就会造成像素差，误判「点击生效」；当前脚本已关闭鼠标绘制，并用像素差覆盖 LCD 区域验证真实数字变化。
- **点击坐标依赖布局**：当前按钮在布局顶部（不是窗口中心偏下）；后续布局改动需要重新定位。更稳妥的做法是给关键控件设 `objectName` + 用 Qt 测试接口（`QTest`/直接调用槽）或在 CI 里用固定布局+坐标常量。
- **CJK 字体**：容器未装中文字体，中文按钮/标签显示为方块；视觉验收前应在镜像里固定安装中文字体（如固定版本的 `fonts-noto-cjk`）。
- **offscreen 冒烟**：`QT_QPA_PLATFORM=offscreen timeout 3 ./bin/qt-spike` 返回 124 正常（事件循环被 timeout 杀掉），无 X 也可用，适合逻辑/内存冒烟。

## 5. Qt VRT CI 方案

建议的 Qt Widgets VRT 分期方案（当前 spike 已验证截图链路，未实现完整 VRT）：

1. **截图方式（首选 `QWidget::grab()`）**：
   - 在应用/测试二进制里加一个 `--screenshot <path>` 模式：创建窗口后不进入事件循环（或定时退出），调用 `widget.Grab()`（MIQT 对应 `QWidget::grab`，需确认 MIQT API 或走 C++ helper）保存 PNG；
   - `QT_QPA_PLATFORM=offscreen` 下无需 Xvfb，CI 更轻、更稳；配合 `QApplication.SetStyle("Fusion")`、`QT_FONT_DPI=96`、固定窗口尺寸/字体/语言环境（`LANG=C.UTF-8` 或固定 locale）、固定字体包版本（如 `fonts-noto-cjk` 固定 apt 版本）；
   - 若 MIQT 未暴露 `grab`，退回本 spike 的 Xvfb + `ffmpeg x11grab -draw_mouse 0`，效果等价但依赖 Xvfb。
2. **交互态**：
   - 简单状态（点击后数字变化、选中态、弹窗）用 `QTest` 或直接调用控件方法/槽函数 + `grab()`；
   - 需要真实鼠标操作时沿用 Xvfb + `xdotool`（如本 spike 的 `visual-check.sh`），但坐标要来自布局常量或用 `objectName`/无障碍查询，避免脆弱的固定百分比。
3. **基线管理**：
   - 基线 PNG 存入仓库（例如 `tests/vrt/baselines/`），CI 对每个页面/状态出图；
   - 逐像素比对可用 Go 标准库 `image/png` 或 Python PIL 写小脚本（参考现有 `assets` VRT 的 Playwright 基线思路），设定小阈值容忍抗锯齿/字体渲染差异（同一容器镜像 + 固定字体/DPI 下可接近 0 容差），失败时上传 diff 图作为 CI artifact；
   - 固定 runner 镜像（Qt 版本、字体版本、locale、`QT_QPA_PLATFORM`）是 VRT 稳定的前提；不同发行版/字体不要混用基线。
4. **与现有流程的关系**：现有前端 VRT 在 Playwright/浏览器里跑；若 UI 最终迁到 Qt，VRT 需要换成 Qt 方案（上述），图表/动画等动态区域需做掩码或冻结时间/帧。

## 6. 下一步建议

1. 在 spike 里加入 **CJK 字体**（固定版本）后重测视觉与 PSS，确认字体/字体配置带来的内存增量。
2. 用 **L2 计时器页 + L3 列表/图表页** 扩展最小窗口，重测 xcb/offscreen PSS，并测交互/切换/最小化再恢复后的稳态。
3. 把 **Go 后端** 与 Qt UI 的合并/侧车方式定下来，测真实总内存（目标仍 <100 MB）。
4. 按 issue #83 的矩阵继续跑 **Gio、Fyne** 的 Linux spike（同页面、同口径），再评估 Android/Windows 资源与 Qt 的 LGPLv3 合规清单。

## 7. 复现命令

```bash
# 构建镜像（首次较慢）
podman build -t localhost/lt-qt6-dev:bookworm spike/qt-widgets

# 构建（容器内；首次 MIQT 编译建议低内存参数）
./spike/qt-widgets/run.sh bash -c 'cd spike/qt-widgets && GOGC=20 GOMEMLIMIT=2GiB GOMAXPROCS=1 go build -p 1 -gcflags=all=-c=1 -ldflags "-s -w" -o bin/qt-spike .'

# offscreen 冒烟（期望 exit=124）
./spike/qt-widgets/run.sh bash -c 'cd spike/qt-widgets && QT_QPA_PLATFORM=offscreen timeout 3 ./bin/qt-spike'

# 无头视觉调试（截图 + 点击前后像素差）
./spike/qt-widgets/visual-check.sh /mnt/cache/tmp/opencode/qt-spike

# PSS 测量
./spike/qt-widgets/measure.sh xcb --out /mnt/cache/tmp/opencode/qt-spike/measure-xcb.log
./spike/qt-widgets/measure.sh offscreen --out /mnt/cache/tmp/opencode/qt-spike/measure-offscreen.log
```
