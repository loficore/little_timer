# 大白话报告：React Native 在 Android 上为什么会比 WebView 还吃内存？证据够不够硬？

> 结论先行：
>
> 1. **机制上完全可能**。React Native（RN）是把一整套 JS 运行时、C++ 渲染层和原生 View 都塞进 App 自己口袋里；系统 WebView 是借系统自带的共享引擎，所以“RN 不一定比 WebView 轻”很正常。
> 2. **但“RN 一定比 WebView 吃内存”目前证据不够硬**。公开材料互相打架：有同行评审的大样本研究说 WebView 系（Ionic/Cordova）反而比 RN 更吃内存；也有 2025–2026 的第三方基准和 RN 自己的 issue 说 RN 新架构/Hermes 在涨内存。但没有一份研究做到“同设备、同功能、同口径、新版 RN vs 系统 WebView”。
> 3. 所以诚实说法是：**RN 不天然省内存，且新版 RN（Fabric + 新 Hermes）内存风险在变大；但它和 WebView 谁高谁低，要看 UI 复杂度、版本、设备和统计口径，现有证据不足以拍板。** 值得开 issue 系统研究，并按统一口径做 Linux / Windows / Android 的多候选 spike。

---

## 1. 先把两边的“内存账本”摊开

一提“内存”，容易被一个数字骗了：任务管理器/系统设置里看到的一个数，往往不是同一种东西。Android 上常用的是 **PSS**（按共享页比例分摊后的内存，看“这个 App 实际该背多少账”），也有直接看 RSS/Java Heap/Native Heap 的。不同文章口径不一样，结论就会打架。

### 1.1 WebView 方案的栈

Android 上的 WebView 通常是 **系统 WebView（Chromium）**。一次打开页面时，大致有这些账：

| 层 | 花在哪 |
|---|---|
| 外壳进程 | 你的 App 的 Java/Kotlin 进程，加 WebView 的 browser-side 对象 |
| 渲染进程 | 单独的 sandboxed renderer 进程（新版 Android WebView 多进程），里面是 Blink 引擎 |
| 页面模型 | DOM 树、CSSOM、样式表、布局树、事件监听、JS 对象 |
| JS 引擎 | V8 的 heap、JIT code、GC 预留 |
| 图形 | Skia 的绘制缓存、图层、GL/GPU 纹理、合成器缓冲 |
| 图片 | 解码后的 Bitmap 缓存 |
| 引擎代码 | Chromium/WebView 的 `.so` / APK 代码页 |

WebView 的“省”主要体现在**引擎是系统组件**：不用把 Chromium 打进 APK；引擎代码页在多个用 WebView 的 App 之间有机会共享（page cache / COW）；版本由系统/Play Store 统一更新。但注意，**共享的只是代码和引擎镜像**，每个 App 打开 WebView 仍然要养自己的 renderer 进程、自己的 DOM/V8/图片缓存。所以 WebView 不是“白送”，页面复杂时照样很重。

### 1.2 React Native 方案的栈

RN 应用（尤其是 0.7x+ 新架构，Hermes 为默认 JS 引擎）大致有这些账：

| 层 | 花在哪 |
|---|---|
| JS 引擎 | **Hermes**（默认）：JS heap、预编译字节码（HBC）、字符串表、GC 元数据 |
| 桥接/运行时 | **JSI + React Common / Fabric + Yoga**：C++ 侧的 Shadow Tree/Fiber 树、布局节点、TurboModule 注册表、HybridData（跨 JS/C++ 的生命周期对象） |
| 跨语言拷贝 | 字符串、数组、事件对象、属性在 JS ↔ C++ ↔ Java 之间传递时的临时缓冲和拷贝 |
| 原生 View 树 | 每个 RN 组件最终落成一个真实的 Android `View`/`ViewGroup`（文本、图片、列表项…），View 对象、layout 参数、监听器都占内存 |
| 图片/媒体 | RN 常用 Fresco 图片库，三层缓存（内存缓存、编码缓存、磁盘缓存）+ 解码 Bitmap |
| 原生库代码 | `libhermes.so`、`libreactnative.so`、`libjsi.so`、`libfbjni.so`、`libyoga.so` 等（ABI/构建不同，几 MB 到几十 MB 级别），加载进进程后计入 PSS |
| 调试/开发 | dev bundle、source map、日志缓冲、DevSupport 等（release 包小很多，但 debug 测量会被它污染） |

