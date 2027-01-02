# Little Timer

Little Timer 是一个基于 Go、Gin、SQLite 和 WebView 开发的跨平台定时器应用，支持倒计时和正计时功能。前端使用 Preact、TypeScript、Vite 和 Tailwind CSS。

## 项目特点

- 🎯 **跨平台**：支持 Linux 和 Windows，Android 提供实验性的 Wails 构建流程
- ⚡ **可靠后端**：使用 Go、Gin 和 SQLite
- 🖥️ **桌面运行时**：可选 WebView 窗口，也可使用 HTTP-only 模式
- 🎨 **现代 UI**：基于 Preact + Tailwind CSS 的响应able 界面
- 🔄 **模块化架构**：清晰的前后端分离设计
- 📱 **移动友好**：支持触摸操作和移动端适配
- ✅ **待办管理**：任务树、项目、标签、排期、估时、依赖（`blocked_by`）、重复任务
- 🗂️ **多视图**：待办页提供列表 / 看板 / 日历三种视图，支持筛选与搜索
- 📥 **导入导出**：Markdown 清单与 JSON 往返
- 📊 **统计**：任务完成情况与专注时长统计（按任务 / 项目 / 天）
- 🔌 **MCP 接入**：无头 HTTP 服务，外部 Agent 可经 `/mcp` 或 `little-timer mcp` stdio 读写任务

## 待办与任务管理

- 任务支持自引用树（子任务）、项目、标签、排期、估时、手动评分与依赖（`blocked_by`）；被依赖的任务未完成时完成操作返回 409 `task_blocked`，可显式 `force` 跳过。
- 重复任务使用 RRULE 子集（`FREQ=DAILY` / `WEEKLY;BYDAY=…` / `MONTHLY`，支持 `COUNT` / `UNTIL`），完成后自动生成下一实例。
- 待办页提供列表 / 看板 / 日历三种视图；可按状态、项目、标签、关键字、日期筛选。
- Markdown 导入支持 `- [ ]` 清单与缩进子任务，行内可用 `#tag`、`@project:名称`、`@due:YYYY-MM-DD`、`@est:分钟`；JSON 导出再导入往返保持结构一致。
- 统计页展示任务完成情况与专注时长（`/api/stats/tasks`、`/api/stats/focus`）。
- 所有修改带 `version` 乐观锁，跨端编辑冲突 → 严格 409 + 提示重拉。

## 凭据安全

WebDAV / S3 备份凭据由**操作系统原生密钥服务**托管：Linux 走 Secret Service（D-Bus），Android 走 Keystore（优先 StrongBox 安全元件），Windows 走 DPAPI（`CryptProtectData`，绑定当前登录账户，零配置）。应用不再有主口令——保护边界是**你的操作系统登录账户**（桌面端）或**设备锁屏**（Android 端）。**不承诺硬件背书**（无 TPM 背书承诺）。

无头服务器没有系统密钥服务时，可用 `--keystore file --key-file <路径>` 把主密钥落到权限 0600 的文件里（见「无头运行与 MCP 接入」）。

依赖与故障排查：

- 桌面环境（GNOME / KDE / Cinnamon）通常自带密钥服务，开箱即用。
- **sway / 最小化安装**可能没有。运行 `gnome-keyring-daemon --daemonize --components=secrets`，或安装 KWallet / KeePassXC。
- 启动时检测不到密钥服务会**直接报错退出**并给出上述命令，而不是静默降级——带着不可解的凭据启动只会让人误以为凭据还在。
- **Windows（DPAPI）** 无需任何服务或守护进程，登录即用。DPAPI blob **无法跨账户/跨机使用**：换了 Windows 账户或搬了机器后既有凭据必然解不开（这是平台特性而非缺陷），在设置中执行"重置凭据"后重新填写即可恢复。
- **v1 遗留凭据文件**：落盘 envelope 的前缀是 `LTMSEKv2`，v1 文件（`LTMSECv1`）不再被读取——v1→v2 的迁移链已整体删除，v1 的主密钥派生方式不再受信任。从 v1 升级的机器上，既有 WebDAV / S3 备份凭据一律不可用，启动日志会给出「检测到不再支持的 v1 凭据文件」告警。**这不是密钥服务故障**，装 keyring、查 KWallet 都不解决问题：唯一出路是在设置中执行一次"重置凭据"清掉旧文件，再重新填写凭据。
- 篡改防护口径：对磁盘上凭据 blob 的任意单字节翻转，应用要么报错拒读、要么返回与原明文逐字节相同的结果——**凭据明文内容不可能被静默改写**；密文/MAC 尾部（blob 末 16 字节）的任意翻转必拒。

