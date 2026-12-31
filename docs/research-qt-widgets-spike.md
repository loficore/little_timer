# Qt Widgets (MIQT) 内存 Spike 结论

> 结论先行：**Qt Widgets（Go + MIQT）在本 spike 的最小窗口形态下满足 <100 MB 目标**。
> Linux 桌面（Qt 6.4.2）：4 次独立运行 PSS 落在 **32.6–39.1 MB** 区间（同一二进制、同一口径），
> 两种平台插件（`xcb` / `offscreen`）的差异**落在噪声内**；叠加前序实测的 Go 后端 25 MB 后约 **58–64 MB**。
> Android 真机（Qt 6.6.1，Huawei P10 / Android 8.0 / arm64-v8a）：PSS **45.3–50.5 MB**（含 17.5 MB 的
> MIQT 全量绑定 Code 开销），交互与渲染均已在真机验证。
>
> 但这是最小窗口、单进程、无 GPU/无 CJK 字体的结果，不等于完整 Little Timer UI 的最终数字；
> 下一步需要用真实组件/真实 Go 后端复测，并继续按 issue #83 与 Gio/Fyne 对比。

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

### 2.1 复测与方差（重要更正）

上表是首轮单次测量。为了拿到可信区间，用**同一个二进制**（重构后重建，见 §2.2）重复跑了 3 轮 × 2 种平台插件：

| 轮次 | `xcb` PSS | `offscreen` PSS |
|---|---|---|
| 1（原表，重构前） | 39.0 MB | 34.2 MB |
| 2 | 35.3 MB | 36.5 MB |
| 3 | 35.9 MB | 36.2 MB |
| 4 | 39.1 MB | 32.6 MB |
| 区间 | **35.3–39.1 MB** | **32.6–36.5 MB** |

更正后的结论：

1. **PSS 的运行间方差约 ±3 MB（约 10%）**，主要来自 Qt 动态库/字体等共享页在不同运行里的分摊方式（`smaps_rollup` 的 `Pss` 按共享者数量摊分）。
2. **`xcb` 与 `offscreen` 的差异在噪声内**：首轮表格里「xcb 比 offscreen 多 4.8 MB」并不能复现，第 2/3 轮里 offscreen 反而更高。**不能把两种模式当作有确定高低关系**，只能当作「同一量级」。
3. 因此对外只应引用区间 **32.6–39.1 MB（Linux 最小窗口）**，而不是某个单点数字；加上 Go 后端后是 **57.6–68.1 MB**，仍**远低于 100 MB** 目标，也远低于 webview 形态的 263–278 MB。

### 2.2 重构说明（Android 适配）

为了让同一份 UI 代码能编出 Android 版本，`main.go` 拆成三份（`spike/qt-widgets/`）：

- `ui.go`：`buildUI()` / `runApp()`，桌面与 Android 共用；
- `main.go`（`//go:build !android`）：桌面入口；
- `android_main.go`（`//go:build android`）：导出 `AndroidMain` 给 Qt for Android 引导器调用。

期间踩到一个坑：初版把 `defer win.Delete()` 写在 `buildUI()` 里，函数一返回窗口就被析构，进程只剩事件循环（`xdotool` 找不到窗口）。现已改为在 `runApp()` 里 `defer win.Delete()`；重构后重跑无头视觉检查通过（窗口 800×600，点击后像素差 bbox `(11,21,789,262)`，LCD 由 `00:00` 变为 `00:01`）。

总账：

- 目标线：Linux 桌面总内存 < 100 MB（`docs/research-ui-runtime-memory.md` 的后端实测 24–29 MB）。
- 窗口 PSS **32.6–39.1 MB** + 后端 25 MB ≈ **57.6–64.1 MB**（后端按 29 MB 上限算则 61.6–68.1 MB），**余量 ≥32 MB**。
- 对照：当前 webview 形态 263–278 MB（WebKit 引擎地板 ~212 MB）；headless server 24–29 MB；浏览器 tab 边际 ~27 MB。
- **判定：Qt Widgets 路线在本 spike 上满足 <100 MB 目标，且显著低于 webview 形态。**

