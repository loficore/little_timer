# WebView 性能/内存测量

这里的文件是**口径与阈值**，不是测量结果。原始数字只进 `perf-out/`（已 gitignore）
或 CI artifact，不写进仓库文档。

## 怎么跑

```bash
# 1) 构建核心（-tags "webview,embed_ui"）与窗口（-tags "webview"）两个二进制
just webview-build                  # 产物 neo-src/bin/server-webview + neo-src/bin/little-timer-ui
# 4.1 开发包的机器（Ubuntu 24.04 / Fedora 43+）：
WEBVIEW_TAGS=webview,webkit41 just webview-build

# 2) 固定场景测量（默认 auto：先 Mutter，起不来回退 Xvfb）
just webview-memory                 # = smoke 场景，产物在 perf-out/memory-<时间戳>/

# 单独跑 / 指定场景与显示后端
scripts/measure-webview-memory.sh --scenario smoke --display xvfb --out perf-out/memory-smoke
scripts/measure-webview-memory.sh --scenario soak  --display mutter --out perf-out/memory-soak

# 引擎地板：窗口只加载空白页（LT_WEBVIEW_URL → data: URL），不 seed 不点计时，
# 只跑 cold_idle(10s) + idle(20s)。用于把 WebKit 自身的固定开销与应用可控内存分开。
scripts/measure-webview-memory.sh --scenario floor --display mutter --out perf-out/floor

# 带壁纸的引擎地板：壁纸拷进临时 http 目录，floor 页用 background-image +
# background-size: cover 铺满窗口，environment.wallpaper 记文件名（无则 none）。
# 壁纸版必须走 http 载体；要和它比边际成本，基线也强制走 http（见下）。
scripts/measure-webview-memory.sh --scenario floor --display mutter \
    --wallpaper ~/.config/little_timer/wallpapers/<id>.jpg --out perf-out/floor-wallpaper
LT_FLOOR_CARRIER=http scripts/measure-webview-memory.sh --scenario floor \
    --display mutter --out perf-out/floor-http        # 同载体、无壁纸的对照

# app 场景的页面 URL 可覆盖（--app-url，默认等于 embed 二进制的 defaultAppURL）。
# 只接受 http/https、只配 smoke|soak；归因实验就是靠它让页面加载带临时开关的 URL
# （临时开关本身不进仓库，用完即回滚——仓库里没有可照抄的开关）。
scripts/measure-webview-memory.sh --scenario smoke --display mutter \
    --app-url 'http://127.0.0.1:8080/?runtime=webview' --out perf-out/memory-smoke
```

`floor` 场景的 `environment.page=floor`（应用场景是 `page=app`），`summary` 只有
`idle_pss_mb` / `idle_cpu_pct`，没有 timer 键；顶层 `time_to_ready_ms` 是从脚本启动到
主窗口出现的时间。若某个 WebKitGTK 版本拒绝 `data:` 顶层导航，脚本会自动回退到临时
`python3 -m http.server` 承载同一张 floor 页，产物里同样记录 `page=floor`。
`LT_WEBVIEW_URL` 是 `-tags "webview,embed_ui"` 二进制上的测量/调试钩子，生产不设置时
行为不变。`floor` 场景用它加载空白页；`app` 场景默认不设置（走二进制的 `defaultAppURL`），
需要时用 `--app-url URL` 覆盖（只接受 http/https，且只配 smoke|soak）。

参考机口径是 mutter + `WEBKIT_DISABLE_DMABUF_RENDERER=1`。`webview-headless.sh` 只在
Xvfb 路径自动设这个变量，mutter 路径要自己 export：不设时本机同场景实测 `timer_cpu_pct`
约为设了之后的两倍，而 idle 阶段 CPU 不变——这是渲染路径差异（GPU/dmabuf vs 共享内存），
不是应用变重，两组数字不可混用。

floor 页有两种载体，`environment.carrier` 记录实际用的那一种：

- `data`（默认）：内联 `data:text/html,...`，零额外进程，是历史基线用的口径；
- `http`：`python3 -m http.server` 承载同一张 floor 页。壁纸是独立资源，`data:` URL
  引用不到，所以 `--wallpaper` 强制 `carrier=http`；`LT_FLOOR_CARRIER=http` 可以不配
  壁纸也走 http，用来做同载体对照。**跨载体比较没有意义**（见「已知结论」）。

`just webview-build` 需要宿主有 GTK3/WebKitGTK 的开发包与 `pkg-config`。宿主只有运行时、
没有 devel 包时，可以把 `PKG_CONFIG_PATH` / `PKG_CONFIG_SYSROOT_DIR` 指到一个与本机
WebKit 版本一致的开发 sysroot 上再构建；不要在仓库里写死任何本机路径。

