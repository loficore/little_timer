# 研究：把当前 UI 迁到 React Native + headless server + webui 能否降低运行时内存

> 结论先行：**能降内存的是「不再内嵌 WebKit」，而这套形态（headless server + 浏览器 webui）在 Linux
> 桌面已经是默认（D6）。React Native 既不是省内存的原因，在桌面 Linux 上也不可用，在 Android 上
> 按公开基准也不比系统 WebView 轻。** 所以「迁移到 RN」不是降低内存的可行路径。

## 1. 问题拆解

原始提法：「把当前 UI 界面迁移到 React Native + headless server 上使用 webui，是否是可行的降低
软件运行时内存的方法？」

它其实是两件事：
- (A) 用 headless Go server + 浏览器 webui 取代「应用内嵌 WebView 窗口」。
- (B) 把当前 Preact 前端重写成 React Native。

只有 (A) 跟内存有关。(B) 是 UI 框架选型，跟运行时内存几乎无关。

## 2. 实测与仓库已有数据

### 2.1 仓库已提交的基线（webview 形态，另一台机器）

来源 `perf/memory-baseline-ci.json`、`perf/README.md:205-216`、本机 `perf-out/accept-1/metrics.json`：

| 指标 | 值 |
|---|---|
| webview 形态 idle PSS（CI / Xvfb） | **278.2 MB** |
| webview 形态 timer 态 PSS | 308.5 MB |
| 引擎地板（空白页 + http 载体） | **212.4 MB** |
| 应用侧可控空间 = 278.2 − 212.4 | ≈ 66 MB |

单次 `accept-1` 的进程拆分（mutter，idle PSS 263.3 MB）：

| 进程 | PSS |
|---|---|
| `WebKitWebProcess` | 123.8 MB |
| `server-webview`（Go + GTK/WebKit 进程内） | 87.2 MB |
| `WebKitNetworkProcess` | 52.3 MB |

→ 内嵌 webview 的成本主体是 **WebKit 的进程模型**（~212 MB 地板），不是 Go 后端，也不是前端 JS。

### 2.2 本次在 worktree 里实测的 headless 形态

同一台容器机、同一套 `smaps_rollup` PSS 口径（`scripts/measure-webview-memory.sh` 的同一指标）：

| 形态 | PSS | 进程数 |
|---|---|---|
| `serve --http-only`，无 UI 请求 | **24–26 MB** | 1 |
| 同上，带 `-tags embed_ui`（内嵌 699 KB singlefile UI） | **24 MB** | 1 |
| 同上，浏览器打开 UI 之后 | 29 MB | 1 |
| 浏览器冷启动 `about:blank` 基线（headless Chromium） | 410 MB | 12 |
| 同一浏览器里再开 Little Timer tab | +27 MB（437 MB） | 13 |
| **可归因总成本（server + 浏览器 tab 边际）** | **≈ 56 MB** | — |
| 若为这个 App 专门冷启动整个浏览器 | 466 MB | 13 |

> 口径提醒：2.1 的数字来自参考机/CI（Xvfb、mutter、更好的 GPU 栈），2.2 的数字来自本容器
> （headless Chromium）。绝对值不能逐字节对比，但量级与归因清楚：**去掉内嵌 WebKit 就省掉
> ~200 MB 的地板；剩下的 Go server 只有 ~25 MB。**

关键分辨：**浏览器是用户本来就开着的，还是为这个 App 冷启动的。**
- 已经开着浏览器 → 本 App 的边际成本 ≈ 25 MB(server) + 27 MB(tab) ≈ **56 MB**，相对 webview
  的 263–278 MB 是 ~4–5× 的下降。
- 必须为它单独拉起一个浏览器 → 466 MB，比 webview 还高。所以「浏览器为默认」成立的前提是
  用户桌面已有浏览器（Linux 桌面场景下基本成立）。

### 2.3 形态现状（不需要迁移就已经有了）