关键差别：**RN 的这整套东西是每个 App 自己打包、自己加载的**，没有“系统共享运行时”这一层。这和“WebView 借系统的 Chromium”在成本结构上就不一样。

---

## 2. 为什么 RN 可能反而更吃内存（机制逐条）

### 2.1 私有运行时，一份都省不掉

WebView 的 Chromium 引擎在系统里只有一份（更新也是系统负责），多个 App 用同一份库还有共享页/COW 的摊薄效应。RN 每个 App 都要带 Hermes + React Native 原生库 + 自己的 JS bundle 字节码，装几个 RN App，系统里就有几套私有运行时。**内存是 App 自己的，不是共享的。**

### 2.2 三套对象模型，不是一套

RN 不是纯原生，也不是浏览器，它同时维护：

1. JS 侧的 React 组件树和 state；
2. C++ 侧的 Fabric Shadow Tree / Yoga 布局树；
3. Android 侧真实的原生 View 树。

这带来两个额外成本：

- **重复表示**：一个组件的信息在 JS、C++、原生 View 里各有一份，跨边界还要做属性/字符串/事件对象的拷贝。
- **三份生命周期**：任一层没及时释放，内存就挂着。JS 侧 GC 之后，C++ 的 Shadow 节点和原生 View 可能还活着；Fabric 下还出现过 HybridData 清理不及时导致的内存不回收问题（见 §3.2 的 RN issue）。

对比之下，WebView 里只有 DOM/CSSOM/JS 一套页面模型（Chromium 内部当然也有多套结构，但它是为浏览器长跑优化的），RN 则多了一层跨语言的 C++ 渲染桥。

### 2.3 Hermes 的内存取舍

Hermes 的设计目标是**启动快、包小**：它把 JS 提前编译成字节码（HBC），不靠 JIT。代价是：

- 字节码和堆结构常驻内存，内存回收策略比 V8 更“保守”，堆碎片可能更明显；
- 字符串表示、对象布局和 V8 不同，某些负载下单位 JS 对象的内存更高；
- RN 0.85 换了新 Hermes 之后，社区已报告同一 App 内存比 0.83 高约 **25–30%**（GitHub issue #57059，启动时约 370 MB → 480 MB，结束时约 560 MB → 720 MB）。

注意：这是 RN 版本内部对比，不是 RN vs WebView，但它证明“RN 运行时本身的内存特性会随版本明显变化”，不能拿老版本的数拍板。

### 2.4 原生 View 也是要花钱的

RN 的 `Text`、`Image`、`View` 不是画出来就完，它们背后是真实的 Android View。列表长、页面层级深、动画多时，View 树的 measure/layout 对象、监听器、Bitmap 全在原生堆里。WebView 那边是 DOM 节点 + Blink 布局对象，两者谁重取决于页面结构——但 RN 的 View 树**叠在** JS 堆和 C++ 树之上，三层一起算总账。

### 2.5 图片缓存和 Native Heap

RN 默认用 Fresco，内存缓存、编码缓存、解码后的 Bitmap 都在 Native Heap（或 Java 堆外），图片多/列表滚动多时很容易成为大头。WebView 也有图片解码缓存（Blink/Skia），但通常更集中、受页面生命周期管理。这一项两边都可能高，取决于 App 怎么用图片。

### 2.6 开发包 vs 发布包

很多博客/基准不写清楚测的是不是 release 包。debug 包带 DevSupport、source map、更多日志、未压缩资源，内存会明显偏高。RN 的 debug 尤其容易比 WebView 的 release 模式“看起来”高很多。

### 2.7 新架构（Fabric + 新 Hermes）的“副作用”