测量前确认 `127.0.0.1:8080` 空闲（embed webview 的 URL 固定 8080）。

Xvfb 路径下 `webview-headless.sh` 会默认导出 `WEBKIT_DISABLE_DMABUF_RENDERER=1`：
软件 X 没有可用的 dmabuf/EGL 路径，WebKitGTK 启动时会在 `webview_navigate` 里偶发
SIGABRT（CI 上稳定复现过）。`measure-webview-memory.sh` 对启动失败最多重试 3 次。

产物结构：

```
perf-out/memory-<时间戳>/
  samples.csv   metrics.json  screenshots/  app.log  display.env
```

## 指标口径

- 主指标 PSS（`/proc/<pid>/smaps_rollup` 的 `Pss:`），按阶段取后 50% 样本的中位数；
  应用合计 = `server-webview` + `little-timer-ui` + `WebKitWebProcess` +
  `WebKitNetworkProcess`（+ `WebKitGPUProcess`，存在时）。桌面合成器（Mutter / Xvfb）
  单独记录，不计入合计。
- USS 用 `Private_Clean + Private_Dirty + Private_Hugetlb`；RSS 只作辅助，不能单独下结论。
- CPU = `/proc/<pid>/stat` 的 `utime+stime` 差分 / 墙钟 / `CLK_TCK`。
- 进程每次采样都按 PPID 重新遍历，并按 `/proc/<pid>/exe` 的文件名归类
  （`comm` 会被截断到 15 字符）。
- `summary.by_process`：idle 阶段按进程的 `pss_mb` / `cpu_pct`，口径与 summary 相同
  （后 50% 样本、逐进程求中位数），按 PSS 降序。只含上面那组应用进程（合成器不在内），
  样本稳定时各项之和与同一阶段的 `idle_pss_mb` 一致，用来回答「Go 后端 vs 各个
  WebKit 进程各占多少」。`measure-webview-memory.sh` 总是带上它；单独跑
  `memory_report.py` 时需要显式加 `--process-breakdown`。
- `cold_idle` 只记录、不参与 summary（首帧/冷启动噪声）。
- 斜率 `soak_slope_mb_per_min` 只在 `--scenario soak` 输出；smoke 的几十秒窗口算斜率
  没有意义，输出 `null`。

## 环境与可比性

`metrics.json` 的 `environment` 记录 `display`（mutter|xvfb）、`build`、
`webkit`、`screen`、`window`、`runner`、`commit`、`page`、`carrier`（floor 页载体
data|http|none）、`wallpaper`（文件名|none）。只有这些字段全部一致的两次测量
才允许互相比较；`check-memory-budget.py` 硬校验 `runner` / `display` / `build` /
`webkit` / `carrier` / `wallpaper` 六项，不匹配时直接报「不可比」并退出 2，不产出
假回归（旧 baseline 缺 `carrier` / `wallpaper` 时跳过这两项，保持兼容）。其余字段
（尤其 `page`）需要人眼确认——拿 data: 载体的 floor 去比 http 载体的
floor-wallpaper 就是假回归。

- 参考机（真实桌面 + GPU + Mutter）：跑 soak，绝对值与 10 分钟斜率只在这里下结论。
- CI（ubuntu-latest + Xvfb + 软件渲染）：跑 smoke，只做相对趋势。Xvfb 路径默认
  `WEBKIT_DISABLE_DMABUF_RENDERER=1`（见上）；如果这个开关丢失，WebKit 会退回坏的
  dmabuf/EGL 路径，`timer_cpu_pct` 会从个位数跳到 80% 以上、PSS 多出约 200 MB——
  这属于环境回退，先查环境再谈回归。

## 预算检查与 CI 门禁

```bash
python3 scripts/check-memory-budget.py METRICS BASELINE [--max-regression 0.15] [--advisory]
```

- 相对回归：默认阈值 15%（`perf/memory-budget-ci.json` 的 `max_regression_pct`）。
- 绝对上限：`ceilings`（`timer_cpu_pct`、`soak_slope_mb_per_min`）。
- `--advisory`：超限也只 WARN、退出 0。CI 首版就是 advisory。

`perf/memory-budget-ci.json` 是 CI 环境的阈值与期望环境标签。
`perf/memory-baseline-ci.json` 是 CI 基线，**由维护者从一次 CI 产物人工确认后提交**。
当前基线取自 2026-12-08 `main` 的运行（Xvfb 路径默认关闭 dmabuf 之后的口径），
只记录 PSS 两项：`timer_cpu_pct` 在 CI 上受渲染路径影响太大（正常是个位数，
dmabuf 回退时会跳到 80% 以上），所以不放进相对门禁，由 `ceilings` 兜底。