## Scheduler

`/schedule` 页面运行纯规则 Scheduler：按任务的手动评分（重要性 / 紧迫度 / 精力 / 语境）、习惯时段和固定工作窗口做确定性摆位。需要自动拆解或打分时，可由外部 Agent 经 MCP 读写任务（见「无头运行与 MCP 接入」）。

## 开源协议

本项目采用 [Apache License 2.0](./LICENSE) 协议，请遵照协议使用。

## 快速开始

### 桌面端（Linux / WSL / Windows）

默认开发流程会同时启动前端开发服务器和 Go HTTP 后端：

```bash
just go-dev
```

Linux 上也可以只运行 HTTP-only 后端（需要 C 编译器用于 go-sqlite3 cgo）：

```bash
cd neo-src
CC="zig cc" CGO_ENABLED=1 go run ./cmd/server serve --http-only
```

需要桌面 WebView 窗口时，使用 `just go-dev-webview`。Linux WebView 运行时依赖系统提供的 WebKitGTK：EL8/EL9 是 `webkit2gtk-4.0`，Ubuntu 22.04+ / Debian 12+ 是 `webkit2gtk-4.1`。源码构建默认链 4.0；只有 4.1 开发包的机器在 `justfile.local` 里设 `WEBVIEW_TAGS=webview,webkit41`。安装包已按此分变体，见下文「脚本构建与打包」。

Linux 安装包的桌面入口（应用菜单里的 Little Timer）默认以桌面形态启动：核心常驻托盘并拉起 `little-timer-ui` 窗口。关闭窗口后应用仍留在托盘，可从托盘菜单重新打开界面、进入轻量模式或退出，也可以用 `little-timer stop` 退出。桌面入口的「在浏览器中打开」动作改用系统浏览器（HTTP-only 服务）；桌面环境没有托盘宿主时核心照常常驻，再点一次图标会把窗口唤回。

### Android

⚠️ **当前状态**：Android 有基于 Wails 的实验性构建脚本，但仍需要本地 Android SDK、NDK 和 Gradle 环境，不代表 Android 发布版支持已经完成。可使用 `just apk` 构建调试 APK，或使用 `just apk-package` 仅执行 Gradle 打包。

## 无头运行与 MCP 接入

无桌面环境（Linux 服务器、容器、WSL）可以直接以 HTTP-only 模式运行后端；没有系统密钥服务时，用 `--keystore file` 把主密钥落到权限 0600 的文件里：

```bash
cd neo-src
CGO_ENABLED=1 go build -tags embed_ui -o bin/server ./cmd/server

./bin/server serve --http-only --host 127.0.0.1 --port 8081 \
  --db-path ~/.config/little_timer/little_timer.db \
  --keystore file --key-file ~/.config/little_timer/keystore.key
```

`--host` 决定监听地址，默认 `127.0.0.1`（只绑回环）。任务库是本机私人数据，绑到 `0.0.0.0` 会把它暴露到局域网与 VPN 网段；确需对外暴露时显式传 `--host 0.0.0.0`。`--cors-origin` 默认 `*`，服务端与前端同源部署时建议收紧成具体 origin（如 `http://127.0.0.1:8081`），避免任意网页通过浏览器读取本地任务数据。

服务端在同一端口暴露 MCP Streamable HTTP 端点 `http://127.0.0.1:8081/mcp`，与 `/api` 共用 Bearer token 鉴权。启用鉴权调用 `POST /api/auth/enable`（body `{"version":0}`）取回 token，之后 `/api` 与 `/mcp` 请求都需带 `Authorization: Bearer <token>`。仓库提供 systemd user unit 模板 `deploy/little-timer.service`，可按需复制到 `~/.config/systemd/user/` 并 `systemctl --user enable --now little-timer.service`。