## 3. 限制与未做项（不要把 32–39 MB 当成最终结论）

1. **只是最小窗口**：只有 LCD 数字、按钮和 3 行标签；没有 Little Timer 的 10 个页面、列表、图表、i18n、主题/样式、图片、复杂布局，也没有长时间运行/频繁切换后的内存行为。真实 UI 的 PSS 一定会更高，需用代表页面（L1 空壳 / L2 计时器页 / L3 列表+图表+动画）复测。
2. **单进程口径**：没有把 Go 后端进程并入同一次测量；总账是「窗口 PSS + 前序实测后端 25 MB」的加法估算，实际如果同进程嵌入（Go + Qt 动态库同一进程）或跨进程，口径要重新定义。
3. **容器/软件渲染环境**：无 GPU、无 CJK 字体（截图中中文显示为方块，只是渲染占位，不代表视觉验收）；未包含 Xvfb 自身内存；换真桌面/真 GPU 栈数字会不同。
4. **Qt 版本与 MIQT 覆盖**：Linux 测的是 Debian 12 的 Qt 6.4.2，Android 测的是 Qt 6.6.1（aqt 安装）+ MIQT v0.15.0；Qt Widgets 只是 Qt 的桌面组件路线，Android 上已在**一台**真机（Huawei P10 / Android 8.0）验证可跑可交互，但没做低端机对照；MIQT 只绑定了一部分 Qt API，复杂控件需确认覆盖。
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

## 5. Android APK（Qt 6.6.1 + MIQT，arm64-v8a）

已产出**可安装的 APK**，用于在真机上测 Qt Widgets 形态的 Android 内存占用。

### 5.1 产物

| 项 | 值 |
|---|---|
| APK | `spike/qt-widgets/build/android/qt-widgets.apk`（17 MB，已 zipalign + apksigner 签名） |
| SHA256 | `c563163e762780135cd73c618217a004c3ff49b3fa1387c38cb41486d15d0207` |
| 包名 | `org.qtproject.example.qt_widgets` |
| 入口 Activity | `org.qtproject.qt.android.bindings.QtActivity`（Qt 模板默认） |
| minSdk / targetSdk | 23 / 33 |
| ABI | `arm64-v8a`（仅此一个） |
| 签名 | 自签名 `CN=Little Timer Spike`（keystore `spike/qt-widgets/build/android.keystore`，口令 `littletimer`） |

APK 内容（关键部分）：`lib/arm64-v8a/` 下有 `libqt-widgets_arm64-v8a.so`（4.7 KB，Qt 引导用的 stub）、`libMiqtGolangApp_arm64-v8a.so`（39 MB，Go c-shared）、`libQt6Core/Gui/Widgets/Svg_arm64-v8a.so`、`libplugins_platforms_qtforandroid_arm64-v8a.so`、各 imageformats/style 插件、`libc++_shared.so`。

### 5.2 构建环境与流程

```bash
./spike/qt-widgets/build-android.sh     # 一条命令出 APK
```

- Qt **6.6.1**（aqt 安装到 `/mnt/cache/tmp/opencode/qt/6.6.1`，含 `gcc_64` 主机工具 + `android_arm64_v8a` 目标）
- NDK `25.1.8937393`、SDK platform `android-33`、build-tools `33.0.2`、JDK 17、Gradle 8.3（AGP 7.4.1）
- 步骤：Go `c-shared` 编译（`GOOS=android GOARCH=arm64`，soname `libMiqtGolangApp_arm64-v8a.so`）→ 生成 stub `.so`（`dlopen` + `dlsym("AndroidMain")`，并链接 Qt Widgets 与 Android 平台插件，让 `androiddeployqt` 认得出这是主库）→ 写 `deployment-settings.json` → `androiddeployqt --release`（自带 Gradle 打包）→ `zipalign -p 4` → `apksigner sign`。
- 交叉编译 MIQT 的 `qt6` 包要重编约 340 个 C++ 文件，**冷编译约 20 分钟**（`-p 1 -gcflags=all=-c=1` 低内存参数；脚本会在 `.so` 比源文件新时跳过重编）。