新架构把旧的异步 Bridge 换成同步的 JSI/Fabric，性能（掉帧、启动）通常更好，但运行时结构更重、C++ 对象更多。RN 0.86 的 issue #57198 报告：在 Fabric 下反复进出某个组件很多的页面，卸载后内存不回收，`dumpsys meminfo` 能看到同一 PID 的 Native 内存持续上涨，作者怀疑是 Hermes 堆碎片。这类问题会让“RN 内存更高”在新版本上更容易出现。

### 2.8 反过来，WebView 什么时候更重？

- 页面大、DOM 深、CSS 动画/复杂布局多时，Blink 的 DOM/样式/布局/合成开销可以远超 RN 的小页面；
- WebView 版本旧、系统 WebView 被厂商定制或没更新；
- 同一 App 里多个 WebView 实例/页面没释放；
- 老的 Ionic/Cordova 应用打包了一整套框架 JS，页面还没显示就先加载一堆代码。

这也是为什么老的学术研究反而得出“WebView 系更费内存”的结论（见下）。

---

## 3. 现有证据逐条审计：够不够硬？

### 3.1 同行评审 / 学术研究

| 来源 | 类型 | 关键数字 | 能证明什么 | 局限 |
|---|---|---|---|---|
| Biørn-Hansen 等，*An empirical investigation of performance overhead in cross-platform mobile development frameworks*，EMSE 2020（Springer，DOI 10.1007/s10664-020-09827-6） | 同行评审，6 款 Android 设备（Android 6–8），release APK，Android Studio Profiler，约 16,290 个数据点 | 空闲 PreRAM 均值：原生 49.5 MB、**RN 57.7 MB**、**Ionic 93.8 MB**、Flutter 101.7 MB；忙时 RAM 均值：原生 55.0、RN 62.2、Ionic 105.7 | **和“RN 比 WebView 费”相反**：WebView 系 Ionic 的空闲内存约为 RN 的 1.6 倍，且方差最大 | 年代早（Android 6–8、RN 旧架构、Ionic/Cordova 旧版）；Profiler 采样口径与 `dumpsys meminfo` PSS 不同；不是“最新 RN vs 最新系统 WebView” |
| SCITEPRESS 2019 论文（scitepress.org/PublishedPapers/2019/78380/78380.pdf） | 会议论文 | 启动内存：Ionic/Cordova 约为原生 10 倍，RN 约 5 倍 | 也是 WebView 系比 RN 更费（启动阶段） | 老版本、只看启动 |
| Oliveira 等，*Analyzing the Resource Usage Overhead of Mobile App Development Frameworks*，EASE 2023（ACM DOI 10.1145/3593434.3593487） | 同行评审，Flutter/RN/Ionic vs 原生，10 个基准 | 全文被 ACM 403 挡住，**具体内存/能耗表未取得，暂不引用结论** | 说明学界仍在做同类横向研究，后续应取全文补进证据表 | 尚未核对全文，不作论据 |
| *Workload-Dependent Performance of React Native's New Architecture on Android*，MDPI 2026 | 同行评审，RN 0.81.5 Legacy vs New Architecture，3 款真机 | 主要测调度延迟、滚动帧率、Kotlin 调用延迟；不提供内存横向对比 | 说明新架构是性能权衡，不是“全面更优” | 不解决内存对比问题 |

**学术侧的小结**：能找到的、方法学较扎实的同行评审研究（虽然是旧版本）给出的结论是 **WebView 系（Ionic/Cordova）比 RN 更吃内存**。这直接说明“RN 比 WebView 费内存”不是学术界的定论。

### 3.2 RN 官方仓库的真实 issue（能证明 RN 自己的内存风险）

| 来源 | 内容 | 局限 |
|---|---|---|
| react-native issue #57059（2026） | 同 App 从 RN 0.83.9 升到 0.85.3（新 Hermes），启动内存 ~370 → ~480 MB，结束 ~560 → ~720 MB，约 +25–30% | 单一 App 版本回归，不是 vs WebView |
| react-native issue #57198（2026，0.86.0-rc.3） | Fabric 下反复卸载/加载大页面后内存不回收，Hermes heap 碎片；`dumpsys meminfo` 同一 PID 的 Native 内存持续上涨 | 特定 bug 场景，不代表所有 RN App |