Bootstrap 流程（换 runner 镜像、WebKit 大版本变化或首次接入时）：

1. 跑一次 `webview-perf` workflow，取 `perf-out/ci` artifact 里的 `metrics.json`；
2. 人工审阅 summary 与 environment，确认没有明显异常（建议连着看 3 次）；
3. 把它作为 `perf/memory-baseline-ci.json` 提交（metrics.json 的子集即可，
   至少包含 `scenario`、`environment`、`summary`）。

更新基线同样走 `workflow_dispatch` 触发 + 人工审阅后提交，不在 PR 里顺手改。
门禁先 advisory：`webview-perf` 不是 `main` 的必需检查，预算步骤带 `--advisory`
只 WARN，所以超限不拦合并；而装包/构建/测量脚本这类基础设施失败会让 job 变红，
不会被 `continue-on-error` 吞成绿色。连续两周数据稳定后，再把它加进必需检查。

## 已知结论（2026-12）

这些方向已经用同一套秤量过，收益低于门槛，不要重复投入：

- **引擎地板**：空白页（`--scenario floor`）与完整 UI 的 idle PSS 差值，才是应用侧
  可优化空间；WebKit 进程模型占大头，内存优化有上限。先看地板，再决定投多少。
- **带壁纸场景**：一张 1200×1893 的 JPEG 铺在 floor 页上，同载体（http）比无壁纸
  多的是个位数到十几 MB，量级就是那张图解码后的位图（1200×1893×4B ≈ 9 MB），落在
  `WebKitWebProcess` 里。所以「无壁纸基线」确实偏低，但壁纸不是主要成本。
  真正要小心的是**载体**：同一张空白页从 `data:` URL 换成本地 http，
  `WebKitNetworkProcess` 的记账会多出约 10–30 MB（高负载本机测得的观测区间，
  参考机复测前只作量级参考；方向——http 更高、区间不重叠——是稳的，具体差值没定）。
  所以壁纸的边际成本只能用 `LT_FLOOR_CARRIER=http` 的同载体 floor 做基线，
  `environment.carrier` 记载体，跨载体一律不可比。两种成本都只体现在单个进程上，
  而总 PSS 的组间中位数会被环境漂移（负载、页缓存）一起抬动十几 MB，判定收益优先看
  `by_process` 的进程级增量。
- **`backdrop-filter` 裁剪**：在参考机（GPU 合成）上去掉时钟玻璃、内容面板、
  顶栏/底栏的模糊，`timer_cpu_pct` 的变化都在测量噪声内。软件渲染（Xvfb）下它确实
  贵，但那是 CI 口径，不是参考机结论。
- **七段管整块 `drop-shadow`**：去掉后收益低于 1 个百分点门槛；数字的发光主要由
  `.seven-segment-seg.is-on` 的段级 `box-shadow` 提供，现状保留。
- **字体子集**：把两个 CJK woff2 压到原来的约十分之一，PSS 只省个位数 MB；未启用，
  仓库继续用完整字体（生僻字/字形回退风险也不值得为这点收益背）。
- **计时态 CPU 归因（时钟数字重画 vs 每秒 JS）**：临时把时钟数字冻成固定 `"25:00"`
  （页面侧临时开关 `?freezeClock=1`，测完回滚、不合并），同机同构建各测 3 次取中位数：
  `timer_cpu_pct` 11.0% → 9.2%，两组取值区间不重叠；降幅全部落在 `WebKitWebProcess`
  （7.0% → 5.1%），Go 侧的 `server-webview` 不动（4.0% → 4.1%）；两组 idle CPU 同为
  0.7%，PSS 差异被环境漂移淹没、不作判据。也就是说：**下降集中在 `WebKitWebProcess`；
  「每秒重画一遍大号数字」只占计时态 CPU 的一小部分（约六分之一），剩余部分本实验无法
  精确拆分（含 SSE 状态推送、进度行每秒更新、合成成本等），不能整体记到 JS diff 账上。**
  **因此 CSS/绘制层面的省法确实到头了**（和上面 backdrop-filter / 发光 / 字体三条一致），
  要再降计时态 CPU 只能从每秒重渲染的数据流入手，不是继续改样式。
  当时的跑法（历史用法，开关已回滚，照抄不会冻结任何东西）：
  `scripts/measure-webview-memory.sh --scenario smoke --display mutter --app-url 'http://127.0.0.1:8080/?runtime=webview&freezeClock=1' --out perf-out/freeze-clock`