### 5.3 踩到的坑：`androiddeployqt` 的「No platform plugin」

第一次打包稳定失败：

```
Error: qmlimportscanner not found at /qmlimportscanner
No platform plugin (libplugins_platforms_qtforandroid.so) included in the deployment.
Make sure the app links to Qt Gui library.
```

查 Qt 6.6.1 源码（`qtbase/src/tools/androiddeployqt/main.cpp`）后确认两个独立问题：

1. `qmlimportscanner` 不在 `PATH` 里 → 用 `--qml-importscanner-binary "$QT_ROOT/gcc_64/libexec/qmlimportscanner"` 显式指定（`gcc_64/libexec/qmlimportscanner` 确实存在）。
2. 「No platform plugin」**不是**插件缺失，而是 **ELF 依赖扫描没扫到任何 Qt 库**：`readInputFileDirectory()` 在 `deployment-settings.json` 里找不到 `qtLibsDirectory` 等键时，**只给 QHash 迭代顺序里的第一个架构**赋默认值（Qt 的 QHash 每次运行种子不同 → 表现为「时好时坏」，MIQT 上游脚本也有同样的重试 workaround）。于是 `arm64-v8a` 的 `qtLibsDirectory` 为空 → 依赖路径拼错 → 扫不到 `libQt6Core_*` → 插件判定失败。
   **修法：在 `deployment-settings.json` 里显式写死这些键**（值为相对 Qt 安装根的路径）：

   ```json
   "qtDataDirectory": ".", "qtLibExecsDirectory": "libexec",
   "qtLibsDirectory": "lib", "qtPluginsDirectory": "plugins", "qtQmlDirectory": "qml"
   ```

### 5.4 真机安装与测量

```bash
adb install -r spike/qt-widgets/build/android/qt-widgets.apk
adb shell am start -n org.qtproject.example.qt_widgets/org.qtproject.qt.android.bindings.QtActivity

# 或用脚本一把测（冷启动→idle→多次采样，取末 3 次中位数）
./spike/qt-widgets/measure-android.sh org.qtproject.example.qt_widgets \
    spike/qt-widgets/build/android/qt-widgets.apk
```

`measure-android.sh` 用 `adb shell dumpsys meminfo <pkg>` 汇总所有进程的 `TOTAL PSS` / `TOTAL RSS`，输出 `PLATFORM=android PSS_MB=… RSS_MB=… PROCS=…`，口径与 Linux 侧的 `smaps_rollup` PSS 对齐（Android 的 `dumpsys meminfo` 的 TOTAL PSS 同样是按共享页摊分后的值）。

> **Android 8 与 Android 9+ 的 dump 格式不同**：8.x 的每进程块里是 `TOTAL <pss> <dirty> <clean> <swap>` 行，没有 `TOTAL PSS:` 行；9+ 才是 `TOTAL PSS: <kb>`。脚本两种都认。RSS 在 8.x 没有 `TOTAL RSS:` 行，改从 `ps -A` 取。

### 5.5 真机实测结果（Huawei P10 / Android 8.0 / arm64-v8a）

设备与系统：`FJH7N19223003703`（Huawei P10，PAR-AL00，Kirin 970，Android 8.0 / EMUI 8，1080×2340，USB 调试）。
APK：`qt-widgets.apk`（Qt 6.6.1 + MIQT v0.15.0 + Go c-shared，minSdk 23 / targetSdk 33，arm64-v8a）。
测量脚本：`spike/qt-widgets/measure-android.sh`（`dumpsys meminfo` 汇总 + `ps` 取 RSS，每轮先清空旧样本）。
口径与 Linux 侧一致：**PSS**（Android `TOTAL PSS` 同样是按共享页摊分后的值）。