- Linux 桌面**默认就是 HTTP-only + 浏览器**：`docs/linux-packaging.md:141`（D6）、
  `packaging/little-timer-desktop`（`serve --port` + `xdg-open`）、
  `neo-src/internal/cli/args.go:78-80`（`defaultHTTPOnly()` 非 Windows 返回 true）。
  webview 只剩桌面菜单里的 `Desktop Action Webview`（`packaging/little-timer.desktop:16-21`）与
  Windows 默认形态。
- 前端在今天**已经**跑在纯浏览器里：`apiClientSingleton.ts:67,75-76` 非 Android 一律选
  `APIClient(window.location.origin)`；`ui.go:15-21,39-42` 提供 `/wails/runtime.js` 桩；
  同源相对 URL，无 base-url 改动。
- **唯一还是 webview 默认的是 Windows**（`defaultHTTPOnly()` 对 Windows 返回 false，
  WebView2 形态）。要在 Windows 上省内存，该动的是这个默认值，而不是 UI 框架。

### 2.4 React Native 这一半的事实

- RN 官方只支持 **Android / iOS**（`Platform.OS` 取值就是 `'android' | 'ios'`，Context7 取到
  reactnative.dev 文档）。桌面 Linux 无官方/成熟平台：`react-native-linux` 是 2026-09 才开的
  pre-alpha（M0 完成、M1 进行中，无 npm 发布、无 app template）；`react-native-windows` /
  `react-native-macos` 也是 out-of-tree 且版本落后/不受支持。
- RN 在 Android 的 PSS 基准（第三方，denext 对照）：RN/Expo **247–248 MB** vs Capacitor
  （WebView）**221–229 MB**；滚动后 RN 303–328 vs WebView 267–274。另一份 2026 基准：
  RN 0.76 idle **185 MB**/stress 310 MB（最快/最轻那档仍是原生）。
  → **RN 不比系统 WebView 轻**；RN 新架构还被官方明说「内存占用更高」。
- 当前 Android 形态是**系统 WebView**（`MainActivity.java:102-232`、`WailsPathHandler`，
  Go 侧不经 Gin，`main_android.go`）。改成 RN 是：把一整套 Preact UI（`assets/src`，402 模块，
  chart.js / daisyUI / Tailwind / i18n / VRT 测试）重写一遍，换来的是内存持平或上升。

## 3. 结论

1. **降低运行时内存的有效动作只有一个：别在进程内跑 WebKit。** 这在 Linux 已经做完（D6 默认
   headless + 浏览器），实测 server 端只剩 ~25 MB。
2. **「迁移到 React Native」不能降低内存**：桌面 Linux 没有可用的 RN 平台；Android 上 RN 不比
   系统 WebView 轻；而且它需要重写整个前端。
3. **真正还留着可省空间的地方是 Windows**：默认还是 WebView2 形态，把它切到 HTTP-only + 浏览器
   （复用同一套 `ui.go` + 已有 `embed_ui`）是唯一还没做的「去内嵌浏览器引擎」的开关。
4. 应用侧在 webview 形态下只剩 ~66 MB 可控空间（278.2 − 212.4），就算全抠到也远小于「换掉
   WebKit 进程模型」省下的 ~200 MB。

## 4. 未做/数据缺口

- 未测 Windows（WebView2 形态的真实进程树内存；无 Windows 环境）。
- 未测 Android 真实设备内存（adb 无设备）；Android 数字全来自第三方基准。
- 浏览器边际 27 MB 用 headless Chromium 测得；真实桌面 Firefox/Chrome 数值会不同，但量级一致。
- 浏览器界面对「用户没开浏览器」的场景没有收益——这是 D6 形态固有的前提条件，不是迁移能解决的。

## 5. 复现方式

- 测量脚本保留在 `/mnt/cache/tmp/opencode/lt-mem/`（未入库）：
  `probe_ab.sh`（http vs embed idle）、`probe_clean.sh`（server + 热浏览器边际）。
- 构建：`cd assets && pnpm run build`; `bash scripts/stage-embedded-ui.sh`;
  `cd neo-src && go build -tags embed_ui -o bin/server-embed ./cmd/server`。
- 无桌面机起服务需要 `--keystore file --key-file <path>`（`autokeystore` 在无会话时会 fail-fast）。