### 2026-12 资源优化轮（12 个任务）的结论

同一套秤量出来的、本轮已经做完并留下证据的方向。字节数都是产物文件的实际大小
（可复算），不是抽样估计。

- **首屏产物 4,281,660 B → 667,606 B（−84.4%）**，门槛「≤1.5 MB」达成。
  构成：音频 base64 → 外置 embed 资源（−68.9%，最大单项）；删 apexcharts（−622,082 B）；
  删 toml 运行时（−37,378 B）；删 SSE 前端死代码（−2,286 B）、清掉 apexcharts 残留样式（−1,721 B）。
  产物仍然是 singlefile，拆 chunk 没有做（见下一条）。
- **图表库收敛到 chart.js 一套**：apexcharts（621 kB min）已从依赖、lock、`node_modules`
  与产物中彻底移除，饼图迁到 chart.js `doughnut`（207 kB min）。饼图视觉差异已逐张人工
  复核（dark/light × desktop/390）。**不要**再把第二个图表库引进来。
- **i18n 去掉运行时 TOML 解析**：三份 TOML 换成构建期 JSON。收益 −37,378 B，未达
  计划里「≥100 kB」的门槛——那是计划对 toml 解析器体积的错误估计（实际入包约 35.5 kB
  min）。改动仍然保留：删掉的是启动期解析与一个运行时依赖，不是纯体积收益。
  `validate:i18n` 的 348 键覆盖已由 `lint:i18n`（读 JSON）+ CI 接手。
- **`/api/tasks` 子任务 N+1 消除**：批量查询后 limit=100 时 101 → 2 次 SQL（limit=1000
  时 1001 → 3），100 个任务实测中位 11.27 ms → 5.33 ms；批内 900 分批阈值是为兼容老驱动
  的 999 变量上限，当前驱动（32766）下不会被数据逼出来。
- **壁纸相关两项是结构性/防御性收益，harness 量不到 MB**：上传上限长边 2560 → 1920
  （既有 1200×1893 壁纸不受影响，只约束新上传的最坏情况 ≤14.7 MB 解码面）；
  新增 `/api/wallpapers/:id/thumb` 让画廊格子不再解码原图。**不要**把这些记成 PSS 收益。
- **SQLite 开 WAL + 还原前清 sidecar 是正确性修复**：DSN `_journal_mode=WAL` +
  `_foreign_keys=on` + `_busy_timeout`，池 4/4；`swapDatabase` 在 rename 前删 `-wal`/`-shm`。
  它的价值是消除还原时旧 WAL 回放的损坏风险，与内存/CPU 无关。
- **前端每秒 diff 收敛**（TimerClock 叶组件 memo、SevenSegment 键修复、DropdownSelect
  比较函数）：结构改进，VRT 像素差异集与改前逐条相同，没有独立的 CPU 数字。
- **CSS / 渲染层优化到此为止，不再投入**：本轮再次确认（backdrop-filter、七段管发光、
  字体子集、时钟数字重画四条同向），剩余的计时态 CPU 在每秒数据流与合成成本上，
  不在样式上；下一步若要动，只能从每秒重渲染的数据流入手。
- **同机同日 A/B（基线 `e3511b4` vs 本分支 HEAD，各 3 次）**：idle PSS 组中位数
  277.8 MB → 263.3 MB（−14.5 MB）；按相邻配对算三对差值是 −14.5 / −28.4 / −30.5 MB
  （配对中位 −28.4，均值 −24.5）。同一批的引擎地板（空白页 + http 载体）两版基本相同
  （212.4 vs 212.0 MB），所以**应用侧可控内存约 −14 MB 起、可能到 −28 MB，几乎全部落在
  `WebKitWebProcess`**（组中位 138.0 → 123.8 MB，对应 68 秒滴答音的解码缓冲不再常驻）；
  `server-webview` −3.9 MB（内嵌 bundle 小了 3.6 MB）。**组内极差（26 MB）比「≥20 MB」
  这个门槛本身还大，本机无法裁决 PSS 这一项**；能确定的是方向为负、且归因清楚。
  另外这条 A/B 跑的是隔离配置、**不加载壁纸**，壁纸泳道的收益不在这个数里（见上面壁纸那条），
  别把两条泳道的数加在一起说。
- **CPU**：idle CPU 0.9% → 0.1%（AI worker 不再空转写 SQLite）；计时态 CPU
  12.3% → 11.5%，没有变差（满足「不高于基线 +0.6pt」），但仍落在噪声地板内，
  **不要**把这点差异当收益。
- 逐次原始样本只在 `perf-out/`（已 gitignore），仓库里只留结论级表述。