### 3.3 第三方博客 / 厂商 benchmark（软证据）

| 来源 | 数字 | 问题 |
|---|---|---|
| denext.dev 对比 | RN/Expo PSS 247–248 MB vs Capacitor（WebView）221–229 MB；滚动后 RN 303–328 vs WebView 267–274 | 博客，单 App/单设备；构建模式、WebView 版本、测量方式不透明；但方向是 RN 略高 |
| jonesconsortium 基准 | RN 0.76 idle 185 MB / stress 310 MB | 只有 RN 绝对值，没有同条件 WebView 对照 |
| 其他 benchmark（crossminiapp 等） | 口径各异 | 多数无原始 dump、无脚本可复现，不能当硬证据 |

### 3.4 审计结论：不够硬

把上面放一起看，能站住脚的只有两句：

1. **RN 不比系统 WebView 天然省内存**（因为 RN 把运行时私有化了，且新架构有真实的内存回归/泄漏案例）。
2. **WebView 也不天然比 RN 省内存**（旧学术研究里 Ionic/Cordova 明显更高；重页面时 Blink 也可能更重）。

但“**在 Little Timer 这种场景下，RN 会比系统 WebView 高多少**”没有答案，因为现有证据存在三个缺口：

- **缺同条件对照**：没有同设备、同功能、同 release 构建、同版本（RN 新架构 + 当前系统 WebView）的对照实验；
- **缺口径统一**：PSS / RSS / Java Heap / Native Heap / 是否含 WebView renderer 进程 / 是否含共享页，各家不一致；
- **缺内存栈拆分**：不知道多出来的部分是 Hermes heap、C++/Fabric、原生 View、图片缓存还是代码页，也就没法判断能不能优化、会不会随页面复杂度失控。

所以：**证据不够硬，应该开 issue 系统研究，并开小 spike 实测。**

---

## 4. 要把它测硬：统一口径与方法

### 4.1 对照实验怎么设计

- **同一份功能、三种实现**：
  1. Android 原生（Kotlin/Views 或 Compose，作为内存地板基线）；
  2. React Native（release、Hermes、新架构 on；可加一组旧架构/旧 Hermes 对照）；
  3. WebView（系统 WebView，最小 Android 外壳加载同一套 web 页面；可对照 Capacitor 或当前 Wails 形态）。
- **页面复杂度分三档**，避免只测空壳或只测极端页面：
  - L1 空壳/单页；
  - L2 典型计时器页（Little Timer 的主界面：计时、按钮、i18n 文案）；
  - L3 中等复杂页（100 项列表 + 图表 + 定时刷新/动画，覆盖列表滚动与图片）。
- **设备至少两档**：低端机（2–4 GB，Android 10–12）+ 中高端机；记录系统 WebView 版本、Android 版本、RN/Expo 版本、Hermes/新架构开关、是否 release、ABI。
- **阶段**：冷启动到首帧 → idle 30s → 交互（滚动/切换/动画）→ 返回/卸载页面 → 后台/回前台 → 连续进出 10 次（查泄漏/碎片）。

### 4.2 测什么、怎么测

| 平台 | 工具 | 指标 |
|---|---|---|
| Linux 桌面 | `/proc/<pid>/smaps_rollup` 汇总整棵进程树 | PSS（主指标）、RSS、Private Dirty、Swap |
| Windows | `Get-Process`（WorkingSet64/PrivateMemorySize64）、`Get-Counter`、必要时 ETW/VMMap | Private Working Set、Working Set、Commit；注意 WebView2 有共享 runtime 进程，要单独说明是否计入 |
| Android | `adb shell dumpsys meminfo <pkg>` / `<pid>`、`dumpsys meminfo -d`、`ps -A` 找 renderer/sandbox 进程；应用内 Hermes `HermesInternal` 堆统计（若可用） | Total PSS，并拆分 Java Heap / Native Heap / Code / Graphics / Stack / Private Other / System；WebView 的 renderer 进程单列后合计 |