### stdio 转发

不支持 Streamable HTTP 的客户端可以用 `mcp` 子命令启动 stdio 转发器；它只把请求转发到服务端 `/mcp`，不直接打开数据库：

```bash
./bin/server mcp --url http://127.0.0.1:8081 --token <token>
# 或通过环境变量
LITTLE_TIMER_URL=http://127.0.0.1:8081 LITTLE_TIMER_TOKEN=<token> ./bin/server mcp
```

`--url` 未传时读取 `LITTLE_TIMER_URL`，再回退到 `http://127.0.0.1:8080`；`--token` 未传时读取 `LITTLE_TIMER_TOKEN`。token 不会打印到输出或日志。

### OpenCode

`opencode.jsonc` 直接连 Streamable HTTP（推荐）：

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "little-timer": {
        "type": "remote",
        "url": "http://127.0.0.1:8081/mcp",
        "oauth": false,
        "headers": { "Authorization": "Bearer {env:LITTLE_TIMER_TOKEN}" }
      }
    }
  }
}
```

或走 stdio 转发（把 `/path/to/server` 换成实际可执行文件路径）：

```jsonc
{
  "mcp": {
    "servers": {
      "little-timer": {
        "type": "local",
        "command": ["/path/to/server", "mcp", "--url", "http://127.0.0.1:8081"],
        "environment": { "LITTLE_TIMER_TOKEN": "{env:LITTLE_TIMER_TOKEN}" }
      }
    }
  }
}
```

### AstrBot

在 `插件 → MCP` 新增服务器：

- **HTTP / SSE**：服务器 URL 填 `http://127.0.0.1:8081/mcp`，认证选 **Bearer Token** 并填入 token。
- **stdio**：选择 stdio 并导入下面的 JSON（把 `/path/to/server` 换成实际可执行文件路径）：

```json
{
  "command": "/path/to/server",
  "args": ["mcp", "--url", "http://127.0.0.1:8081"],
  "env": { "LITTLE_TIMER_TOKEN": "<token>" }
}
```

> AstrBot 的 stdio 命令白名单默认只放行 python/node/uv 等解释器。若提示命令不允许，把可执行文件加入环境变量 `ASTRBOT_MCP_STDIO_ALLOWED_COMMANDS`，或改用上面的 Streamable HTTP 方式。

## 依赖与环境要求

- **Go**：使用 `neo-src/go.mod` 声明的 Go 1.25.0
- **Node.js + pnpm**：用于前端开发与构建（前端代码位于 assets/）
- **C 编译器**：`just go-build` / `just go-dev` 需要 gcc、clang、cc 或 `zig cc`（自动探测，优先级递减）。go-sqlite3 需要 cgo，无 C 编译器会导致运行时 "go-sqlite3 requires cgo" 错误。`just` 配方在文件顶部以 `export CC := …` + `export CGO_ENABLED := "1"` 自动设置 cgo 环境并选择编译器。
- **系统库**（仅桌面 WebView 模式）：GTK3 + 对应发行版的 WebKitGTK（EL8/EL9 为 `webkit2gtk-4.0`，Ubuntu 22.04+ / Debian 12+ 为 `webkit2gtk-4.1`）；构建包还需要各自的 `-devel` / `-dev`。源码构建默认链 4.0，4.1 用 `WEBVIEW_TAGS=webview,webkit41`。缺少此库时 WebView 窗口模式运行时 panic，HTTP-only 模式不受影响。

> 若你只运行后端，HTTP-only 模式默认使用已存在的前端产物；需要修改 UI 时请看下方“前端开发与构建流程”。

## 前端开发与构建流程

进入前端目录并安装依赖：

```bash
cd assets
pnpm install
```

本地开发（HMR）：

```bash
pnpm run dev
```

生产构建（输出到 assets/dist）：

```bash
pnpm run build
```

代码检查：

```bash
pnpm run lint
```

## 脚本构建与打包

Go 构建（go-sqlite3 是 cgo-only，需要 C 编译器；`justfile` 会自动探测 gcc / clang / `zig cc`）：

