# Gio Linux / Android 最小窗口内存 Spike 结论

> 结论先行：**Gio 的内存高度依赖 GL 栈**。
> **GPU 桌面（Fedora 45 / KDE Wayland / RTX 4060）实测 PSS 69.3–73.5 MB**（6 轮；首次冷缓存那轮 131.9 MB），
> **低于 100 MB 目标**；**无 GPU 的 Linux（Mesa llvmpipe）111.7–112.8 MB**，**超目标**。
> **Android 真机（Huawei P10 / Android 8.0，真 GPU）PSS 50.0–53.0 MB**，与 Qt（45.3–50.5 MB）同量级、略高。
> 交互（点击 00:00→00:02）在 Linux 与 Android 都已验证。构建与打包体验 Gio 明显更轻：编译秒级、`gogio` 一条命令出 2.6 MB APK。

相关：issue [#83](https://github.com/loficore/little_timer/issues/83)；对照：`docs/research-qt-widgets-spike.md`（Qt Linux 32.6–39.1 MB / Android 45.3–50.5 MB）；计划：`docs/superpowers/plans/2026-12-31-gio-spike.md`。

## 1. 环境与口径

| 项 | Linux | Android |
|---|---|---|
| 框架 | `gioui.org` **v0.10.3**（Go 1.24 要求，宿主 Go 1.26.5） | 同左（`gogio` v0.10.3） |
| 程序 | `spike/gio/main.go`：800×600 窗口，H1 数字 + `material.Button`「开始」+ 3 行标签（与 Qt spike 同款） | 同左 |
| 平台 | Debian 12 容器（`spike/gio/Containerfile`）+ Xvfb `:98` + **Mesa llvmpipe 软件渲染**（无 GPU）；另在 **Fedora 45 / KDE Wayland / NVIDIA RTX 4060** 真 GPU 桌面复测（§2.4） | Huawei P10（PAR-AL00，Kirin 970，Android 8.0 / EMUI 8，arm64-v8a，真 GPU） |
| 构建 | `-tags novulkan`（X11 上 Gio 本来 `vulkanBuggy=true` 禁 Vulkan）→ EGL/GLES | `gogio -target android -arch arm64 -appid com.littletimer.spike.gio -minsdk 23 -targetsdk 33` |
| 口径 | `/proc/<pid>/smaps_rollup` `Pss` + `/proc/<pid>/status` `VmRSS`；2/5/10/15/20s 采样、末 3 次中位数；**多轮取区间** | `dumpsys meminfo` `TOTAL PSS` + `ps -A` RSS；force-stop → 冷启动 → idle 30s → 点击两次；**多轮取区间** |

与 Qt spike 同口径（PSS 均按共享页摊分）。容器无 CJK 字体 → Linux 截图中文是方块，只作链路冒烟，不作视觉验收；Android 真机有中文字体。

## 2. Linux 实测

### 2.1 数字（3 轮，默认 GALLIUM_DRIVER=llvmpipe）

| 轮 | 稳态 PSS | 稳态 RSS |
|---|---:|---:|
| 1 | 112.8 MB | 114.0 MB |
| 2 | 112.7 MB | 113.8 MB |
| 3 | 111.7 MB | 112.9 MB |
| **区间** | **111.7–112.8 MB** | **112.9–114.0 MB** |

冷启动 t=2s 时 PSS 仅 ~11 MB（首帧还没到），5s 后升到 ~114 MB 稳定。

### 2.2 112 MB 的构成（`smaps` 按映射汇总，稳态）

| 映射 | PSS | 说明 |
|---|---:|---|
| `libLLVM-15.so.1` | **54.4 MB** | llvmpipe 用 LLVM JIT 编译着色器 |
| `[anon]` | 33.7 MB | Gio 纹理/图层 + Go heap + 线程栈 |
| `dri/swrast_dri.so` | 9.3 MB | llvmpipe/softpipe 驱动 |
| `bin/gio-spike` | 7.0 MB | 静态 Go 二进制（自身代码页） |
| 其它 lib（stdc++/z3/X11/EGL/ICU…） | ~8 MB | |
| **合计** | **~112 MB** | 27 个线程 |

→ **约 66 MB（54.4 + 9.3 + z3/libglapi 等）是 Mesa 软件 GL 栈**，不是 Gio 的代码或数据。Gio 自身（Go runtime + 窗口 + anon + 二进制）约 **46 MB**。

### 2.3 对照与判定（无 GPU 环境）

| 形态 | PSS | 说明 |
|---|---:|---|
| **Gio + llvmpipe（本 spike）** | **111.7–112.8 MB** | 含 ~66 MB 软件 GL 栈 |
| Gio + softpipe（`GALLIUM_DRIVER=softpipe`） | 142.8–143.5 MB | 更差（anon 77.6 MB + libLLVM 40.6 MB），不用 |
| Gio 自身（扣除软件 GL 栈的估算） | ~46 MB | `112 − 66`，单进程（含 Go runtime，不需要另加后端 25 MB） |
| Qt Widgets 最小窗口（raster，无 GL） | 32.6–39.1 MB | `docs/research-qt-widgets-spike.md`；+ 后端 25 MB ≈ 58–64 MB |
| 当前 webview 形态 | 263–278 MB | 前序实测 |

判定：

- **在有 GPU 的桌面**：Gio 大概率 < 100 MB（软件 GL 栈那 66 MB 换成厂商驱动，且驱动代码页被多进程共享分摊），但它**必须**有一份 GL 驱动栈，这部分取决于驱动。
- **在没有 GPU 的环境（VM、CI、远程桌面、本 spike 容器）**：llvmpipe 的 libLLVM 直接把进程顶到 ~112 MB，**超 100 MB 目标**。这是选型时必须写进风险清单的一条。
- 与 Qt 直接比：本环境下 Gio 比 Qt 重 3 倍，但**差异的 2/3 是 GL 栈**（Qt 用的是 raster 后端，不碰 GL）；把 GL 栈扣掉后 Gio 自身 ~46 MB 反而比 Qt 窗口（35 MB）+ 后端（25 MB）= 60 MB 略低（因为 Gio 是单进程）。

### 2.4 GPU 桌面实测（Fedora 45 / KDE Wayland / NVIDIA RTX 4060）

把容器里编好的同一个 `bin/gio-spike`（xz 后 2.4 MB）传到有 GPU 的桌面机，在用户会话里跑
（`WAYLAND_DISPLAY=wayland-1`、`XDG_RUNTIME_DIR=/run/user/1000`，Gio 先试 Wayland，成功即用；
驱动 `nvidia 620.85.02`，`libEGL_nvidia` + `/dev/nvidiactl` 已映射 → 真 GPU 路径）。

| 轮 | 稳态 PSS | 稳态 RSS |
|---|---:|---:|
| 1（首批，冷缓存） | **131.9 MB** | 194.8 MB |
| 2 | 69.3 MB | 134.1 MB |
| 3 | 71.4 MB | 137.0 MB |
| 4 | 73.4 MB | 137.2 MB |
| 5 | 73.5 MB | 137.2 MB |
| 6 | 71.3 MB | 134.3 MB |
| 7 | 72.0 MB | 134.8 MB |
| **区间（去掉冷缓存那轮）** | **69.3–73.5 MB** | **134.1–137.2 MB** |

稳态分项（`smaps` 按映射汇总，后 4 轮一致）：

| 映射 | PSS |
|---|---:|
| `[anon]` | 36.8 MB |
| `libnvidia-gpucomp.so` | 7.9 MB |
| `bin/gio-spike` | 7.1 MB |
| `/dev/nvidiactl` | 5.3–6.1 MB |
| `libLLVM.so.23` | 5.3 MB |
| `libnvidia-eglcore.so` | 3.4 MB |
| `libgallium-26.3.2.so` | 1.9 MB |
| 其它 | ~1.5 MB |

要点：

1. **真 GPU 桌面 69.3–73.5 MB，低于 100 MB**。之前「扣掉 llvmpipe 后 ≈46 MB」的减法估算**偏低**：GPU 路径仍有
   ~22 MB 的 NVIDIA 驱动用户态（gpucomp/eglcore/nvidiactl）**加 ~7 MB 的 Mesa（libLLVM+gallium，Gio 的 EGL
   路径仍会摸到）**，加上 Gio 自身 ~45 MB。
2. **首次运行那轮 131.9 MB**（`[anon]` 87.4 MB vs 之后 36.8 MB）——最可能是 Mesa 着色器缓存冷、llvmpipe 做了一次
   LLVM JIT 编译；之后缓存命中就回到 ~72 MB。20s 内 PSS 从 t=2 起就是平的，不是慢慢涨。
3. 截图确认窗口在 KDE Wayland 上正常渲染（中文标签正常，设备有 CJK 字体）：`00:00` + 蓝色「开始」+ 三行标签。
4. 桌面有 GPU → 与无 GPU 容器（111.7–112.8 MB）差 ~40 MB，差的就是 GL 栈形态。

### 2.5 对照与判定（跨环境）

| 环境 | Gio PSS | Qt Widgets (raster) | 判定 |
|---|---:|---:|---|
| Linux 无 GPU（容器/VM/CI/远程桌面） | **111.7–112.8 MB** | 32.6–39.1 MB | **Gio 超 100 MB**；Qt 过关 |
| Linux 有 GPU（Fedora + RTX 4060 + Wayland） | **69.3–73.5 MB** | 未测（应同 35 左右） | 都 < 100；Gio 比 Qt 窗口高 ~35 MB，但 Gio 单进程已含 Go runtime |
| Android（P10 / Android 8.0） | 50.0–53.0 MB | 45.3–50.5 MB | 同量级，Qt 略低 |

→ **Gio 的 <100 MB 目标只在有 GPU 的桌面上成立**（实测 69–74 MB）；无 GPU 环境（VM、CI、远程桌面、老机器）
直接 112 MB 超标。Qt 因为有 raster 后端，在所有环境都是 ~35 MB 窗口。

> 更新：上一版这里写「Gio 自身 ≈46 MB、GPU 桌面大概率 <100 MB，但未实测」——现在实测了：GPU 桌面是
> 69.3–73.5 MB（不是 46），仍然 <100，但余量从「30+ MB」缩到「~27 MB」，且无 GPU 时超标。

## 3. Android 实测（Huawei P10 / Android 8.0 / arm64-v8a）

APK：`spike/gio/build/android/gio-widgets.apk`（2.6 MB，arm64-v8a，包名 `com.littletimer.spike.gio`，minSdk 23 / targetSdk 33）。

| 轮 | 阶段 | PSS |
|---|---|---:|
| 1 | idle / 点击后（坐标没点中，仅 idle） | 50.1 MB |
| 2 | idle / 点击后（同上） | 50.2 MB |
| 3 | 冷启动 t≈1s | 4.8 MB |
| 3 | idle 30s | 50.0 MB |
| 3 | 点击 1 次后 | 52.8 MB |
| 3 | 点击 2 次后 | **53.0 MB** |
| **区间** | **idle** | **50.0–50.2 MB** |
| | **交互后** | **52.8–53.0 MB** |

稳态分项（轮 3，交互后 `dumpsys meminfo` App Summary）：Java Heap 1.6 MB、Native Heap 9.5 MB、Code 5.3 MB、Graphics 5.5 MB、**Private Other 28.3 MB**、System 4.1 MB、Stack 0.06 MB → **TOTAL 53.0 MB**。RSS 稳态 102.5 MB（文件映射共享页，不能当「App 占 102 MB」）。

- **交互验证**：`adb shell input tap 540 645` 点两次 → 截图 `00:00` → `00:02`、状态标签变「计时中…」；像素差 bbox `(656,124)-(811,377)`。第一次坐标给错（345）没点中，截图是 00:00 才发现——tap 坐标必须用截图确认。
- **与 Qt Android 对照**：Qt 45.3–50.5 MB，Gio 50.0–53.0 MB → **同量级、Gio 高 ~3–5 MB**。分项差异最大的是 Qt 的 `Code` 17.5 MB（MIQT 全量绑定符号表）vs Gio 的 `Private Other` 28.3 MB（Gio 的 GL/纹理/匿名映射）。

## 4. 构建 / 打包体验（与 Qt+MIQT 对照）

| 项 | Gio | Qt Widgets (MIQT) |
|---|---|---|
| 首次编译 | **秒级**（纯 Go + cgo，依赖十来 MB） | ~20 分钟（340 个 C++ 绑定文件，峰值 6 GB，需低内存参数） |
| 产物大小 | 二进制 7.5 MB；APK **2.6 MB**（arm64 only） | 二进制 27 MB；APK 17 MB（arm64） |
| Android 打包 | `gogio -target android` **一条命令**，自动 Java 类/AAPT/sign | `androiddeployqt` + Gradle，踩 `qt*Directory` 哈希顺序坑等 6 处 |
| 依赖 | 系统只需 X11/EGL 头（`libx11-xcb-dev` 易漏） | Qt 6.6.1 整套（aqt ~1 GB）+ NDK SDK + Gradle |
| 可不带 Vulkan | 是（`-tags novulkan`） | N/A |
| 渲染 | 必须 GL（无 CPU 光栅） | Qt Widgets 默认 raster（无 GL 也跑） |
| 控件 | 即时模式，只有 material 基础件；LCD/列表/图表要自己搭 | 完整 Widget 集（QLCDNumber、QListView、…） |
| 真机 | P10 可跑、可交互 | P10 可跑、可交互 |
| 共同限制 | 容器无 CJK 字体 → Linux 截图中文方块；本地无 GPU | 同左 |

## 5. 无头视觉调试

与 Qt spike 同款流程（`spike/gio/visual-check.sh`）：`Xvfb :98` → 容器内起 `bin/gio-spike` → `ffmpeg x11grab -draw_mouse 0` 截 `shot-before.png` → `xdotool` 点击按钮 → `shot-after.png` → PIL 断言。

- 按钮坐标**不能照搬 Qt 的 27%**：Gio 的 `material` 布局是左上对齐，H1 之后紧跟全宽按钮（实测按钮带 y 124..156，点 `(400,140)`）。先用一张 probe 截图定位再写常量。
- 点击后像素差 32,810 px，bbox `(0,18)-(800,173)`，数字 `00:00`→`00:01`。
- Gio **没有** Qt 的 `QWidget::grab()` 那种内置抓帧 API；VRT 要么继续 Xvfb+ffmpeg，要么用 `gioui.org/gpu/headless`（要 EGL/Vulkan 上下文，本环境的 llvmpipe 同样吃 66 MB）。

## 6. 限制与未做项

1. **Linux 有两种环境，数字差 40 MB**：无 GPU（容器/VM/CI，Mesa llvmpipe）111.7–112.8 MB；有 GPU（Fedora + RTX 4060 + Wayland）69.3–73.5 MB（§2.4）。GPU 桌面的 72 MB 仍比「扣掉 llvmpipe 的 46 MB」估算高 ~26 MB（驱动 + Mesa 仍要摸 LLVM/gallium）。首次运行的冷缓存那轮 131.9 MB 只见过一次，原因未深究。
2. 最小窗口、单进程、无滚动/动画/图表/i18n/长时间运行；Linux 容器无 CJK 字体。
3. Android 只有一台设备（P10 / Android 8.0），两个数据点 50.0 / 50.2 idle，一个交互后 53.0；没做低端机对照。
4. `-tags novulkan`：只测了 EGL/GLES 路径；Vulkan 路径（需 `libvulkan-dev`）未测，且 X11 上 Gio 自己标记 `vulkanBuggy`。
5. 控件/生态没细评（无障碍、输入法、系统托盘、通知、文件对话框、i18n、图表等）——本 spike 只覆盖「内存 + 构建 + 渲染 + 交互」。
6. `spike/gio` 是 throwaway，未接 `neo-src`。

## 7. 复现命令

```bash
# 构建镜像（首次约 15 分钟，apt 下载慢）
podman build -t localhost/lt-gio-dev:bookworm spike/gio

# 构建（秒级）
./spike/gio/run.sh bash -c 'cd spike/gio && go build -tags novulkan -ldflags "-s -w" -o bin/gio-spike .'

# 无头视觉检查（Xvfb + ffmpeg + xdotool）
./spike/gio/visual-check.sh /mnt/cache/tmp/opencode/gio-spike

# Linux PSS：3 轮取区间
./spike/gio/measure.sh --runs 3 --out /mnt/cache/tmp/opencode/gio-spike/measure-linux.log
GALLIUM_DRIVER=softpipe ./spike/gio/measure.sh --runs 2   # 更差，仅作对照

# GPU 桌面（Fedora/RTX 4060/Wayland）：传 bin/gio-spike（xz ~2.4 MB），在会话里直接跑，
# 用 WAYLAND_DISPLAY=wayland-1 XDG_RUNTIME_DIR=/run/user/1000，按 /proc/<pid>/smaps_rollup 采样

# Android APK（gogio；需 ANDROID_HOME + JDK + NDK）
./spike/gio/build-android.sh
# 传安卓机 + 测量见 docs/research-qt-widgets-spike.md §5.4（measure-android.sh 传包名 com.littletimer.spike.gio）
```