所有 spike 都要求：**固定脚本 + 原始输出落盘 + 机器/版本元数据写进报告**，否则只能算软证据。每份报告至少给出：idle PSS、交互峰值 PSS、卸载后回落值、冷启动 10 次前的基线。

---

## 5. 多平台候选框架矩阵（内存 × 生态成熟度 × 易用性）

### 5.1 候选清单（按“一码三端 Linux/Windows/Android”筛）

| 候选 | 语言/绑定 | Linux | Windows | Android | 许可证（需确认） | 内存栈要点 | 生态成熟度（初判） | 主要风险 |
|---|---|---|---|---|---|---|---|---|
| **Qt 6 + MIQT** | Go + Qt（C++ 绑定） | 强 | 强 | **可行**（MIQT 有 Android 构建支持；Qt 官方 Android 文档也列了 Qt Widgets） | Qt 多数模块 **LGPLv3**（动态链接 + 附声明/源码要约）；MIQT **MIT** | QtCore/Gui/Widgets 或 Quick/QML + 平台插件 + 光栅/OpenGL 绘制 | Qt 很成熟；MIQT 社区小但活跃（v0.15.0） | LGPLv3 合规流程；Go 绑定覆盖的 Qt 模块有限；Android 上 Widgets 体验/打包需实测；VRT/无头截图要自建 |
| **Gio** | 纯 Go | 强 | 强 | 强（官方支持） | Unlicense OR MIT | Go runtime + 即时模式 UI + GPU 绘制 + 文本 shaping/字体 | 中等（官方支持全平台，社区较小） | 控件要自己搭/找扩展；无障碍、输入法、系统集成需验证 |
| **Fyne** | 纯 Go | 强 | 强 | 强（移动端支持） | BSD-3-Clause | Go runtime + Canvas/OpenGL + 字体/主题 | 中等偏上（Go 生态里最知名） | 视觉风格/复杂控件/性能上限待测；移动端成熟度需实测 |
| **Slint** | Rust / C++（JS 有但移动端看 Rust） | 强 | 强 | Rust/C++ 支持 Android | GPLv3 / 商业授权（需法务确认，影响 Apache-2.0 项目） | 轻量运行时 + 自绘/GPU + 声明式 UI | 中等，商业公司维护 | 许可证先过；Go 无官方绑定（要么 Rust/C++ 重写侧车，要么 FFI） |
| **Compose Multiplatform** | Kotlin | 强（JVM） | 强（JVM） | 原生强（Android） | Apache-2.0 | JVM + Skiko/Skia + Compose 运行时 | 很强（JetBrains/Android 生态） | 桌面 JVM 常驻内存可能偏高（需实测）；与 Go 后端跨进程/网络集成 |
| **Flutter** | Dart | 强 | 强 | 强 | BSD-3-Clause | Flutter engine + Dart VM + Skia/Impeller | 很强 | 桌面/移动内存下限历史上不低（需实测）；引入全新语言/生态 |
| **Avalonia** | C# / .NET | 强 | 强 | 移动支持（需确认成熟度/版本） | MIT | .NET runtime + Skia + Avalonia 渲染 | 中等偏上（.NET 桌面） | .NET 运行时内存、Android 成熟度待测；引入 .NET 栈 |
| **GTK4 / gotk4** | Go（gotk4）/ C / Rust | 强 | 可用（MSYS2，见仓库文档） | **弱/基本不可用** | LGPL | GLib/GTK4 + Pango/Cairo/Gsk | 成熟（Linux） | 不满足 Android 覆盖；不再作为“一码三端”主候选 |
| **egui / iced** | Rust | 强（egui/iced） | 强 | egui 有移动实验路线，iced 基本桌面 | MIT/Apache | Rust + GPU 渲染 | 中等 | Android 不成熟；Rust 重写成本 |
| **React Native** | JS/TS | **无成熟平台**（react-native-linux pre-alpha） | out-of-tree，非官方 | 强（官方） | MIT | Hermes + JSI/Fabric + Android Views + Fresco | Android 生态很强，桌面覆盖失败 | 桌面 Linux 不满足；Android 内存证据本身有争议；需重写 Preact 前端 |
| 现形态（WebView 系） | Preact + 系统 WebView / WebKit | 已实测 webview 263–278 MB；默认已切 HTTP+浏览器 | WebView2 默认 | 系统 WebView | 现仓库 Apache-2.0 | 见 §1.1/前序报告 | — | 作为**对照基线**，不是候选 |