```bash
just go-build        # → neo-src/bin/server
just go-dev          # 前端 dev server + Go 后端，一起起
```

**在 Windows 上开发**：见 [docs/windows-msys2-dev.md](docs/windows-msys2-dev.md) ——
msys2 下的工具链、cgo 环境变量、HTTP-only 与原生 WebView 两种形态的跑法。

打包脚本：

```bash
just package 1.0.0        # tar.gz（embed_ui，无 webview 依赖）
just package-linux 1.0.0  # rpm + deb；也可分开跑 package-rpm / package-deb
bash scripts/package-windows.sh 1.0.0   # Windows：NSIS 安装器 + 便携 zip（需 NSIS）
```

Linux 安装包按系统 WebKit 分两个变体，不能互换：rpm 链 `webkit2gtk-4.0`（EL8/EL9），deb 链 `webkit2gtk-4.1`（Ubuntu 22.04+ / Debian 12+）。宿主机没有对应开发包时脚本自动进容器构建（需要 docker）。包依赖里带 `gnome-keyring` 推荐项，没有 Secret Service 的机器首启会按 `README` 的凭据口径报错退出。

## 桌面 WebView 容器构建 (podman)

**为什么需要容器构建**：AlmaLinux/RHEL9 缺少 GTK3 / WebKitGTK 开发包，无法在本地直接编译 `-tags webview` 的桌面 WebView 版本，因此借助 podman 容器提供完整的构建环境。

**如何使用**：

```bash
just webview-image            # 构建/拉取带 WebView 依赖的构建镜像
just webview-build-container  # 在容器内编译 -tags webview 的桌面版本
```

**构建代理（Proxy）**：构建期代理通过 `HTTP_PROXY` / `HTTPS_PROXY` / `http_proxy` / `https_proxy` 环境变量透传进容器。容器以 `--network=host` 运行，因此容器内 `localhost:7897` 即指向宿主机的 Clash 代理。若 Clash 走的是本地 HTTP 代理（非 TUN 模式），必须同时设置**大写和小写**两套代理环境变量，否则部分工具链/依赖下载可能不走代理。

**前置条件**：

1. **需要 podman**：建议使用 rootless（无 root）模式——若用 rootful 运行，容器内写入的文件会归 root 所有，宿主侧难以直接清理/修改。
2. **SELinux 绑定挂载**：宿主为 SELinux Enforcing 时需要给 bind mount 加 `:Z` 重新打标签（否则容器读不到宿主目录）；若 `:Z` 不合适，可回退用 `--security-opt label=disable`。注意 `:Z` 会对整个工作区目录持久地重新标记 SELinux 上下文。
3. **代理变量成对设置**：如上所述，`HTTP_PROXY`/`http_proxy`、`HTTPS_PROXY`/`https_proxy` 需同时配置。

## 配置说明

运行时配置已改为 SQLite 持久化，不再读取 `settings.toml`。

- 主数据库：`little_timer.db`（默认在程序工作目录）
- 设置项：存储在 SQLite 的 settings 相关表中
- 预设与习惯：统一存储在 SQLite 中

可通过接口查看/更新设置：

- `GET /api/settings`
- `POST /api/settings`

## 关于工具使用

```bash
# 构建 Go 后端并运行静态检查
just go-build
just go-vet

# 查看可用任务
just --list
```

## 常见问题

**Q：为什么编译失败？**
A：确认 Go 1.25.0、Node.js 和 pnpm 已安装。嵌入前端时还要先在 `assets/` 执行 `pnpm run build`。

**Q：运行时报 "go-sqlite3 requires cgo"？**
A：go-sqlite3 是 cgo-only 驱动。`just go-dev` / `just go-build` 已自动通过 justfile 顶部的 `export CC` / `export CGO_ENABLED` 设置 cgo 环境。手动执行 `go run` 时需加 `CC="zig cc" CGO_ENABLED=1` 前缀（或用 gcc/clang，无需显式设置 CC）。

**Q：编译很慢？**
A：首次构建会下载 Go 和前端依赖，后续构建会使用本地缓存。

**Q：我想了解更多技术细节？**
A：参考 [neo-src/](./neo-src/) 和 [android/](./android/) 目录。