两轮独立测量（每轮：force-stop → 冷启动 → idle 30s → 点击两次）：

| 阶段 | PSS（轮 1） | PSS（轮 2） | RSS（稳态） |
|---|---:|---:|---:|
| 冷启动 t≈1s | 6.8 MB | 6.2 MB | 80.7–82.7 MB |
| idle 30s | 46.0 MB | 45.3 MB | 96.4–97.9 MB |
| 点击 1 次后 | 45.7 MB | 45.5 MB | 96.6–98.8 MB |
| 点击 2 次后 | 45.6 MB | 45.5 MB | 96.5–98.9 MB |

冷启动 1s 时的 PSS 只有 6 MB 而 RSS 已 80 MB：进程刚起，文件映射页还没被触碰；**PSS 要等页面真正驻留后才反映真实占用**，所以报告取 idle 稳态值。

另一轮（App 已在后台跑了几分钟后才采样）稳态 PSS 为 **49.7–50.5 MB**，即同一应用在设备上多待一会儿会再涨 ~4 MB（Go 堆/字体缓存等），故 Android 侧对外给区间 **45.3–50.5 MB**。

稳态分项（`dumpsys meminfo` App Summary，轮 2 最后一次采样）：

| 类别 | KB | 约合 |
|---|---:|---:|
| Java Heap（ART/QtActivity 侧） | 3296 | 3.2 MB |
| Native Heap（Go runtime + Qt 堆） | 18372 | 17.9 MB |
| Code（.so/.oat/.dex 映射页） | 17924 | 17.5 MB |
| Graphics（GL 缓冲） | 2056 | 2.0 MB |
| Private Other | 2164 | 2.1 MB |
| System | 2709 | 2.6 MB |
| Stack | 48 | 0.05 MB |
| **TOTAL PSS** | **46569** | **45.5 MB** |

交互与渲染验证：

- 截图确认 UI 正常渲染（LCD 数字、开始按钮、中文标签；设备自带中文字体，Linux 侧反而缺字体）。
- `adb shell input tap` 点击「开始」两次：LCD 由 `00:00` 变为 `00:02`，状态标签变为「计时中…」；LCD 区域像素差 14,668 px（bbox `(851,89)-(1018,417)`）。

与 Linux 的横向对照：

| 平台 | Qt | PSS（最小窗口） |
|---|---|---:|
| Linux x86_64（xcb，软件渲染，无 CJK 字体） | 6.4.2 | 32.6–39.1 MB |
| Android arm64（Kirin 970，Android 8.0，真 GPU） | 6.6.1 | **45.3–50.5 MB** |

Android 比 Linux 高 ~8–12 MB，主要来自 Java/ART 侧（3.2 MB）、GL 缓冲（2.0 MB）和更硬的内存分配策略；**两端都远低于 100 MB 目标**。

Android 侧的限制：

1. **只有一台设备、一个系统版本、一个应用形态**（最小窗口、无滚动/动画/图表、无 i18n 切换、无长时间压测）；没有低端机对照。
2. **Code 项 17.5 MB 里含 MIQT 绑定膨胀**：Go 侧那个 39 MB 的 `libMiqtGolangApp_arm64-v8a.so` 带了全量 Qt6 绑定的动态符号表/元数据，启动时被动态链接器读入并驻留。真实项目若只绑定用到的类，这项会明显下降——**当前数字是 MIQT 全量绑定的上界**。
3. **RSS 96.5 MB 不要当成「App 占 96 MB」**：差值是文件映射的共享页（.so 从 APK 解出后映射），PSS 才是同口径指标。
4. spike 的最后一个标签仍写着「Linux 桌面内存实测占位页面」（Android 上是占位文案，未按平台切换），属外观问题，不影响内存测量。
5. 真机上 Go 的 `c-shared` 由 stub `.so` 在 Qt 进程内 dlopen 并调用导出的 `AndroidMain`（MIQT 官方 Android 流程同款）；Qt 侧的 QApplication 在主线程创建。