> 说明：
> - 上面是**初筛矩阵**，成熟度/内存结论都标了“待测/待确认”，不要把初判当实测结果。
> - Qt Widgets 在 Android 上“能跑”和“体验/生态成熟”是两回事；Qt Quick(QML) 才是 Qt 移动端的主路线，但 Go 绑定/重写成本要另算，spike 里要分别看。
> - 许可证：仓库是 Apache-2.0，LGPLv3 动态链接通常可兼容（需附 LGPLv3 文本、Qt 声明、可替换库和源码/书面要约）；Slint 的 GPLv3 需单独评估。前序研究已确认未找到 Qt 针对合规开源项目的公开诉讼/警告案例，但合规义务仍在。

### 5.2 三个评价维度怎么打分

| 维度 | 具体指标 |
|---|---|
| **内存占用**（建议权重 40%） | Linux idle/交互峰值 PSS、Windows Private Working Set/Commit、Android Total PSS + 分项（Java/Native/Code/Graphics）；是否随页面复杂度线性增长；卸载/后台是否回落；冷启动基线 |
| **生态成熟度**（30%） | 三端官方支持级别与版本节奏；发行/维护活跃度；文档与 issue 响应；系统集成能力（托盘、通知、单实例、文件对话框、自启动、深链、输入法、无障碍）；打包与签名（deb/rpm/AppImage/MSIX/APK）；图表/i18n/主题等现成组件；许可证兼容性 |
| **易用性**（30%） | 现有团队/代码库衔接（Go 后端、Preact 32k 行/204 文件的迁移量）；工具链安装与跨平台构建难度；调试/热重载/无头截图与 VRT 可行性；CI 成本；构建时间与产物大小；API 心智负担 |

### 5.3 Spike 矩阵（建议分批）

| 阶段 | 平台 | 候选 | 产出 | 现实约束 |
|---|---|---|---|---|
| **S0（本 issue）** | 文档 | 全部 | 本报告 + 内存栈清单 + 测量脚本规范 + 统一页面定义 | 现在就能做 |
| **S1（Linux，可立即做）** | Linux（容器/宿主 Xvfb） | 先做 3 个短名单：**Gio、Fyne、Qt Widgets(MIQT)**；如有余力加 Gio 对照 GTK4/WebView 基线（已有 263–278 MB） | 每个候选：L1/L2/L3 页面 idle+交互 PSS、构建/打包体验、系统集成清单 | 容器有 Go/Qt/Xvfb；无需外部设备 |
| **S2（Android）** | 真机（低端+中端各一） | 短名单里通过 Linux 门槛的 + RN（对照）+ 原生（地板）+ 当前系统 WebView | release APK 的 `dumpsys meminfo` 分项、渲染进程合计、10 次进出回收测试、生态/易用评分 | **当前容器没有连接设备、没有 emulator/system-image**；需要接真机（USB/无线调试）或云真机（Firebase Test Lab/BrowserStack 等） |
| **S3（Windows）** | Windows 主机/VM | 同上短名单 | WebView2 形态基线、候选的 Private Working Set/Commit、安装包/托盘/通知体验 | **当前环境没有 Windows**；需要 Windows 机器/VM/CI runner |
| **S4（收口）** | 文档 | — | 综合打分表 + 推荐方案 + Qt LGPLv3 合规清单/许可台账 | — |

