# WebView 性能/内存测量

这里的文件是**口径与阈值**，不是测量结果。原始数字只进 `perf-out/`（已 gitignore）
或 CI artifact，不写进仓库文档。

## 怎么跑

```bash
# 1) 构建 release/embed 形态（-tags "webview,embed_ui"）的二进制
just webview-build                  # 产物 neo-src/bin/server-webview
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
```

`floor` 场景的 `environment.page=floor`（应用场景是 `page=app`），`summary` 只有
`idle_pss_mb` / `idle_cpu_pct`，没有 timer 键；顶层 `time_to_ready_ms` 是从脚本启动到
主窗口出现的时间。若某个 WebKitGTK 版本拒绝 `data:` 顶层导航，脚本会自动回退到临时
`python3 -m http.server` 承载同一张 floor 页，产物里同样记录 `page=floor`。
`LT_WEBVIEW_URL` 是 `-tags "webview,embed_ui"` 二进制上的测量/调试钩子，生产不设置时
行为不变。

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
  应用合计 = `server-webview` + `WebKitWebProcess` + `WebKitNetworkProcess`
  （+ `WebKitGPUProcess`，存在时）。桌面合成器（Mutter / Xvfb）单独记录，不计入合计。
- USS 用 `Private_Clean + Private_Dirty + Private_Hugetlb`；RSS 只作辅助，不能单独下结论。
- CPU = `/proc/<pid>/stat` 的 `utime+stime` 差分 / 墙钟 / `CLK_TCK`。
- 进程每次采样都按 PPID 重新遍历，并按 `/proc/<pid>/exe` 的文件名归类
  （`comm` 会被截断到 15 字符）。
- `cold_idle` 只记录、不参与 summary（首帧/冷启动噪声）。
- 斜率 `soak_slope_mb_per_min` 只在 `--scenario soak` 输出；smoke 的几十秒窗口算斜率
  没有意义，输出 `null`。

## 环境与可比性

`metrics.json` 的 `environment` 记录 `display`（mutter|xvfb）、`build`、
`webkit`、`screen`、`window`、`runner`、`commit`。只有这些字段全部一致的两次测量
才允许互相比较；不匹配时 `check-memory-budget.py` 直接报「不可比」并退出 2，
不产出假回归。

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
- **`backdrop-filter` 裁剪**：在参考机（GPU 合成）上去掉时钟玻璃、内容面板、
  顶栏/底栏的模糊，`timer_cpu_pct` 的变化都在测量噪声内。软件渲染（Xvfb）下它确实
  贵，但那是 CI 口径，不是参考机结论。
- **七段管整块 `drop-shadow`**：去掉后收益低于 1 个百分点门槛；数字的发光主要由
  `.seven-segment-seg.is-on` 的段级 `box-shadow` 提供，现状保留。
- **字体子集**：把两个 CJK woff2 压到原来的约十分之一，PSS 只省个位数 MB；未启用，
  仓库继续用完整字体（生僻字/字形回退风险也不值得为这点收益背）。