### 5.6 诚实声明

- **这个 APK 已在一台真机上跑通**（Huawei P10 / Android 8.0，见 §5.5）：能启动、能交互（点击后 LCD 00:00→00:02）、内存数字见 §5.5。但**只有一台设备、一个系统版本、一个最小窗口形态**，不能外推到低端机或完整 UI。
- 已知风险点：Go 的 `c-shared` 在 Android 上是 dlopen 进 Qt 进程里跑（MIQT 官方 Android 流程也是这么做的）；若启动失败，先看 `adb logcat | grep -E "miqt_stub|Qt|AndroidRuntime"`。
- 即便真机数字拿到，这个 APK 也只是**最小窗口基线**（LCD + 按钮 + 3 行标签），不是完整 Little Timer UI。
- Android 上 Qt 的合规义务与桌面端一致（LGPLv3 动态链接 + 源码要约 + 可替换库）。**Qt for Android 本身就是 LGPLv3 开源版本**（Qt Wiki: "Qt for Android uses the LGPL version of Qt"，动态链接是推荐做法），不需要商业授权；之前稿子里「Qt for Android 官方支持要商业授权」的说法不准确，已更正。

## 6. Qt VRT CI 方案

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

## 7. 下一步建议

1. 在 spike 里加入 **CJK 字体**（固定版本）后重测视觉与 PSS，确认字体/字体配置带来的内存增量。
2. 用 **L2 计时器页 + L3 列表/图表页** 扩展最小窗口，重测 xcb/offscreen PSS，并测交互/切换/最小化再恢复后的稳态。
3. 把 **Go 后端** 与 Qt UI 的合并/侧车方式定下来，测真实总内存（目标仍 <100 MB）。
4. **Android 真机**：已在 Huawei P10 / Android 8.0 上取到第一组数据（PSS 45.3–50.5 MB，§5.5）。下一步补：低端机（≤2 GB RAM）对照、完整 UI（L2/L3 页面）、滚动/动画/长时间运行的稳态，以及「Code 项」里 MIQT 绑定膨胀的削减空间。
5. 按 issue #83 的矩阵继续跑 **Gio、Fyne** 的 Linux spike（同页面、同口径），再评估 Android/Windows 资源与 Qt 的 LGPLv3 合规清单。

## 8. 复现命令

```bash
# 构建镜像（首次较慢）
podman build -t localhost/lt-qt6-dev:bookworm spike/qt-widgets

# 构建（容器内；首次 MIQT 编译建议低内存参数）
./spike/qt-widgets/run.sh bash -c 'cd spike/qt-widgets && GOGC=20 GOMEMLIMIT=2GiB GOMAXPROCS=1 go build -p 1 -gcflags=all=-c=1 -ldflags "-s -w" -o bin/qt-spike .'

# offscreen 冒烟（期望 exit=124）
./spike/qt-widgets/run.sh bash -c 'cd spike/qt-widgets && QT_QPA_PLATFORM=offscreen timeout 3 ./bin/qt-spike'

# 无头视觉调试（截图 + 点击前后像素差）
./spike/qt-widgets/visual-check.sh /mnt/cache/tmp/opencode/qt-spike

# PSS 测量（连跑多轮取区间，单次数字有 ±3 MB 方差）
./spike/qt-widgets/measure.sh xcb --out /mnt/cache/tmp/opencode/qt-spike/measure-xcb.log
./spike/qt-widgets/measure.sh offscreen --out /mnt/cache/tmp/opencode/qt-spike/measure-offscreen.log
```

Android（见 §5）：

```bash
# 一条命令出 APK（Qt 6.6.1 + NDK 25.1 + SDK 33 + Gradle 8.3）
./spike/qt-widgets/build-android.sh

# 真机安装 + 内存测量
./spike/qt-widgets/measure-android.sh org.qtproject.example.qt_widgets \
    spike/qt-widgets/build/android/qt-widgets.apk
```