> 说明：每个 spike 都要有明确时间盒和“只验证关键问题”的最小原型（L1/L2/L3 三屏，不重写全部 UI）。先过 Linux 内存门槛（idle PSS < 100 MB 是目标线）再进 Android/Windows，避免在重平台上白花时间。

---

## 6. 建议的 GitHub Issue 草案

标题建议：

> `research: UI 运行时跨平台选型 — 内存栈、生态成熟度与易用性对比（Linux/Windows/Android）`

正文要点（可直接贴 issue）：

- **背景**：当前 UI 为 Preact + WebView/WebKit；Linux 默认已切 HTTP-only + 浏览器（server 实测 24–29 MB PSS），webview 形态 263–278 MB（引擎地板 212 MB）。目标：Linux 桌面 <100 MB，同时覆盖 Android（及 Windows），寻找综合最优替代方案。
- **问题**：先前基于第三方基准认为“Android 上 RN 不比系统 WebView 轻”，但证据审计发现现有公开材料不一致（EMSE 2020 等旧研究显示 Ionic/Cordova > RN；RN 新架构/Hermes 有内存回归 issue），且缺同条件对照与内存栈拆分，不能拍板。详见 `docs/research-rn-android-memory.md`。
- **任务**：
  1. 建立统一测量规范（PSS / Private Working Set / `dumpsys meminfo` 分项；冷启动/idle/交互/卸载/10 次循环）；
  2. Linux spike：Gio、Fyne、Qt Widgets(MIQT)（+ 现有 WebView 基线）；
  3. Android spike：真机 release APK 实测（RN vs 系统 WebView vs 原生；短名单候选），记录 WebView/RN/Hermes/新架构版本；
  4. Windows spike：候选框架 + WebView2 基线（Private Working Set/Commit）；
  5. 生态成熟度与易用性清单（系统集成、打包、工具链、迁移成本、许可证）；
  6. 汇总推荐与风险（含 Qt LGPLv3 合规台账）。
- **候选**：Qt 6 + MIQT、Gio、Fyne、Slint（许可证待评估）、Compose Multiplatform、Flutter、Avalonia、GTK4/gotk4（Android 弱）、egui/iced（Android 弱）、React Native（桌面 Linux 无成熟平台）、WebView 系（对照组）。
- **不在范围**：完整重写 Preact UI；iOS；性能/帧率之外的深度基准（可作为后续）。
- **阻塞项/需要资源**：Android 真机或云真机；Windows 主机/VM；若做 Qt Android，需要 Android NDK/Qt Android 工具链验证。
- **验收**：每个候选一张固定模板的实测表（原始 dump + 版本元数据），一页综合评分与推荐。

---

## 7. 和已有 Qt spike 计划的关系

此前已经写好一份 Qt Widgets(MIQT) 的 Linux 最小窗口 spike 计划（`docs/superpowers/plans/2026-12-31-qt-widgets-spike.md`，本地未提交）。它可以作为本文 S1 里的 **Qt 候选 lane** 直接复用，不需要作废；但建议：

1. 先确认 issue 的候选短名单和统一测量规范，再按统一模板产出，避免只测得“能起窗口”却没有可比的 PSS 数据；
2. 把“Linux <100 MB 门槛”纳入 spike 结论，而不是只看 Qt 能不能跑；
3. Android/Windows 的实测明确依赖真机/主机资源，先把阻塞写在 issue 里，不要假装有数。

---

## 8. 附：现有仓库/实测线索（便于回溯）

- 前序报告：`docs/research-ui-runtime-memory.md`（headless server 24–29 MB PSS、webview 263–278 MB、Linux 默认形态 D6 等）。
- 现有 Android 形态：`android/app/src/main/java/com/littletimer/MainActivity.java`（系统 WebView + Wails bridge）。
- 现有前端：`assets/src/`（204 文件约 32k 行，10 页面、chart.js、i18n）。
- 现有内存测量工具链：`scripts/measure-webview-memory.sh`、`scripts/webview-headless.sh`、`scripts/check-memory-budget.py`。
